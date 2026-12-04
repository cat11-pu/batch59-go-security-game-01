package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-sys-11"
)

func newPtraceGuard(scope, budget int) *impl.PtraceScopeGuard {
	return impl.NewPtraceScopeGuard(scope, budget)
}

func mustRegisterProcess(t *testing.T, g *impl.PtraceScopeGuard, pid, parent, uid int, dumpable bool) {
	t.Helper()
	if err := g.Register(pid, parent, uid, dumpable); err != nil {
		t.Fatalf("Register(%d, %d, %d, %v) failed: %v", pid, parent, uid, dumpable, err)
	}
}

func TestRegisterRejectsInvalidAndDuplicateProcesses(t *testing.T) {
	g := newPtraceGuard(0, 3)
	if err := g.Register(0, 0, 1000, true); !errors.Is(err, impl.ErrInvalidPID) {
		t.Fatalf("Register(0) error = %v, want ErrInvalidPID", err)
	}
	if err := g.Register(10, -1, 1000, true); !errors.Is(err, impl.ErrInvalidPID) {
		t.Fatalf("Register(10, -1) error = %v, want ErrInvalidPID", err)
	}
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	if err := g.Register(10, 0, 1000, true); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate Register error = %v, want ErrProcessExists", err)
	}
	if err := g.Register(11, 99, 1000, true); !errors.Is(err, impl.ErrNoSuchProcess) {
		t.Fatalf("Register with missing parent error = %v, want ErrNoSuchProcess", err)
	}
}

func TestSetParentRejectsCycles(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 10, 1000, true)
	mustRegisterProcess(t, g, 12, 11, 1000, true)
	if err := g.SetParent(10, 12); !errors.Is(err, impl.ErrParentCycle) {
		t.Fatalf("SetParent(10, 12) error = %v, want ErrParentCycle", err)
	}
	if err := g.SetParent(10, 10); !errors.Is(err, impl.ErrParentCycle) {
		t.Fatalf("SetParent(10, 10) error = %v, want ErrParentCycle", err)
	}
	if err := g.SetParent(11, 0); err != nil {
		t.Fatalf("SetParent(11, 0) failed: %v", err)
	}
}

func TestClassicScopeAllowsSameUserOnly(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	mustRegisterProcess(t, g, 30, 0, 2000, true)
	res, err := g.Attach(20, 10, false, 100)
	if err != nil {
		t.Fatalf("Attach(20, 10) failed: %v", err)
	}
	if !res.Allowed || res.Tracer != 20 || res.Tracee != 10 {
		t.Fatalf("Attach(20, 10) = %+v, want allowed with tracer 20 tracee 10", res)
	}
	if tracer, err := g.TracerOf(10); err != nil || tracer != 20 {
		t.Fatalf("TracerOf(10) = %d, %v; want 20, nil", tracer, err)
	}
	if err := g.Detach(20, 10); err != nil {
		t.Fatalf("Detach(20, 10) failed: %v", err)
	}
	if _, err := g.Attach(30, 10, false, 101); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("Attach different user error = %v, want ErrScopeDenied", err)
	}
}

func TestAttachRejectsSelfAndSecondTracer(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	mustRegisterProcess(t, g, 30, 0, 1000, true)
	if _, err := g.Attach(10, 10, false, 100); !errors.Is(err, impl.ErrSelfAttach) {
		t.Fatalf("self Attach error = %v, want ErrSelfAttach", err)
	}
	if _, err := g.Attach(20, 10, false, 100); err != nil {
		t.Fatalf("Attach(20, 10) failed: %v", err)
	}
	if _, err := g.Attach(30, 10, false, 101); !errors.Is(err, impl.ErrAlreadyTraced) {
		t.Fatalf("second tracer error = %v, want ErrAlreadyTraced", err)
	}
}

func TestDumpableFlagBlocksUnprivilegedAttach(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if err := g.SetDumpable(10, false); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	if _, err := g.Attach(20, 10, false, 100); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("unprivileged Attach error = %v, want ErrNotDumpable", err)
	}
	if _, err := g.Attach(20, 10, true, 101); err != nil {
		t.Fatalf("privileged Attach failed: %v", err)
	}
}

func TestRestrictedScopeRequiresAncestor(t *testing.T) {
	g := newPtraceGuard(1, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 10, 1000, true)
	mustRegisterProcess(t, g, 12, 10, 1000, true)
	mustRegisterProcess(t, g, 13, 0, 1000, true)
	if _, err := g.Attach(12, 11, false, 100); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("sibling Attach error = %v, want ErrScopeDenied", err)
	}
	if _, err := g.Attach(10, 11, false, 101); err != nil {
		t.Fatalf("parent Attach failed: %v", err)
	}
	if _, err := g.Attach(13, 12, false, 102); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("unrelated Attach error = %v, want ErrScopeDenied", err)
	}
}

func TestExceptionGrantBypassesRestrictedScopeOnce(t *testing.T) {
	g := newPtraceGuard(1, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 10, 1000, true)
	mustRegisterProcess(t, g, 12, 0, 1000, true)
	if err := g.GrantException(11, 12, 500); err != nil {
		t.Fatalf("GrantException failed: %v", err)
	}
	if _, err := g.Attach(12, 11, false, 100); err != nil {
		t.Fatalf("Attach with grant failed: %v", err)
	}
	if err := g.Detach(12, 11); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if _, err := g.Attach(12, 11, false, 200); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("consumed grant Attach error = %v, want ErrScopeDenied", err)
	}
	if err := g.GrantException(11, 12, 50); err != nil {
		t.Fatalf("GrantException expired grant failed: %v", err)
	}
	if _, err := g.Attach(12, 11, false, 100); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("expired grant Attach error = %v, want ErrScopeDenied", err)
	}
}

func TestAdminScopeRequiresPrivilegeOrGrant(t *testing.T) {
	g := newPtraceGuard(2, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if _, err := g.Attach(20, 10, false, 100); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("unprivileged Attach error = %v, want ErrScopeDenied", err)
	}
	if err := g.GrantException(10, 20, 500); err != nil {
		t.Fatalf("GrantException failed: %v", err)
	}
	if _, err := g.Attach(20, 10, false, 101); err != nil {
		t.Fatalf("granted Attach failed: %v", err)
	}
	if err := g.Detach(20, 10); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if _, err := g.Attach(20, 10, true, 102); err != nil {
		t.Fatalf("privileged Attach failed: %v", err)
	}
}

func TestDenialBudgetLocksTarget(t *testing.T) {
	g := newPtraceGuard(0, 2)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if err := g.SetDumpable(10, false); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	if _, err := g.Attach(20, 10, false, 100); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("first denial error = %v, want ErrNotDumpable", err)
	}
	if _, err := g.Attach(20, 10, false, 101); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("second denial error = %v, want ErrNotDumpable", err)
	}
	if err := g.SetDumpable(10, true); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	if _, err := g.Attach(20, 10, false, 102); !errors.Is(err, impl.ErrAttemptBudget) {
		t.Fatalf("exhausted budget error = %v, want ErrAttemptBudget", err)
	}
}

func TestDetachRequiresCurrentTracer(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	mustRegisterProcess(t, g, 30, 0, 1000, true)
	if _, err := g.Attach(20, 10, false, 100); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if err := g.Detach(30, 10); !errors.Is(err, impl.ErrNotTracer) {
		t.Fatalf("wrong Detach error = %v, want ErrNotTracer", err)
	}
	if err := g.Detach(20, 10); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if tracer, err := g.TracerOf(10); err != nil || tracer != 0 {
		t.Fatalf("TracerOf(10) after detach = %d, %v; want 0, nil", tracer, err)
	}
	if _, err := g.Attach(30, 10, false, 101); err != nil {
		t.Fatalf("Attach after detach failed: %v", err)
	}
}

func TestPrivilegeChangingExecDetachesTarget(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if _, err := g.Attach(20, 10, false, 100); err != nil {
		t.Fatalf("Attach(20, 10) failed: %v", err)
	}
	if err := g.OnExec(10, true); err != nil {
		t.Fatalf("OnExec privilege change failed: %v", err)
	}
	if tracer, err := g.TracerOf(10); err != nil || tracer != 0 {
		t.Fatalf("TracerOf(10) after exec = %d, %v; want 0, nil", tracer, err)
	}
	if _, err := g.Attach(20, 10, false, 101); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("Attach after privilege exec error = %v, want ErrNotDumpable", err)
	}
	if _, err := g.Attach(20, 11, false, 102); err != nil {
		t.Fatalf("Attach(20, 11) failed: %v", err)
	}
	if err := g.OnExec(11, false); err != nil {
		t.Fatalf("OnExec normal failed: %v", err)
	}
	if tracer, err := g.TracerOf(11); err != nil || tracer != 20 {
		t.Fatalf("TracerOf(11) after normal exec = %d, %v; want 20, nil", tracer, err)
	}
}

func TestTracerExitDetachesAllTargets(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if _, err := g.Attach(20, 10, false, 100); err != nil {
		t.Fatalf("Attach(20, 10) failed: %v", err)
	}
	if _, err := g.Attach(20, 11, false, 101); err != nil {
		t.Fatalf("Attach(20, 11) failed: %v", err)
	}
	if err := g.OnExit(20); err != nil {
		t.Fatalf("OnExit(20) failed: %v", err)
	}
	for _, pid := range []int{10, 11} {
		if tracer, err := g.TracerOf(pid); err != nil || tracer != 0 {
			t.Fatalf("TracerOf(%d) = %d, %v; want 0, nil", pid, tracer, err)
		}
	}
	stats, err := g.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Traced != 0 {
		t.Fatalf("Stats.Traced = %d, want 0", stats.Traced)
	}
}

func TestTraceeExitFreesTracerSlot(t *testing.T) {
	g := newPtraceGuard(0, 3)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if _, err := g.Attach(20, 10, false, 100); err != nil {
		t.Fatalf("Attach(20, 10) failed: %v", err)
	}
	if err := g.OnExit(10); err != nil {
		t.Fatalf("OnExit(10) failed: %v", err)
	}
	if _, err := g.TracerOf(10); !errors.Is(err, impl.ErrNoSuchProcess) {
		t.Fatalf("TracerOf exited process error = %v, want ErrNoSuchProcess", err)
	}
	if _, err := g.Attach(20, 11, false, 101); err != nil {
		t.Fatalf("Attach(20, 11) failed: %v", err)
	}
	stats, err := g.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Traced != 1 {
		t.Fatalf("Stats.Traced = %d, want 1", stats.Traced)
	}
}

func TestSnapshotRestoreKeepsLinksAndDenials(t *testing.T) {
	g := newPtraceGuard(0, 2)
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if err := g.SetDumpable(11, false); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	if _, err := g.Attach(20, 11, false, 100); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("first denial error = %v, want ErrNotDumpable", err)
	}
	if _, err := g.Attach(20, 10, false, 101); err != nil {
		t.Fatalf("Attach(20, 10) failed: %v", err)
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := g.Detach(20, 10); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if err := g.SetDumpable(11, true); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	if err := g.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if tracer, err := g.TracerOf(10); err != nil || tracer != 20 {
		t.Fatalf("TracerOf(10) after restore = %d, %v; want 20, nil", tracer, err)
	}
	if _, err := g.Attach(20, 11, false, 102); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("restored denial error = %v, want ErrNotDumpable", err)
	}
	if err := g.SetDumpable(11, true); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	if _, err := g.Attach(20, 11, false, 103); !errors.Is(err, impl.ErrAttemptBudget) {
		t.Fatalf("restored budget error = %v, want ErrAttemptBudget", err)
	}
}

func TestStatsAndScopeValidation(t *testing.T) {
	g := newPtraceGuard(0, 3)
	if err := g.SetScope(3); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("SetScope(3) error = %v, want ErrInvalidScope", err)
	}
	if err := g.SetScope(1); err != nil {
		t.Fatalf("SetScope(1) failed: %v", err)
	}
	if err := g.SetScope(0); err != nil {
		t.Fatalf("SetScope(0) failed: %v", err)
	}
	mustRegisterProcess(t, g, 10, 0, 1000, true)
	mustRegisterProcess(t, g, 11, 0, 1000, true)
	mustRegisterProcess(t, g, 20, 0, 1000, true)
	if _, err := g.Attach(20, 10, false, 100); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if err := g.SetDumpable(11, false); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	if _, err := g.Attach(20, 11, false, 101); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("denial error = %v, want ErrNotDumpable", err)
	}
	if err := g.GrantException(11, 20, 500); err != nil {
		t.Fatalf("GrantException failed: %v", err)
	}
	stats, err := g.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Processes != 3 || stats.Traced != 1 || stats.Denials != 1 || stats.Grants != 1 {
		t.Fatalf("Stats = %+v, want Processes 3, Traced 1, Denials 1, Grants 1", stats)
	}
}
