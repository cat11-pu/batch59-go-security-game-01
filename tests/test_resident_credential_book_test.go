package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-auth-02"
)

func mustBook(t *testing.T, limit int) *impl.ResidentCredentialBook {
	t.Helper()
	return impl.NewResidentCredentialBook(limit)
}

func register(t *testing.T, b *impl.ResidentCredentialBook, credID, userID, reqID string, tick int64) impl.RegisterResult {
	t.Helper()
	got, err := b.Register(impl.RegisterRequest{CredentialID: credID, UserID: userID, RequestID: reqID, Tick: tick})
	if err != nil {
		t.Fatalf("register %s: %v", credID, err)
	}
	return got
}

func TestCredentialRegister(t *testing.T) {
	b := mustBook(t, 2)
	got := register(t, b, "cred-a", "user-a", "reg-a", 10)
	if got.CredentialID != "cred-a" || got.State != impl.CredentialActive || got.EvictedID != "" {
		t.Fatalf("unexpected register result: %+v", got)
	}
	view, err := b.Credential("cred-a")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if view.State != impl.CredentialActive || view.LastUsedTick != 10 || view.Uses != 0 {
		t.Fatalf("unexpected view: %+v", view)
	}
}

func TestCredentialDuplicateID(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	_, err := b.Register(impl.RegisterRequest{CredentialID: "cred-a", UserID: "user-b", RequestID: "reg-b", Tick: 11})
	if !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("want ErrCredentialExists, got %v", err)
	}
}

func TestCredentialEmptyIDRejected(t *testing.T) {
	b := mustBook(t, 2)
	_, err := b.Register(impl.RegisterRequest{CredentialID: "", UserID: "user-a", RequestID: "reg-a", Tick: 10})
	if !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("want ErrInvalidCredential, got %v", err)
	}
}

func TestCredentialRegisterReplay(t *testing.T) {
	b := mustBook(t, 2)
	first := register(t, b, "cred-a", "user-a", "reg-a", 10)
	second, err := b.Register(impl.RegisterRequest{CredentialID: "cred-a", UserID: "user-a", RequestID: "reg-a", Tick: 10})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !second.Replayed || second.CredentialID != first.CredentialID {
		t.Fatalf("unexpected replay: %+v", second)
	}
	if got := len(b.List()); got != 1 {
		t.Fatalf("want one active, got %d", got)
	}
}

func TestCredentialRequestConflict(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	_, err := b.Register(impl.RegisterRequest{CredentialID: "cred-b", UserID: "user-b", RequestID: "reg-a", Tick: 11})
	if !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("want ErrRequestConflict, got %v", err)
	}
}

func TestCredentialEvictsOldest(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	register(t, b, "cred-b", "user-b", "reg-b", 20)
	got := register(t, b, "cred-c", "user-c", "reg-c", 30)
	if got.EvictedID != "cred-a" {
		t.Fatalf("want cred-a evicted, got %+v", got)
	}
	view, err := b.Credential("cred-a")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if view.State != impl.CredentialEvicted {
		t.Fatalf("want evicted, got %s", view.State)
	}
}

func TestCredentialEvictionTieByID(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 5)
	register(t, b, "cred-b", "user-b", "reg-b", 5)
	got := register(t, b, "cred-c", "user-c", "reg-c", 6)
	if got.EvictedID != "cred-a" {
		t.Fatalf("want cred-a evicted on tie, got %+v", got)
	}
}

func TestCredentialAuthenticateUpdates(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	if err := b.Authenticate("cred-a", 20); err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	view, err := b.Credential("cred-a")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if view.LastUsedTick != 20 || view.Uses != 1 {
		t.Fatalf("unexpected view: %+v", view)
	}
}

func TestCredentialAuthenticateEvicted(t *testing.T) {
	b := mustBook(t, 1)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	if err := b.Evict("cred-a", "evict-a"); err != nil {
		t.Fatalf("evict: %v", err)
	}
	if err := b.Authenticate("cred-a", 20); !errors.Is(err, impl.ErrCredentialRetired) {
		t.Fatalf("want ErrCredentialRetired, got %v", err)
	}
}

func TestCredentialAuthenticateTickOrder(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	if err := b.Authenticate("cred-a", 20); err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if err := b.Authenticate("cred-a", 19); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("want ErrTickOrder, got %v", err)
	}
}

func TestCredentialProtect(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	if err := b.Protect("cred-a"); err != nil {
		t.Fatalf("protect: %v", err)
	}
	view, err := b.Credential("cred-a")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if !view.Protected {
		t.Fatalf("want protected, got %+v", view)
	}
	if err := b.Unprotect("cred-a"); err != nil {
		t.Fatalf("unprotect: %v", err)
	}
	view, err = b.Credential("cred-a")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if view.Protected {
		t.Fatalf("want unprotected, got %+v", view)
	}
}

func TestCredentialExplicitEvict(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	if err := b.Evict("cred-a", "evict-a"); err != nil {
		t.Fatalf("evict: %v", err)
	}
	view, err := b.Credential("cred-a")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if view.State != impl.CredentialEvicted {
		t.Fatalf("want evicted, got %s", view.State)
	}
	if got := len(b.List()); got != 0 {
		t.Fatalf("want empty list, got %d", got)
	}
}

func TestCredentialEvictIdempotent(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	if err := b.Evict("cred-a", "evict-a"); err != nil {
		t.Fatalf("first evict: %v", err)
	}
	if err := b.Evict("cred-a", "evict-a"); err != nil {
		t.Fatalf("replay evict: %v", err)
	}
	if err := b.Evict("cred-a", "evict-b"); !errors.Is(err, impl.ErrCredentialRetired) {
		t.Fatalf("want ErrCredentialRetired, got %v", err)
	}
}

func TestCredentialSetSlotLimit(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	register(t, b, "cred-b", "user-b", "reg-b", 20)
	if err := b.SetSlotLimit(1); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("want ErrSlotLimit, got %v", err)
	}
	if err := b.SetSlotLimit(3); err != nil {
		t.Fatalf("raise limit: %v", err)
	}
	register(t, b, "cred-c", "user-c", "reg-c", 30)
	if got := len(b.List()); got != 3 {
		t.Fatalf("want three active, got %d", got)
	}
}

func TestCredentialSnapshotRestore(t *testing.T) {
	b := mustBook(t, 2)
	register(t, b, "cred-a", "user-a", "reg-a", 10)
	register(t, b, "cred-b", "user-b", "reg-b", 20)
	if err := b.Protect("cred-b"); err != nil {
		t.Fatalf("protect: %v", err)
	}
	snap := b.Snapshot()
	if err := b.Evict("cred-a", "evict-a"); err != nil {
		t.Fatalf("evict: %v", err)
	}
	restored := mustBook(t, 1)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	view, err := restored.Credential("cred-a")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if view.State != impl.CredentialActive {
		t.Fatalf("want active, got %s", view.State)
	}
	view, err = restored.Credential("cred-b")
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	if !view.Protected {
		t.Fatalf("want protected, got %+v", view)
	}
	if got := len(restored.List()); got != 2 {
		t.Fatalf("want two active, got %d", got)
	}
}
