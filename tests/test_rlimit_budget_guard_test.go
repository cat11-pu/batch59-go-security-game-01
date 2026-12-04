package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-sys-05"
)

func testRlimitConfig() impl.RlimitConfig {
	return impl.RlimitConfig{
		MaxProcesses: 8,
		HardCeiling:  1000,
		DefaultSoft:  50,
		DefaultHard:  100,
		MaxUIDHard:   1000,
		MaxRaises:    2,
	}
}

func mustRlimitGuard(t *testing.T, cfg impl.RlimitConfig) *impl.RlimitBudgetGuard {
	t.Helper()
	g, err := impl.NewRlimitBudgetGuard(cfg)
	if err != nil {
		t.Fatalf("NewRlimitBudgetGuard failed: %v", err)
	}
	return g
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.RlimitConfig{
		{MaxProcesses: 0, HardCeiling: 1000, DefaultSoft: 50, DefaultHard: 100, MaxUIDHard: 1000, MaxRaises: 1},
		{MaxProcesses: 8, HardCeiling: 0, DefaultSoft: 50, DefaultHard: 100, MaxUIDHard: 1000, MaxRaises: 1},
		{MaxProcesses: 8, HardCeiling: 1000, DefaultSoft: 200, DefaultHard: 100, MaxUIDHard: 1000, MaxRaises: 1},
		{MaxProcesses: 8, HardCeiling: 1000, DefaultSoft: 50, DefaultHard: 1200, MaxUIDHard: 1000, MaxRaises: 1},
		{MaxProcesses: 8, HardCeiling: 1000, DefaultSoft: 50, DefaultHard: 100, MaxUIDHard: 50, MaxRaises: 1},
		{MaxProcesses: 8, HardCeiling: 1000, DefaultSoft: 50, DefaultHard: 100, MaxUIDHard: 1000, MaxRaises: -1},
	}
	for i, cfg := range cases {
		if _, err := impl.NewRlimitBudgetGuard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestRegisterRootValidationAndDefaults(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(0, 1); !errors.Is(err, impl.ErrInvalidProcess) {
		t.Fatalf("zero pid error = %v, want ErrInvalidProcess", err)
	}
	if err := g.RegisterRoot(100, -1); !errors.Is(err, impl.ErrInvalidProcess) {
		t.Fatalf("negative uid error = %v, want ErrInvalidProcess", err)
	}
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.RegisterRoot(100, 1); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate process error = %v, want ErrProcessExists", err)
	}
	limit, ok := g.GetLimit(100, "nofile")
	if !ok || limit.Soft != 50 || limit.Hard != 100 {
		t.Fatalf("default limit = %+v/%v, want 50/100", limit, ok)
	}
	if _, ok := g.GetLimit(999, "nofile"); ok {
		t.Fatal("GetLimit(999) = found, want missing")
	}
}

func TestProcessLimit(t *testing.T) {
	cfg := testRlimitConfig()
	cfg.MaxProcesses = 2
	g := mustRlimitGuard(t, cfg)
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot(100) failed: %v", err)
	}
	if err := g.RegisterRoot(101, 1); err != nil {
		t.Fatalf("RegisterRoot(101) failed: %v", err)
	}
	if err := g.RegisterRoot(102, 1); !errors.Is(err, impl.ErrProcessLimit) {
		t.Fatalf("capacity error = %v, want ErrProcessLimit", err)
	}
	if err := g.Release(100); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if err := g.RegisterRoot(102, 1); err != nil {
		t.Fatalf("RegisterRoot after release failed: %v", err)
	}
}

func TestSpawnValidation(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.Spawn(999, 101, 1); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrProcessNotFound", err)
	}
	if err := g.Spawn(100, 101, 2); !errors.Is(err, impl.ErrCredentialMismatch) {
		t.Fatalf("uid mismatch error = %v, want ErrCredentialMismatch", err)
	}
	if err := g.Spawn(100, 101, 1); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if err := g.Spawn(100, 101, 1); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate child error = %v, want ErrProcessExists", err)
	}
}

func TestSpawnInheritsButDoesNotTrackParent(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 200, 300, true); err != nil {
		t.Fatalf("SetLimit failed: %v", err)
	}
	if err := g.Spawn(100, 101, 1); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	child, ok := g.GetLimit(101, "nofile")
	if !ok || child.Soft != 200 || child.Hard != 300 {
		t.Fatalf("inherited limit = %+v/%v, want 200/300", child, ok)
	}
	if err := g.SetLimit(100, "nofile", 150, 250, false); err != nil {
		t.Fatalf("parent SetLimit failed: %v", err)
	}
	parent, _ := g.GetLimit(100, "nofile")
	if parent.Soft != 150 || parent.Hard != 250 {
		t.Fatalf("parent limit = %+v, want 150/250", parent)
	}
	child, _ = g.GetLimit(101, "nofile")
	if child.Soft != 200 || child.Hard != 300 {
		t.Fatalf("child followed parent to %+v, want 200/300", child)
	}
}

func TestSetLimitRejectsInvalidValues(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.SetLimit(100, "", 50, 100, false); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("empty resource error = %v, want ErrInvalidLimit", err)
	}
	if err := g.SetLimit(100, "nofile", 300, 200, false); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("soft above hard error = %v, want ErrInvalidLimit", err)
	}
	if err := g.SetLimit(100, "nofile", 50, 1200, true); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("ceiling error = %v, want ErrInvalidLimit", err)
	}
	limit, _ := g.GetLimit(100, "nofile")
	if limit.Soft != 50 || limit.Hard != 100 {
		t.Fatalf("limit changed after rejected writes: %+v", limit)
	}
}

func TestUnprivilegedCannotRaiseHard(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 80, 150, false); !errors.Is(err, impl.ErrHardIncrease) {
		t.Fatalf("hard increase error = %v, want ErrHardIncrease", err)
	}
	if err := g.SetLimit(100, "nofile", 80, 100, false); err != nil {
		t.Fatalf("soft raise within hard failed: %v", err)
	}
	limit, _ := g.GetLimit(100, "nofile")
	if limit.Soft != 80 || limit.Hard != 100 {
		t.Fatalf("limit = %+v, want 80/100", limit)
	}
	if err := g.SetLimit(100, "nofile", 40, 90, false); err != nil {
		t.Fatalf("hard lowering failed: %v", err)
	}
	limit, _ = g.GetLimit(100, "nofile")
	if limit.Soft != 40 || limit.Hard != 90 {
		t.Fatalf("lowered limit = %+v, want 40/90", limit)
	}
}

func TestPrivilegedRaiseStopsAtCeiling(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 100, 200, true); err != nil {
		t.Fatalf("privileged raise failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 100, 1200, true); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("ceiling error = %v, want ErrInvalidLimit", err)
	}
	limit, _ := g.GetLimit(100, "nofile")
	if limit.Hard != 200 {
		t.Fatalf("hard after ceiling rejection = %d, want 200", limit.Hard)
	}
}

func TestRaiseBudget(t *testing.T) {
	cfg := testRlimitConfig()
	cfg.MaxRaises = 1
	g := mustRlimitGuard(t, cfg)
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 100, 150, true); err != nil {
		t.Fatalf("first privileged raise failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 100, 200, true); !errors.Is(err, impl.ErrRaiseBudget) {
		t.Fatalf("second raise error = %v, want ErrRaiseBudget", err)
	}
	if err := g.SetLimit(100, "nofile", 100, 120, false); err != nil {
		t.Fatalf("lowering after raise budget failed: %v", err)
	}
	limit, _ := g.GetLimit(100, "nofile")
	if limit.Hard != 120 {
		t.Fatalf("hard after lowering = %d, want 120", limit.Hard)
	}
}

func TestReleaseRequiresLeafProcess(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.Spawn(100, 101, 1); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if err := g.Release(100); !errors.Is(err, impl.ErrHasChildren) {
		t.Fatalf("release parent error = %v, want ErrHasChildren", err)
	}
	if err := g.Release(101); err != nil {
		t.Fatalf("release child failed: %v", err)
	}
	if err := g.Release(100); err != nil {
		t.Fatalf("release parent failed: %v", err)
	}
	if err := g.Release(100); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("second release error = %v, want ErrProcessNotFound", err)
	}
}

func TestAggregateUIDBudget(t *testing.T) {
	cfg := testRlimitConfig()
	cfg.MaxUIDHard = 300
	g := mustRlimitGuard(t, cfg)
	for _, pid := range []int{100, 101} {
		if err := g.RegisterRoot(pid, 1); err != nil {
			t.Fatalf("RegisterRoot(%d) failed: %v", pid, err)
		}
	}
	if err := g.SetLimit(100, "nofile", 100, 250, true); !errors.Is(err, impl.ErrUIDBudget) {
		t.Fatalf("over-budget raise error = %v, want ErrUIDBudget", err)
	}
	limit, _ := g.GetLimit(100, "nofile")
	if limit.Hard != 100 {
		t.Fatalf("rejected raise changed hard to %d, want 100", limit.Hard)
	}
	if err := g.SetLimit(101, "nofile", 100, 150, true); err != nil {
		t.Fatalf("first in-budget raise failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 100, 140, true); err != nil {
		t.Fatalf("second in-budget raise failed: %v", err)
	}
	if got := g.UIDUsage(1, "nofile"); got != 290 {
		t.Fatalf("uid usage = %d, want 290", got)
	}
}

func TestUIDUsageAndChildCount(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	for _, child := range []int{101, 102} {
		if err := g.Spawn(100, child, 1); err != nil {
			t.Fatalf("Spawn(%d) failed: %v", child, err)
		}
	}
	if err := g.SetLimit(101, "nofile", 60, 120, true); err != nil {
		t.Fatalf("SetLimit(101) failed: %v", err)
	}
	if err := g.SetLimit(102, "nofile", 70, 130, true); err != nil {
		t.Fatalf("SetLimit(102) failed: %v", err)
	}
	if got := g.UIDUsage(1, "nofile"); got != 350 {
		t.Fatalf("uid usage = %d, want 350", got)
	}
	if got := g.ChildCount(100); got != 2 {
		t.Fatalf("child count = %d, want 2", got)
	}
	if got := g.ChildCount(101); got != 0 {
		t.Fatalf("leaf child count = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesTreeAndLimits(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 200, 300, true); err != nil {
		t.Fatalf("SetLimit failed: %v", err)
	}
	if err := g.Spawn(100, 101, 1); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := mustRlimitGuard(t, testRlimitConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ChildCount(100); got != 1 {
		t.Fatalf("restored child count = %d, want 1", got)
	}
	for _, pid := range []int{100, 101} {
		limit, ok := restored.GetLimit(pid, "nofile")
		if !ok || limit.Soft != 200 || limit.Hard != 300 {
			t.Fatalf("restored limit(%d) = %+v/%v, want 200/300", pid, limit, ok)
		}
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.ChildCount(100); got != 1 {
		t.Fatalf("bad restore changed child count to %d", got)
	}
}

func TestConcurrentRegisterIsAtomic(t *testing.T) {
	g := mustRlimitGuard(t, testRlimitConfig())
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.RegisterRoot(100, 1)
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	duplicates := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrProcessExists):
			duplicates++
		default:
			t.Fatalf("unexpected register error: %v", err)
		}
	}
	if success != 1 || duplicates != workers-1 {
		t.Fatalf("concurrent register = %d success and %d duplicates, want 1 and %d", success, duplicates, workers-1)
	}
	if got := g.ProcessCount(); got != 1 {
		t.Fatalf("process count = %d, want 1", got)
	}
}

func TestSpawnChecksAggregateBeforeCreation(t *testing.T) {
	cfg := testRlimitConfig()
	cfg.MaxUIDHard = 300
	g := mustRlimitGuard(t, cfg)
	if err := g.RegisterRoot(100, 1); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := g.SetLimit(100, "nofile", 200, 250, true); err != nil {
		t.Fatalf("SetLimit failed: %v", err)
	}
	if err := g.Spawn(100, 101, 1); !errors.Is(err, impl.ErrUIDBudget) {
		t.Fatalf("spawn over budget error = %v, want ErrUIDBudget", err)
	}
	if got := g.ChildCount(100); got != 0 {
		t.Fatalf("child count after rejected spawn = %d, want 0", got)
	}
	if got := g.ProcessCount(); got != 1 {
		t.Fatalf("process count after rejected spawn = %d, want 1", got)
	}
}
