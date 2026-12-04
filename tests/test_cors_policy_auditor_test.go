package task

import (
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-vuln-07"
)

func TestInstallPolicyAndReadBack(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	res, err := a.Install("api", impl.CorsPolicy{
		AllowOrigins:  []string{"https://app.example"},
		AllowMethods:  []string{"GET"},
		MaxAgeSeconds: 120,
	})
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if !res.Changed || res.Version != 1 {
		t.Fatalf("install result = %+v, want changed version 1", res)
	}
	p, ok := a.Policy("api")
	if !ok {
		t.Fatal("policy missing after install")
	}
	if len(p.AllowOrigins) != 1 || p.AllowOrigins[0] != "https://app.example" {
		t.Fatalf("policy origins = %v", p.AllowOrigins)
	}
}

func TestDuplicateInstallUnchanged(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{AllowOrigins: []string{"https://app.example"}, AllowMethods: []string{"GET"}}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("first install: %v", err)
	}
	res, err := a.Install("api", p)
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if res.Changed || res.Version != 1 {
		t.Fatalf("second result = %+v, want unchanged version 1", res)
	}
	if got := a.Stats().Unchanged; got != 1 {
		t.Fatalf("unchanged count = %d, want 1", got)
	}
}

func TestChangedPolicyBumpsVersionAndReplacesFindings(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	bad := impl.CorsPolicy{AllowOrigins: []string{"*"}, AllowCredentials: true, AllowMethods: []string{"GET"}}
	if _, err := a.Install("api", bad); err != nil {
		t.Fatalf("install bad: %v", err)
	}
	good := impl.CorsPolicy{AllowOrigins: []string{"https://app.example"}, AllowMethods: []string{"GET"}}
	res, err := a.Install("api", good)
	if err != nil {
		t.Fatalf("install good: %v", err)
	}
	if !res.Changed || res.Version != 2 {
		t.Fatalf("replace result = %+v, want changed version 2", res)
	}
	for _, f := range a.Findings() {
		if f.Endpoint == "api" && f.Category == impl.FindingWildcardCredentials {
			t.Fatalf("stale wildcard finding survived: %+v", f)
		}
	}
}

func TestExactOriginAllowed(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{AllowOrigins: []string{"https://app.example"}, AllowMethods: []string{"GET"}}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Evaluate("api", impl.CorsRequest{Origin: "https://app.example", Method: "GET"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !d.Allowed || d.AllowOrigin != "https://app.example" {
		t.Fatalf("decision = %+v, want exact origin allowed", d)
	}
}

func TestWildcardWithoutCredentialsAllowed(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	if _, err := a.Install("api", impl.CorsPolicy{AllowOrigins: []string{"*"}, AllowMethods: []string{"GET"}}); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Evaluate("api", impl.CorsRequest{Origin: "https://other.example", Method: "GET"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !d.Allowed || d.AllowOrigin != "*" {
		t.Fatalf("decision = %+v, want wildcard allowed", d)
	}
}

func TestWildcardWithCredentialsDenied(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{AllowOrigins: []string{"*"}, AllowCredentials: true, AllowMethods: []string{"GET"}}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Evaluate("api", impl.CorsRequest{Origin: "https://other.example", Method: "GET", Credentials: true})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if d.Allowed {
		t.Fatalf("decision = %+v, want denied", d)
	}
}

func TestNullOriginOnlyMatchesNull(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	if _, err := a.Install("api", impl.CorsPolicy{AllowOrigins: []string{"null"}, AllowMethods: []string{"GET"}}); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Evaluate("api", impl.CorsRequest{Origin: "null", Method: "GET"})
	if err != nil {
		t.Fatalf("evaluate null: %v", err)
	}
	if !d.Allowed {
		t.Fatalf("null origin denied: %+v", d)
	}
	d, err = a.Evaluate("api", impl.CorsRequest{Origin: "https://app.example", Method: "GET"})
	if err != nil {
		t.Fatalf("evaluate other: %v", err)
	}
	if d.Allowed {
		t.Fatalf("non-null origin matched literal null: %+v", d)
	}
}

func TestPreflightMethodNotAllowed(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{AllowOrigins: []string{"https://app.example"}, AllowMethods: []string{"GET"}}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Preflight("api", impl.CorsRequest{Origin: "https://app.example", Method: "POST"})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if d.Allowed {
		t.Fatalf("preflight allowed disallowed method: %+v", d)
	}
}

func TestPreflightHeaderCaseInsensitive(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{
		AllowOrigins: []string{"https://app.example"},
		AllowMethods: []string{"GET"},
		AllowHeaders: []string{"x-token"},
	}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Preflight("api", impl.CorsRequest{
		Origin:  "https://app.example",
		Method:  "GET",
		Headers: []string{"X-Token"},
	})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if !d.Allowed {
		t.Fatalf("case-insensitive header denied: %+v", d)
	}
}

func TestPreflightWildcardHeaderCredentialsDenied(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{
		AllowOrigins:     []string{"https://app.example"},
		AllowCredentials: true,
		AllowMethods:     []string{"GET"},
		AllowHeaders:     []string{"*"},
	}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Preflight("api", impl.CorsRequest{
		Origin:  "https://app.example",
		Method:  "GET",
		Headers: []string{"X-Custom"},
	})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if d.Allowed {
		t.Fatalf("wildcard header with credentials allowed: %+v", d)
	}
}

func TestMaxAgeClampedInDecision(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{
		AllowOrigins:  []string{"https://app.example"},
		AllowMethods:  []string{"GET"},
		MaxAgeSeconds: 3600,
	}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	d, err := a.Preflight("api", impl.CorsRequest{Origin: "https://app.example", Method: "GET"})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if d.MaxAgeSeconds != 600 {
		t.Fatalf("max age = %d, want 600", d.MaxAgeSeconds)
	}
}

func TestFindingForWildcardCredentials(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{AllowOrigins: []string{"*"}, AllowCredentials: true, AllowMethods: []string{"GET"}}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	for _, f := range a.Findings() {
		if f.Endpoint == "api" && f.Category == impl.FindingWildcardCredentials {
			return
		}
	}
	t.Fatalf("missing %s finding, got %+v", impl.FindingWildcardCredentials, a.Findings())
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{
		AllowOrigins:     []string{"https://app.example"},
		AllowCredentials: true,
		AllowMethods:     []string{"GET", "POST"},
		AllowHeaders:     []string{"x-token"},
		MaxAgeSeconds:    300,
		VaryOrigin:       true,
	}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	blob, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	b := impl.NewCorsPolicyAuditor(600, 8)
	if err := b.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, ok := b.Policy("api")
	if !ok {
		t.Fatal("restored policy missing")
	}
	if len(got.AllowOrigins) != 1 || got.AllowOrigins[0] != "https://app.example" {
		t.Fatalf("restored origins = %v", got.AllowOrigins)
	}
	if !got.AllowCredentials || !got.VaryOrigin || got.MaxAgeSeconds != 300 {
		t.Fatalf("restored flags = %+v", got)
	}
	if len(got.AllowMethods) != 2 || len(got.AllowHeaders) != 1 {
		t.Fatalf("restored allow lists = %+v", got)
	}
	if b.Stats().Findings != a.Stats().Findings {
		t.Fatalf("restored finding count = %d, want %d", b.Stats().Findings, a.Stats().Findings)
	}
}

func TestConcurrentInstallSamePolicy(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{AllowOrigins: []string{"https://app.example"}, AllowMethods: []string{"GET"}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	changed, failed := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := a.Install("api", p)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed++
				return
			}
			if res.Changed {
				changed++
			}
			if res.Version != 1 {
				t.Errorf("version = %d, want 1", res.Version)
			}
		}()
	}
	wg.Wait()
	if failed != 0 {
		t.Fatalf("failed installs = %d, want 0", failed)
	}
	if changed != 1 {
		t.Fatalf("changed installs = %d, want 1", changed)
	}
}

func TestStatsCountsDenials(t *testing.T) {
	a := impl.NewCorsPolicyAuditor(600, 8)
	p := impl.CorsPolicy{AllowOrigins: []string{"https://app.example"}, AllowMethods: []string{"GET"}}
	if _, err := a.Install("api", p); err != nil {
		t.Fatalf("install: %v", err)
	}
	for i := 0; i < 2; i++ {
		d, err := a.Evaluate("api", impl.CorsRequest{Origin: "https://evil.example", Method: "GET"})
		if err != nil {
			t.Fatalf("evaluate: %v", err)
		}
		if d.Allowed {
			t.Fatalf("denied origin allowed: %+v", d)
		}
	}
	stats := a.Stats()
	if stats.Evaluations != 2 || stats.Denied != 2 {
		t.Fatalf("stats = %+v, want 2 evaluations and 2 denials", stats)
	}
}
