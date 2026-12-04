package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-vuln-10"
)

func newAuditor(maxCookies, maxBytes int) *impl.CookieScopeAuditor {
	return impl.NewCookieScopeAuditor(impl.CookieConfig{
		MaxCookies:     maxCookies,
		MaxCookieBytes: maxBytes,
	})
}

func requestOrigin(host, path string, secure bool) impl.Origin {
	return impl.Origin{Host: host, Path: path, Secure: secure}
}

func mustStore(t *testing.T, a *impl.CookieScopeAuditor, origin impl.Origin, setCookie string, tick int64) impl.CookieRecord {
	t.Helper()
	record, err := a.Store(origin, setCookie, tick)
	if err != nil {
		t.Fatalf("Store(%q) failed: %v", setCookie, err)
	}
	return record
}

func cookieNames(records []impl.CookieRecord) []string {
	names := make([]string, len(records))
	for i, record := range records {
		names[i] = record.Name
	}
	return names
}

func TestStoreRejectsInvalidCookie(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	cases := []string{
		"bad name=1; Secure; Path=/",
		"sid=1; Secure; Secure; Path=/",
		"sid=1; Secure; SameSite=Sometimes; Path=/",
		"sid=1; Secure=yes; Path=/",
	}
	for _, setCookie := range cases {
		if _, err := a.Store(origin, setCookie, 0); !errors.Is(err, impl.ErrInvalidCookie) {
			t.Fatalf("Store(%q) error = %v, want ErrInvalidCookie", setCookie, err)
		}
	}
	if got := a.Count(); got != 0 {
		t.Fatalf("count after rejected cookies = %d, want 0", got)
	}
}

func TestPrefixRules(t *testing.T) {
	a := newAuditor(8, 256)
	hostOrigin := requestOrigin("app.example.com", "/app/index", true)
	if _, err := a.Store(hostOrigin, "__Host-sid=abc; Secure; Path=/; Domain=example.com", 0); !errors.Is(err, impl.ErrCookiePrefix) {
		t.Fatalf("host prefix with domain error = %v, want ErrCookiePrefix", err)
	}
	if _, err := a.Store(hostOrigin, "__Host-sid=abc; Secure; Path=/app", 0); !errors.Is(err, impl.ErrCookiePrefix) {
		t.Fatalf("host prefix with non-root path error = %v, want ErrCookiePrefix", err)
	}
	hostRecord := mustStore(t, a, hostOrigin, "__Host-sid=abc; Secure; Path=/", 0)
	if !hostRecord.HostOnly || !hostRecord.Secure {
		t.Fatalf("host prefix record = %+v, want host-only secure record", hostRecord)
	}
	secureOrigin := requestOrigin("app.example.com", "/", true)
	if _, err := a.Store(secureOrigin, "__Secure-sid=abc; Path=/", 0); !errors.Is(err, impl.ErrCookiePrefix) {
		t.Fatalf("secure prefix without secure error = %v, want ErrCookiePrefix", err)
	}
	secureRecord := mustStore(t, a, secureOrigin, "__Secure-sid=abc; Secure; Path=/", 0)
	if !secureRecord.Secure || secureRecord.Name != "__Secure-sid" {
		t.Fatalf("secure prefix record = %+v, want secure attribute", secureRecord)
	}
}

func TestSameSiteNoneRules(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	if _, err := a.Store(origin, "sid=abc; SameSite=None; Path=/", 0); !errors.Is(err, impl.ErrCookiePrefix) {
		t.Fatalf("same-site none without secure error = %v, want ErrCookiePrefix", err)
	}
	record := mustStore(t, a, origin, "sid=abc; SameSite=None; Secure; Path=/", 0)
	if record.SameSite != impl.SameSiteNone || !record.Secure {
		t.Fatalf("same-site none record = %+v, want None and Secure", record)
	}
}

func TestDomainMatchRules(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	if _, err := a.Store(origin, "sid=abc; Domain=ample.com; Path=/", 0); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("partial suffix domain error = %v, want ErrDomainMismatch", err)
	}
	record := mustStore(t, a, origin, "sid=abc; Domain=example.com; Path=/", 0)
	if record.Domain != "example.com" || record.HostOnly {
		t.Fatalf("domain cookie record = %+v, want example.com domain cookie", record)
	}
	ipOrigin := requestOrigin("10.0.0.1", "/", true)
	if _, err := a.Store(ipOrigin, "sid=abc; Domain=0.0.1; Path=/", 0); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("ip host with domain error = %v, want ErrDomainMismatch", err)
	}
}

func TestPathRules(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/app/page", true)
	if _, err := a.Store(origin, "sid=abc; Path=/other", 0); !errors.Is(err, impl.ErrPathMismatch) {
		t.Fatalf("foreign path error = %v, want ErrPathMismatch", err)
	}
	defaulted := mustStore(t, a, origin, "sid=abc; Secure", 0)
	if defaulted.Path != "/app" {
		t.Fatalf("default path = %q, want /app", defaulted.Path)
	}
	explicit := mustStore(t, a, origin, "uid=abc; Path=/app", 0)
	if explicit.Path != "/app" {
		t.Fatalf("explicit path = %q, want /app", explicit.Path)
	}
}

func TestDuplicateReplacesKeepsCreated(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	first := mustStore(t, a, origin, "sid=one; Path=/", 0)
	second := mustStore(t, a, origin, "sid=two; Path=/", 1)
	if first.Created == 0 || second.Created != first.Created {
		t.Fatalf("created values = %d then %d, want same non-zero value", first.Created, second.Created)
	}
	selected := a.Select(origin, 2)
	if len(selected) != 1 || selected[0].Value != "two" {
		t.Fatalf("selected = %+v, want single sid=two", selected)
	}
	if got := a.Count(); got != 1 {
		t.Fatalf("count after replacement = %d, want 1", got)
	}
}

func TestSelectFiltersHostAndDomain(t *testing.T) {
	a := newAuditor(8, 256)
	app := requestOrigin("app.example.com", "/", true)
	other := requestOrigin("other.example.com", "/", true)
	mustStore(t, a, app, "a=1; Path=/", 0)
	mustStore(t, a, other, "b=2; Path=/", 0)
	mustStore(t, a, app, "c=3; Domain=example.com; Path=/", 0)

	fromApp := cookieNames(a.Select(app, 1))
	if len(fromApp) != 2 || fromApp[0] != "a" || fromApp[1] != "c" {
		t.Fatalf("select from app = %v, want [a c]", fromApp)
	}
	fromOther := cookieNames(a.Select(other, 1))
	if len(fromOther) != 2 || fromOther[0] != "b" || fromOther[1] != "c" {
		t.Fatalf("select from other = %v, want [b c]", fromOther)
	}
}

func TestSelectOrdersByPathAndCreation(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/app/sub/page", true)
	mustStore(t, a, origin, "root=1; Path=/", 0)
	mustStore(t, a, origin, "deep=2; Path=/app/sub", 1)
	mustStore(t, a, origin, "mid=3; Path=/app", 2)
	names := cookieNames(a.Select(origin, 3))
	want := []string{"deep", "mid", "root"}
	if len(names) != len(want) {
		t.Fatalf("selected names = %v, want %v", names, want)
	}
	for i, name := range want {
		if names[i] != name {
			t.Fatalf("selected[%d] = %q, want %q (all %v)", i, names[i], name, names)
		}
	}
}

func TestSelectFiltersSecureAndExpiry(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	mustStore(t, a, origin, "plain=1; Path=/", 0)
	mustStore(t, a, origin, "locked=2; Secure; Max-Age=10; Path=/", 100)

	plainOnly := cookieNames(a.Select(origin, 101))
	if len(plainOnly) != 1 || plainOnly[0] != "plain" {
		t.Fatalf("insecure request selected = %v, want [plain]", plainOnly)
	}
	secureAt105 := cookieNames(a.Select(origin, 105))
	if len(secureAt105) != 2 || secureAt105[0] != "plain" || secureAt105[1] != "locked" {
		t.Fatalf("secure request at 105 selected = %v, want [plain locked]", secureAt105)
	}
	secureAt110 := cookieNames(a.Select(origin, 110))
	if len(secureAt110) != 1 || secureAt110[0] != "plain" {
		t.Fatalf("secure request at 110 selected = %v, want [plain]", secureAt110)
	}
}

func TestDeleteWithMaxAgeZero(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	mustStore(t, a, origin, "sid=abc; Path=/", 0)
	deleted, err := a.Store(origin, "sid=; Max-Age=0; Path=/", 1)
	if err != nil {
		t.Fatalf("delete store failed: %v", err)
	}
	if !deleted.Deleted {
		t.Fatalf("delete record = %+v, want Deleted true", deleted)
	}
	if got := a.Select(origin, 2); len(got) != 0 {
		t.Fatalf("select after delete = %+v, want empty", got)
	}
	if got := a.Count(); got != 0 {
		t.Fatalf("count after delete = %d, want 0", got)
	}
}

func TestRemoveByName(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	mustStore(t, a, origin, "a=1; Path=/", 0)
	mustStore(t, a, origin, "b=2; Path=/", 0)
	if got := a.Remove("a"); got != 1 {
		t.Fatalf("first Remove(a) = %d, want 1", got)
	}
	if got := a.Remove("a"); got != 0 {
		t.Fatalf("second Remove(a) = %d, want 0", got)
	}
	remaining := a.Cookies()
	if len(remaining) != 1 || remaining[0].Name != "b" {
		t.Fatalf("remaining cookies = %+v, want only b", remaining)
	}
}

func TestAuditReportsIssues(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	mustStore(t, a, origin, "sid=abc; Path=/", 0)
	mustStore(t, a, origin, "dom=1; Domain=example.com; Secure; HttpOnly; Max-Age=100; Path=/", 0)
	issues := a.Audit(1)
	if len(issues) != 3 {
		t.Fatalf("audit issues = %+v, want three issues", issues)
	}
	want := []string{impl.IssueDomainScope, impl.IssueMissingSecure, impl.IssueSessionCookie}
	for i, code := range want {
		if issues[i].Code != code {
			t.Fatalf("issue[%d] = %q, want %q (all %+v)", i, issues[i].Code, code, issues)
		}
	}
}

func TestBudgetRejectsExtraAndOversized(t *testing.T) {
	a := newAuditor(1, 64)
	origin := requestOrigin("app.example.com", "/", true)
	mustStore(t, a, origin, "a=1; Path=/", 0)
	if _, err := a.Store(origin, "b=2; Path=/", 1); !errors.Is(err, impl.ErrCookieBudget) {
		t.Fatalf("second cookie error = %v, want ErrCookieBudget", err)
	}
	if got := a.Count(); got != 1 {
		t.Fatalf("count at budget = %d, want 1", got)
	}
	longValue := make([]byte, 80)
	for i := range longValue {
		longValue[i] = 'x'
	}
	oversized := "a=" + string(longValue) + "; Path=/"
	if _, err := a.Store(origin, oversized, 2); !errors.Is(err, impl.ErrInvalidCookie) {
		t.Fatalf("oversized cookie error = %v, want ErrInvalidCookie", err)
	}
}

func TestConcurrentSameTripleKeepsOneValue(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := a.Store(origin, fmt.Sprintf("sid=v%d; Path=/", n), 0)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Store error = %v, want nil", err)
		}
		accepted++
	}
	if accepted != workers {
		t.Fatalf("accepted stores = %d, want %d", accepted, workers)
	}
	selected := a.Select(origin, 1)
	if len(selected) != 1 {
		t.Fatalf("selected records = %+v, want one surviving value", selected)
	}
	if selected[0].Created == 0 {
		t.Fatalf("surviving created value = %d, want a non-zero creation order", selected[0].Created)
	}
	if selected[0].Value[:1] != "v" {
		t.Fatalf("surviving value = %q, want one of the concurrent values", selected[0].Value)
	}
}

func TestSnapshotRestorePreservesJar(t *testing.T) {
	a := newAuditor(8, 256)
	origin := requestOrigin("app.example.com", "/", true)
	mustStore(t, a, origin, "a=1; Path=/", 0)
	mustStore(t, a, origin, "b=2; Domain=example.com; Path=/app", 0)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuditor(8, 256)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Count(); got != 2 {
		t.Fatalf("restored count = %d, want 2", got)
	}
	selection := requestOrigin("app.example.com", "/app/x", true)
	names := cookieNames(restored.Select(selection, 1))
	if len(names) != 2 || names[0] != "b" || names[1] != "a" {
		t.Fatalf("restored selection = %v, want [b a]", names)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}
