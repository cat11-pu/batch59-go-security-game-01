package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-vuln-02"
)

var corsNow = time.Date(2026, 9, 2, 10, 0, 0, 0, time.UTC)

func newCors() *impl.CorsPreflightArbiter {
	g := impl.NewCorsPreflightArbiter(impl.CorsConfig{
		MaxEndpoints:    4,
		MaxCacheEntries: 4,
		MaxAgeCap:       time.Hour,
	})
	g.SetNow(corsNow)
	return g
}

func basePolicy() impl.CorsPolicy {
	return impl.CorsPolicy{
		AllowedOrigins: []string{"https://app.example"},
		AllowedMethods: []string{"GET", "POST", "PUT"},
		AllowedHeaders: []string{"content-type", "x-token"},
		MaxAge:         5 * time.Minute,
	}
}

func setPolicy(t *testing.T, g *impl.CorsPreflightArbiter, endpointID string, policy impl.CorsPolicy) impl.PolicyRevision {
	t.Helper()
	rev, err := g.SetPolicy(endpointID, policy)
	if err != nil {
		t.Fatalf("SetPolicy(%q) failed: %v", endpointID, err)
	}
	return rev
}

func preflight(t *testing.T, g *impl.CorsPreflightArbiter, endpointID, origin, method string, headers []string) impl.PreflightGrant {
	t.Helper()
	grant, err := g.Preflight(endpointID, origin, method, headers)
	if err != nil {
		t.Fatalf("Preflight(%q,%q,%q) failed: %v", endpointID, origin, method, err)
	}
	return grant
}

func TestSetPolicyNormalizes(t *testing.T) {
	g := newCors()
	policy := basePolicy()
	policy.AllowedOrigins = []string{"HTTPS://App.Example:443", "https://app.example"}
	policy.AllowedMethods = []string{"GET", "POST"}
	policy.AllowedHeaders = []string{"Content-Type"}
	rev := setPolicy(t, g, "ep-1", policy)
	if rev.Revision != 1 || rev.EndpointID != "ep-1" {
		t.Fatalf("revision = %+v, want endpoint ep-1 revision 1", rev)
	}
	if len(rev.AllowedOrigins) != 1 || rev.AllowedOrigins[0] != "https://app.example" {
		t.Fatalf("origins = %v, want deduped normalized origin", rev.AllowedOrigins)
	}
	if len(rev.AllowedMethods) != 2 || rev.AllowedMethods[0] != "GET" || rev.AllowedMethods[1] != "POST" {
		t.Fatalf("methods = %v, want GET/POST", rev.AllowedMethods)
	}
	if len(rev.AllowedHeaders) != 1 || rev.AllowedHeaders[0] != "content-type" {
		t.Fatalf("headers = %v, want content-type", rev.AllowedHeaders)
	}
	if rev.MaxAge != 5*time.Minute {
		t.Fatalf("max age = %v, want 5m", rev.MaxAge)
	}
	if got := g.EndpointCount(); got != 1 {
		t.Fatalf("endpoint count = %d, want 1", got)
	}
	if _, ok := g.PolicyOf("ep-1"); !ok {
		t.Fatal("PolicyOf did not find registered endpoint")
	}
	if _, ok := g.PolicyOf("missing"); ok {
		t.Fatal("PolicyOf found unknown endpoint")
	}
}

func TestSetPolicyValidation(t *testing.T) {
	g := newCors()
	if _, err := g.SetPolicy(" ", basePolicy()); !errors.Is(err, impl.ErrInvalidEndpoint) {
		t.Fatalf("blank endpoint error = %v, want ErrInvalidEndpoint", err)
	}
	badOrigins := []string{
		"https://app.example/path",
		"https://app.example?x=1",
		"ftp://app.example",
		"https://user@app.example",
	}
	for _, origin := range badOrigins {
		policy := basePolicy()
		policy.AllowedOrigins = []string{origin}
		if _, err := g.SetPolicy("ep-bad", policy); !errors.Is(err, impl.ErrInvalidOrigin) {
			t.Fatalf("origin %q error = %v, want ErrInvalidOrigin", origin, err)
		}
	}
	empty := basePolicy()
	empty.AllowedOrigins = nil
	if _, err := g.SetPolicy("ep-bad", empty); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("empty origin error = %v, want ErrInvalidPolicy", err)
	}
	zeroAge := basePolicy()
	zeroAge.MaxAge = 0
	if _, err := g.SetPolicy("ep-bad", zeroAge); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("zero max age error = %v, want ErrInvalidPolicy", err)
	}
	lowerMethod := basePolicy()
	lowerMethod.AllowedMethods = []string{"get"}
	if _, err := g.SetPolicy("ep-bad", lowerMethod); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("lowercase method error = %v, want ErrInvalidMethod", err)
	}
	if got := g.EndpointCount(); got != 0 {
		t.Fatalf("endpoint count after rejected policies = %d, want 0", got)
	}
}

func TestWildcardAndCredentialPolicy(t *testing.T) {
	g := newCors()
	wildCred := basePolicy()
	wildCred.AllowedOrigins = []string{"*"}
	wildCred.AllowCredentials = true
	if _, err := g.SetPolicy("ep-1", wildCred); !errors.Is(err, impl.ErrCredentialWildcard) {
		t.Fatalf("wildcard credential error = %v, want ErrCredentialWildcard", err)
	}
	wildMixed := basePolicy()
	wildMixed.AllowedOrigins = []string{"*", "https://app.example"}
	if _, err := g.SetPolicy("ep-1", wildMixed); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("mixed wildcard error = %v, want ErrInvalidPolicy", err)
	}
	wildOnly := basePolicy()
	wildOnly.AllowedOrigins = []string{"*"}
	rev := setPolicy(t, g, "ep-1", wildOnly)
	if len(rev.AllowedOrigins) != 1 || rev.AllowedOrigins[0] != "*" {
		t.Fatalf("wildcard origins = %v, want [*]", rev.AllowedOrigins)
	}
}

func TestPreflightCachesGrant(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	grant := preflight(t, g, "ep-1", "https://app.example", "POST", []string{"x-token", "content-type"})
	if grant.EndpointID != "ep-1" || grant.Origin != "https://app.example" || grant.Method != "POST" {
		t.Fatalf("grant = %+v, want endpoint/origin/method", grant)
	}
	if len(grant.Headers) != 2 || grant.Headers[0] != "content-type" || grant.Headers[1] != "x-token" {
		t.Fatalf("grant headers = %v, want sorted content-type/x-token", grant.Headers)
	}
	wantExpiry := corsNow.Add(5 * time.Minute)
	if !grant.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, wantExpiry)
	}
	if grant.Revision != 1 {
		t.Fatalf("grant revision = %d, want 1", grant.Revision)
	}
	if got := g.CacheSize("ep-1"); got != 1 {
		t.Fatalf("cache size = %d, want 1", got)
	}
}

func TestPreflightRejections(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	if _, err := g.Preflight("ep-1", "https://other.example", "POST", nil); !errors.Is(err, impl.ErrOriginDenied) {
		t.Fatalf("unknown origin error = %v, want ErrOriginDenied", err)
	}
	if _, err := g.Preflight("ep-1", "https://app.example", "DELETE", nil); !errors.Is(err, impl.ErrMethodNotAllowed) {
		t.Fatalf("unlisted method error = %v, want ErrMethodNotAllowed", err)
	}
	if _, err := g.Preflight("ep-1", "https://app.example", "POST", []string{"x-extra"}); !errors.Is(err, impl.ErrHeaderNotAllowed) {
		t.Fatalf("unlisted header error = %v, want ErrHeaderNotAllowed", err)
	}
	if _, err := g.Preflight("ep-1", "https://app.example", "post", nil); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("lowercase method error = %v, want ErrInvalidMethod", err)
	}
	if got := g.CacheSize("ep-1"); got != 0 {
		t.Fatalf("cache size after rejections = %d, want 0", got)
	}
}

func TestSimpleActualRequestsSkipPreflight(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	dec, err := g.CheckActual("ep-1", "https://app.example", "GET", []string{"accept"}, false)
	if err != nil {
		t.Fatalf("simple GET failed: %v", err)
	}
	if dec.AllowOrigin != "https://app.example" || dec.CacheHit || dec.Revision != 1 {
		t.Fatalf("simple decision = %+v, want exact origin without cache", dec)
	}
	if _, err := g.CheckActual("ep-1", "https://app.example", "POST", []string{"accept-language"}, false); err != nil {
		t.Fatalf("simple POST failed: %v", err)
	}
}

func TestActualRequiresPreflight(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	if _, err := g.CheckActual("ep-1", "https://app.example", "PUT", nil, false); !errors.Is(err, impl.ErrPreflightRequired) {
		t.Fatalf("PUT without preflight error = %v, want ErrPreflightRequired", err)
	}
	if _, err := g.CheckActual("ep-1", "https://app.example", "POST", []string{"x-token"}, false); !errors.Is(err, impl.ErrPreflightRequired) {
		t.Fatalf("custom header without preflight error = %v, want ErrPreflightRequired", err)
	}
}

func TestActualCoveredByPreflight(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	preflight(t, g, "ep-1", "https://app.example", "POST", []string{"content-type", "x-token"})
	dec, err := g.CheckActual("ep-1", "https://app.example", "POST", []string{"x-token"}, false)
	if err != nil {
		t.Fatalf("covered actual failed: %v", err)
	}
	if !dec.CacheHit || dec.Revision != 1 {
		t.Fatalf("covered decision = %+v, want cache hit revision 1", dec)
	}
	if _, err := g.CheckActual("ep-1", "https://app.example", "POST", []string{"content-type", "x-extra"}, false); !errors.Is(err, impl.ErrPreflightRequired) {
		t.Fatalf("extra header error = %v, want ErrPreflightRequired", err)
	}
	if _, err := g.CheckActual("ep-1", "https://app.example", "PUT", nil, false); !errors.Is(err, impl.ErrPreflightRequired) {
		t.Fatalf("uncovered method error = %v, want ErrPreflightRequired", err)
	}
}

func TestPreflightExpiryBoundary(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	preflight(t, g, "ep-1", "https://app.example", "PUT", nil)
	g.SetNow(corsNow.Add(5 * time.Minute))
	if _, err := g.CheckActual("ep-1", "https://app.example", "PUT", nil, false); !errors.Is(err, impl.ErrPreflightRequired) {
		t.Fatalf("expired preflight error = %v, want ErrPreflightRequired", err)
	}
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("sweep count = %d, want 1", got)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("second sweep count = %d, want 0", got)
	}
}

func TestNewPolicyRevisionInvalidatesCache(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	preflight(t, g, "ep-1", "https://app.example", "PUT", nil)
	rev := setPolicy(t, g, "ep-1", basePolicy())
	if rev.Revision != 2 {
		t.Fatalf("revision = %d, want 2", rev.Revision)
	}
	if got := g.CacheSize("ep-1"); got != 0 {
		t.Fatalf("cache size after policy change = %d, want 0", got)
	}
	if _, err := g.CheckActual("ep-1", "https://app.example", "PUT", nil, false); !errors.Is(err, impl.ErrPreflightRequired) {
		t.Fatalf("stale preflight error = %v, want ErrPreflightRequired", err)
	}
}

func TestInvalidateDropsGrants(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	preflight(t, g, "ep-1", "https://app.example", "POST", nil)
	preflight(t, g, "ep-1", "https://app.example", "PUT", nil)
	if got := g.Invalidate("ep-1"); got != 2 {
		t.Fatalf("invalidate count = %d, want 2", got)
	}
	if got := g.Invalidate("ep-1"); got != 0 {
		t.Fatalf("second invalidate count = %d, want 0", got)
	}
	if got := g.Invalidate("missing"); got != -1 {
		t.Fatalf("unknown invalidate = %d, want -1", got)
	}
}

func TestPreflightCacheCap(t *testing.T) {
	g := impl.NewCorsPreflightArbiter(impl.CorsConfig{MaxEndpoints: 2, MaxCacheEntries: 2, MaxAgeCap: time.Hour})
	g.SetNow(corsNow)
	policy := basePolicy()
	policy.AllowedOrigins = []string{"https://a.example", "https://b.example", "https://c.example"}
	setPolicy(t, g, "ep-1", policy)
	for _, origin := range []string{"https://a.example", "https://b.example", "https://c.example"} {
		grant := preflight(t, g, "ep-1", origin, "PUT", nil)
		if grant.Origin != origin {
			t.Fatalf("grant origin = %q, want %q", grant.Origin, origin)
		}
	}
	if got := g.CacheSize("ep-1"); got > 2 {
		t.Fatalf("cache size = %d, want at most 2", got)
	}
}

func TestCredentialsPolicy(t *testing.T) {
	g := newCors()
	cred := basePolicy()
	cred.AllowCredentials = true
	setPolicy(t, g, "ep-1", cred)
	dec, err := g.CheckActual("ep-1", "https://app.example", "GET", nil, true)
	if err != nil {
		t.Fatalf("credentialed actual failed: %v", err)
	}
	if !dec.AllowCredentials {
		t.Fatalf("decision = %+v, want allow credentials", dec)
	}
	plain := newCors()
	setPolicy(t, plain, "ep-1", basePolicy())
	if _, err := plain.CheckActual("ep-1", "https://app.example", "GET", nil, true); !errors.Is(err, impl.ErrCredentialsDenied) {
		t.Fatalf("credentials denied error = %v, want ErrCredentialsDenied", err)
	}
	wild := newCors()
	wildPolicy := basePolicy()
	wildPolicy.AllowedOrigins = []string{"*"}
	setPolicy(t, wild, "ep-1", wildPolicy)
	dec, err = wild.CheckActual("ep-1", "https://any.example", "GET", nil, false)
	if err != nil || dec.AllowOrigin != "*" || dec.AllowCredentials {
		t.Fatalf("wildcard decision = %+v, %v; want wildcard origin without credentials", dec, err)
	}
}

func TestEndpointLimitAndSnapshot(t *testing.T) {
	limit := impl.NewCorsPreflightArbiter(impl.CorsConfig{MaxEndpoints: 1, MaxCacheEntries: 2, MaxAgeCap: time.Hour})
	limit.SetNow(corsNow)
	setPolicy(t, limit, "ep-1", basePolicy())
	if _, err := limit.SetPolicy("ep-2", basePolicy()); !errors.Is(err, impl.ErrEndpointLimit) {
		t.Fatalf("endpoint limit error = %v, want ErrEndpointLimit", err)
	}

	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	second := basePolicy()
	second.AllowedOrigins = []string{"https://ops.example"}
	setPolicy(t, g, "ep-2", second)
	preflight(t, g, "ep-1", "https://app.example", "PUT", nil)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCors()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.EndpointCount(); got != 2 {
		t.Fatalf("restored endpoint count = %d, want 2", got)
	}
	if rev, ok := restored.PolicyOf("ep-2"); !ok || rev.Revision != 1 {
		t.Fatalf("restored policy ep-2 = %+v ok=%v, want revision 1", rev, ok)
	}
	if got := restored.CacheSize("ep-1"); got != 1 {
		t.Fatalf("restored cache size = %d, want 1", got)
	}
	if _, err := restored.CheckActual("ep-1", "https://app.example", "PUT", nil, false); err != nil {
		t.Fatalf("restored grant failed: %v", err)
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.EndpointCount(); got != 2 {
		t.Fatalf("endpoint count after bad restore = %d, want 2", got)
	}
}

func TestConcurrentPreflightSingleCacheEntry(t *testing.T) {
	g := newCors()
	setPolicy(t, g, "ep-1", basePolicy())
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Preflight("ep-1", "https://app.example", "POST", []string{"x-token"})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent preflight error = %v", err)
		}
	}
	if got := g.CacheSize("ep-1"); got != 1 {
		t.Fatalf("cache size = %d, want 1", got)
	}
}
