package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the CORS auditor.
var (
	ErrInvalidEndpoint    = errors.New("invalid endpoint")
	ErrEndpointExists     = errors.New("endpoint already registered")
	ErrEndpointLimit      = errors.New("endpoint limit reached")
	ErrEndpointNotFound   = errors.New("endpoint not found")
	ErrInvalidPolicy      = errors.New("invalid cors policy")
	ErrCredentialWildcard = errors.New("wildcard origin cannot allow credentials")
	ErrInvalidOrigin      = errors.New("invalid origin")
	ErrOriginDenied       = errors.New("origin denied")
	ErrInvalidMethod      = errors.New("invalid method")
	ErrMethodNotAllowed   = errors.New("method not allowed")
	ErrHeaderNotAllowed   = errors.New("header not allowed")
	ErrCredentialsDenied  = errors.New("credentials not allowed")
	ErrPreflightRequired  = errors.New("preflight required")
	ErrBadSnapshot        = errors.New("malformed cors snapshot")
)

// CorsConfig carries the endpoint and preflight cache limits.
type CorsConfig struct {
	MaxEndpoints    int
	MaxCacheEntries int
	MaxAgeCap       time.Duration
}

// CorsPolicy is one endpoint policy before normalization.
type CorsPolicy struct {
	AllowedOrigins   []string
	AllowCredentials bool
	AllowedMethods   []string
	AllowedHeaders   []string
	MaxAge           time.Duration
}

// PolicyRevision is the normalized active policy of one endpoint.
type PolicyRevision struct {
	EndpointID       string
	Revision         uint64
	AllowedOrigins   []string
	AllowCredentials bool
	AllowedMethods   []string
	AllowedHeaders   []string
	MaxAge           time.Duration
}

// PreflightGrant is the cached result of one successful preflight.
type PreflightGrant struct {
	EndpointID string
	Origin     string
	Method     string
	Headers    []string
	Revision   uint64
	ExpiresAt  time.Time
}

// ActualDecision reports one allowed actual request.
type ActualDecision struct {
	EndpointID       string
	Origin           string
	Method           string
	AllowOrigin      string
	AllowCredentials bool
	CacheHit         bool
	Revision         uint64
}

type policyRecord struct {
	origins     []string
	originSet   map[string]bool
	wildcard    bool
	credentials bool
	methods     map[string]bool
	headers     map[string]bool
	headerAll   bool
	maxAge      time.Duration
	revision    uint64
}

type grantRecord struct {
	origin    string
	method    string
	headers   map[string]bool
	revision  uint64
	expiresAt time.Time
}

type endpointRecord struct {
	endpointID string
	policy     *policyRecord
	grants     map[string]*grantRecord
}

// CorsPreflightArbiter owns endpoint policies and preflight caches.
type CorsPreflightArbiter struct {
	cfg CorsConfig

	mu        sync.Mutex
	now       time.Time
	endpoints map[string]*endpointRecord
}

// NewCorsPreflightArbiter builds an empty auditor with the given limits.
func NewCorsPreflightArbiter(cfg CorsConfig) *CorsPreflightArbiter {
	return &CorsPreflightArbiter{cfg: cfg, endpoints: make(map[string]*endpointRecord)}
}

// Config returns the limits the auditor was built with.
func (g *CorsPreflightArbiter) Config() CorsConfig {
	return g.cfg
}

// SetNow moves the module clock used for preflight expiry.
func (g *CorsPreflightArbiter) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// SetPolicy installs a normalized policy and invalidates old preflights.
func (g *CorsPreflightArbiter) SetPolicy(endpointID string, policy CorsPolicy) (PolicyRevision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(endpointID) == "" {
		return PolicyRevision{}, ErrInvalidEndpoint
	}
	if _, exists := g.endpoints[endpointID]; !exists && len(g.endpoints) >= g.cfg.MaxEndpoints {
		return PolicyRevision{}, ErrEndpointLimit
	}

	record, err := buildPolicyRecord(policy, g.cfg.MaxAgeCap)
	if err != nil {
		return PolicyRevision{}, err
	}

	ep, exists := g.endpoints[endpointID]
	if !exists {
		ep = &endpointRecord{endpointID: endpointID, grants: make(map[string]*grantRecord)}
		g.endpoints[endpointID] = ep
		record.revision = 1
	} else {
		record.revision = ep.policy.revision + 1
	}
	ep.policy = record
	ep.grants = make(map[string]*grantRecord)

	return record.revisionState(endpointID), nil
}

// PolicyOf returns the active policy of one endpoint.
func (g *CorsPreflightArbiter) PolicyOf(endpointID string) (PolicyRevision, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ep, ok := g.endpoints[endpointID]
	if !ok || ep.policy == nil {
		return PolicyRevision{}, false
	}
	return ep.policy.revisionState(endpointID), true
}

// Preflight evaluates a preflight request and caches its grant.
func (g *CorsPreflightArbiter) Preflight(endpointID, origin, method string, headers []string) (PreflightGrant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ep, err := g.endpointLocked(endpointID)
	if err != nil {
		return PreflightGrant{}, err
	}
	policy := ep.policy

	normMethod, err := normalizeMethod(method)
	if err != nil {
		return PreflightGrant{}, err
	}
	normHeaders, err := normalizeHeaders(headers)
	if err != nil {
		return PreflightGrant{}, err
	}
	normOrigin, err := normalizeOrigin(origin)
	if err != nil {
		return PreflightGrant{}, err
	}
	if _, err := policy.matchOrigin(normOrigin); err != nil {
		return PreflightGrant{}, err
	}
	if !policy.methods[normMethod] {
		return PreflightGrant{}, ErrMethodNotAllowed
	}
	for _, header := range normHeaders {
		if !policy.headerAllowed(header) {
			return PreflightGrant{}, ErrHeaderNotAllowed
		}
	}

	expiresAt := g.nowLocked().Add(policy.maxAge)
	key := originKey(normOrigin, normMethod)
	if existing := ep.grants[key]; existing != nil {
		existing.origin = normOrigin
		existing.method = normMethod
		existing.headers = headerSet(normHeaders)
		existing.revision = policy.revision
		existing.expiresAt = expiresAt
	} else {
		g.evictForCapLocked(ep)
		ep.grants[key] = &grantRecord{
			origin:    normOrigin,
			method:    normMethod,
			headers:   headerSet(normHeaders),
			revision:  policy.revision,
			expiresAt: expiresAt,
		}
	}

	return PreflightGrant{
		EndpointID: endpointID,
		Origin:     normOrigin,
		Method:     normMethod,
		Headers:    append([]string(nil), normHeaders...),
		Revision:   policy.revision,
		ExpiresAt:  expiresAt,
	}, nil
}

// CheckActual evaluates one actual cross-origin request.
func (g *CorsPreflightArbiter) CheckActual(endpointID, origin, method string, headers []string, withCredentials bool) (ActualDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ep, err := g.endpointLocked(endpointID)
	if err != nil {
		return ActualDecision{}, err
	}
	policy := ep.policy

	normMethod, err := normalizeMethod(method)
	if err != nil {
		return ActualDecision{}, err
	}
	normHeaders, err := normalizeHeaders(headers)
	if err != nil {
		return ActualDecision{}, err
	}
	normOrigin, err := normalizeOrigin(origin)
	if err != nil {
		return ActualDecision{}, err
	}
	allowOrigin, err := policy.matchOrigin(normOrigin)
	if err != nil {
		return ActualDecision{}, err
	}
	if withCredentials && !policy.credentials {
		return ActualDecision{}, ErrCredentialsDenied
	}

	decision := ActualDecision{
		EndpointID:       endpointID,
		Origin:           normOrigin,
		Method:           normMethod,
		AllowOrigin:      allowOrigin,
		AllowCredentials: policy.credentials,
		Revision:         policy.revision,
	}

	if isSimpleActual(normMethod, normHeaders) {
		return decision, nil
	}

	grant, ok := ep.grants[originKey(normOrigin, normMethod)]
	if !ok || grant.revision != policy.revision || !grant.expiresAt.After(g.nowLocked()) {
		return ActualDecision{}, ErrPreflightRequired
	}
	for _, header := range normHeaders {
		if !grant.headers[header] {
			return ActualDecision{}, ErrPreflightRequired
		}
	}

	decision.CacheHit = true
	decision.Revision = grant.revision
	return decision, nil
}

// Invalidate drops every cached preflight of one endpoint.
func (g *CorsPreflightArbiter) Invalidate(endpointID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	ep, ok := g.endpoints[endpointID]
	if !ok {
		return -1
	}
	removed := len(ep.grants)
	ep.grants = make(map[string]*grantRecord)
	return removed
}

// CacheSize returns the number of cached preflights of one endpoint.
func (g *CorsPreflightArbiter) CacheSize(endpointID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	ep, ok := g.endpoints[endpointID]
	if !ok {
		return 0
	}
	return len(ep.grants)
}

// SweepExpired drops expired preflight grants and reports the count.
func (g *CorsPreflightArbiter) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.nowLocked()
	removed := 0
	for _, ep := range g.endpoints {
		for key, grant := range ep.grants {
			if !grant.expiresAt.After(now) {
				delete(ep.grants, key)
				removed++
			}
		}
	}
	return removed
}

// EndpointCount returns the number of registered endpoints.
func (g *CorsPreflightArbiter) EndpointCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.endpoints)
}

// Snapshot exports policies, revisions and cached preflights.
func (g *CorsPreflightArbiter) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return marshalCorsSnapshot(g)
}

// Restore replaces the whole auditor state from a snapshot.
func (g *CorsPreflightArbiter) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot corsSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	restored := make(map[string]*endpointRecord, len(snapshot.Endpoints))
	for _, item := range snapshot.Endpoints {
		if strings.TrimSpace(item.EndpointID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[item.EndpointID]; duplicate {
			return ErrBadSnapshot
		}
		policy, err := restorePolicyRecord(item)
		if err != nil {
			return err
		}
		grants := make(map[string]*grantRecord)
		for _, itemGrant := range item.Grants {
			if itemGrant.Revision < 1 || itemGrant.Revision > policy.revision {
				return ErrBadSnapshot
			}
			origin, err := normalizeOrigin(itemGrant.Origin)
			if err != nil || origin != itemGrant.Origin {
				return ErrBadSnapshot
			}
			method, err := normalizeMethod(itemGrant.Method)
			if err != nil || method != itemGrant.Method {
				return ErrBadSnapshot
			}
			headers, err := normalizeHeaders(itemGrant.Headers)
			if err != nil {
				return ErrBadSnapshot
			}
			key := originKey(origin, method)
			grants[key] = &grantRecord{
				origin:    origin,
				method:    method,
				headers:   headerSet(headers),
				revision:  itemGrant.Revision,
				expiresAt: itemGrant.ExpiresAt,
			}
		}
		restored[item.EndpointID] = &endpointRecord{
			endpointID: item.EndpointID,
			policy:     policy,
			grants:     grants,
		}
	}

	g.endpoints = restored
	return nil
}

// nowLocked returns the controlled clock when one was installed, otherwise
// the wall clock. Callers must hold g.mu.
func (g *CorsPreflightArbiter) nowLocked() time.Time {
	if g.now.IsZero() {
		return time.Now()
	}
	return g.now
}

// buildPolicyRecord normalizes and validates one incoming policy without
// touching arbiter state.
func buildPolicyRecord(policy CorsPolicy, maxAgeCap time.Duration) (*policyRecord, error) {
	if len(policy.AllowedOrigins) == 0 {
		return nil, ErrInvalidPolicy
	}
	if len(policy.AllowedMethods) == 0 {
		return nil, ErrInvalidPolicy
	}
	if policy.MaxAge <= 0 {
		return nil, ErrInvalidPolicy
	}

	record := &policyRecord{
		originSet:   make(map[string]bool),
		methods:     make(map[string]bool),
		headers:     make(map[string]bool),
		credentials: policy.AllowCredentials,
	}

	seenOrigins := make(map[string]bool, len(policy.AllowedOrigins))
	origins := make([]string, 0, len(policy.AllowedOrigins))
	for _, raw := range policy.AllowedOrigins {
		normalized := "*"
		if raw != "*" {
			norm, err := normalizeOrigin(raw)
			if err != nil {
				return nil, err
			}
			normalized = norm
		}
		if seenOrigins[normalized] {
			continue
		}
		seenOrigins[normalized] = true
		origins = append(origins, normalized)
		if normalized == "*" {
			record.wildcard = true
		} else {
			record.originSet[normalized] = true
		}
	}
	if record.wildcard && len(origins) > 1 {
		return nil, ErrInvalidPolicy
	}
	if record.wildcard && record.credentials {
		return nil, ErrCredentialWildcard
	}

	for _, raw := range policy.AllowedMethods {
		method, err := normalizeMethod(raw)
		if err != nil {
			return nil, err
		}
		record.methods[method] = true
	}

	headers, err := normalizeHeaders(policy.AllowedHeaders)
	if err != nil {
		return nil, err
	}
	for _, header := range headers {
		if header == "*" {
			record.headerAll = true
			continue
		}
		record.headers[header] = true
	}

	maxAge := policy.MaxAge
	if maxAgeCap > 0 && maxAge > maxAgeCap {
		maxAge = maxAgeCap
	}
	record.maxAge = maxAge
	sort.Strings(origins)
	record.origins = origins
	return record, nil
}

// restorePolicyRecord rebuilds a validated policy from snapshot data.
func restorePolicyRecord(item snapshotEndpoint) (*policyRecord, error) {
	if len(item.AllowedOrigins) == 0 || len(item.AllowedMethods) == 0 ||
		item.MaxAgeNanos <= 0 || item.Revision < 1 {
		return nil, ErrBadSnapshot
	}

	record := &policyRecord{
		originSet:   make(map[string]bool),
		methods:     make(map[string]bool),
		headers:     make(map[string]bool),
		credentials: item.AllowCredentials,
		maxAge:      time.Duration(item.MaxAgeNanos),
		revision:    item.Revision,
	}

	seenOrigins := make(map[string]bool, len(item.AllowedOrigins))
	origins := make([]string, 0, len(item.AllowedOrigins))
	for _, raw := range item.AllowedOrigins {
		normalized := "*"
		if raw != "*" {
			norm, err := normalizeOrigin(raw)
			if err != nil || norm != raw {
				return nil, ErrBadSnapshot
			}
			normalized = norm
		}
		if seenOrigins[normalized] {
			continue
		}
		seenOrigins[normalized] = true
		origins = append(origins, normalized)
		if normalized == "*" {
			record.wildcard = true
		} else {
			record.originSet[normalized] = true
		}
	}
	if record.wildcard && len(origins) > 1 {
		return nil, ErrBadSnapshot
	}
	if record.wildcard && record.credentials {
		return nil, ErrBadSnapshot
	}
	sort.Strings(origins)
	record.origins = origins

	for _, raw := range item.AllowedMethods {
		method, err := normalizeMethod(raw)
		if err != nil || method != raw {
			return nil, ErrBadSnapshot
		}
		record.methods[method] = true
	}

	headers, err := normalizeHeaders(item.AllowedHeaders)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	for _, header := range headers {
		if header == "*" {
			record.headerAll = true
			continue
		}
		record.headers[header] = true
	}
	return record, nil
}

// headerAllowed reports whether a request header name is covered by the
// policy. A wildcard header set covers ordinary headers but never
// Authorization, which must be listed explicitly.
func (p *policyRecord) headerAllowed(name string) bool {
	if name == "authorization" {
		return p.headers["authorization"]
	}
	return p.headerAll || p.headers[name]
}

// isSimpleActual classifies requests the browser sends without a
// preflight: GET/HEAD and POST carrying only the CORS-safe headers.
func isSimpleActual(method string, headers []string) bool {
	switch method {
	case "GET", "HEAD", "POST":
	default:
		return false
	}
	for _, header := range headers {
		if !simpleHeaders[header] {
			return false
		}
	}
	return true
}

func headerSet(headers []string) map[string]bool {
	set := make(map[string]bool, len(headers))
	for _, header := range headers {
		set[header] = true
	}
	return set
}

// evictForCapLocked makes room for a new cache key by dropping the grant
// with the earliest absolute expiry until the endpoint stays within cap.
// Callers must hold g.mu and must only call it for a brand-new key.
func (g *CorsPreflightArbiter) evictForCapLocked(ep *endpointRecord) {
	capacity := g.cfg.MaxCacheEntries
	if capacity <= 0 {
		return
	}
	for len(ep.grants) >= capacity {
		key := earliestGrantKey(ep.grants)
		delete(ep.grants, key)
	}
}

func earliestGrantKey(grants map[string]*grantRecord) string {
	earliestKey := ""
	earliestExpiry := time.Time{}
	first := true
	for key, grant := range grants {
		if first || grant.expiresAt.Before(earliestExpiry) ||
			(grant.expiresAt.Equal(earliestExpiry) && key < earliestKey) {
			earliestKey = key
			earliestExpiry = grant.expiresAt
			first = false
		}
	}
	return earliestKey
}

var simpleHeaders = map[string]bool{
	"accept":           true,
	"accept-language":  true,
	"content-language": true,
}

func normalizeOrigin(raw string) (string, error) {
	if raw == "" || raw != strings.TrimSpace(raw) {
		return "", ErrInvalidOrigin
	}
	if raw == "null" {
		return "null", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", ErrInvalidOrigin
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrInvalidOrigin
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", ErrInvalidOrigin
	}
	if u.Path != "" && u.Path != "/" {
		return "", ErrInvalidOrigin
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimRight(host, ".")
	if host == "" {
		return "", ErrInvalidOrigin
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port), nil
	}
	if strings.Contains(host, ":") {
		return scheme + "://[" + host + "]", nil
	}
	return scheme + "://" + host, nil
}

func normalizeMethod(raw string) (string, error) {
	if raw == "" || raw != strings.TrimSpace(raw) || len(raw) > 20 {
		return "", ErrInvalidMethod
	}
	for _, r := range raw {
		if r < 'A' || r > 'Z' {
			return "", ErrInvalidMethod
		}
	}
	return raw, nil
}

func normalizeHeaders(headers []string) ([]string, error) {
	out := make([]string, 0, len(headers))
	seen := make(map[string]bool, len(headers))
	for _, h := range headers {
		v := strings.ToLower(strings.TrimSpace(h))
		if v == "" || strings.ContainsAny(v, " \t\r\n:") {
			return nil, ErrHeaderNotAllowed
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out, nil
}

func originKey(origin, method string) string {
	return origin + "\x00" + method
}

func (g *CorsPreflightArbiter) endpointLocked(endpointID string) (*endpointRecord, error) {
	if strings.TrimSpace(endpointID) == "" {
		return nil, ErrInvalidEndpoint
	}
	ep, ok := g.endpoints[endpointID]
	if !ok {
		return nil, ErrEndpointNotFound
	}
	return ep, nil
}

func (p *policyRecord) revisionState(endpointID string) PolicyRevision {
	rev := PolicyRevision{
		EndpointID:       endpointID,
		Revision:         p.revision,
		AllowedOrigins:   append([]string(nil), p.origins...),
		AllowCredentials: p.credentials,
		AllowedMethods:   make([]string, 0, len(p.methods)),
		AllowedHeaders:   make([]string, 0, len(p.headers)),
		MaxAge:           p.maxAge,
	}
	for m := range p.methods {
		rev.AllowedMethods = append(rev.AllowedMethods, m)
	}
	for h := range p.headers {
		rev.AllowedHeaders = append(rev.AllowedHeaders, h)
	}
	if p.headerAll {
		rev.AllowedHeaders = []string{"*"}
	}
	sort.Strings(rev.AllowedMethods)
	sort.Strings(rev.AllowedHeaders)
	return rev
}

func (p *policyRecord) matchOrigin(origin string) (string, error) {
	if p.wildcard {
		if origin == "null" {
			return "", ErrOriginDenied
		}
		return "*", nil
	}
	if !p.originSet[origin] {
		return "", ErrOriginDenied
	}
	return origin, nil
}

type snapshotGrant struct {
	Origin    string    `json:"origin"`
	Method    string    `json:"method"`
	Headers   []string  `json:"headers"`
	Revision  uint64    `json:"revision"`
	ExpiresAt time.Time `json:"expires_at"`
}

type snapshotEndpoint struct {
	EndpointID       string          `json:"endpoint_id"`
	AllowedOrigins   []string        `json:"allowed_origins"`
	AllowCredentials bool            `json:"allow_credentials"`
	AllowedMethods   []string        `json:"allowed_methods"`
	AllowedHeaders   []string        `json:"allowed_headers"`
	MaxAgeNanos      int64           `json:"max_age_nanos"`
	Revision         uint64          `json:"revision"`
	Grants           []snapshotGrant `json:"grants"`
}

type corsSnapshot struct {
	Version   int                `json:"version"`
	Endpoints []snapshotEndpoint `json:"endpoints"`
}

func marshalCorsSnapshot(g *CorsPreflightArbiter) ([]byte, error) {
	snap := corsSnapshot{Version: 1}
	ids := make([]string, 0, len(g.endpoints))
	for id := range g.endpoints {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		ep := g.endpoints[id]
		p := ep.policy
		se := snapshotEndpoint{
			EndpointID:       id,
			AllowedOrigins:   append([]string(nil), p.origins...),
			AllowCredentials: p.credentials,
			MaxAgeNanos:      int64(p.maxAge),
			Revision:         p.revision,
		}
		for m := range p.methods {
			se.AllowedMethods = append(se.AllowedMethods, m)
		}
		for h := range p.headers {
			se.AllowedHeaders = append(se.AllowedHeaders, h)
		}
		if p.headerAll {
			se.AllowedHeaders = []string{"*"}
		}
		sort.Strings(se.AllowedMethods)
		sort.Strings(se.AllowedHeaders)
		keys := make([]string, 0, len(ep.grants))
		for key := range ep.grants {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			gr := ep.grants[key]
			hs := make([]string, 0, len(gr.headers))
			for h := range gr.headers {
				hs = append(hs, h)
			}
			sort.Strings(hs)
			se.Grants = append(se.Grants, snapshotGrant{
				Origin:    gr.origin,
				Method:    gr.method,
				Headers:   hs,
				Revision:  gr.revision,
				ExpiresAt: gr.expiresAt,
			})
		}
		snap.Endpoints = append(snap.Endpoints, se)
	}
	return json.Marshal(snap)
}
