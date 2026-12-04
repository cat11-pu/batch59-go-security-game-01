package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-av-01"
)

func baseCutConfig() impl.CutConfig {
	return impl.CutConfig{Threshold: 10, ConfirmFrames: 2, MinSegmentTicks: 5, MaxCutsPerWindow: 2, WindowTicks: 20}
}

func newArbiter(t *testing.T, cfg impl.CutConfig) *impl.SceneCutArbiter {
	t.Helper()
	a, err := impl.NewSceneCutArbiter(cfg)
	if err != nil {
		t.Fatalf("new arbiter: %v", err)
	}
	return a
}

func push(t *testing.T, a *impl.SceneCutArbiter, tick int64, metric uint32) impl.PushResult {
	t.Helper()
	res, err := a.Push(impl.FrameSample{Tick: tick, Metric: metric})
	if err != nil {
		t.Fatalf("push tick %d: %v", tick, err)
	}
	return res
}

func TestSceneNewRejectsInvalidConfig(t *testing.T) {
	cfg := baseCutConfig()
	cfg.ConfirmFrames = 0
	_, err := impl.NewSceneCutArbiter(cfg)
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestSceneFirstFrameStartsSegment(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	res := push(t, a, 0, 100)
	if res.Candidate || res.Confirmed {
		t.Fatalf("unexpected first frame result: %+v", res)
	}
	cur, err := a.Current()
	if err != nil {
		t.Fatalf("current: %v", err)
	}
	if cur.Index != 0 || cur.StartTick != 0 || cur.Closed {
		t.Fatalf("unexpected current: %+v", cur)
	}
}

func TestSceneBelowThreshold(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	res := push(t, a, 1, 105)
	if res.Candidate {
		t.Fatalf("want no candidate: %+v", res)
	}
	if pending, _ := a.Pending(); pending {
		t.Fatalf("want no pending candidate")
	}
}

func TestSceneCandidateNotConfirmed(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	res := push(t, a, 5, 120)
	if !res.Candidate || res.Confirmed {
		t.Fatalf("want candidate only: %+v", res)
	}
	pending, start := a.Pending()
	if !pending || start != 5 {
		t.Fatalf("unexpected pending state: %v %d", pending, start)
	}
	if got := len(a.Segments()); got != 1 {
		t.Fatalf("want one segment, got %d", got)
	}
}

func TestSceneCutAtConfirmFrame(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	res := push(t, a, 6, 140)
	if !res.Confirmed || res.CutTick != 6 {
		t.Fatalf("unexpected confirm result: %+v", res)
	}
	segs := a.Segments()
	if len(segs) != 2 {
		t.Fatalf("want two segments, got %+v", segs)
	}
	if segs[0].EndTick != 5 || !segs[0].Closed || segs[1].StartTick != 6 {
		t.Fatalf("unexpected segments: %+v", segs)
	}
}

func TestSceneCandidateRunReset(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	push(t, a, 6, 125)
	push(t, a, 7, 140)
	push(t, a, 8, 160)
	segs := a.Segments()
	if len(segs) != 2 {
		t.Fatalf("want two segments, got %+v", segs)
	}
	if segs[0].EndTick != 7 || segs[1].StartTick != 8 {
		t.Fatalf("unexpected cut point: %+v", segs)
	}
}

func TestSceneMinSegmentBlocksCut(t *testing.T) {
	cfg := baseCutConfig()
	cfg.MinSegmentTicks = 10
	a := newArbiter(t, cfg)
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	push(t, a, 6, 140)
	if got := len(a.Segments()); got != 1 {
		t.Fatalf("want blocked cut, got %+v", a.Segments())
	}
	push(t, a, 11, 160)
	push(t, a, 12, 180)
	segs := a.Segments()
	if len(segs) != 2 || segs[1].StartTick != 12 {
		t.Fatalf("unexpected later cut: %+v", segs)
	}
}

func TestSceneMultipleCuts(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	push(t, a, 6, 140)
	push(t, a, 11, 160)
	push(t, a, 12, 180)
	segs := a.Segments()
	if len(segs) != 3 {
		t.Fatalf("want three segments, got %+v", segs)
	}
	if segs[1].StartTick != 6 || segs[1].EndTick != 11 || segs[2].StartTick != 12 {
		t.Fatalf("unexpected segments: %+v", segs)
	}
}

func TestSceneWindowBudget(t *testing.T) {
	cfg := baseCutConfig()
	cfg.MaxCutsPerWindow = 1
	a := newArbiter(t, cfg)
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	push(t, a, 6, 140)
	push(t, a, 11, 160)
	push(t, a, 12, 180)
	if got := len(a.Segments()); got != 2 {
		t.Fatalf("want window-blocked cut, got %+v", a.Segments())
	}
	push(t, a, 26, 200)
	push(t, a, 27, 220)
	segs := a.Segments()
	if len(segs) != 3 || segs[2].StartTick != 27 {
		t.Fatalf("unexpected window reset: %+v", segs)
	}
}

func TestSceneTickOrder(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	if _, err := a.Push(impl.FrameSample{Tick: 0, Metric: 110}); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("want ErrTickOrder, got %v", err)
	}
}

func TestSceneFlush(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	push(t, a, 1, 101)
	segs, err := a.Flush(4)
	if err != nil {
		t.Fatalf("flush: %v", err)
	}
	if len(segs) != 1 || segs[0].EndTick != 4 || !segs[0].Closed {
		t.Fatalf("unexpected flushed segments: %+v", segs)
	}
}

func TestScenePushAfterFlush(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	if _, err := a.Flush(2); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if _, err := a.Push(impl.FrameSample{Tick: 3, Metric: 110}); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("want ErrSealed, got %v", err)
	}
}

func TestSceneCurrentAndSegments(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	push(t, a, 6, 140)
	cur, err := a.Current()
	if err != nil {
		t.Fatalf("current: %v", err)
	}
	if cur.Index != 1 || cur.StartTick != 6 || cur.Closed {
		t.Fatalf("unexpected current: %+v", cur)
	}
	segs := a.Segments()
	if len(segs) != 2 || !segs[0].Closed || segs[1].Closed {
		t.Fatalf("unexpected segments: %+v", segs)
	}
}

func TestSceneSnapshotRestore(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	push(t, a, 6, 140)
	snap := a.Snapshot()
	restored := newArbiter(t, baseCutConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := len(restored.Segments()); got != 2 {
		t.Fatalf("want two segments after restore, got %d", got)
	}
	if _, err := restored.Push(impl.FrameSample{Tick: 7, Metric: 150}); err != nil {
		t.Fatalf("push after restore: %v", err)
	}
}

func TestSceneStats(t *testing.T) {
	a := newArbiter(t, baseCutConfig())
	push(t, a, 0, 100)
	push(t, a, 5, 120)
	push(t, a, 6, 140)
	stats := a.Stats()
	if stats.Frames != 3 || stats.Cuts != 1 || stats.Segments != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
