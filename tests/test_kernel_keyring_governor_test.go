package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-sys-08"
)

func newGovernor(t *testing.T, cfg impl.KeyringConfig) *impl.KernelKeyringGovernor {
	t.Helper()
	g, err := impl.NewKernelKeyringGovernor(cfg)
	if err != nil {
		t.Fatalf("NewKernelKeyringGovernor: %v", err)
	}
	g.SetNow(time.Unix(1000, 0))
	return g
}

func baseKeyringConfig() impl.KeyringConfig {
	return impl.KeyringConfig{
		MaxKeysPerOwner:     3,
		MaxBytesPerOwner:    64,
		MaxKeyringsPerOwner: 2,
		MaxLinksPerKeyring:  3,
		AllowedTypes:        []string{"user", "logon"},
	}
}

func mustCreateRing(t *testing.T, g *impl.KernelKeyringGovernor, owner, name string) impl.KeyringInfo {
	t.Helper()
	ring, err := g.CreateKeyring(owner, name)
	if err != nil {
		t.Fatalf("CreateKeyring(%s/%s): %v", owner, name, err)
	}
	return ring
}

func mustAddKey(t *testing.T, g *impl.KernelKeyringGovernor, owner, description string) impl.KeyInfo {
	t.Helper()
	key, err := g.AddKey(owner, "user", description, []byte("abc"), time.Time{})
	if err != nil {
		t.Fatalf("AddKey(%s/%s): %v", owner, description, err)
	}
	return key
}

func TestKeyringConfigRejectsZeroKeys(t *testing.T) {
	cfg := baseKeyringConfig()
	cfg.MaxKeysPerOwner = 0
	_, err := impl.NewKernelKeyringGovernor(cfg)
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("want ErrBadConfig, got %v", err)
	}
}

func TestKeyringCreateRejectsDuplicate(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	if _, err := g.CreateKeyring("alice", "ring"); !errors.Is(err, impl.ErrKeyringExists) {
		t.Fatalf("want ErrKeyringExists, got %v", err)
	}
}

func TestKeyringCreateBudget(t *testing.T) {
	cfg := baseKeyringConfig()
	cfg.MaxKeyringsPerOwner = 2
	g := newGovernor(t, cfg)
	mustCreateRing(t, g, "alice", "ring-1")
	mustCreateRing(t, g, "alice", "ring-2")
	if _, err := g.CreateKeyring("alice", "ring-3"); !errors.Is(err, impl.ErrKeyringBudget) {
		t.Fatalf("want ErrKeyringBudget, got %v", err)
	}
}

func TestKeyringAddUnknownOwner(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	_, err := g.AddKey("ghost", "user", "desc", []byte("abc"), time.Time{})
	if !errors.Is(err, impl.ErrUnknownOwner) {
		t.Fatalf("want ErrUnknownOwner, got %v", err)
	}
}

func TestKeyringAddRejectsType(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	_, err := g.AddKey("alice", "secret", "desc", []byte("abc"), time.Time{})
	if !errors.Is(err, impl.ErrKeyType) {
		t.Fatalf("want ErrKeyType, got %v", err)
	}
}

func TestKeyringAddRejectsDuplicate(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	mustAddKey(t, g, "alice", "desc")
	_, err := g.AddKey("alice", "user", "desc", []byte("xyz"), time.Time{})
	if !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("want ErrKeyExists, got %v", err)
	}
}

func TestKeyringQuotaKeys(t *testing.T) {
	cfg := baseKeyringConfig()
	cfg.MaxKeysPerOwner = 2
	g := newGovernor(t, cfg)
	mustCreateRing(t, g, "alice", "ring")
	mustAddKey(t, g, "alice", "one")
	mustAddKey(t, g, "alice", "two")
	if _, err := g.AddKey("alice", "user", "three", []byte("abc"), time.Time{}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("want ErrQuotaExceeded, got %v", err)
	}
	quota, err := g.Quota("alice")
	if err != nil {
		t.Fatalf("Quota: %v", err)
	}
	if quota.Keys != 2 || quota.MaxKeys != 2 {
		t.Fatalf("quota = %+v", quota)
	}
}

func TestKeyringQuotaBytes(t *testing.T) {
	cfg := baseKeyringConfig()
	cfg.MaxKeysPerOwner = 5
	cfg.MaxBytesPerOwner = 10
	g := newGovernor(t, cfg)
	mustCreateRing(t, g, "alice", "ring")
	if _, err := g.AddKey("alice", "user", "one", []byte("123456"), time.Time{}); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if _, err := g.AddKey("alice", "user", "two", []byte("12345"), time.Time{}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("want ErrQuotaExceeded, got %v", err)
	}
	quota, err := g.Quota("alice")
	if err != nil {
		t.Fatalf("Quota: %v", err)
	}
	if quota.Bytes != 6 || quota.MaxBytes != 10 {
		t.Fatalf("quota = %+v", quota)
	}
}

func TestKeyringLinkAndListSorted(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	first := mustAddKey(t, g, "alice", "one")
	second := mustAddKey(t, g, "alice", "two")
	if err := g.LinkKey("alice", "ring", first.KeyID); err != nil {
		t.Fatalf("link first: %v", err)
	}
	if err := g.LinkKey("alice", "ring", second.KeyID); err != nil {
		t.Fatalf("link second: %v", err)
	}
	list, err := g.ListKeyring("alice", "ring")
	if err != nil {
		t.Fatalf("ListKeyring: %v", err)
	}
	if len(list) != 2 || list[0].KeyID != first.KeyID || list[1].KeyID != second.KeyID {
		t.Fatalf("list = %+v", list)
	}
}

func TestKeyringLinkIdempotent(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	key := mustAddKey(t, g, "alice", "one")
	if err := g.LinkKey("alice", "ring", key.KeyID); err != nil {
		t.Fatalf("first link: %v", err)
	}
	if err := g.LinkKey("alice", "ring", key.KeyID); err != nil {
		t.Fatalf("second link: %v", err)
	}
	info, ok := g.KeyInfo(key.KeyID)
	if !ok || info.Linked != 1 {
		t.Fatalf("info = %+v, %v", info, ok)
	}
}

func TestKeyringLinkRejectsOwnerMismatch(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	mustCreateRing(t, g, "bob", "ring")
	bobKey := mustAddKey(t, g, "bob", "one")
	if err := g.LinkKey("alice", "ring", bobKey.KeyID); !errors.Is(err, impl.ErrKeyOwner) {
		t.Fatalf("want ErrKeyOwner, got %v", err)
	}
}

func TestKeyringRevokeState(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	key := mustAddKey(t, g, "alice", "one")
	if err := g.RevokeKey(key.KeyID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	info, ok := g.KeyInfo(key.KeyID)
	if !ok || info.State != "revoked" {
		t.Fatalf("info = %+v, %v", info, ok)
	}
	if err := g.RevokeKey(key.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("want ErrKeyRevoked, got %v", err)
	}
}

func TestKeyringInvalidateState(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	key := mustAddKey(t, g, "alice", "one")
	if err := g.InvalidateKey(key.KeyID); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	info, ok := g.KeyInfo(key.KeyID)
	if !ok || info.State != "invalidated" {
		t.Fatalf("info = %+v, %v", info, ok)
	}
	if err := g.RevokeKey(key.KeyID); !errors.Is(err, impl.ErrKeyInvalidated) {
		t.Fatalf("want ErrKeyInvalidated, got %v", err)
	}
}

func TestKeyringReapUnlinkedTerminal(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	key := mustAddKey(t, g, "alice", "one")
	if err := g.LinkKey("alice", "ring", key.KeyID); err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := g.UnlinkKey("alice", "ring", key.KeyID); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if err := g.RevokeKey(key.KeyID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if reaped := g.Reap(); reaped != 1 {
		t.Fatalf("reaped = %d, want 1", reaped)
	}
	if _, ok := g.KeyInfo(key.KeyID); ok {
		t.Fatal("reaped key still present")
	}
	quota, err := g.Quota("alice")
	if err != nil {
		t.Fatalf("Quota: %v", err)
	}
	if quota.Keys != 0 || quota.Bytes != 0 {
		t.Fatalf("quota after reap = %+v", quota)
	}
}

func TestKeyringSnapshotRestore(t *testing.T) {
	g := newGovernor(t, baseKeyringConfig())
	mustCreateRing(t, g, "alice", "ring")
	key := mustAddKey(t, g, "alice", "one")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := newGovernor(t, baseKeyringConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	info, ok := restored.KeyInfo(key.KeyID)
	if !ok || info.Description != "one" || info.State != "active" {
		t.Fatalf("restored info = %+v, %v", info, ok)
	}
	quota, err := restored.Quota("alice")
	if err != nil {
		t.Fatalf("Quota: %v", err)
	}
	if quota.Keys != 1 {
		t.Fatalf("quota = %+v", quota)
	}
}
