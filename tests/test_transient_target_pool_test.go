package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-render-03"
)

func target(label string, bytes int, format string, samples int) impl.TargetSpec {
	return impl.TargetSpec{Label: label, Bytes: bytes, Format: format, Samples: samples}
}

func newPool(budget int) *impl.TransientTargetPool {
	return impl.NewTransientTargetPool(budget)
}

func mustBegin(t *testing.T, p *impl.TransientTargetPool, frame uint64) {
	t.Helper()
	if err := p.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func mustDeclare(t *testing.T, p *impl.TransientTargetPool, name string, writes []impl.TargetSpec, reads []string) {
	t.Helper()
	if err := p.DeclarePass(name, writes, reads); err != nil {
		t.Fatalf("DeclarePass(%q) failed: %v", name, err)
	}
}

func mustPlan(t *testing.T, p *impl.TransientTargetPool) impl.FramePlan {
	t.Helper()
	plan, err := p.PlanFrame()
	if err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	return plan
}

func mustEnd(t *testing.T, p *impl.TransientTargetPool) {
	t.Helper()
	if err := p.EndFrame(); err != nil {
		t.Fatalf("EndFrame failed: %v", err)
	}
}

func TestFrameOrderAndActiveFrame(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	if err := p.BeginFrame(2); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("second begin error = %v, want ErrFrameActive", err)
	}
	if _, err := p.PlanFrame(); err != nil {
		t.Fatalf("empty plan failed: %v", err)
	}
	mustEnd(t, p)
	if err := p.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("old frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("zero frame error = %v, want ErrFrameOrder", err)
	}
	mustBegin(t, p, 2)
	if err := p.AbortFrame(); err != nil {
		t.Fatalf("AbortFrame failed: %v", err)
	}
}

func TestDeclarePassValidation(t *testing.T) {
	p := newPool(100)
	if err := p.DeclarePass("p0", nil, nil); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("declare before begin error = %v, want ErrNoActiveFrame", err)
	}
	mustBegin(t, p, 1)
	if err := p.DeclarePass("", nil, nil); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("blank pass error = %v, want ErrInvalidPass", err)
	}
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	if err := p.DeclarePass("p0", nil, nil); !errors.Is(err, impl.ErrDuplicatePass) {
		t.Fatalf("duplicate pass error = %v, want ErrDuplicatePass", err)
	}
	if err := p.DeclarePass("p1", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("duplicate target error = %v, want ErrDuplicateTarget", err)
	}
	if err := p.DeclarePass("p2", []impl.TargetSpec{target("", 40, "rgba8", 1)}, nil); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("blank label error = %v, want ErrInvalidSpec", err)
	}
	if err := p.DeclarePass("p2", []impl.TargetSpec{target("x", 0, "rgba8", 1)}, nil); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("zero bytes error = %v, want ErrInvalidSpec", err)
	}
	if err := p.DeclarePass("p2", []impl.TargetSpec{target("x", 40, "", 1)}, nil); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("blank format error = %v, want ErrInvalidSpec", err)
	}
	if err := p.DeclarePass("p2", []impl.TargetSpec{target("x", 40, "rgba8", 0)}, nil); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("zero samples error = %v, want ErrInvalidSpec", err)
	}
	if err := p.DeclarePass("p2", nil, []string{"missing"}); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("unknown read error = %v, want ErrUnknownTarget", err)
	}
	if err := p.DeclarePass("p2", []impl.TargetSpec{target("b", 40, "rgba8", 1)}, []string{"b"}); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("same pass read error = %v, want ErrUnknownTarget", err)
	}
	if err := p.AbortFrame(); err != nil {
		t.Fatalf("AbortFrame failed: %v", err)
	}
}

func TestSinglePassPlan(t *testing.T) {
	p := newPool(100)
	if p.BudgetBytes() != 100 {
		t.Fatalf("budget = %d, want 100", p.BudgetBytes())
	}
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	plan := mustPlan(t, p)
	if plan.Frame != 1 || len(plan.Placements) != 1 || plan.PeakBytes != 40 || plan.Reused != 0 {
		t.Fatalf("plan = %+v", plan)
	}
	place := plan.Placements[0]
	if place.Pass != "p0" || place.Label != "a" || place.Slot != 1 || place.Bytes != 40 || place.Format != "rgba8" || place.Samples != 1 || place.Reused {
		t.Fatalf("placement = %+v", place)
	}
	stats := p.Stats()
	if stats.AllocatedBytes != 40 || stats.SlotCount != 1 || stats.PeakBytes != 40 {
		t.Fatalf("stats after plan = %+v", stats)
	}
	mustEnd(t, p)
	if stats := p.Stats(); stats.FramesCompleted != 1 {
		t.Fatalf("frames completed = %d, want 1", stats.FramesCompleted)
	}
}

func TestSequentialTargetsReuseSlot(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	mustDeclare(t, p, "p1", nil, []string{"a"})
	mustDeclare(t, p, "p2", []impl.TargetSpec{target("b", 40, "rgba8", 1)}, nil)
	mustDeclare(t, p, "p3", nil, []string{"b"})
	plan := mustPlan(t, p)
	if len(plan.Placements) != 2 {
		t.Fatalf("placements = %+v, want two writes", plan.Placements)
	}
	first, second := plan.Placements[0], plan.Placements[1]
	if first.Label != "a" || second.Label != "b" {
		t.Fatalf("placement order = %+v", plan.Placements)
	}
	if first.Slot != second.Slot || !second.Reused || first.Reused {
		t.Fatalf("reuse detail = first %+v second %+v", first, second)
	}
	if plan.PeakBytes != 40 || plan.Reused != 1 {
		t.Fatalf("plan peak/reuse = %d/%d, want 40/1", plan.PeakBytes, plan.Reused)
	}
	mustEnd(t, p)
	if stats := p.Stats(); stats.ReuseCount != 1 || stats.AllocatedBytes != 40 || stats.SlotCount != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestOverlappingTargetsDoNotAlias(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	mustDeclare(t, p, "p1", []impl.TargetSpec{target("b", 40, "rgba8", 1)}, []string{"a"})
	plan := mustPlan(t, p)
	if len(plan.Placements) != 2 {
		t.Fatalf("placements = %+v", plan.Placements)
	}
	if plan.Placements[0].Slot == plan.Placements[1].Slot {
		t.Fatalf("overlapping targets share slot %d", plan.Placements[0].Slot)
	}
	if plan.PeakBytes != 80 || plan.Reused != 0 {
		t.Fatalf("peak/reuse = %d/%d, want 80/0", plan.PeakBytes, plan.Reused)
	}
	mustEnd(t, p)
}

func TestDifferentFormatDoesNotAlias(t *testing.T) {
	p := newPool(120)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	mustDeclare(t, p, "p1", nil, []string{"a"})
	mustDeclare(t, p, "p2", []impl.TargetSpec{target("b", 40, "rgba16f", 1)}, nil)
	plan := mustPlan(t, p)
	if len(plan.Placements) != 2 {
		t.Fatalf("placements = %+v", plan.Placements)
	}
	if plan.Placements[0].Slot == plan.Placements[1].Slot || plan.Reused != 0 {
		t.Fatalf("different formats aliased: %+v", plan.Placements)
	}
	if stats := p.Stats(); stats.AllocatedBytes != 80 || stats.SlotCount != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	mustEnd(t, p)
}

func TestBudgetExceededIsAtomic(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 60, "rgba8", 1)}, nil)
	mustDeclare(t, p, "p1", []impl.TargetSpec{target("b", 60, "rgba8", 1)}, []string{"a"})
	if _, err := p.PlanFrame(); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("budget error = %v, want ErrBudgetExceeded", err)
	}
	stats := p.Stats()
	if stats.AllocatedBytes != 0 || stats.SlotCount != 0 || stats.PeakBytes != 0 {
		t.Fatalf("stats after failure = %+v, want empty pool", stats)
	}
	if err := p.EndFrame(); !errors.Is(err, impl.ErrPlanMissing) {
		t.Fatalf("end after failed plan error = %v, want ErrPlanMissing", err)
	}
	if err := p.AbortFrame(); err != nil {
		t.Fatalf("AbortFrame failed: %v", err)
	}
	mustBegin(t, p, 2)
	if _, err := p.PlanFrame(); err != nil {
		t.Fatalf("empty plan after abort failed: %v", err)
	}
	mustEnd(t, p)
}

func TestAcquireReleaseLifecycle(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	mustPlan(t, p)

	lease, err := p.Acquire("p0", "a")
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if lease.Pass != "p0" || lease.Label != "a" || lease.Slot != 1 || lease.ID == 0 {
		t.Fatalf("lease = %+v", lease)
	}
	if _, err := p.Acquire("p0", "a"); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("second acquire error = %v, want ErrLeaseExists", err)
	}
	if _, err := p.Acquire("p0", "missing"); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("unknown acquire error = %v, want ErrUnknownTarget", err)
	}
	if _, err := p.Acquire("other", "a"); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("wrong pass acquire error = %v, want ErrUnknownTarget", err)
	}
	if err := p.Release(lease); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if err := p.Release(lease); !errors.Is(err, impl.ErrStaleLease) {
		t.Fatalf("double release error = %v, want ErrStaleLease", err)
	}
	mustEnd(t, p)
}

func TestEndFrameRejectsOutstandingLease(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	mustPlan(t, p)
	lease, err := p.Acquire("p0", "a")
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if err := p.EndFrame(); !errors.Is(err, impl.ErrOutstandingLease) {
		t.Fatalf("end with lease error = %v, want ErrOutstandingLease", err)
	}
	if err := p.Release(lease); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	mustEnd(t, p)
}

func TestEndFrameRequiresPlan(t *testing.T) {
	p := newPool(100)
	if err := p.AbortFrame(); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("abort idle error = %v, want ErrNoActiveFrame", err)
	}
	mustBegin(t, p, 1)
	if err := p.EndFrame(); !errors.Is(err, impl.ErrPlanMissing) {
		t.Fatalf("end without plan error = %v, want ErrPlanMissing", err)
	}
	if err := p.AbortFrame(); err != nil {
		t.Fatalf("AbortFrame failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsSlotsAndFrame(t *testing.T) {
	p := newPool(200)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	mustPlan(t, p)
	mustEnd(t, p)
	snap, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	mustBegin(t, p, 2)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("b", 80, "depth32", 1)}, nil)
	mustPlan(t, p)
	mustEnd(t, p)
	if stats := p.Stats(); stats.FramesCompleted != 2 || stats.SlotCount != 2 {
		t.Fatalf("stats before restore = %+v", stats)
	}

	if err := p.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := p.Stats()
	if stats.FramesCompleted != 1 || stats.SlotCount != 1 || stats.AllocatedBytes != 40 || stats.PeakBytes != 40 {
		t.Fatalf("stats after restore = %+v", stats)
	}
	mustBegin(t, p, 2)
	if _, err := p.PlanFrame(); err != nil {
		t.Fatalf("empty plan after restore failed: %v", err)
	}
	mustEnd(t, p)
}

func TestBadSnapshotPreservesState(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
	mustPlan(t, p)
	mustEnd(t, p)
	if err := p.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if stats := p.Stats(); stats.FramesCompleted != 1 || stats.SlotCount != 1 || stats.AllocatedBytes != 40 {
		t.Fatalf("stats after bad restore = %+v", stats)
	}
	mustBegin(t, p, 2)
	if _, err := p.PlanFrame(); err != nil {
		t.Fatalf("empty plan after bad restore failed: %v", err)
	}
	mustEnd(t, p)
}

func TestConcurrentBeginFrameSingleWinner(t *testing.T) {
	p := newPool(100)
	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := p.BeginFrame(1)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				successes++
				return
			}
			if !errors.Is(err, impl.ErrFrameActive) {
				t.Errorf("BeginFrame error = %v, want ErrFrameActive", err)
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful begins = %d, want 1", successes)
	}
	if _, err := p.PlanFrame(); err != nil {
		t.Fatalf("empty plan failed: %v", err)
	}
	mustEnd(t, p)
	if stats := p.Stats(); stats.FramesCompleted != 1 {
		t.Fatalf("frames completed = %d, want 1", stats.FramesCompleted)
	}
}

func TestEmptyPlan(t *testing.T) {
	p := newPool(100)
	mustBegin(t, p, 1)
	plan := mustPlan(t, p)
	if plan.Frame != 1 || len(plan.Placements) != 0 || plan.PeakBytes != 0 || plan.Reused != 0 {
		t.Fatalf("empty plan = %+v", plan)
	}
	mustEnd(t, p)
	if stats := p.Stats(); stats.FramesCompleted != 1 || stats.PeakBytes != 0 || stats.SlotCount != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestPlanIsDeterministic(t *testing.T) {
	build := func() *impl.TransientTargetPool {
		p := newPool(200)
		mustBegin(t, p, 1)
		mustDeclare(t, p, "p0", []impl.TargetSpec{target("a", 40, "rgba8", 1)}, nil)
		mustDeclare(t, p, "p1", nil, []string{"a"})
		mustDeclare(t, p, "p2", []impl.TargetSpec{target("b", 40, "rgba8", 1)}, nil)
		mustDeclare(t, p, "p3", []impl.TargetSpec{target("c", 80, "depth32", 1)}, []string{"b"})
		return p
	}
	first := build()
	second := build()
	planA := mustPlan(t, first)
	planB := mustPlan(t, second)
	if !reflect.DeepEqual(planA, planB) {
		t.Fatalf("plans differ:\n%+v\n%+v", planA, planB)
	}
	if !reflect.DeepEqual(first.Stats(), second.Stats()) {
		t.Fatalf("stats differ: %+v vs %+v", first.Stats(), second.Stats())
	}
}
