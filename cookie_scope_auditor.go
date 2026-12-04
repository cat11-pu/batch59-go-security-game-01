package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// CookieScopeAuditor owns the cookie jar keyed by name, domain and path.
type CookieScopeAuditor struct {
	cfg CookieConfig
	mu  sync.Mutex
}

// NewCookieScopeAuditor builds an empty auditor with the given limits.
func NewCookieScopeAuditor(cfg CookieConfig) *CookieScopeAuditor {
	return &CookieScopeAuditor{cfg: cfg}
}

// Config returns the limits the auditor was built with.
func (a *CookieScopeAuditor) Config() CookieConfig {
	return a.cfg
}

// Store validates one Set-Cookie declaration and writes or deletes its record.
func (a *CookieScopeAuditor) Store(origin Origin, setCookie string, tick int64) (CookieRecord, error) {
	return CookieRecord{}, errNotImplemented
}

// Select returns the cookies that should be sent for one request context.
func (a *CookieScopeAuditor) Select(origin Origin, tick int64) []CookieRecord {
	return nil
}

// Remove deletes every stored record with the given name and reports the count.
func (a *CookieScopeAuditor) Remove(name string) int {
	return 0
}

// Audit reports the security issues found in the stored records.
func (a *CookieScopeAuditor) Audit(tick int64) []AuditIssue {
	return nil
}

// Cookies returns every stored record in stable order.
func (a *CookieScopeAuditor) Cookies() []CookieRecord {
	return nil
}

// Count returns the number of stored records.
func (a *CookieScopeAuditor) Count() int {
	return 0
}

// Snapshot exports the jar and its creation counter.
func (a *CookieScopeAuditor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole jar from a snapshot.
func (a *CookieScopeAuditor) Restore(data []byte) error {
	return errNotImplemented
}
