package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-auth-08"
)

func newVault(t *testing.T, perRP, global int, retention time.Duration) *impl.ResidentCredentialVault {
	t.Helper()
	v, err := impl.NewResidentCredentialVault(impl.VaultConfig{
		PerRPSlots:      perRP,
		GlobalSlots:     global,
		RetentionWindow: retention,
	})
	if err != nil {
		t.Fatalf("NewResidentCredentialVault: %v", err)
	}
	return v
}

func mustRegister(t *testing.T, v *impl.ResidentCredentialVault, rp, handle string) impl.Credential {
	t.Helper()
	c, err := v.Register(impl.CredentialRequest{RPID: rp, UserHandle: handle, UserName: handle})
	if err != nil {
		t.Fatalf("Register(%s/%s): %v", rp, handle, err)
	}
	return c
}

func TestVaultConfigRejectsZeroSlots(t *testing.T) {
	_, err := impl.NewResidentCredentialVault(impl.VaultConfig{
		PerRPSlots:      0,
		GlobalSlots:     4,
		RetentionWindow: time.Minute,
	})
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("want ErrBadConfig, got %v", err)
	}
}

func TestVaultRegisterRejectsEmptyFields(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	_, err := v.Register(impl.CredentialRequest{RPID: "rp", UserHandle: "", UserName: "user"})
	if !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest, got %v", err)
	}
}

func TestVaultRegisterRejectsDuplicate(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	v.SetNow(time.Unix(1000, 0))
	mustRegister(t, v, "rp", "user-1")
	_, err := v.Register(impl.CredentialRequest{RPID: "rp", UserHandle: "user-1", UserName: "user-1"})
	if !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("want ErrCredentialExists, got %v", err)
	}
}

func TestVaultLookupReturnsCopy(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	v.SetNow(time.Unix(1000, 0))
	created := mustRegister(t, v, "rp", "user-1")

	got, ok := v.Lookup("rp", "user-1")
	if !ok || got.ID != created.ID {
		t.Fatalf("lookup = %+v, %v", got, ok)
	}
	got.UserName = "changed"
	got.Sequence = 99

	again, ok := v.Lookup("rp", "user-1")
	if !ok || again.UserName != "user-1" || again.Sequence != created.Sequence {
		t.Fatalf("stored credential changed through copy: %+v", again)
	}
}

func TestVaultEvictsOldestInSameRP(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	t0 := time.Unix(1000, 0)
	v.SetNow(t0)
	oldest := mustRegister(t, v, "rp-a", "user-1")
	mustRegister(t, v, "rp-a", "user-2")

	v.SetNow(t0.Add(time.Minute + time.Second))
	newest := mustRegister(t, v, "rp-a", "user-3")

	if _, ok := v.Lookup("rp-a", "user-1"); ok {
		t.Fatalf("credential %s should have been evicted", oldest.ID)
	}
	if got, ok := v.Lookup("rp-a", "user-3"); !ok || got.ID != newest.ID {
		t.Fatalf("new credential missing: %+v, %v", got, ok)
	}
	if stats := v.Stats(); stats.Evictions != 1 || stats.Credentials != 2 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestVaultRejectsThirdWhenProtected(t *testing.T) {
	v := newVault(t, 1, 4, time.Minute)
	v.SetNow(time.Unix(1000, 0))
	mustRegister(t, v, "rp-a", "user-1")
	_, err := v.Register(impl.CredentialRequest{RPID: "rp-a", UserHandle: "user-2", UserName: "user-2"})
	if !errors.Is(err, impl.ErrSlotsFull) {
		t.Fatalf("want ErrSlotsFull, got %v", err)
	}
}

func TestVaultEvictsOldestAcrossRPs(t *testing.T) {
	v := newVault(t, 3, 3, time.Minute)
	t0 := time.Unix(1000, 0)
	v.SetNow(t0)
	first := mustRegister(t, v, "rp-a", "user-1")
	mustRegister(t, v, "rp-a", "user-2")
	mustRegister(t, v, "rp-b", "user-1")

	v.SetNow(t0.Add(time.Minute + time.Second))
	mustRegister(t, v, "rp-c", "user-1")

	if _, ok := v.Lookup("rp-a", "user-1"); ok {
		t.Fatalf("credential %s should have been evicted globally", first.ID)
	}
	if _, ok := v.Lookup("rp-b", "user-1"); !ok {
		t.Fatal("rp-b credential should remain")
	}
	if stats := v.Stats(); stats.Evictions != 1 {
		t.Fatalf("evictions = %d", stats.Evictions)
	}
}

func TestVaultTouchUpdatesUsage(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	t0 := time.Unix(1000, 0)
	v.SetNow(t0)
	created := mustRegister(t, v, "rp", "user-1")
	at := t0.Add(30 * time.Second)
	v.SetNow(at)

	if err := v.Touch(created.ID); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	info, ok := v.CredentialInfo(created.ID)
	if !ok || !info.LastUsedAt.Equal(at) || info.UseCount != 1 {
		t.Fatalf("credential info = %+v, %v", info, ok)
	}
}

func TestVaultTouchUnknown(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	if err := v.Touch("missing"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("want ErrUnknownCredential, got %v", err)
	}
}

func TestVaultRemoveFreesSlot(t *testing.T) {
	v := newVault(t, 1, 2, time.Minute)
	v.SetNow(time.Unix(1000, 0))
	created := mustRegister(t, v, "rp", "user-1")
	if err := v.Remove(created.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, ok := v.Lookup("rp", "user-1"); ok {
		t.Fatal("removed credential still present")
	}
	mustRegister(t, v, "rp", "user-2")
	if stats := v.Stats(); stats.Credentials != 1 {
		t.Fatalf("credentials = %d", stats.Credentials)
	}
}

func TestVaultRemoveUnknown(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	if err := v.Remove("missing"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("want ErrUnknownCredential, got %v", err)
	}
}

func TestVaultSetLimitsRaise(t *testing.T) {
	v := newVault(t, 1, 2, time.Minute)
	v.SetNow(time.Unix(1000, 0))
	mustRegister(t, v, "rp", "user-1")
	if err := v.SetLimits(2, 3); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	if cfg := v.Config(); cfg.PerRPSlots != 2 || cfg.GlobalSlots != 3 {
		t.Fatalf("config = %+v", cfg)
	}
	mustRegister(t, v, "rp", "user-2")
	if stats := v.Stats(); stats.Credentials != 2 {
		t.Fatalf("credentials = %d", stats.Credentials)
	}
}

func TestVaultListSortedBySequence(t *testing.T) {
	v := newVault(t, 3, 5, time.Minute)
	v.SetNow(time.Unix(1000, 0))
	first := mustRegister(t, v, "rp", "user-1")
	second := mustRegister(t, v, "rp", "user-2")
	third := mustRegister(t, v, "rp", "user-3")

	list := v.List("rp")
	if len(list) != 3 {
		t.Fatalf("list length = %d", len(list))
	}
	want := []string{first.ID, second.ID, third.ID}
	for i, id := range want {
		if list[i].ID != id {
			t.Fatalf("list[%d] = %s, want %s", i, list[i].ID, id)
		}
	}
	if got := v.List("missing"); len(got) != 0 {
		t.Fatalf("unknown rp list = %+v", got)
	}
}

func TestVaultSweepUnused(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	t0 := time.Unix(1000, 0)
	v.SetNow(t0)
	mustRegister(t, v, "rp", "user-1")
	mustRegister(t, v, "rp", "user-2")

	v.SetNow(t0.Add(2 * time.Minute))
	removed := v.SweepUnused(t0.Add(time.Minute))
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	if stats := v.Stats(); stats.Credentials != 0 {
		t.Fatalf("credentials = %d", stats.Credentials)
	}
}

func TestVaultSnapshotRestore(t *testing.T) {
	v := newVault(t, 2, 4, time.Minute)
	v.SetNow(time.Unix(1000, 0))
	created := mustRegister(t, v, "rp", "user-1")

	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := newVault(t, 2, 4, time.Minute)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, ok := restored.Lookup("rp", "user-1")
	if !ok || got.ID != created.ID || got.Sequence != created.Sequence {
		t.Fatalf("restored credential = %+v, %v", got, ok)
	}
}
