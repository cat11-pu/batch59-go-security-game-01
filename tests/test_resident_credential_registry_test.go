package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-auth-10"
)

func newRegistry(maxSlots int) *impl.ResidentCredentialRegistry {
	return impl.NewResidentCredentialRegistry(impl.Config{MaxResidentSlots: maxSlots})
}

func registerOK(t *testing.T, r *impl.ResidentCredentialRegistry, req impl.RegisterRequest) impl.RegisterResult {
	t.Helper()
	res, err := r.Register(req)
	if err != nil {
		t.Fatalf("register %s: %v", req.CredentialID, err)
	}
	return res
}

func TestRegisterStoresCredential(t *testing.T) {
	r := newRegistry(2)
	res := registerOK(t, r, impl.RegisterRequest{
		RequestID: "req-1", AuthenticatorID: "auth-a", RPID: "rp.example",
		UserHandle: "user-1", CredentialID: "cred-1", UserVerified: true,
	})
	if res.Replaced || res.Duplicate || res.SlotsUsed != 1 {
		t.Fatalf("result = %+v", res)
	}
	if res.Credential.Generation != 1 || res.Credential.UseCount != 0 {
		t.Fatalf("credential = %+v", res.Credential)
	}
	got, ok := r.Lookup("cred-1")
	if !ok || got.RPID != "rp.example" || got.UserHandle != "user-1" {
		t.Fatalf("lookup = %+v,%v", got, ok)
	}
	if used := r.SlotsUsed("auth-a"); used != 1 {
		t.Fatalf("slots used = %d, want 1", used)
	}
}

func TestRegisterValidatesRequiredFields(t *testing.T) {
	r := newRegistry(2)
	cases := []impl.RegisterRequest{
		{AuthenticatorID: "a", RPID: "rp", UserHandle: "u", CredentialID: "c"},
		{RequestID: "r", RPID: "rp", UserHandle: "u", CredentialID: "c"},
		{RequestID: "r", AuthenticatorID: "a", UserHandle: "u", CredentialID: "c"},
		{RequestID: "r", AuthenticatorID: "a", RPID: "rp", CredentialID: "c"},
		{RequestID: "r", AuthenticatorID: "a", RPID: "rp", UserHandle: "u"},
	}
	for i, req := range cases {
		if _, err := r.Register(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d err = %v, want ErrInvalidRequest", i, err)
		}
	}
	bad := impl.NewResidentCredentialRegistry(impl.Config{MaxResidentSlots: 0})
	if _, err := bad.Register(impl.RegisterRequest{
		RequestID: "r", AuthenticatorID: "a", RPID: "rp", UserHandle: "u", CredentialID: "c",
	}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config err = %v, want ErrInvalidConfig", err)
	}
}

func TestRegisterRejectsDuplicateCredentialID(t *testing.T) {
	r := newRegistry(2)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "shared",
	})
	if _, err := r.Register(impl.RegisterRequest{
		RequestID: "r2", AuthenticatorID: "a2", RPID: "rp", UserHandle: "u2", CredentialID: "shared",
	}); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential err = %v, want ErrCredentialExists", err)
	}
}

func TestRegisterReplacesSameUserHandle(t *testing.T) {
	r := newRegistry(2)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "cred-old",
	})
	res := registerOK(t, r, impl.RegisterRequest{
		RequestID: "r2", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "cred-new",
	})
	if !res.Replaced || res.Credential.Generation != 2 || res.SlotsUsed != 1 {
		t.Fatalf("replace result = %+v", res)
	}
	if _, ok := r.Lookup("cred-old"); ok {
		t.Fatal("old credential still present after replacement")
	}
	if got, ok := r.Lookup("cred-new"); !ok || got.Generation != 2 {
		t.Fatalf("new credential = %+v,%v", got, ok)
	}
}

func TestRegisterEnforcesSlotBudget(t *testing.T) {
	r := newRegistry(1)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	})
	if _, err := r.Register(impl.RegisterRequest{
		RequestID: "r2", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u2", CredentialID: "c2",
	}); !errors.Is(err, impl.ErrSlotBudget) {
		t.Fatalf("slot budget err = %v, want ErrSlotBudget", err)
	}
	if used := r.SlotsUsed("a1"); used != 1 {
		t.Fatalf("slots used = %d, want 1", used)
	}
}

func TestRegisterRejectsExcludedCredential(t *testing.T) {
	r := newRegistry(2)
	if err := r.AddExclusion("blocked"); err != nil {
		t.Fatalf("add exclusion: %v", err)
	}
	if !r.Excluded("blocked") {
		t.Fatal("exclusion not visible")
	}
	if _, err := r.Register(impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "blocked",
	}); !errors.Is(err, impl.ErrExcluded) {
		t.Fatalf("excluded err = %v, want ErrExcluded", err)
	}
}

func TestRegisterRequiresUserVerification(t *testing.T) {
	r := impl.NewResidentCredentialRegistry(impl.Config{MaxResidentSlots: 2, RequireUV: true})
	if _, err := r.Register(impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	}); !errors.Is(err, impl.ErrUVRequired) {
		t.Fatalf("uv err = %v, want ErrUVRequired", err)
	}
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r2", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
		UserVerified: true,
	})
}

func TestRegisterRequestIDIdempotent(t *testing.T) {
	r := newRegistry(2)
	req := impl.RegisterRequest{
		RequestID: "same", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	}
	first := registerOK(t, r, req)
	second := registerOK(t, r, req)
	if !second.Duplicate || second.Credential.ID != first.Credential.ID {
		t.Fatalf("second result = %+v", second)
	}
	if used := r.SlotsUsed("a1"); used != 1 {
		t.Fatalf("slots used = %d, want 1", used)
	}
}

func TestRegisterRequestIDConflict(t *testing.T) {
	r := newRegistry(2)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "same", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	})
	if _, err := r.Register(impl.RegisterRequest{
		RequestID: "same", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u2", CredentialID: "c2",
	}); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("request conflict err = %v, want ErrRequestConflict", err)
	}
}

func TestAuthenticateChecksBindingAndCounts(t *testing.T) {
	r := newRegistry(2)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	})
	res, err := r.Authenticate(impl.AssertionRequest{
		RequestID: "a1", CredentialID: "c1", RPID: "rp", UserHandle: "u1",
	})
	if err != nil || res.UseCount != 1 || res.Credential.UseCount != 1 {
		t.Fatalf("first assertion = %+v, %v", res, err)
	}
	if _, err := r.Authenticate(impl.AssertionRequest{
		RequestID: "a2", CredentialID: "c1", RPID: "other", UserHandle: "u1",
	}); !errors.Is(err, impl.ErrCredentialMismatch) {
		t.Fatalf("wrong rp err = %v, want ErrCredentialMismatch", err)
	}
	if _, err := r.Authenticate(impl.AssertionRequest{
		RequestID: "a3", CredentialID: "c1", RPID: "rp", UserHandle: "u2",
	}); !errors.Is(err, impl.ErrCredentialMismatch) {
		t.Fatalf("wrong user err = %v, want ErrCredentialMismatch", err)
	}
	if _, err := r.Authenticate(impl.AssertionRequest{
		RequestID: "a4", CredentialID: "ghost", RPID: "rp", UserHandle: "u1",
	}); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential err = %v, want ErrCredentialNotFound", err)
	}
	res, err = r.Authenticate(impl.AssertionRequest{
		RequestID: "a5", CredentialID: "c1", RPID: "rp", UserHandle: "u1",
	})
	if err != nil || res.UseCount != 2 {
		t.Fatalf("second assertion = %+v, %v", res, err)
	}
}

func TestAuthenticateRequiresUserVerification(t *testing.T) {
	r := impl.NewResidentCredentialRegistry(impl.Config{MaxResidentSlots: 2, RequireUV: true})
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1",
		CredentialID: "c1", UserVerified: true,
	})
	if _, err := r.Authenticate(impl.AssertionRequest{
		RequestID: "a1", CredentialID: "c1", RPID: "rp", UserHandle: "u1",
	}); !errors.Is(err, impl.ErrUVRequired) {
		t.Fatalf("assertion uv err = %v, want ErrUVRequired", err)
	}
	if _, err := r.Authenticate(impl.AssertionRequest{
		RequestID: "a2", CredentialID: "c1", RPID: "rp", UserHandle: "u1", UserVerified: true,
	}); err != nil {
		t.Fatalf("verified assertion: %v", err)
	}
}

func TestAuthenticateRequestIDIdempotent(t *testing.T) {
	r := newRegistry(2)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	})
	req := impl.AssertionRequest{RequestID: "same", CredentialID: "c1", RPID: "rp", UserHandle: "u1"}
	first, err := r.Authenticate(req)
	if err != nil {
		t.Fatalf("first assertion: %v", err)
	}
	second, err := r.Authenticate(req)
	if err != nil {
		t.Fatalf("second assertion: %v", err)
	}
	if !second.Duplicate || second.UseCount != first.UseCount {
		t.Fatalf("second = %+v, first = %+v", second, first)
	}
	got, _ := r.Lookup("c1")
	if got.UseCount != 1 {
		t.Fatalf("stored use count = %d, want 1", got.UseCount)
	}
}

func TestRevokeAndRemoveReleaseSlots(t *testing.T) {
	r := newRegistry(1)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	})
	if _, err := r.Register(impl.RegisterRequest{
		RequestID: "r2", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u2", CredentialID: "c2",
	}); !errors.Is(err, impl.ErrSlotBudget) {
		t.Fatalf("budget err = %v, want ErrSlotBudget", err)
	}
	if err := r.Revoke("c1"); err != nil {
		t.Fatalf("revoke c1: %v", err)
	}
	if used := r.SlotsUsed("a1"); used != 0 {
		t.Fatalf("slots after revoke = %d, want 0", used)
	}
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r2", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u2", CredentialID: "c2",
	})
	if err := r.Remove("rp", "u2"); err != nil {
		t.Fatalf("remove user: %v", err)
	}
	if _, ok := r.Lookup("c2"); ok {
		t.Fatal("removed credential still present")
	}
	if err := r.Revoke("ghost"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("revoke unknown err = %v, want ErrCredentialNotFound", err)
	}
}

func TestDiscoverableSorted(t *testing.T) {
	r := newRegistry(4)
	entries := []impl.RegisterRequest{
		{RequestID: "r1", AuthenticatorID: "auth-b", RPID: "rp", UserHandle: "u2", CredentialID: "c2"},
		{RequestID: "r2", AuthenticatorID: "auth-a", RPID: "rp", UserHandle: "u3", CredentialID: "c3"},
		{RequestID: "r3", AuthenticatorID: "auth-a", RPID: "rp", UserHandle: "u1", CredentialID: "c1"},
		{RequestID: "r4", AuthenticatorID: "auth-a", RPID: "other", UserHandle: "u0", CredentialID: "c0"},
	}
	for _, req := range entries {
		registerOK(t, r, req)
	}
	list := r.Discoverable("rp")
	if len(list) != 3 {
		t.Fatalf("discoverable = %d, want 3", len(list))
	}
	want := []string{"c1", "c3", "c2"}
	for i, id := range want {
		if list[i].ID != id {
			t.Fatalf("discoverable[%d] = %s, want %s", i, list[i].ID, id)
		}
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	r := newRegistry(2)
	registerOK(t, r, impl.RegisterRequest{
		RequestID: "r1", AuthenticatorID: "a1", RPID: "rp", UserHandle: "u1", CredentialID: "c1",
	})
	if err := r.AddExclusion("blocked"); err != nil {
		t.Fatalf("exclude: %v", err)
	}
	if _, err := r.Authenticate(impl.AssertionRequest{
		RequestID: "a1", CredentialID: "c1", RPID: "rp", UserHandle: "u1",
	}); err != nil {
		t.Fatalf("assertion: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if err := r.Revoke("c1"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := r.RemoveExclusion("blocked"); err != nil {
		t.Fatalf("remove exclusion: %v", err)
	}
	if err := r.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, ok := r.Lookup("c1")
	if !ok || got.UseCount != 1 {
		t.Fatalf("restored credential = %+v,%v", got, ok)
	}
	if !r.Excluded("blocked") {
		t.Fatal("restored exclusion missing")
	}
	before := r.Stats()
	if err := r.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	after := r.Stats()
	if before != after {
		t.Fatalf("stats changed after bad restore: %+v vs %+v", before, after)
	}
}
