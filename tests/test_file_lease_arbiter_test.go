package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-sys-06"
)

func newArbiter(t *testing.T, cfg impl.LeaseConfig) *impl.FileLeaseArbiter {
	t.Helper()
	if cfg.MaxFiles == 0 {
		cfg.MaxFiles = 4
	}
	if cfg.MaxLeases == 0 {
		cfg.MaxLeases = 4
	}
	if cfg.Grace == 0 {
		cfg.Grace = 5
	}
	a, err := impl.NewFileLeaseArbiter(cfg)
	if err != nil {
		t.Fatalf("NewFileLeaseArbiter(%+v) failed: %v", cfg, err)
	}
	return a
}

func mustFile(t *testing.T, a *impl.FileLeaseArbiter, id string) {
	t.Helper()
	if err := a.RegisterFile(id); err != nil {
		t.Fatalf("RegisterFile(%q) failed: %v", id, err)
	}
}

func mustAcquire(t *testing.T, a *impl.FileLeaseArbiter, file, holder string, mode impl.LeaseMode, tick, ttl uint64) impl.LeaseRecord {
	t.Helper()
	lease, err := a.Acquire(file, holder, mode, tick, ttl)
	if err != nil {
		t.Fatalf("Acquire(%q,%q,%q) failed: %v", file, holder, mode, err)
	}
	return lease
}

func mustAccess(t *testing.T, a *impl.FileLeaseArbiter, file, holder string, write bool, tick uint64) impl.AccessOutcome {
	t.Helper()
	out, err := a.RequestAccess(file, holder, write, tick)
	if err != nil {
		t.Fatalf("RequestAccess(%q,%q,%v) failed: %v", file, holder, write, err)
	}
	return out
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	bad := []impl.LeaseConfig{
		{MaxFiles: 0, MaxLeases: 2, Grace: 3},
		{MaxFiles: 2, MaxLeases: 0, Grace: 3},
		{MaxFiles: 2, MaxLeases: 2, Grace: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewFileLeaseArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	if _, err := impl.NewFileLeaseArbiter(impl.LeaseConfig{MaxFiles: 2, MaxLeases: 2, Grace: 1}); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestRegisterFileValidation(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{MaxFiles: 2})
	for _, id := range []string{"", "   "} {
		if err := a.RegisterFile(id); !errors.Is(err, impl.ErrInvalidFile) {
			t.Fatalf("blank file %q error = %v, want ErrInvalidFile", id, err)
		}
	}
	mustFile(t, a, "f1")
	if err := a.RegisterFile("f1"); !errors.Is(err, impl.ErrFileExists) {
		t.Fatalf("duplicate file error = %v, want ErrFileExists", err)
	}
	mustFile(t, a, "f2")
	if err := a.RegisterFile("f3"); !errors.Is(err, impl.ErrFileLimit) {
		t.Fatalf("third file error = %v, want ErrFileLimit", err)
	}
}

func TestAcquireValidation(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	if _, err := a.Acquire("missing", "h", impl.LeaseRead, 1, 10); !errors.Is(err, impl.ErrUnknownFile) {
		t.Fatalf("unknown file acquire error = %v, want ErrUnknownFile", err)
	}
	bad := []struct {
		holder string
		mode   impl.LeaseMode
		tick   uint64
		ttl    uint64
	}{
		{"", impl.LeaseRead, 1, 10},
		{"h", impl.LeaseMode("append"), 1, 10},
		{"h", impl.LeaseRead, 0, 10},
		{"h", impl.LeaseRead, 1, 0},
	}
	for i, req := range bad {
		if _, err := a.Acquire("f1", req.holder, req.mode, req.tick, req.ttl); !errors.Is(err, impl.ErrInvalidLease) {
			t.Fatalf("bad acquire %d error = %v, want ErrInvalidLease", i, err)
		}
	}
	lease := mustAcquire(t, a, "f1", "h1", impl.LeaseWrite, 10, 20)
	if lease.ID == "" || lease.State != impl.LeaseActive || lease.ExpiresAt != 30 || lease.Mode != impl.LeaseWrite {
		t.Fatalf("lease = %+v, want active write expiring at 30", lease)
	}
}

func TestAcquireBusyAndBudget(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{MaxFiles: 2, MaxLeases: 1})
	mustFile(t, a, "f1")
	mustFile(t, a, "f2")
	mustAcquire(t, a, "f1", "h1", impl.LeaseRead, 1, 10)
	if _, err := a.Acquire("f2", "h2", impl.LeaseRead, 1, 10); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("second live lease error = %v, want ErrLeaseLimit", err)
	}
	other := newArbiter(t, impl.LeaseConfig{MaxFiles: 2, MaxLeases: 4})
	mustFile(t, other, "f1")
	mustAcquire(t, other, "f1", "h1", impl.LeaseRead, 1, 10)
	if _, err := other.Acquire("f1", "h2", impl.LeaseWrite, 1, 10); !errors.Is(err, impl.ErrLeaseBusy) {
		t.Fatalf("same file acquire error = %v, want ErrLeaseBusy", err)
	}
}

func TestReadLeaseAllowsReadAccess(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	mustAcquire(t, a, "f1", "reader-1", impl.LeaseRead, 10, 100)
	out := mustAccess(t, a, "f1", "reader-2", false, 20)
	if !out.Granted || out.Reason != "shared-read" {
		t.Fatalf("shared read outcome = %+v, want granted shared-read", out)
	}
	if lease, _ := a.Lease("l1"); lease.State != impl.LeaseActive || lease.BreakHolder != "" {
		t.Fatalf("lease state = %+v, want active without a break", lease)
	}
}

func TestReadLeaseBreaksOnWriteThenRelease(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "reader", impl.LeaseRead, 10, 100)
	out := mustAccess(t, a, "f1", "writer", true, 20)
	if out.Granted || out.LeaseID != lease.ID || out.BreakDeadline != 25 || out.Reason != "break-pending" {
		t.Fatalf("write access outcome = %+v, want pending break at 25", out)
	}
	if got, _ := a.Lease(lease.ID); got.State != impl.LeaseBreaking || got.BreakHolder != "writer" || !got.BreakWrite {
		t.Fatalf("lease after break = %+v, want breaking for writer", got)
	}
	if err := a.Respond(lease.ID, "release", 21); err != nil {
		t.Fatalf("Respond(release) failed: %v", err)
	}
	if got, _ := a.Lease(lease.ID); got.State != impl.LeaseRevoked {
		t.Fatalf("lease state after release = %q, want revoked", got.State)
	}
	if out := mustAccess(t, a, "f1", "writer", true, 22); !out.Granted || out.Reason != "free" {
		t.Fatalf("access after release = %+v, want granted free", out)
	}
}

func TestWriteLeaseBlocksRead(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "writer", impl.LeaseWrite, 10, 100)
	out := mustAccess(t, a, "f1", "reader", false, 20)
	if out.Granted || out.Reason != "break-pending" || out.BreakDeadline != 25 {
		t.Fatalf("read against write lease = %+v, want pending break", out)
	}
	if got, _ := a.Lease(lease.ID); got.State != impl.LeaseBreaking || got.BreakWrite {
		t.Fatalf("lease = %+v, want breaking for a read request", got)
	}
}

func TestSameHolderAccessDoesNotBreak(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "holder", impl.LeaseWrite, 10, 100)
	out := mustAccess(t, a, "f1", "holder", false, 20)
	if !out.Granted || out.Reason != "holder" {
		t.Fatalf("same holder access = %+v, want granted holder", out)
	}
	if got, _ := a.Lease(lease.ID); got.State != impl.LeaseActive {
		t.Fatalf("lease state = %q, want active", got.State)
	}
}

func TestRespondRelease(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "reader", impl.LeaseRead, 10, 100)
	mustAccess(t, a, "f1", "writer", true, 20)
	if err := a.Respond(lease.ID, "release", 21); err != nil {
		t.Fatalf("Respond(release) failed: %v", err)
	}
	if _, ok := a.Lease(lease.ID); !ok {
		t.Fatal("released lease disappeared")
	}
	if err := a.Respond(lease.ID, "release", 22); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("second release error = %v, want ErrUnknownLease", err)
	}
}

func TestRespondDowngrade(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "writer", impl.LeaseWrite, 10, 100)
	mustAccess(t, a, "f1", "reader", false, 20)
	if err := a.Respond(lease.ID, "downgrade", 21); err != nil {
		t.Fatalf("Respond(downgrade) failed: %v", err)
	}
	got, _ := a.Lease(lease.ID)
	if got.State != impl.LeaseActive || got.Mode != impl.LeaseRead {
		t.Fatalf("downgraded lease = %+v, want active read", got)
	}
	if out := mustAccess(t, a, "f1", "reader", false, 22); !out.Granted || out.Reason != "shared-read" {
		t.Fatalf("read after downgrade = %+v, want granted shared-read", out)
	}
}

func TestForcedBreakAfterDeadline(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "writer", impl.LeaseWrite, 10, 100)
	mustAccess(t, a, "f1", "other-writer", true, 20)
	out := mustAccess(t, a, "f1", "other-writer", true, 27)
	if !out.Granted || out.Reason != "forced" {
		t.Fatalf("forced outcome = %+v, want granted forced", out)
	}
	if got, _ := a.Lease(lease.ID); got.State != impl.LeaseRevoked {
		t.Fatalf("lease state = %q, want revoked", got.State)
	}
	if stats := a.Stats(); stats.Forced != 1 {
		t.Fatalf("forced count = %d, want 1", stats.Forced)
	}
}

func TestTickExpiresLease(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "reader", impl.LeaseRead, 10, 10)
	if got := a.Tick(19); got != 0 {
		t.Fatalf("early tick changed %d leases", got)
	}
	if got := a.Tick(20); got != 1 {
		t.Fatalf("expiry tick changed %d leases, want 1", got)
	}
	if got, _ := a.Lease(lease.ID); got.State != impl.LeaseExpired {
		t.Fatalf("lease state = %q, want expired", got.State)
	}
	if out := mustAccess(t, a, "f1", "new-reader", false, 21); !out.Granted || out.Reason != "free" {
		t.Fatalf("access after expiry = %+v, want granted free", out)
	}
}

func TestRenewAndExpiredErrors(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "reader", impl.LeaseRead, 10, 10)
	if err := a.Renew(lease.ID, 15, 10); err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if got, _ := a.Lease(lease.ID); got.ExpiresAt != 25 {
		t.Fatalf("expiry after renew = %d, want 25", got.ExpiresAt)
	}
	if err := a.Renew(lease.ID, 25, 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew expired error = %v, want ErrLeaseExpired", err)
	}
	if err := a.Release(lease.ID); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if err := a.Renew(lease.ID, 26, 10); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("renew released error = %v, want ErrUnknownLease", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	lease := mustAcquire(t, a, "f1", "reader", impl.LeaseRead, 10, 100)
	mustAccess(t, a, "f1", "writer", true, 20)
	snap, err := a.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	if err := a.Respond(lease.ID, "release", 21); err != nil {
		t.Fatalf("Respond failed: %v", err)
	}
	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got, ok := a.Lease(lease.ID)
	if !ok || got.State != impl.LeaseBreaking || got.BreakDeadline != 25 || got.Mode != impl.LeaseRead {
		t.Fatalf("lease after restore = %+v/%v, want breaking at 25", got, ok)
	}
	out := mustAccess(t, a, "f1", "writer", true, 22)
	if out.Granted || out.BreakDeadline != 25 {
		t.Fatalf("access after restore = %+v, want pending break at 25", out)
	}
}

func TestRestoreMalformedAndStats(t *testing.T) {
	a := newArbiter(t, impl.LeaseConfig{})
	mustFile(t, a, "f1")
	mustAcquire(t, a, "f1", "reader", impl.LeaseRead, 10, 100)
	if out := mustAccess(t, a, "f1", "reader", false, 20); !out.Granted {
		t.Fatalf("same holder access = %+v, want granted", out)
	}
	before := a.Stats()
	for _, bad := range [][]byte{nil, []byte("{not json"), []byte("[]")} {
		if err := a.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", bad, err)
		}
	}
	after := a.Stats()
	if after.Files != before.Files || after.Active != before.Active || after.Grants != before.Grants {
		t.Fatalf("state changed after failed restore: %+v vs %+v", after, before)
	}
	if after.Files != 1 || after.Active != 1 || after.Grants != 1 {
		t.Fatalf("stats = %+v, want 1 file/1 active/1 grant", after)
	}
}
