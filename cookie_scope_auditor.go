package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while validating and selecting cookies.
var (
	ErrInvalidConfig  = errors.New("invalid cookie config")
	ErrInvalidCookie  = errors.New("invalid cookie")
	ErrCookiePrefix   = errors.New("cookie prefix violation")
	ErrDomainMismatch = errors.New("cookie domain mismatch")
	ErrPathMismatch   = errors.New("cookie path mismatch")
	ErrCookieBudget   = errors.New("cookie budget exhausted")
	ErrBadSnapshot    = errors.New("malformed cookie snapshot")
)

// SameSite values accepted by the auditor.
const (
	SameSiteLax    = "Lax"
	SameSiteStrict = "Strict"
	SameSiteNone   = "None"
)

// Audit issue codes reported for stored cookies.
const (
	IssueMissingSecure = "missing_secure"
	IssueDomainScope   = "domain_scope"
	IssueSessionCookie = "session_cookie"
)

// Severity values attached to audit issues; higher means more urgent.
const (
	issueSeverityMissingSecure = 3
	issueSeverityDomainScope   = 2
	issueSeveritySessionCookie = 1
)

const snapshotVersion = 1

// CookieConfig carries the hard limits of the cookie jar.
type CookieConfig struct {
	MaxCookies     int
	MaxCookieBytes int
}

// Origin is one request context used for storing or selecting cookies.
type Origin struct {
	Host   string
	Path   string
	Secure bool
}

// CookieRecord is one stored cookie and its effective attributes.
type CookieRecord struct {
	Name        string
	Value       string
	Domain      string
	Path        string
	SameSite    string
	Secure      bool
	HttpOnly    bool
	HostOnly    bool
	Deleted     bool
	ExpiresTick int64
	Created     int
}

// AuditIssue is one security weakness found in the stored jar.
type AuditIssue struct {
	Name     string
	Domain   string
	Path     string
	Code     string
	Severity int
}

// cookieKey is the name/domain/path triple that identifies one credential.
type cookieKey struct {
	Name   string
	Domain string
	Path   string
}

// storedCookie keeps the public record together with expiry knowledge that is
// not represented by a single tick value (a session cookie has no expiry).
type storedCookie struct {
	Record    CookieRecord
	HasExpiry bool
}

// snapshotEnvelope is the versioned, stdlib-only serialized jar state.
type snapshotEnvelope struct {
	Version int              `json:"version"`
	Config  CookieConfig     `json:"config"`
	Seq     int              `json:"seq"`
	Cookies []snapshotCookie `json:"cookies"`
}

type snapshotCookie struct {
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	Path        string `json:"path"`
	Value       string `json:"value"`
	SameSite    string `json:"same_site"`
	Secure      bool   `json:"secure"`
	HttpOnly    bool   `json:"http_only"`
	HostOnly    bool   `json:"host_only"`
	Deleted     bool   `json:"deleted"`
	ExpiresTick int64  `json:"expires_tick"`
	Created     int    `json:"created"`
	HasExpiry   bool   `json:"has_expiry"`
}

// CookieScopeAuditor owns the cookie jar keyed by name, domain and path.
type CookieScopeAuditor struct {
	cfg     CookieConfig
	mu      sync.Mutex
	cookies map[cookieKey]storedCookie
	seq     int
}

// NewCookieScopeAuditor builds an empty auditor with the given limits.
func NewCookieScopeAuditor(cfg CookieConfig) *CookieScopeAuditor {
	return &CookieScopeAuditor{
		cfg:     cfg,
		cookies: make(map[cookieKey]storedCookie),
	}
}

// Config returns the limits the auditor was built with.
func (a *CookieScopeAuditor) Config() CookieConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Store validates one Set-Cookie declaration and writes or deletes its record.
//
// All validation and the triple/budget/creation-order decision happen under one
// lock, so concurrent writes to the same triple leave exactly one value and
// budget accounting is atomic.
func (a *CookieScopeAuditor) Store(origin Origin, setCookie string, tick int64) (CookieRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(setCookie) > a.cfg.MaxCookieBytes {
		return CookieRecord{}, ErrInvalidCookie
	}

	record, key, hasExpiry, err := parseSetCookie(origin, setCookie, tick)
	if err != nil {
		return CookieRecord{}, err
	}

	if record.Deleted {
		delete(a.cookies, key)
		return record, nil
	}

	if existing, ok := a.cookies[key]; ok {
		// Re-writing the same triple replaces value and attributes but keeps
		// the first creation order.
		record.Created = existing.Record.Created
		a.cookies[key] = storedCookie{Record: record, HasExpiry: hasExpiry}
		return record, nil
	}

	if len(a.cookies) >= a.cfg.MaxCookies {
		return CookieRecord{}, ErrCookieBudget
	}

	a.seq++
	record.Created = a.seq
	a.cookies[key] = storedCookie{Record: record, HasExpiry: hasExpiry}
	return record, nil
}

// Select returns the cookies that should be sent for one request context.
// The returned slice is a fresh copy ordered by longest path first, then by
// first creation order.
func (a *CookieScopeAuditor) Select(origin Origin, tick int64) []CookieRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	selected := make([]CookieRecord, 0, len(a.cookies))
	for _, stored := range a.cookies {
		record := stored.Record
		if stored.HasExpiry && tick >= record.ExpiresTick {
			continue
		}
		if record.Secure && !origin.Secure {
			continue
		}
		if !hostMatches(record, origin.Host) {
			continue
		}
		if !pathMatches(record.Path, origin.Path) {
			continue
		}
		selected = append(selected, record)
	}

	sort.SliceStable(selected, func(i, j int) bool {
		if len(selected[i].Path) != len(selected[j].Path) {
			return len(selected[i].Path) > len(selected[j].Path)
		}
		if selected[i].Created != selected[j].Created {
			return selected[i].Created < selected[j].Created
		}
		return recordIdentityLess(selected[i], selected[j])
	})
	return selected
}

// Remove deletes every stored record with the given name and reports the count.
func (a *CookieScopeAuditor) Remove(name string) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	removed := 0
	for key := range a.cookies {
		if key.Name == name {
			delete(a.cookies, key)
			removed++
		}
	}
	return removed
}

// Audit reports the security issues found in the stored records. Issues are
// sorted by name, domain, path and issue code for stable output.
func (a *CookieScopeAuditor) Audit(tick int64) []AuditIssue {
	a.mu.Lock()
	defer a.mu.Unlock()

	issues := make([]AuditIssue, 0)
	for _, stored := range a.cookies {
		record := stored.Record
		if !record.Secure {
			issues = append(issues, AuditIssue{
				Name:     record.Name,
				Domain:   record.Domain,
				Path:     record.Path,
				Code:     IssueMissingSecure,
				Severity: issueSeverityMissingSecure,
			})
		}
		if !record.HostOnly {
			issues = append(issues, AuditIssue{
				Name:     record.Name,
				Domain:   record.Domain,
				Path:     record.Path,
				Code:     IssueDomainScope,
				Severity: issueSeverityDomainScope,
			})
		}
		if !stored.HasExpiry {
			issues = append(issues, AuditIssue{
				Name:     record.Name,
				Domain:   record.Domain,
				Path:     record.Path,
				Code:     IssueSessionCookie,
				Severity: issueSeveritySessionCookie,
			})
		}
	}

	sort.SliceStable(issues, func(i, j int) bool {
		left, right := issues[i], issues[j]
		if left.Name != right.Name {
			return left.Name < right.Name
		}
		if left.Domain != right.Domain {
			return left.Domain < right.Domain
		}
		if left.Path != right.Path {
			return left.Path < right.Path
		}
		return left.Code < right.Code
	})
	return issues
}

// Cookies returns every stored record in first-creation order as copies.
func (a *CookieScopeAuditor) Cookies() []CookieRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	records := make([]CookieRecord, 0, len(a.cookies))
	for _, stored := range a.cookies {
		records = append(records, stored.Record)
	}
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Created != records[j].Created {
			return records[i].Created < records[j].Created
		}
		return recordIdentityLess(records[i], records[j])
	})
	return records
}

// Count returns the number of stored records.
func (a *CookieScopeAuditor) Count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.cookies)
}

// Snapshot exports the jar, its creation counter and the active config.
func (a *CookieScopeAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	keys := make([]cookieKey, 0, len(a.cookies))
	for key := range a.cookies {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return a.cookies[keys[i]].Record.Created < a.cookies[keys[j]].Record.Created
	})

	envelope := snapshotEnvelope{
		Version: snapshotVersion,
		Config:  a.cfg,
		Seq:     a.seq,
		Cookies: make([]snapshotCookie, 0, len(keys)),
	}
	for _, key := range keys {
		stored := a.cookies[key]
		record := stored.Record
		envelope.Cookies = append(envelope.Cookies, snapshotCookie{
			Name:        key.Name,
			Domain:      key.Domain,
			Path:        key.Path,
			Value:       record.Value,
			SameSite:    record.SameSite,
			Secure:      record.Secure,
			HttpOnly:    record.HttpOnly,
			HostOnly:    record.HostOnly,
			Deleted:     record.Deleted,
			ExpiresTick: record.ExpiresTick,
			Created:     record.Created,
			HasExpiry:   stored.HasExpiry,
		})
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode cookie snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole jar from a snapshot. Any malformed snapshot is
// reported as ErrBadSnapshot and leaves the current jar untouched.
func (a *CookieScopeAuditor) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, envelope.Version)
	}

	restored := make(map[cookieKey]storedCookie, len(envelope.Cookies))
	maxCreated := 0
	for _, item := range envelope.Cookies {
		if item.Name == "" || !strings.HasPrefix(item.Path, "/") {
			return fmt.Errorf("%w: record with invalid identity", ErrBadSnapshot)
		}
		key := cookieKey{Name: item.Name, Domain: item.Domain, Path: item.Path}
		sameSite := item.SameSite
		if sameSite == "" {
			sameSite = SameSiteLax
		}
		record := CookieRecord{
			Name:        item.Name,
			Value:       item.Value,
			Domain:      item.Domain,
			Path:        item.Path,
			SameSite:    sameSite,
			Secure:      item.Secure,
			HttpOnly:    item.HttpOnly,
			HostOnly:    item.HostOnly,
			Deleted:     item.Deleted,
			ExpiresTick: item.ExpiresTick,
			Created:     item.Created,
		}
		restored[key] = storedCookie{Record: record, HasExpiry: item.HasExpiry}
		if item.Created > maxCreated {
			maxCreated = item.Created
		}
	}

	seq := envelope.Seq
	if seq < maxCreated {
		seq = maxCreated
	}

	a.mu.Lock()
	a.cfg = envelope.Config
	a.seq = seq
	a.cookies = restored
	a.mu.Unlock()
	return nil
}

// parseSetCookie turns one raw Set-Cookie value into a validated record and its
// storage key. It returns the resolved HasExpiry flag separately because a
// zero ExpiresTick is also a valid expiry instant on the logical scale.
func parseSetCookie(origin Origin, raw string, tick int64) (CookieRecord, cookieKey, bool, error) {
	segments := strings.Split(raw, ";")
	pair := strings.TrimSpace(segments[0])
	namePart, value, _ := strings.Cut(pair, "=")
	name := strings.TrimSpace(namePart)
	if !isToken(name) {
		return CookieRecord{}, cookieKey{}, false, ErrInvalidCookie
	}

	record := CookieRecord{
		Name:     name,
		Value:    value,
		SameSite: SameSiteLax,
	}

	seenAttributes := make(map[string]struct{})
	hasDomain := false
	domainValue := ""
	hasPath := false
	pathValue := ""
	hasMaxAge := false
	maxAge := int64(0)
	hasExpires := false
	expiresValue := ""

	for _, segment := range segments[1:] {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}

		attributeNameRaw, attributeValue, hasValue := strings.Cut(segment, "=")
		attributeName := strings.ToLower(strings.TrimSpace(attributeNameRaw))
		attributeValue = strings.TrimSpace(attributeValue)

		if _, duplicate := seenAttributes[attributeName]; duplicate {
			return CookieRecord{}, cookieKey{}, false, ErrInvalidCookie
		}
		seenAttributes[attributeName] = struct{}{}

		switch attributeName {
		case "secure":
			if hasValue {
				return CookieRecord{}, cookieKey{}, false, ErrInvalidCookie
			}
			record.Secure = true
		case "httponly":
			if hasValue {
				return CookieRecord{}, cookieKey{}, false, ErrInvalidCookie
			}
			record.HttpOnly = true
		case "path":
			hasPath = true
			pathValue = attributeValue
		case "domain":
			hasDomain = true
			domainValue = attributeValue
		case "samesite":
			switch strings.ToLower(attributeValue) {
			case strings.ToLower(SameSiteLax):
				record.SameSite = SameSiteLax
			case strings.ToLower(SameSiteStrict):
				record.SameSite = SameSiteStrict
			case strings.ToLower(SameSiteNone):
				record.SameSite = SameSiteNone
			default:
				return CookieRecord{}, cookieKey{}, false, ErrInvalidCookie
			}
		case "max-age":
			parsed, err := strconv.ParseInt(attributeValue, 10, 64)
			if err != nil {
				return CookieRecord{}, cookieKey{}, false, ErrInvalidCookie
			}
			hasMaxAge = true
			maxAge = parsed
		case "expires":
			hasExpires = true
			expiresValue = attributeValue
		default:
			// Unknown attributes are ignored.
		}
	}

	host := strings.ToLower(strings.TrimSpace(origin.Host))
	if hasDomain {
		domain := strings.ToLower(strings.TrimSpace(domainValue))
		// Remove exactly one leading dot before label-boundary matching.
		domain = strings.TrimPrefix(domain, ".")
		if isIPLiteral(host) {
			return CookieRecord{}, cookieKey{}, false, ErrDomainMismatch
		}
		if !domainSuffixMatch(host, domain) {
			return CookieRecord{}, cookieKey{}, false, ErrDomainMismatch
		}
		record.Domain = domain
		record.HostOnly = false
	} else {
		record.Domain = host
		record.HostOnly = true
	}

	if !hasPath {
		record.Path = defaultCookiePath(origin.Path)
	} else {
		path := strings.TrimSpace(pathValue)
		if !strings.HasPrefix(path, "/") || !pathScopesCompatible(path, origin.Path) {
			return CookieRecord{}, cookieKey{}, false, ErrPathMismatch
		}
		record.Path = path
	}

	// Case-sensitive prefix policies.
	if strings.HasPrefix(name, "__Host-") {
		if !record.Secure || record.Path != "/" || hasDomain {
			return CookieRecord{}, cookieKey{}, false, ErrCookiePrefix
		}
	}
	if strings.HasPrefix(name, "__Secure-") && !record.Secure {
		return CookieRecord{}, cookieKey{}, false, ErrCookiePrefix
	}
	if record.SameSite == SameSiteNone && !record.Secure {
		return CookieRecord{}, cookieKey{}, false, ErrCookiePrefix
	}

	key := cookieKey{Name: name, Domain: record.Domain, Path: record.Path}

	switch {
	case hasMaxAge:
		if maxAge <= 0 {
			record.Deleted = true
			return record, key, false, nil
		}
		record.ExpiresTick = tick + maxAge
		return record, key, true, nil
	case hasExpires:
		expiresAt, err := http.ParseTime(expiresValue)
		if err != nil {
			return CookieRecord{}, cookieKey{}, false, ErrInvalidCookie
		}
		record.ExpiresTick = expiresAt.Unix()
		return record, key, true, nil
	default:
		record.ExpiresTick = 0
		return record, key, false, nil
	}
}

// isToken reports whether value is an RFC 7230 token.
func isToken(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if !isTokenChar(value[i]) {
			return false
		}
	}
	return true
}

func isTokenChar(char byte) bool {
	switch {
	case char >= 'a' && char <= 'z':
		return true
	case char >= 'A' && char <= 'Z':
		return true
	case char >= '0' && char <= '9':
		return true
	}
	switch char {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}

// defaultCookiePath implements the RFC 6265 default-path rule: the directory
// of the request path, i.e. everything up to but not including the last
// slash (a path with a single leading slash defaults to "/").
func defaultCookiePath(requestPath string) string {
	if requestPath == "" || !strings.HasPrefix(requestPath, "/") {
		return "/"
	}
	lastSlash := strings.LastIndexByte(requestPath, '/')
	if lastSlash <= 0 {
		return "/"
	}
	return requestPath[:lastSlash]
}

// domainSuffixMatch reports whether host is the domain itself or a subdomain
// separated from it by a dot on a label boundary.
func domainSuffixMatch(host, domain string) bool {
	if domain == "" {
		return false
	}
	if host == domain {
		return true
	}
	return strings.HasSuffix(host, "."+domain)
}

// hostMatches applies host-only exact matching or domain label-boundary
// suffix matching.
func hostMatches(record CookieRecord, requestHost string) bool {
	host := strings.ToLower(strings.TrimSpace(requestHost))
	domain := strings.ToLower(record.Domain)
	if record.HostOnly {
		return host == domain
	}
	return domainSuffixMatch(host, domain)
}

// pathMatches applies directory-boundary path matching.
func pathMatches(cookiePath, requestPath string) bool {
	if requestPath == "" {
		requestPath = "/"
	}
	if cookiePath == requestPath {
		return true
	}
	if !strings.HasPrefix(requestPath, cookiePath) {
		return false
	}
	if strings.HasSuffix(cookiePath, "/") {
		return true
	}
	return requestPath[len(cookiePath)] == '/'
}

// pathScopesCompatible validates an explicit Path against the request path at
// store time. The declared path must be absolute and the two scopes must
// overlap on a directory boundary in either direction: the cookie path is a
// directory prefix of the request path, or the request path is a directory
// prefix of the cookie path. Disjoint scopes such as Path=/other against
// /app/page are rejected.
func pathScopesCompatible(cookiePath, requestPath string) bool {
	if requestPath == "" {
		requestPath = "/"
	}
	return pathMatches(cookiePath, requestPath) || pathMatches(requestPath, cookiePath)
}

// isIPLiteral reports whether host is an IP literal (bracketed IPv6 allowed).
func isIPLiteral(host string) bool {
	literal := host
	if strings.HasPrefix(literal, "[") {
		if closing := strings.IndexByte(literal, ']'); closing > 0 {
			literal = literal[1:closing]
		}
	}
	return net.ParseIP(literal) != nil
}

// recordIdentityLess provides a total deterministic tie-break for records
// that share path length and creation order.
func recordIdentityLess(left, right CookieRecord) bool {
	if left.Name != right.Name {
		return left.Name < right.Name
	}
	if left.Domain != right.Domain {
		return left.Domain < right.Domain
	}
	return left.Path < right.Path
}
