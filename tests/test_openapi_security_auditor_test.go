package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-vuln-05"
)

func testOpenApiConfig() impl.OpenApiConfig {
	return impl.OpenApiConfig{
		MaxDocuments:        4,
		MaxOperationsPerDoc: 10,
		MaxSchemesPerDoc:    5,
	}
}

func mustOpenApiAuditor(t *testing.T, cfg impl.OpenApiConfig) *impl.OpenApiSecurityAuditor {
	t.Helper()
	a, err := impl.NewOpenApiSecurityAuditor(cfg)
	if err != nil {
		t.Fatalf("NewOpenApiSecurityAuditor failed: %v", err)
	}
	return a
}

func testRequirement(scheme string, scopes ...string) impl.SecurityRequirement {
	return impl.SecurityRequirement{Scheme: scheme, Scopes: scopes}
}

func testOperation(method, path string, explicit bool, requirements ...impl.SecurityRequirement) impl.OperationSpec {
	return impl.OperationSpec{
		Method:       method,
		Path:         path,
		Requirements: requirements,
		SecuritySet:  explicit,
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.OpenApiConfig{
		{MaxDocuments: 0, MaxOperationsPerDoc: 10, MaxSchemesPerDoc: 5},
		{MaxDocuments: 4, MaxOperationsPerDoc: 0, MaxSchemesPerDoc: 5},
		{MaxDocuments: 4, MaxOperationsPerDoc: 10, MaxSchemesPerDoc: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewOpenApiSecurityAuditor(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestBeginRevisionCreatesAndOrders(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("", 1); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("empty doc error = %v, want ErrInvalidSpec", err)
	}
	if err := a.BeginRevision("pets", 0); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("zero revision error = %v, want ErrInvalidSpec", err)
	}
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if rev, ok := a.Revision("pets"); ok || rev != 0 {
		t.Fatalf("revision before activation = %d/%v, want 0/false", rev, ok)
	}
	if err := a.BeginRevision("pets", 1); !errors.Is(err, impl.ErrRevisionOrder) {
		t.Fatalf("same revision error = %v, want ErrRevisionOrder", err)
	}
	if err := a.BeginRevision("pets", 2); err != nil {
		t.Fatalf("next revision failed: %v", err)
	}
	if err := a.Activate("pets", 2); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if rev, ok := a.Revision("pets"); !ok || rev != 2 {
		t.Fatalf("revision after activation = %d/%v, want 2/true", rev, ok)
	}
}

func TestDocumentLimit(t *testing.T) {
	cfg := testOpenApiConfig()
	cfg.MaxDocuments = 1
	a := mustOpenApiAuditor(t, cfg)
	if err := a.BeginRevision("one", 1); err != nil {
		t.Fatalf("BeginRevision(one) failed: %v", err)
	}
	if err := a.BeginRevision("two", 1); !errors.Is(err, impl.ErrDocumentLimit) {
		t.Fatalf("second document error = %v, want ErrDocumentLimit", err)
	}
}

func TestRegisterSchemeValidationAndLimits(t *testing.T) {
	cfg := testOpenApiConfig()
	cfg.MaxSchemesPerDoc = 2
	a := mustOpenApiAuditor(t, cfg)
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	invalid := []impl.SecurityScheme{
		{Name: "", Type: "apiKey", In: "header"},
		{Name: "bad-type", Type: "magic"},
		{Name: "bad-place", Type: "apiKey", In: "path"},
		{Name: "bad-http", Type: "http", HTTPScheme: "digest"},
	}
	for i, scheme := range invalid {
		if err := a.RegisterScheme("pets", scheme); !errors.Is(err, impl.ErrInvalidSpec) {
			t.Fatalf("case %d error = %v, want ErrInvalidSpec", i, err)
		}
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "token", Type: "apiKey", In: "header"}); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "token", Type: "apiKey", In: "header"}); !errors.Is(err, impl.ErrSchemeExists) {
		t.Fatalf("duplicate scheme error = %v, want ErrSchemeExists", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "basic", Type: "http", HTTPScheme: "basic"}); err != nil {
		t.Fatalf("RegisterScheme(second) failed: %v", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "extra", Type: "oauth2"}); !errors.Is(err, impl.ErrSchemeLimit) {
		t.Fatalf("scheme limit error = %v, want ErrSchemeLimit", err)
	}
}

func TestRegisterOperationValidationAndLimits(t *testing.T) {
	cfg := testOpenApiConfig()
	cfg.MaxOperationsPerDoc = 2
	a := mustOpenApiAuditor(t, cfg)
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("TRACE", "/pets", false)); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("bad method error = %v, want ErrInvalidSpec", err)
	}
	if err := a.RegisterOperation("pets", testOperation("GET", "pets", false)); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("bad path error = %v, want ErrInvalidSpec", err)
	}
	if err := a.RegisterOperation("pets", testOperation("GET", "/pets", true, testRequirement(""))); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("empty requirement error = %v, want ErrInvalidSpec", err)
	}
	if err := a.RegisterOperation("pets", testOperation("GET", "/pets", false)); err != nil {
		t.Fatalf("RegisterOperation failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("get", "/pets", false)); !errors.Is(err, impl.ErrOperationExists) {
		t.Fatalf("duplicate operation error = %v, want ErrOperationExists", err)
	}
	if err := a.RegisterOperation("pets", testOperation("POST", "/pets", false)); err != nil {
		t.Fatalf("RegisterOperation(second) failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("DELETE", "/pets", false)); !errors.Is(err, impl.ErrOperationLimit) {
		t.Fatalf("operation limit error = %v, want ErrOperationLimit", err)
	}
}

func TestActivateValidation(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.Activate("ghost", 1); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown document error = %v, want ErrDocumentNotFound", err)
	}
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.Activate("pets", 2); !errors.Is(err, impl.ErrRevisionMismatch) {
		t.Fatalf("wrong draft error = %v, want ErrRevisionMismatch", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if err := a.Activate("pets", 1); !errors.Is(err, impl.ErrRevisionMismatch) {
		t.Fatalf("second activation error = %v, want ErrRevisionMismatch", err)
	}
}

func TestRevisionSwitchIsolatesDraft(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision(1) failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("GET", "/old", false)); err != nil {
		t.Fatalf("RegisterOperation(old) failed: %v", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate(1) failed: %v", err)
	}
	if err := a.BeginRevision("pets", 2); err != nil {
		t.Fatalf("BeginRevision(2) failed: %v", err)
	}
	if rev, _ := a.Revision("pets"); rev != 1 {
		t.Fatalf("active revision during draft = %d, want 1", rev)
	}
	if got := a.Operations("pets"); len(got) != 1 || got[0].Path != "/old" {
		t.Fatalf("active operations during draft = %+v, want only /old", got)
	}
	if err := a.RegisterOperation("pets", testOperation("GET", "/new", false)); err != nil {
		t.Fatalf("RegisterOperation(new) failed: %v", err)
	}
	if err := a.Activate("pets", 2); err != nil {
		t.Fatalf("Activate(2) failed: %v", err)
	}
	if got := a.Operations("pets"); len(got) != 1 || got[0].Path != "/new" {
		t.Fatalf("operations after switch = %+v, want only /new", got)
	}
}

func TestAuditUndefinedScheme(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("POST", "/pets", true, testRequirement("ghost"))); err != nil {
		t.Fatalf("RegisterOperation failed: %v", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	findings := a.Audit("pets")
	if len(findings) != 1 || findings[0].Kind != "undefined-scheme" || findings[0].Severity != 5 || findings[0].Scheme != "ghost" {
		t.Fatalf("findings = %+v, want one undefined-scheme at severity 5", findings)
	}
}

func TestAuditUnauthenticatedWrite(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("POST", "/pets", true)); err != nil {
		t.Fatalf("RegisterOperation(POST) failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("GET", "/pets", false)); err != nil {
		t.Fatalf("RegisterOperation(GET) failed: %v", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	findings := a.Audit("pets")
	if len(findings) != 1 || findings[0].Kind != "unauthenticated-write" || findings[0].Operation != "POST /pets" {
		t.Fatalf("findings = %+v, want one unauthenticated-write for POST /pets", findings)
	}
}

func TestAuditInheritedGlobalSecurity(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "token", Type: "apiKey", In: "header"}); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.SetGlobalSecurity("pets", []impl.SecurityRequirement{testRequirement("token")}); err != nil {
		t.Fatalf("SetGlobalSecurity failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("POST", "/pets", false)); err != nil {
		t.Fatalf("RegisterOperation(inherit) failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("DELETE", "/pets", true)); err != nil {
		t.Fatalf("RegisterOperation(explicit empty) failed: %v", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	findings := a.Audit("pets")
	if len(findings) != 1 || findings[0].Operation != "DELETE /pets" {
		t.Fatalf("findings = %+v, want only DELETE /pets unauthenticated", findings)
	}
}

func TestAuditOAuthEmptyScope(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "oidc", Type: "oauth2"}); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.SetGlobalSecurity("pets", []impl.SecurityRequirement{testRequirement("oidc")}); err != nil {
		t.Fatalf("SetGlobalSecurity failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("GET", "/pets", false)); err != nil {
		t.Fatalf("RegisterOperation failed: %v", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	findings := a.Audit("pets")
	if len(findings) != 1 || findings[0].Kind != "oauth2-empty-scope" || findings[0].Severity != 3 {
		t.Fatalf("findings = %+v, want one oauth2-empty-scope", findings)
	}
}

func TestAuditAPIKeyInQueryOnce(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "keyq", Type: "apiKey", In: "query"}); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.SetGlobalSecurity("pets", []impl.SecurityRequirement{testRequirement("keyq")}); err != nil {
		t.Fatalf("SetGlobalSecurity failed: %v", err)
	}
	for _, path := range []string{"/one", "/two"} {
		if err := a.RegisterOperation("pets", testOperation("GET", path, false)); err != nil {
			t.Fatalf("RegisterOperation(%s) failed: %v", path, err)
		}
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	findings := a.Audit("pets")
	if len(findings) != 1 || findings[0].Kind != "apikey-in-query" || findings[0].Operation != "-" {
		t.Fatalf("findings = %+v, want one apikey-in-query on the scheme", findings)
	}
}

func TestAuditFindingsAreOrdered(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "oidc", Type: "oauth2"}); err != nil {
		t.Fatalf("RegisterScheme(oidc) failed: %v", err)
	}
	if err := a.RegisterScheme("pets", impl.SecurityScheme{Name: "keyq", Type: "apiKey", In: "query"}); err != nil {
		t.Fatalf("RegisterScheme(keyq) failed: %v", err)
	}
	operations := []impl.OperationSpec{
		testOperation("POST", "/z", true, testRequirement("ghost")),
		testOperation("POST", "/a", true),
		testOperation("GET", "/b", true, testRequirement("oidc")),
		testOperation("GET", "/c", true, testRequirement("keyq")),
	}
	for _, operation := range operations {
		if err := a.RegisterOperation("pets", operation); err != nil {
			t.Fatalf("RegisterOperation failed: %v", err)
		}
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	findings := a.Audit("pets")
	want := []string{"undefined-scheme", "unauthenticated-write", "oauth2-empty-scope", "apikey-in-query"}
	if len(findings) != len(want) {
		t.Fatalf("finding count = %d, want %d", len(findings), len(want))
	}
	for i, kind := range want {
		if findings[i].Kind != kind {
			t.Fatalf("finding %d = %q, want %q", i, findings[i].Kind, kind)
		}
	}
	again := a.Audit("pets")
	for i := range findings {
		if again[i].Fingerprint != findings[i].Fingerprint {
			t.Fatalf("finding %d changed between audits", i)
		}
	}
}

func TestRemoveOperationAndSnapshot(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.RegisterOperation("pets", testOperation("POST", "/a", true)); err != nil {
		t.Fatalf("RegisterOperation(/a) failed: %v", err)
	}
	if !a.RemoveOperation("pets", "post", "/a") {
		t.Fatal("RemoveOperation(existing) = false, want true")
	}
	if a.RemoveOperation("pets", "POST", "/a") {
		t.Fatal("second RemoveOperation = true, want false")
	}
	if err := a.RegisterOperation("pets", testOperation("POST", "/b", true)); err != nil {
		t.Fatalf("RegisterOperation(/b) failed: %v", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if got := a.FindingCount("pets"); got != 1 {
		t.Fatalf("finding count = %d, want 1", got)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if rev, ok := restored.Revision("pets"); !ok || rev != 1 {
		t.Fatalf("restored revision = %d/%v, want 1/true", rev, ok)
	}
	if got := restored.Operations("pets"); len(got) != 1 || got[0].Path != "/b" {
		t.Fatalf("restored operations = %+v, want only /b", got)
	}
	if got := restored.FindingCount("pets"); got != 1 {
		t.Fatalf("restored finding count = %d, want 1", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.FindingCount("pets"); got != 1 {
		t.Fatalf("bad restore changed findings to %d", got)
	}
}

func TestConcurrentBeginRevisionIsAtomic(t *testing.T) {
	a := mustOpenApiAuditor(t, testOpenApiConfig())
	if err := a.BeginRevision("pets", 1); err != nil {
		t.Fatalf("BeginRevision failed: %v", err)
	}
	if err := a.Activate("pets", 1); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.BeginRevision("pets", 2)
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	ordered := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrRevisionOrder):
			ordered++
		default:
			t.Fatalf("unexpected revision error: %v", err)
		}
	}
	if success != 1 || ordered != workers-1 {
		t.Fatalf("concurrent begin = %d success and %d ordered, want 1 and %d", success, ordered, workers-1)
	}
}
