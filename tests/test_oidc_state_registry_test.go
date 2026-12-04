package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-03"
)

func newRegistry(t *testing.T, globalCap, perClientCap int) *impl.OidcStateRegistry {
	t.Helper()
	r, err := impl.NewOidcStateRegistry(globalCap, perClientCap)
	if err != nil {
		t.Fatalf("NewOidcStateRegistry(%d, %d) failed: %v", globalCap, perClientCap, err)
	}
	return r
}

func validRequest(state, nonce, clientID string) impl.AuthRequest {
	return impl.AuthRequest{
		State:       state,
		Nonce:       nonce,
		ClientID:    clientID,
		RedirectURI: "https://app.example/callback",
		TTL:         120,
	}
}

func register(t *testing.T, r *impl.OidcStateRegistry, req impl.AuthRequest, now int64) impl.Registered {
	t.Helper()
	reg, err := r.Register(req, now)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", req.State, err)
	}
	return reg
}

func TestNewRegistryRejectsInvalidLimits(t *testing.T) {
	cases := []struct {
		global    int
		perClient int
	}{
		{0, 1},
		{1, 0},
		{1, 1000001},
	}
	for i, tc := range cases {
		if _, err := impl.NewOidcStateRegistry(tc.global, tc.perClient); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestRegisterRejectsInvalidRequest(t *testing.T) {
	r := newRegistry(t, 10, 10)
	cases := []impl.AuthRequest{
		{State: "short", Nonce: "nonce-0123456789abcdef", ClientID: "c1", RedirectURI: "https://app.example/cb", TTL: 120},
		{State: "state-0123456789abcdef", Nonce: "short", ClientID: "c1", RedirectURI: "https://app.example/cb", TTL: 120},
		{State: "state-0123456789abcdef", Nonce: "nonce-0123456789abcdef", ClientID: "", RedirectURI: "https://app.example/cb", TTL: 120},
		{State: "state-0123456789abcdef", Nonce: "nonce-0123456789abcdef", ClientID: "c1", RedirectURI: "http://app.example/cb", TTL: 120},
		{State: "state-0123456789abcdef", Nonce: "nonce-0123456789abcdef", ClientID: "c1", RedirectURI: "https://app.example/cb#frag", TTL: 120},
		{State: "state-0123456789abcdef", Nonce: "nonce-0123456789abcdef", ClientID: "c1", RedirectURI: "https://app.example/cb", TTL: 10},
	}
	for i, req := range cases {
		if _, err := r.Register(req, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if _, err := r.Register(validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1"), -1); !errors.Is(err, impl.ErrInvalidClock) {
		t.Fatalf("negative clock error = %v, want ErrInvalidClock", err)
	}
}

func TestRegisterComputesExpiry(t *testing.T) {
	r := newRegistry(t, 10, 10)
	req := validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1")
	reg := register(t, r, req, 1000)
	if reg.State != req.State || reg.ClientID != "c1" || reg.ExpiresAt != 1120 {
		t.Fatalf("registration = %+v, want state, c1 and expiry 1120", reg)
	}
	info, ok := r.Lookup(req.State, 1000)
	if !ok || info.ExpiresAt != 1120 || info.ClientID != "c1" {
		t.Fatalf("lookup = %+v, %v, want pending expiry 1120", info, ok)
	}
	if stats := r.Stats(); stats.Pending != 1 {
		t.Fatalf("pending = %d, want 1", stats.Pending)
	}
}

func TestRegisterIdenticalRequestReturnsFirst(t *testing.T) {
	r := newRegistry(t, 10, 10)
	req := validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1")
	first := register(t, r, req, 1000)
	second := register(t, r, req, 2000)
	if second.ExpiresAt != first.ExpiresAt {
		t.Fatalf("second expiry = %d, want first expiry %d", second.ExpiresAt, first.ExpiresAt)
	}
	if stats := r.Stats(); stats.Pending != 1 {
		t.Fatalf("pending after duplicate = %d, want 1", stats.Pending)
	}
}

func TestRegisterConflictingRequestRejected(t *testing.T) {
	r := newRegistry(t, 10, 10)
	register(t, r, validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1"), 1000)
	changed := validRequest("state-0123456789abcdef", "nonce-ffffffffffffffff", "c1")
	if _, err := r.Register(changed, 1000); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("conflicting state error = %v, want ErrStateConflict", err)
	}
}

func TestPerClientPendingLimit(t *testing.T) {
	r := newRegistry(t, 10, 2)
	register(t, r, validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1"), 1000)
	register(t, r, validRequest("state-111111111111111111", "nonce-111111111111111111", "c1"), 1000)
	third := validRequest("state-222222222222222222", "nonce-222222222222222222", "c1")
	if _, err := r.Register(third, 1000); !errors.Is(err, impl.ErrClientCap) {
		t.Fatalf("client cap error = %v, want ErrClientCap", err)
	}
}

func TestGlobalPendingLimit(t *testing.T) {
	r := newRegistry(t, 2, 10)
	register(t, r, validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1"), 1000)
	register(t, r, validRequest("state-111111111111111111", "nonce-111111111111111111", "c2"), 1000)
	third := validRequest("state-222222222222222222", "nonce-222222222222222222", "c3")
	if _, err := r.Register(third, 1000); !errors.Is(err, impl.ErrGlobalCap) {
		t.Fatalf("global cap error = %v, want ErrGlobalCap", err)
	}
}

func TestConsumeSuccess(t *testing.T) {
	r := newRegistry(t, 10, 10)
	req := validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1")
	register(t, r, req, 1000)
	got, err := r.Consume(req.State, req.ClientID, req.RedirectURI, req.Nonce, 1010)
	if err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	if got.SessionRef == "" || got.Replay || got.State != req.State || got.Nonce != req.Nonce {
		t.Fatalf("consumed = %+v, want a fresh non-empty session reference", got)
	}
	if _, ok := r.Lookup(req.State, 1010); ok {
		t.Fatal("consumed state still returned by Lookup")
	}
}

func TestConsumeUnknownState(t *testing.T) {
	r := newRegistry(t, 10, 10)
	if _, err := r.Consume("state-unknown-00000000", "c1", "https://app.example/callback", "nonce-0123456789abcdef", 1000); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("unknown state error = %v, want ErrStateUnknown", err)
	}
}

func TestConsumeRejectsBindingMismatch(t *testing.T) {
	r := newRegistry(t, 10, 10)
	cases := []struct {
		state    string
		client   string
		redirect string
		nonce    string
		want     error
	}{
		{"state-0123456789abcdef", "c2", "https://app.example/callback", "nonce-0123456789abcdef", impl.ErrClientMismatch},
		{"state-111111111111111111", "c1", "https://app.example/other", "nonce-111111111111111111", impl.ErrRedirectMismatch},
		{"state-222222222222222222", "c1", "https://app.example/callback", "nonce-ffffffffffffffff", impl.ErrNonceMismatch},
	}
	for i, tc := range cases {
		register(t, r, validRequest(tc.state, "nonce-"+tc.state[6:], "c1"), 1000)
		_, err := r.Consume(tc.state, tc.client, tc.redirect, tc.nonce, 1010)
		if !errors.Is(err, tc.want) {
			t.Fatalf("case %d error = %v, want %v", i, err, tc.want)
		}
	}
}

func TestConsumeExpiredState(t *testing.T) {
	r := newRegistry(t, 10, 10)
	req := validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1")
	register(t, r, req, 1000)
	if _, err := r.Consume(req.State, req.ClientID, req.RedirectURI, req.Nonce, 1121); !errors.Is(err, impl.ErrStateExpired) {
		t.Fatalf("expired state error = %v, want ErrStateExpired", err)
	}
	if _, ok := r.Lookup(req.State, 1121); ok {
		t.Fatal("expired state still returned by Lookup")
	}
	if _, err := r.Register(req, 1121); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("re-register expired state error = %v, want ErrStateExists", err)
	}
}

func TestConsumeReplayReturnsFirstResult(t *testing.T) {
	r := newRegistry(t, 10, 10)
	req := validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1")
	register(t, r, req, 1000)
	first, err := r.Consume(req.State, req.ClientID, req.RedirectURI, req.Nonce, 1010)
	if err != nil {
		t.Fatalf("first Consume failed: %v", err)
	}
	second, err := r.Consume(req.State, req.ClientID, req.RedirectURI, req.Nonce, 1011)
	if err != nil {
		t.Fatalf("replayed Consume failed: %v", err)
	}
	if !second.Replay || second.SessionRef != first.SessionRef {
		t.Fatalf("replay = %+v, want replay true and session %q", second, first.SessionRef)
	}
	if stats := r.Stats(); stats.Consumed != 1 {
		t.Fatalf("consumed count = %d, want 1", stats.Consumed)
	}
}

func TestConcurrentConsumeSingleFreshSuccess(t *testing.T) {
	r := newRegistry(t, 10, 10)
	req := validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1")
	register(t, r, req, 1000)
	const workers = 8
	var wg sync.WaitGroup
	replays := make(chan bool, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := r.Consume(req.State, req.ClientID, req.RedirectURI, req.Nonce, 1010)
			errs <- err
			if err == nil {
				replays <- got.Replay
			}
		}()
	}
	wg.Wait()
	close(errs)
	close(replays)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Consume failed: %v", err)
		}
	}
	fresh := 0
	for replay := range replays {
		if !replay {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("fresh successes = %d, want exactly 1", fresh)
	}
}

func TestSnapshotRestoreKeepsConsumedAndPending(t *testing.T) {
	r := newRegistry(t, 10, 10)
	consumedReq := validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1")
	pendingReq := validRequest("state-111111111111111111", "nonce-111111111111111111", "c2")
	register(t, r, consumedReq, 1000)
	register(t, r, pendingReq, 1000)
	first, err := r.Consume(consumedReq.State, consumedReq.ClientID, consumedReq.RedirectURI, consumedReq.Nonce, 1010)
	if err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	snapshot, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	q := newRegistry(t, 10, 10)
	if err := q.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	replayed, err := q.Consume(consumedReq.State, consumedReq.ClientID, consumedReq.RedirectURI, consumedReq.Nonce, 1011)
	if err != nil {
		t.Fatalf("replay after restore failed: %v", err)
	}
	if !replayed.Replay || replayed.SessionRef != first.SessionRef {
		t.Fatalf("replay after restore = %+v, want replay true and session %q", replayed, first.SessionRef)
	}
	if _, ok := q.Lookup(pendingReq.State, 1010); !ok {
		t.Fatal("pending request lost after restore")
	}
	if _, err := q.Consume(pendingReq.State, pendingReq.ClientID, pendingReq.RedirectURI, pendingReq.Nonce, 1010); err != nil {
		t.Fatalf("pending consume after restore failed: %v", err)
	}
}

func TestRevokeClientAndPrune(t *testing.T) {
	r := newRegistry(t, 10, 10)
	register(t, r, validRequest("state-0123456789abcdef", "nonce-0123456789abcdef", "c1"), 0)
	register(t, r, validRequest("state-111111111111111111", "nonce-111111111111111111", "c1"), 0)
	register(t, r, validRequest("state-222222222222222222", "nonce-222222222222222222", "c2"), 0)
	if removed := r.RevokeClient("c1"); removed != 2 {
		t.Fatalf("revoked = %d, want 2", removed)
	}
	if _, ok := r.Lookup("state-0123456789abcdef", 10); ok {
		t.Fatal("revoked state still pending")
	}
	if _, ok := r.Lookup("state-222222222222222222", 10); !ok {
		t.Fatal("other client state was removed")
	}
	if removed := r.Prune(1000); removed != 1 {
		t.Fatalf("pruned = %d, want 1 expired pending record", removed)
	}
	if stats := r.Stats(); stats.Pending != 0 {
		t.Fatalf("pending after prune = %d, want 0", stats.Pending)
	}
}
