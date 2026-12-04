package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-auth-15"
)

var clientNow = time.Date(2026, 9, 14, 11, 0, 0, 0, time.UTC)

func newClientRegistry() *impl.OAuthClientRegistry {
	r := impl.NewOAuthClientRegistry(impl.ClientRegistryConfig{
		MaxClientsPerTenant: 2,
		MaxRedirectURIs:     3,
		SecretOverlap:       10 * time.Minute,
	})
	r.SetNow(clientNow)
	return r
}

func webClientRegistration() impl.ClientRegistration {
	return impl.ClientRegistration{
		Name:         "Console",
		ClientType:   impl.ClientTypeWeb,
		GrantTypes:   []string{"authorization_code", "refresh_token"},
		RedirectURIs: []string{"https://app.example/cb"},
	}
}

func mustRegisterClient(t *testing.T, r *impl.OAuthClientRegistry, tenant string, reg impl.ClientRegistration) impl.RegistrationResult {
	t.Helper()
	result, err := r.Register(tenant, reg)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", tenant, err)
	}
	return result
}

func TestRegisterConfigAndInputValidation(t *testing.T) {
	broken := impl.NewOAuthClientRegistry(impl.ClientRegistryConfig{
		MaxClientsPerTenant: 0,
		MaxRedirectURIs:     2,
		SecretOverlap:       time.Minute,
	})
	if _, err := broken.Register("tenant", webClientRegistration()); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("broken config error = %v, want ErrInvalidConfig", err)
	}
	r := newClientRegistry()
	if _, err := r.Register("", webClientRegistration()); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	cases := []impl.ClientRegistration{
		{Name: "", ClientType: impl.ClientTypeWeb, GrantTypes: []string{"authorization_code"}, RedirectURIs: []string{"https://app.example/cb"}},
		{Name: "App", ClientType: "desktop", GrantTypes: []string{"authorization_code"}, RedirectURIs: []string{"https://app.example/cb"}},
		{Name: "App", ClientType: impl.ClientTypeWeb, GrantTypes: nil, RedirectURIs: []string{"https://app.example/cb"}},
		{Name: "App", ClientType: impl.ClientTypeWeb, GrantTypes: []string{"implicit"}, RedirectURIs: []string{"https://app.example/cb"}},
	}
	for i, reg := range cases {
		if _, err := r.Register("tenant", reg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid registration %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
}

func TestRegisterGrantRules(t *testing.T) {
	r := newClientRegistry()
	noRedirect := impl.ClientRegistration{
		Name:       "NoRedirect",
		ClientType: impl.ClientTypeWeb,
		GrantTypes: []string{"authorization_code"},
	}
	if _, err := r.Register("tenant", noRedirect); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("authorization_code without redirect error = %v, want ErrInvalidRequest", err)
	}
	ccWithRedirect := impl.ClientRegistration{
		Name:         "Service",
		ClientType:   impl.ClientTypeWeb,
		GrantTypes:   []string{"client_credentials"},
		RedirectURIs: []string{"https://app.example/cb"},
	}
	if _, err := r.Register("tenant", ccWithRedirect); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("client_credentials with redirect error = %v, want ErrInvalidRequest", err)
	}
	duplicateGrant := impl.ClientRegistration{
		Name:         "Duplicate",
		ClientType:   impl.ClientTypeWeb,
		GrantTypes:   []string{"client_credentials", "client_credentials"},
		RedirectURIs: nil,
	}
	if _, err := r.Register("tenant", duplicateGrant); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate grant error = %v, want ErrInvalidRequest", err)
	}
	service := impl.ClientRegistration{
		Name:       "Service",
		ClientType: impl.ClientTypeWeb,
		GrantTypes: []string{"client_credentials"},
	}
	if _, err := r.Register("tenant", service); err != nil {
		t.Fatalf("valid client_credentials registration failed: %v", err)
	}
}

func TestRegisterRedirectRules(t *testing.T) {
	cases := []struct {
		name string
		reg  impl.ClientRegistration
	}{
		{
			name: "web http",
			reg:  impl.ClientRegistration{Name: "App", ClientType: impl.ClientTypeWeb, GrantTypes: []string{"authorization_code"}, RedirectURIs: []string{"http://app.example/cb"}},
		},
		{
			name: "fragment",
			reg:  impl.ClientRegistration{Name: "App", ClientType: impl.ClientTypeWeb, GrantTypes: []string{"authorization_code"}, RedirectURIs: []string{"https://app.example/cb#frag"}},
		},
		{
			name: "wildcard",
			reg:  impl.ClientRegistration{Name: "App", ClientType: impl.ClientTypeWeb, GrantTypes: []string{"authorization_code"}, RedirectURIs: []string{"https://*.example/cb"}},
		},
	}
	for _, tc := range cases {
		r := newClientRegistry()
		if _, err := r.Register("tenant", tc.reg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("%s error = %v, want ErrInvalidRequest", tc.name, err)
		}
	}
	native := newClientRegistry()
	nativeReg := impl.ClientRegistration{
		Name:         "Native",
		ClientType:   impl.ClientTypeNative,
		GrantTypes:   []string{"authorization_code"},
		RedirectURIs: []string{"http://127.0.0.1:8080/cb"},
	}
	if _, err := native.Register("tenant", nativeReg); err != nil {
		t.Fatalf("native loopback registration failed: %v", err)
	}
	web := newClientRegistry()
	upper := impl.ClientRegistration{
		Name:         "Upper",
		ClientType:   impl.ClientTypeWeb,
		GrantTypes:   []string{"authorization_code"},
		RedirectURIs: []string{"HTTPS://App.Example.COM/cb"},
	}
	if _, err := web.Register("tenant", upper); err != nil {
		t.Fatalf("uppercase https registration failed: %v", err)
	}
}

func TestRegisterNormalizesAndDeduplicatesRedirects(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", impl.ClientRegistration{
		Name:         "Normalized",
		ClientType:   impl.ClientTypeWeb,
		GrantTypes:   []string{"authorization_code"},
		RedirectURIs: []string{"HTTPS://App.Example.COM:443/cb"},
	})
	allowed, err := r.RedirectAllowed("tenant", result.Client.ClientID, "https://app.example.com/cb")
	if err != nil || !allowed {
		t.Fatalf("normalized redirect = %v, %v; want true, nil", allowed, err)
	}
	allowed, err = r.RedirectAllowed("tenant", result.Client.ClientID, "https://app.example.com:443/cb")
	if err != nil || !allowed {
		t.Fatalf("default port redirect = %v, %v; want true, nil", allowed, err)
	}
	duplicate := newClientRegistry()
	dupReg := impl.ClientRegistration{
		Name:         "Duplicate",
		ClientType:   impl.ClientTypeWeb,
		GrantTypes:   []string{"authorization_code"},
		RedirectURIs: []string{"https://app.example/cb", "HTTPS://APP.EXAMPLE:443/cb"},
	}
	if _, err := duplicate.Register("tenant", dupReg); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate normalized redirect error = %v, want ErrInvalidRequest", err)
	}
}

func TestRegisterTenantQuota(t *testing.T) {
	r := newClientRegistry()
	first := mustRegisterClient(t, r, "tenant", webClientRegistration())
	mustRegisterClient(t, r, "tenant", webClientRegistration())
	if _, err := r.Register("tenant", webClientRegistration()); !errors.Is(err, impl.ErrTenantQuota) {
		t.Fatalf("over quota error = %v, want ErrTenantQuota", err)
	}
	if got := r.TenantClientCount("tenant"); got != 2 {
		t.Fatalf("TenantClientCount = %d, want 2", got)
	}
	if err := r.Retire("tenant", first.Client.ClientID); err != nil {
		t.Fatalf("Retire(first) failed: %v", err)
	}
	if got := r.TenantClientCount("tenant"); got != 1 {
		t.Fatalf("TenantClientCount after retire = %d, want 1", got)
	}
	mustRegisterClient(t, r, "tenant", webClientRegistration())
	if got := r.TenantClientCount("tenant"); got != 2 {
		t.Fatalf("TenantClientCount after refill = %d, want 2", got)
	}
}

func TestRegisterReturnsSecretOnce(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	if result.Secret.Secret == "" {
		t.Fatal("first secret is empty")
	}
	if result.Secret.Generation != 1 || result.Client.SecretGeneration != 1 {
		t.Fatalf("secret generations = %d/%d, want 1/1", result.Secret.Generation, result.Client.SecretGeneration)
	}
	if result.Client.State != impl.ClientActive {
		t.Fatalf("client state = %q, want active", result.Client.State)
	}
	record, ok := r.Get("tenant", result.Client.ClientID)
	if !ok || record.SecretGeneration != 1 || record.State != impl.ClientActive {
		t.Fatalf("Get = %+v, %v; want active generation 1", record, ok)
	}
	decision, err := r.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret)
	if err != nil || decision.Generation != 1 {
		t.Fatalf("Authenticate first secret = %+v, %v; want generation 1", decision, err)
	}
}

func TestAuthenticateUnknownClientAndSecret(t *testing.T) {
	r := newClientRegistry()
	if _, err := r.Authenticate("tenant", "ghost", "secret"); !errors.Is(err, impl.ErrSecretMismatch) {
		t.Fatalf("unknown client error = %v, want ErrSecretMismatch", err)
	}
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	if _, err := r.Authenticate("tenant", result.Client.ClientID, "wrong-secret"); !errors.Is(err, impl.ErrSecretMismatch) {
		t.Fatalf("wrong secret error = %v, want ErrSecretMismatch", err)
	}
	if _, err := r.Authenticate("tenant", result.Client.ClientID, ""); !errors.Is(err, impl.ErrSecretMismatch) {
		t.Fatalf("empty secret error = %v, want ErrSecretMismatch", err)
	}
}

func TestSuspendAndResume(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	if err := r.Suspend("tenant", result.Client.ClientID); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	if _, err := r.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret); !errors.Is(err, impl.ErrClientSuspended) {
		t.Fatalf("suspended authenticate error = %v, want ErrClientSuspended", err)
	}
	if err := r.Suspend("tenant", result.Client.ClientID); err != nil {
		t.Fatalf("second Suspend failed: %v", err)
	}
	if err := r.Resume("tenant", result.Client.ClientID); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	if _, err := r.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret); err != nil {
		t.Fatalf("authenticate after resume failed: %v", err)
	}
	if err := r.Resume("tenant", result.Client.ClientID); err != nil {
		t.Fatalf("second Resume failed: %v", err)
	}
}

func TestRetireTerminal(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	if err := r.Retire("tenant", result.Client.ClientID); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if _, err := r.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret); !errors.Is(err, impl.ErrClientRetired) {
		t.Fatalf("retired authenticate error = %v, want ErrClientRetired", err)
	}
	if err := r.Suspend("tenant", result.Client.ClientID); !errors.Is(err, impl.ErrClientRetired) {
		t.Fatalf("suspend retired error = %v, want ErrClientRetired", err)
	}
	if err := r.Retire("tenant", result.Client.ClientID); err != nil {
		t.Fatalf("second Retire failed: %v", err)
	}
	if got := r.TenantClientCount("tenant"); got != 0 {
		t.Fatalf("TenantClientCount after retire = %d, want 0", got)
	}
}

func TestRotateSecretOverlap(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	rotated, err := r.RotateSecret("tenant", result.Client.ClientID, 1)
	if err != nil {
		t.Fatalf("RotateSecret failed: %v", err)
	}
	if rotated.Generation != 2 || rotated.Secret == "" || rotated.Secret == result.Secret.Secret {
		t.Fatalf("rotated issue = %+v, want generation 2 with a new secret", rotated)
	}
	if want := clientNow.Add(10 * time.Minute); !rotated.PreviousValidUntil.Equal(want) {
		t.Fatalf("previous valid until = %v, want %v", rotated.PreviousValidUntil, want)
	}
	oldDecision, err := r.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret)
	if err != nil || oldDecision.Generation != 1 {
		t.Fatalf("old secret decision = %+v, %v; want generation 1", oldDecision, err)
	}
	newDecision, err := r.Authenticate("tenant", result.Client.ClientID, rotated.Secret)
	if err != nil || newDecision.Generation != 2 {
		t.Fatalf("new secret decision = %+v, %v; want generation 2", newDecision, err)
	}
	record, _ := r.Get("tenant", result.Client.ClientID)
	if record.SecretGeneration != 2 {
		t.Fatalf("client generation = %d, want 2", record.SecretGeneration)
	}
}

func TestRotateSweepExpiresPrevious(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	rotated, err := r.RotateSecret("tenant", result.Client.ClientID, 1)
	if err != nil {
		t.Fatalf("RotateSecret failed: %v", err)
	}
	r.SetNow(clientNow.Add(10*time.Minute + time.Second))
	if _, err := r.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret); !errors.Is(err, impl.ErrSecretExpired) {
		t.Fatalf("expired previous secret error = %v, want ErrSecretExpired", err)
	}
	if got := r.SweepSecrets(); got != 1 {
		t.Fatalf("SweepSecrets = %d, want 1", got)
	}
	if got := r.SweepSecrets(); got != 0 {
		t.Fatalf("second SweepSecrets = %d, want 0", got)
	}
	if _, err := r.Authenticate("tenant", result.Client.ClientID, rotated.Secret); err != nil {
		t.Fatalf("current secret after sweep failed: %v", err)
	}
}

func TestRotateGenerationConflict(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	if _, err := r.RotateSecret("tenant", result.Client.ClientID, 2); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("stale generation rotation error = %v, want ErrGenerationConflict", err)
	}
	if _, err := r.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret); err != nil {
		t.Fatalf("secret after conflict failed: %v", err)
	}
	record, _ := r.Get("tenant", result.Client.ClientID)
	if record.SecretGeneration != 1 {
		t.Fatalf("client generation after conflict = %d, want 1", record.SecretGeneration)
	}
}

func TestRedirectAllowedStates(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	allowed, err := r.RedirectAllowed("tenant", result.Client.ClientID, "https://app.example/cb")
	if err != nil || !allowed {
		t.Fatalf("exact redirect = %v, %v; want true, nil", allowed, err)
	}
	allowed, err = r.RedirectAllowed("tenant", result.Client.ClientID, "https://app.example/other")
	if err != nil || allowed {
		t.Fatalf("different path redirect = %v, %v; want false, nil", allowed, err)
	}
	allowed, err = r.RedirectAllowed("tenant", result.Client.ClientID, "not a uri")
	if err != nil || allowed {
		t.Fatalf("malformed redirect = %v, %v; want false, nil", allowed, err)
	}
	if _, err := r.RedirectAllowed("tenant", "ghost", "https://app.example/cb"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("unknown client redirect error = %v, want ErrClientNotFound", err)
	}
	if err := r.Suspend("tenant", result.Client.ClientID); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	if _, err := r.RedirectAllowed("tenant", result.Client.ClientID, "https://app.example/cb"); !errors.Is(err, impl.ErrClientSuspended) {
		t.Fatalf("suspended redirect error = %v, want ErrClientSuspended", err)
	}
}

func TestConcurrentRotateSingleWinner(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.RotateSecret("tenant", result.Client.ClientID, 1)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	conflict := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrGenerationConflict):
			conflict++
		default:
			t.Fatalf("concurrent rotation error = %v, want nil or ErrGenerationConflict", err)
		}
	}
	if success != 1 || conflict != workers-1 {
		t.Fatalf("concurrent rotations = %d success / %d conflict, want 1 / %d", success, conflict, workers-1)
	}
	record, _ := r.Get("tenant", result.Client.ClientID)
	if record.SecretGeneration != 2 {
		t.Fatalf("client generation = %d, want 2", record.SecretGeneration)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	r := newClientRegistry()
	result := mustRegisterClient(t, r, "tenant", webClientRegistration())
	rotated, err := r.RotateSecret("tenant", result.Client.ClientID, 1)
	if err != nil {
		t.Fatalf("RotateSecret failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOAuthClientRegistry(r.Config())
	restored.SetNow(clientNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.Authenticate("tenant", result.Client.ClientID, rotated.Secret); err != nil {
		t.Fatalf("current secret after restore failed: %v", err)
	}
	if decision, err := restored.Authenticate("tenant", result.Client.ClientID, result.Secret.Secret); err != nil || decision.Generation != 1 {
		t.Fatalf("previous secret after restore = %+v, %v; want generation 1", decision, err)
	}
	bad := newClientRegistry()
	other := mustRegisterClient(t, bad, "tenant-b", webClientRegistration())
	if err := bad.Restore([]byte("not-a-client-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := bad.Get("tenant-b", other.Client.ClientID); !ok {
		t.Fatal("bad restore removed existing client")
	}
}
