package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-sys-02"
)

func newArbiter(scope int) *impl.PtraceScopeArbiter {
	return impl.NewPtraceScopeArbiter(impl.ScopeConfig{
		Scope:        scope,
		MaxProcesses: 64,
		MaxTracee:    4,
		MaxDepth:     16,
	})
}

func register(t *testing.T, g *impl.PtraceScopeArbiter, pid, parent int, dumpable bool) impl.ProcessState {
	t.Helper()
	st, err := g.RegisterProcess(impl.ProcessSpec{PID: pid, ParentPID: parent, Dumpable: dumpable})
	if err != nil {
		t.Fatalf("RegisterProcess(%d,%d) failed: %v", pid, parent, err)
	}
	return st
}

func attach(t *testing.T, g *impl.PtraceScopeArbiter, tracer, tracee int, privileged bool) impl.AttachResult {
	t.Helper()
	res, err := g.Attach(tracer, tracee, privileged)
	if err != nil {
		t.Fatalf("Attach(%d,%d) failed: %v", tracer, tracee, err)
	}
	return res
}

func TestRegisterProcessTree(t *testing.T) {
	g := newArbiter(0)
	root := register(t, g, 100, 0, true)
	if root.PID != 100 || root.ParentPID != 0 || !root.Dumpable {
		t.Fatalf("root state = %+v, want pid 100 parent 0 dumpable", root)
	}
	if root.Generation == 0 {
		t.Fatal("root generation = 0, want positive")
	}
	child := register(t, g, 101, 100, false)
	if child.ParentPID != 100 || child.Dumpable {
		t.Fatalf("child state = %+v, want parent 100 not dumpable", child)
	}
	if child.Generation <= root.Generation {
		t.Fatalf("child generation = %d, want greater than %d", child.Generation, root.Generation)
	}
	if got := g.ProcessCount(); got != 2 {
		t.Fatalf("process count = %d, want 2", got)
	}
	if st, ok := g.Process(101); !ok || st.ParentPID != 100 {
		t.Fatalf("Process(101) = %+v, %v; want parent 100", st, ok)
	}
	if _, ok := g.Process(999); ok {
		t.Fatal("Process(999) reported an unknown process")
	}
}

func TestRegisterProcessValidation(t *testing.T) {
	g := impl.NewPtraceScopeArbiter(impl.ScopeConfig{Scope: 0, MaxProcesses: 2, MaxTracee: 2, MaxDepth: 8})
	if _, err := g.RegisterProcess(impl.ProcessSpec{PID: 0}); !errors.Is(err, impl.ErrInvalidPID) {
		t.Fatalf("zero pid error = %v, want ErrInvalidPID", err)
	}
	if _, err := g.RegisterProcess(impl.ProcessSpec{PID: 5, ParentPID: 5}); !errors.Is(err, impl.ErrSelfParent) {
		t.Fatalf("self parent error = %v, want ErrSelfParent", err)
	}
	if _, err := g.RegisterProcess(impl.ProcessSpec{PID: 5, ParentPID: 4}); !errors.Is(err, impl.ErrParentUnknown) {
		t.Fatalf("unknown parent error = %v, want ErrParentUnknown", err)
	}
	register(t, g, 1, 0, true)
	register(t, g, 2, 1, true)
	if _, err := g.RegisterProcess(impl.ProcessSpec{PID: 2, ParentPID: 1, Dumpable: true}); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate pid error = %v, want ErrProcessExists", err)
	}
	if _, err := g.RegisterProcess(impl.ProcessSpec{PID: 3, ParentPID: 1, Dumpable: true}); !errors.Is(err, impl.ErrProcessLimit) {
		t.Fatalf("process limit error = %v, want ErrProcessLimit", err)
	}
}

func TestScopeZeroAllowsAnyDumpableProcess(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 10, 0, true)
	register(t, g, 11, 0, true)
	register(t, g, 12, 0, true)
	res := attach(t, g, 10, 12, false)
	if res.TracerPID != 10 || res.TraceePID != 12 || res.Scope != 0 {
		t.Fatalf("attach result = %+v, want 10 -> 12 on scope 0", res)
	}
	if tracer, ok := g.TracerOf(12); !ok || tracer != 10 {
		t.Fatalf("tracer of 12 = %d, %v; want 10", tracer, ok)
	}
	if got := g.Tracees(10); len(got) != 1 || got[0] != 12 {
		t.Fatalf("tracees of 10 = %v, want [12]", got)
	}
	if got := g.Scope(); got != 0 {
		t.Fatalf("scope = %d, want 0", got)
	}
}

func TestScopeOneAncestorOnly(t *testing.T) {
	g := newArbiter(1)
	register(t, g, 1, 0, true)
	register(t, g, 2, 1, true)
	register(t, g, 3, 2, true)
	register(t, g, 4, 1, true)
	if _, err := g.Attach(4, 3, false); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("sibling attach error = %v, want ErrScopeDenied", err)
	}
	res := attach(t, g, 1, 3, false)
	if res.TraceePID != 3 {
		t.Fatalf("ancestor attach result = %+v, want tracee 3", res)
	}
}

func TestScopeTwoAndThree(t *testing.T) {
	two := newArbiter(2)
	register(t, two, 20, 0, true)
	register(t, two, 21, 0, true)
	register(t, two, 22, 0, true)
	if _, err := two.Attach(20, 21, false); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("unprivileged scope 2 error = %v, want ErrScopeDenied", err)
	}
	attach(t, two, 20, 22, true)

	three := newArbiter(3)
	register(t, three, 30, 0, true)
	register(t, three, 31, 0, true)
	if _, err := three.Attach(30, 31, true); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("scope 3 error = %v, want ErrScopeDenied", err)
	}
}

func TestDumpableFlagRequired(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 40, 0, true)
	register(t, g, 41, 0, false)
	if _, err := g.Attach(40, 41, false); !errors.Is(err, impl.ErrNotDumpable) {
		t.Fatalf("non-dumpable attach error = %v, want ErrNotDumpable", err)
	}
	if err := g.SetDumpable(41, true); err != nil {
		t.Fatalf("SetDumpable failed: %v", err)
	}
	attach(t, g, 40, 41, false)
}

func TestSelfTraceAndCycleRejected(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 50, 0, true)
	register(t, g, 51, 50, true)
	if _, err := g.Attach(50, 50, false); !errors.Is(err, impl.ErrSelfTrace) {
		t.Fatalf("self trace error = %v, want ErrSelfTrace", err)
	}
	if _, err := g.Attach(51, 50, false); !errors.Is(err, impl.ErrTraceCycle) {
		t.Fatalf("cycle attach error = %v, want ErrTraceCycle", err)
	}
}

func TestAttachIdempotentAndExclusive(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 60, 0, true)
	register(t, g, 61, 0, true)
	register(t, g, 62, 0, true)
	first := attach(t, g, 60, 61, false)
	again := attach(t, g, 60, 61, false)
	if first.ImageGeneration != again.ImageGeneration || again.TracerPID != 60 {
		t.Fatalf("idempotent attach = %+v then %+v, want unchanged", first, again)
	}
	if _, err := g.Attach(62, 61, false); !errors.Is(err, impl.ErrAlreadyTraced) {
		t.Fatalf("second tracer error = %v, want ErrAlreadyTraced", err)
	}
}

func TestDetachRules(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 70, 0, true)
	register(t, g, 71, 0, true)
	register(t, g, 72, 0, true)
	attach(t, g, 70, 71, false)
	if err := g.Detach(72, 71); !errors.Is(err, impl.ErrNotTracer) {
		t.Fatalf("wrong tracer detach error = %v, want ErrNotTracer", err)
	}
	if err := g.Detach(70, 71); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if _, ok := g.TracerOf(71); ok {
		t.Fatal("tracee still reports a tracer after detach")
	}
	if err := g.Detach(70, 71); !errors.Is(err, impl.ErrNotAttached) {
		t.Fatalf("repeat detach error = %v, want ErrNotAttached", err)
	}
	if err := g.Detach(70, 999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown detach error = %v, want ErrProcessNotFound", err)
	}
}

func TestExecDetachesAndAdvancesImage(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 80, 0, true)
	register(t, g, 81, 0, true)
	attach(t, g, 80, 81, false)
	res, err := g.Exec(81, false)
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if !res.Detached || res.FormerTracer != 80 || res.ImageGeneration != 1 || !res.Dumpable {
		t.Fatalf("exec result = %+v, want detached by 80 at image 1 dumpable", res)
	}
	if _, ok := g.TracerOf(81); ok {
		t.Fatal("trace relationship survived exec")
	}
	attach(t, g, 80, 81, false)
	if st, _ := g.Process(81); st.ImageGeneration != 1 {
		t.Fatalf("image generation = %d, want 1", st.ImageGeneration)
	}
}

func TestUnregisterProcessRules(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 90, 0, true)
	register(t, g, 91, 90, true)
	register(t, g, 92, 0, true)
	attach(t, g, 91, 92, false)
	if _, err := g.UnregisterProcess(92); !errors.Is(err, impl.ErrTracedProcess) {
		t.Fatalf("unregister tracee error = %v, want ErrTracedProcess", err)
	}
	if _, err := g.UnregisterProcess(91); !errors.Is(err, impl.ErrHasTracees) {
		t.Fatalf("unregister tracer error = %v, want ErrHasTracees", err)
	}
	if _, err := g.UnregisterProcess(90); !errors.Is(err, impl.ErrHasChildren) {
		t.Fatalf("unregister parent error = %v, want ErrHasChildren", err)
	}
	if err := g.Detach(91, 92); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if removed, err := g.UnregisterProcess(92); err != nil || !removed {
		t.Fatalf("unregister free process = %v, %v; want true, nil", removed, err)
	}
	if removed, err := g.UnregisterProcess(92); err != nil || removed {
		t.Fatalf("repeat unregister = %v, %v; want false, nil", removed, err)
	}
}

func TestTraceeLimitPerTracer(t *testing.T) {
	g := impl.NewPtraceScopeArbiter(impl.ScopeConfig{Scope: 0, MaxProcesses: 8, MaxTracee: 1, MaxDepth: 8})
	register(t, g, 1, 0, true)
	register(t, g, 2, 0, true)
	register(t, g, 3, 0, true)
	register(t, g, 4, 0, true)
	attach(t, g, 1, 2, false)
	if _, err := g.Attach(1, 3, false); !errors.Is(err, impl.ErrTraceLimit) {
		t.Fatalf("tracee limit error = %v, want ErrTraceLimit", err)
	}
	attach(t, g, 3, 4, false)
}

func TestSnapshotRestorePreservesTracing(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 1, 0, true)
	register(t, g, 2, 1, false)
	register(t, g, 3, 2, true)
	attach(t, g, 1, 3, false)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ProcessCount(); got != 3 {
		t.Fatalf("restored process count = %d, want 3", got)
	}
	if st, ok := restored.Process(2); !ok || st.ParentPID != 1 || st.Dumpable {
		t.Fatalf("restored process 2 = %+v ok=%v, want child of 1 not dumpable", st, ok)
	}
	if tracer, ok := restored.TracerOf(3); !ok || tracer != 1 {
		t.Fatalf("restored tracer of 3 = %d, %v; want 1", tracer, ok)
	}
	if got := restored.Tracees(1); len(got) != 1 || got[0] != 3 {
		t.Fatalf("restored tracees = %v, want [3]", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newArbiter(0)
	register(t, g, 1, 0, true)
	register(t, g, 2, 1, true)
	attach(t, g, 1, 2, false)
	if err := g.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := g.ProcessCount(); got != 2 {
		t.Fatalf("process count after bad restore = %d, want 2", got)
	}
	if tracer, ok := g.TracerOf(2); !ok || tracer != 1 {
		t.Fatalf("trace after bad restore = %d, %v; want 1", tracer, ok)
	}
}

func TestConcurrentAttachSingleWinner(t *testing.T) {
	g := impl.NewPtraceScopeArbiter(impl.ScopeConfig{Scope: 0, MaxProcesses: 64, MaxTracee: 4, MaxDepth: 8})
	register(t, g, 500, 0, true)
	for pid := 501; pid <= 520; pid++ {
		register(t, g, pid, 0, true)
	}
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(tracer int) {
			defer wg.Done()
			_, err := g.Attach(tracer, 500, false)
			errs <- err
		}(501 + i)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrAlreadyTraced):
		default:
			t.Fatalf("concurrent attach error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("attach winners = %d, want 1", wins)
	}
	if _, ok := g.TracerOf(500); !ok {
		t.Fatal("winning attach did not record a tracer")
	}
}
