package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-net-05"
)

func testAlpnConfig() impl.AlpnConfig {
	return impl.AlpnConfig{
		MaxPolicies:   4,
		MaxProtocols:  4,
		MaxOffers:     4,
		MaxHandshakes: 4,
	}
}

func mustAlpnArbiter(t *testing.T, cfg impl.AlpnConfig) *impl.AlpnPolicyArbiter {
	t.Helper()
	a, err := impl.NewAlpnPolicyArbiter(cfg)
	if err != nil {
		t.Fatalf("NewAlpnPolicyArbiter failed: %v", err)
	}
	return a
}

func alpnPolicy(sni string, protocols []string, required, fallback string, allowFallback bool) impl.AlpnPolicy {
	return impl.AlpnPolicy{
		SNI:           sni,
		Protocols:     protocols,
		Required:      required,
		Fallback:      fallback,
		AllowFallback: allowFallback,
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.AlpnConfig{
		{MaxPolicies: 0, MaxProtocols: 4, MaxOffers: 4, MaxHandshakes: 4},
		{MaxPolicies: 4, MaxProtocols: 0, MaxOffers: 4, MaxHandshakes: 4},
		{MaxPolicies: 4, MaxProtocols: 4, MaxOffers: 0, MaxHandshakes: 4},
		{MaxPolicies: 4, MaxProtocols: 4, MaxOffers: 4, MaxHandshakes: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewAlpnPolicyArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestInstallPolicyValidation(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	cases := []impl.AlpnPolicy{
		alpnPolicy("", []string{"h2"}, "", "", false),
		alpnPolicy("api.example.com", nil, "", "", false),
		alpnPolicy("api.example.com", []string{"h2", "h2"}, "", "", false),
		alpnPolicy("api.example.com", []string{"h2"}, "spdy", "", false),
		alpnPolicy("api.example.com", []string{"h2"}, "", "spdy", false),
		alpnPolicy("api.example.com", []string{"h2"}, "", "", true),
		alpnPolicy("api.example.com", []string{""}, "", "", false),
	}
	for i, policy := range cases {
		if _, err := a.InstallPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d error = %v, want ErrInvalidPolicy", i, err)
		}
	}
	if got := a.PolicyCount(); got != 0 {
		t.Fatalf("policy count after invalid installs = %d, want 0", got)
	}
}

func TestPolicyLimitAndGeneration(t *testing.T) {
	cfg := testAlpnConfig()
	cfg.MaxPolicies = 2
	a := mustAlpnArbiter(t, cfg)
	first, err := a.InstallPolicy(alpnPolicy("API.Example.COM.", []string{"h2"}, "", "", false))
	if err != nil {
		t.Fatalf("InstallPolicy(first) failed: %v", err)
	}
	if first.SNI != "api.example.com" || first.Generation != 1 {
		t.Fatalf("first policy = %+v, want normalized SNI and generation 1", first)
	}
	if _, err := a.InstallPolicy(alpnPolicy("other.example.com", []string{"h2"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy(second) failed: %v", err)
	}
	if _, err := a.InstallPolicy(alpnPolicy("third.example.com", []string{"h2"}, "", "", false)); !errors.Is(err, impl.ErrPolicyLimit) {
		t.Fatalf("policy limit error = %v, want ErrPolicyLimit", err)
	}
	updated, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2", "http/1.1"}, "", "", false))
	if err != nil {
		t.Fatalf("replacement failed: %v", err)
	}
	if updated.Generation != 2 {
		t.Fatalf("replacement generation = %d, want 2", updated.Generation)
	}
	if got := a.PolicyCount(); got != 2 {
		t.Fatalf("policy count = %d, want 2", got)
	}
}

func TestProtocolAndOfferLimits(t *testing.T) {
	cfg := testAlpnConfig()
	cfg.MaxProtocols = 2
	a := mustAlpnArbiter(t, cfg)
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2", "http/1.1", "spdy"}, "", "", false)); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("protocol limit error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2", "http/1.1"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	handshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake failed: %v", err)
	}
	offers := []string{"h2", "http/1.1", "spdy", "http/1.0", "ftp"}
	if _, err := a.Negotiate(handshake, offers); !errors.Is(err, impl.ErrOfferLimit) {
		t.Fatalf("offer limit error = %v, want ErrOfferLimit", err)
	}
}

func TestLookupAndRemovePolicy(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, ok := a.LookupPolicy("missing.example.com"); ok {
		t.Fatal("LookupPolicy(missing) = found, want missing")
	}
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	state, ok := a.LookupPolicy("API.EXAMPLE.COM.")
	if !ok || state.Generation != 1 || len(state.Protocols) != 1 {
		t.Fatalf("LookupPolicy = %+v/%v, want generation 1 with one protocol", state, ok)
	}
	if !a.RemovePolicy("api.example.com") {
		t.Fatal("RemovePolicy(existing) = false, want true")
	}
	if a.RemovePolicy("api.example.com") {
		t.Fatal("second RemovePolicy = true, want false")
	}
	if got := a.PolicyCount(); got != 0 {
		t.Fatalf("policy count = %d, want 0", got)
	}
}

func TestBeginHandshakeWithoutPolicy(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.BeginHandshake("api.example.com"); !errors.Is(err, impl.ErrNoPolicy) {
		t.Fatalf("missing policy error = %v, want ErrNoPolicy", err)
	}
	if _, err := a.InstallPolicy(alpnPolicy("*", []string{"http/1.1"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy(wildcard) failed: %v", err)
	}
	handshake, err := a.BeginHandshake("unknown.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake with wildcard failed: %v", err)
	}
	decision, err := a.Negotiate(handshake, []string{"http/1.1"})
	if err != nil || !decision.Allowed || decision.Selected != "http/1.1" || decision.Generation != 1 {
		t.Fatalf("wildcard decision = %+v/%v, want http/1.1 generation 1", decision, err)
	}
}

func TestServerPreferenceWinsOverClientOrder(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2", "http/1.1"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	handshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake failed: %v", err)
	}
	decision, err := a.Negotiate(handshake, []string{"http/1.1", "h2"})
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	if !decision.Allowed || decision.Selected != "h2" || decision.Reason != "selected" {
		t.Fatalf("decision = %+v, want h2 selected by server preference", decision)
	}
}

func TestRequiredProtocolMissing(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2", "http/1.1"}, "h2", "", false)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	handshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake failed: %v", err)
	}
	decision, err := a.Negotiate(handshake, []string{"http/1.1"})
	if err != nil {
		t.Fatalf("Negotiate returned error: %v", err)
	}
	if decision.Allowed || decision.Reason != "required-missing" || decision.Selected != "" {
		t.Fatalf("decision = %+v, want required-missing", decision)
	}
}

func TestNoOverlapAndFallback(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2", "http/1.1"}, "", "http/1.1", true)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	first, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake failed: %v", err)
	}
	denied, err := a.Negotiate(first, []string{"spdy"})
	if err != nil {
		t.Fatalf("Negotiate returned error: %v", err)
	}
	if denied.Allowed || denied.Reason != "no-overlap" {
		t.Fatalf("decision = %+v, want no-overlap", denied)
	}
	second, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake(second) failed: %v", err)
	}
	fallback, err := a.Negotiate(second, []string{"spdy", "http/1.1"})
	if err != nil {
		t.Fatalf("Negotiate(second) failed: %v", err)
	}
	if !fallback.Allowed || fallback.Selected != "http/1.1" || fallback.Reason != "fallback" {
		t.Fatalf("fallback decision = %+v, want http/1.1 via fallback", fallback)
	}
}

func TestExactPolicyBeatsWildcard(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.InstallPolicy(alpnPolicy("*", []string{"http/1.1"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy(wildcard) failed: %v", err)
	}
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy(exact) failed: %v", err)
	}
	exact, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake(exact) failed: %v", err)
	}
	exactDecision, err := a.Negotiate(exact, []string{"http/1.1", "h2"})
	if err != nil || exactDecision.Selected != "h2" {
		t.Fatalf("exact decision = %+v/%v, want h2", exactDecision, err)
	}
	other, err := a.BeginHandshake("other.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake(other) failed: %v", err)
	}
	otherDecision, err := a.Negotiate(other, []string{"http/1.1", "h2"})
	if err != nil || otherDecision.Selected != "http/1.1" {
		t.Fatalf("wildcard decision = %+v/%v, want http/1.1", otherDecision, err)
	}
}

func TestHandshakePinsPolicyGeneration(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy(first) failed: %v", err)
	}
	oldHandshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake(old) failed: %v", err)
	}
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"http/1.1"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy(second) failed: %v", err)
	}
	oldDecision, err := a.Negotiate(oldHandshake, []string{"h2", "http/1.1"})
	if err != nil {
		t.Fatalf("Negotiate(old) failed: %v", err)
	}
	if oldDecision.Selected != "h2" || oldDecision.Generation != 1 {
		t.Fatalf("pinned decision = %+v, want h2 generation 1", oldDecision)
	}
	newHandshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake(new) failed: %v", err)
	}
	newDecision, err := a.Negotiate(newHandshake, []string{"h2", "http/1.1"})
	if err != nil {
		t.Fatalf("Negotiate(new) failed: %v", err)
	}
	if newDecision.Selected != "http/1.1" || newDecision.Generation != 2 {
		t.Fatalf("new decision = %+v, want http/1.1 generation 2", newDecision)
	}
}

func TestRemovalDoesNotAffectStartedHandshake(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	handshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake failed: %v", err)
	}
	if !a.RemovePolicy("api.example.com") {
		t.Fatal("RemovePolicy = false, want true")
	}
	decision, err := a.Negotiate(handshake, []string{"h2"})
	if err != nil || !decision.Allowed || decision.Selected != "h2" {
		t.Fatalf("decision after removal = %+v/%v, want pinned h2", decision, err)
	}
	if _, err := a.BeginHandshake("api.example.com"); !errors.Is(err, impl.ErrNoPolicy) {
		t.Fatalf("new handshake error = %v, want ErrNoPolicy", err)
	}
}

func TestHandshakeLifecycleAndLimit(t *testing.T) {
	cfg := testAlpnConfig()
	cfg.MaxHandshakes = 1
	a := mustAlpnArbiter(t, cfg)
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	handshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake failed: %v", err)
	}
	if _, err := a.BeginHandshake("api.example.com"); !errors.Is(err, impl.ErrHandshakeLimit) {
		t.Fatalf("handshake limit error = %v, want ErrHandshakeLimit", err)
	}
	if !a.EndHandshake(handshake) {
		t.Fatal("EndHandshake(existing) = false, want true")
	}
	if a.EndHandshake(handshake) {
		t.Fatal("second EndHandshake = true, want false")
	}
	if got := a.ActiveHandshakes(); got != 0 {
		t.Fatalf("active handshakes = %d, want 0", got)
	}
	if _, err := a.BeginHandshake("api.example.com"); err != nil {
		t.Fatalf("BeginHandshake after end failed: %v", err)
	}
}

func TestSnapshotRestorePreservesPins(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	if _, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2", "http/1.1"}, "", "", false)); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	handshake, err := a.BeginHandshake("api.example.com")
	if err != nil {
		t.Fatalf("BeginHandshake failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := mustAlpnArbiter(t, testAlpnConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.PolicyCount(); got != 1 {
		t.Fatalf("restored policy count = %d, want 1", got)
	}
	decision, err := restored.Negotiate(handshake, []string{"http/1.1", "h2"})
	if err != nil || decision.Selected != "h2" {
		t.Fatalf("restored negotiate = %+v/%v, want h2", decision, err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.PolicyCount(); got != 1 {
		t.Fatalf("bad restore changed policy count to %d", got)
	}
}

func TestConcurrentInstallBumpsGenerationAtomically(t *testing.T) {
	a := mustAlpnArbiter(t, testAlpnConfig())
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.InstallPolicy(alpnPolicy("api.example.com", []string{"h2"}, "", "", false))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent InstallPolicy failed: %v", err)
		}
	}
	if got := a.PolicyCount(); got != 1 {
		t.Fatalf("policy count = %d, want 1", got)
	}
	state, ok := a.LookupPolicy("api.example.com")
	if !ok || state.Generation != workers {
		t.Fatalf("final generation = %d/%v, want %d", state.Generation, ok, workers)
	}
}
