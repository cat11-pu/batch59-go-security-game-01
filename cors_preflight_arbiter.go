package task

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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
	return PolicyRevision{}, errNotImplemented
}

// PolicyOf returns the active policy of one endpoint.
func (g *CorsPreflightArbiter) PolicyOf(endpointID string) (PolicyRevision, bool) {
	return PolicyRevision{}, false
}

// Preflight evaluates a preflight request and caches its grant.
func (g *CorsPreflightArbiter) Preflight(endpointID, origin, method string, headers []string) (PreflightGrant, error) {
	return PreflightGrant{}, errNotImplemented
}

// CheckActual evaluates one actual cross-origin request.
func (g *CorsPreflightArbiter) CheckActual(endpointID, origin, method string, headers []string, withCredentials bool) (ActualDecision, error) {
	return ActualDecision{}, errNotImplemented
}

// Invalidate drops every cached preflight of one endpoint.
func (g *CorsPreflightArbiter) Invalidate(endpointID string) int {
	return 0
}

// CacheSize returns the number of cached preflights of one endpoint.
func (g *CorsPreflightArbiter) CacheSize(endpointID string) int {
	return 0
}

// SweepExpired drops expired preflight grants and reports the count.
func (g *CorsPreflightArbiter) SweepExpired() int {
	return 0
}

// EndpointCount returns the number of registered endpoints.
func (g *CorsPreflightArbiter) EndpointCount() int {
	return 0
}

// Snapshot exports policies, revisions and cached preflights.
func (g *CorsPreflightArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole auditor state from a snapshot.
func (g *CorsPreflightArbiter) Restore(data []byte) error {
	return errNotImplemented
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
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", ErrInvalidOrigin
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", ErrInvalidOrigin
	}
	if u.Path != "" && u.Path != "/" {
		return "", ErrInvalidOrigin
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return "", ErrInvalidOrigin
	}
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return u.Scheme + "://" + net.JoinHostPort(host, port), nil
	}
	if strings.Contains(host, ":") {
		return u.Scheme + "://[" + host + "]", nil
	}
	return u.Scheme + "://" + host, nil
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
