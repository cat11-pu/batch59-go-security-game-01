package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-render-05"
)

func testResolutionConfig() impl.ResolutionConfig {
	return impl.ResolutionConfig{
		MinPercent:          50,
		MaxPercent:          100,
		StepPercent:         10,
		BudgetMicros:        10000,
		DownFrames:          2,
		UpFrames:            2,
		WindowFrames:        10,
		MaxChangesPerWindow: 4,
		MaxHistory:          3,
	}
}

func mustGovernor(t *testing.T, cfg impl.ResolutionConfig) *impl.DynamicResolutionGovernor {
	t.Helper()
	g, err := impl.NewDynamicResolutionGovernor(cfg)
	if err != nil {
		t.Fatalf("NewDynamicResolutionGovernor failed: %v", err)
	}
	return g
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.ResolutionConfig{
		{MinPercent: 90, MaxPercent: 80, StepPercent: 10, BudgetMicros: 10000, DownFrames: 1, UpFrames: 1, WindowFrames: 10, MaxHistory: 1},
		{MinPercent: 50, MaxPercent: 100, StepPercent: 0, BudgetMicros: 10000, DownFrames: 1, UpFrames: 1, WindowFrames: 10, MaxHistory: 1},
		{MinPercent: 50, MaxPercent: 110, StepPercent: 10, BudgetMicros: 10000, DownFrames: 1, UpFrames: 1, WindowFrames: 10, MaxHistory: 1},
		{MinPercent: 50, MaxPercent: 95, StepPercent: 10, BudgetMicros: 10000, DownFrames: 1, UpFrames: 1, WindowFrames: 10, MaxHistory: 1},
		{MinPercent: 50, MaxPercent: 100, StepPercent: 10, BudgetMicros: 0, DownFrames: 1, UpFrames: 1, WindowFrames: 10, MaxHistory: 1},
		{MinPercent: 50, MaxPercent: 100, StepPercent: 10, BudgetMicros: 10000, DownFrames: 0, UpFrames: 1, WindowFrames: 10, MaxHistory: 1},
		{MinPercent: 50, MaxPercent: 100, StepPercent: 10, BudgetMicros: 10000, DownFrames: 1, UpFrames: 1, WindowFrames: 10, MaxHistory: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewDynamicResolutionGovernor(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestSubmitRejectsInvalidSamples(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	if _, err := g.Submit(impl.FrameSample{Frame: 0, RenderMicros: 5000}); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("zero frame error = %v, want ErrInvalidSample", err)
	}
	if _, err := g.Submit(impl.FrameSample{Frame: 1, RenderMicros: -1}); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("negative micros error = %v, want ErrInvalidSample", err)
	}
	if got := g.FrameCount(); got != 0 {
		t.Fatalf("frame count = %d, want 0", got)
	}
}

func TestSubmitRejectsDuplicateOrOlderFrame(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	if _, err := g.Submit(impl.FrameSample{Frame: 10, RenderMicros: 8000}); err != nil {
		t.Fatalf("first Submit failed: %v", err)
	}
	if _, err := g.Submit(impl.FrameSample{Frame: 10, RenderMicros: 8000}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := g.Submit(impl.FrameSample{Frame: 9, RenderMicros: 8000}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	if got := g.FrameCount(); got != 1 {
		t.Fatalf("frame count = %d, want 1", got)
	}
}

func TestSteadySamplesHoldMaxScale(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	for frame := uint64(1); frame <= 3; frame++ {
		adjustment, err := g.Submit(impl.FrameSample{Frame: frame, RenderMicros: 8000})
		if err != nil {
			t.Fatalf("Submit(frame %d) failed: %v", frame, err)
		}
		if adjustment.Reason != "steady" || adjustment.FromPercent != 100 || adjustment.ToPercent != 100 {
			t.Fatalf("adjustment %d = %+v, want steady at 100", frame, adjustment)
		}
	}
	if got := g.Current(); got.Percent != 100 || got.Frame != 3 {
		t.Fatalf("current state = %+v, want percent 100 at frame 3", got)
	}
	if got := g.Stats().Frames; got != 3 {
		t.Fatalf("frames = %d, want 3", got)
	}
}

func TestDownAfterConsecutiveOverBudgetFrames(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	first, err := g.Submit(impl.FrameSample{Frame: 1, RenderMicros: 12000})
	if err != nil {
		t.Fatalf("first Submit failed: %v", err)
	}
	if first.Reason != "steady" || first.ToPercent != 100 {
		t.Fatalf("first over-budget adjustment = %+v, want held at 100", first)
	}
	second, err := g.Submit(impl.FrameSample{Frame: 2, RenderMicros: 12000})
	if err != nil {
		t.Fatalf("second Submit failed: %v", err)
	}
	if second.Reason != "down" || second.FromPercent != 100 || second.ToPercent != 90 {
		t.Fatalf("second over-budget adjustment = %+v, want down 100->90", second)
	}
	if got := g.Stats().DownSteps; got != 1 {
		t.Fatalf("down steps = %d, want 1", got)
	}
}

func TestMidSampleResetsDownStreak(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	for _, sample := range []impl.FrameSample{
		{Frame: 1, RenderMicros: 12000},
		{Frame: 2, RenderMicros: 8000},
		{Frame: 3, RenderMicros: 12000},
	} {
		adjustment, err := g.Submit(sample)
		if err != nil {
			t.Fatalf("Submit(frame %d) failed: %v", sample.Frame, err)
		}
		if adjustment.ToPercent != 100 {
			t.Fatalf("frame %d changed scale to %d, want hold at 100", sample.Frame, adjustment.ToPercent)
		}
	}
	if got := g.Current().Percent; got != 100 {
		t.Fatalf("percent = %d, want 100", got)
	}
}

func TestScaleNeverGoesBelowMinimum(t *testing.T) {
	cfg := testResolutionConfig()
	cfg.DownFrames = 1
	g := mustGovernor(t, cfg)
	for frame := uint64(1); frame <= 8; frame++ {
		if _, err := g.Submit(impl.FrameSample{Frame: frame, RenderMicros: 20000}); err != nil {
			t.Fatalf("Submit(frame %d) failed: %v", frame, err)
		}
	}
	if got := g.Current().Percent; got != 50 {
		t.Fatalf("percent = %d, want floor 50", got)
	}
	if got := g.Stats().DownSteps; got != 5 {
		t.Fatalf("down steps = %d, want 5", got)
	}
}

func TestUpAfterConsecutiveComfortableFrames(t *testing.T) {
	cfg := testResolutionConfig()
	cfg.DownFrames = 1
	g := mustGovernor(t, cfg)
	if _, err := g.Submit(impl.FrameSample{Frame: 1, RenderMicros: 12000}); err != nil {
		t.Fatalf("down Submit failed: %v", err)
	}
	if got := g.Current().Percent; got != 90 {
		t.Fatalf("percent after down = %d, want 90", got)
	}
	second, err := g.Submit(impl.FrameSample{Frame: 2, RenderMicros: 5000})
	if err != nil {
		t.Fatalf("comfortable Submit 1 failed: %v", err)
	}
	if second.ToPercent != 90 {
		t.Fatalf("first comfortable frame changed scale to %d, want hold", second.ToPercent)
	}
	third, err := g.Submit(impl.FrameSample{Frame: 3, RenderMicros: 5000})
	if err != nil {
		t.Fatalf("comfortable Submit 2 failed: %v", err)
	}
	if third.Reason != "up" || third.FromPercent != 90 || third.ToPercent != 100 {
		t.Fatalf("second comfortable adjustment = %+v, want up 90->100", third)
	}
	fourth, err := g.Submit(impl.FrameSample{Frame: 4, RenderMicros: 5000})
	if err != nil {
		t.Fatalf("max scale Submit failed: %v", err)
	}
	if fourth.ToPercent != 100 || fourth.Reason != "steady" {
		t.Fatalf("max scale adjustment = %+v, want steady at 100", fourth)
	}
}

func TestComfortableSampleResetsDownStreak(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	for _, sample := range []impl.FrameSample{
		{Frame: 1, RenderMicros: 12000},
		{Frame: 2, RenderMicros: 5000},
		{Frame: 3, RenderMicros: 12000},
	} {
		adjustment, err := g.Submit(sample)
		if err != nil {
			t.Fatalf("Submit(frame %d) failed: %v", sample.Frame, err)
		}
		if adjustment.ToPercent != 100 {
			t.Fatalf("frame %d changed scale to %d, want hold at 100", sample.Frame, adjustment.ToPercent)
		}
	}
}

func TestEffectiveSizeUsesIntegerFloor(t *testing.T) {
	cfg := testResolutionConfig()
	cfg.DownFrames = 1
	g := mustGovernor(t, cfg)
	width, height, err := g.EffectiveSize(1920, 1080)
	if err != nil || width != 1920 || height != 1080 {
		t.Fatalf("full size = %dx%d/%v, want 1920x1080", width, height, err)
	}
	if _, err := g.Submit(impl.FrameSample{Frame: 1, RenderMicros: 12000}); err != nil {
		t.Fatalf("down Submit failed: %v", err)
	}
	width, height, err = g.EffectiveSize(1920, 1080)
	if err != nil || width != 1728 || height != 972 {
		t.Fatalf("scaled size = %dx%d/%v, want 1728x972", width, height, err)
	}
	if _, _, err := g.EffectiveSize(0, 1080); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("invalid size error = %v, want ErrInvalidSize", err)
	}
}

func TestFreezeHoldsScaleAndResumeRestarts(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	if err := g.Freeze(1); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if !g.Current().Frozen {
		t.Fatal("Current().Frozen = false, want true")
	}
	for frame := uint64(2); frame <= 4; frame++ {
		adjustment, err := g.Submit(impl.FrameSample{Frame: frame, RenderMicros: 12000})
		if err != nil {
			t.Fatalf("frozen Submit(frame %d) failed: %v", frame, err)
		}
		if adjustment.Reason != "frozen" || adjustment.ToPercent != 100 {
			t.Fatalf("frozen adjustment = %+v, want frozen at 100", adjustment)
		}
	}
	if got := g.Stats().FrozenFrames; got != 3 {
		t.Fatalf("frozen frames = %d, want 3", got)
	}
	if err := g.Resume(5); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	if g.Current().Frozen {
		t.Fatal("Current().Frozen = true after resume")
	}
	if err := g.Resume(6); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second Resume error = %v, want ErrNotFrozen", err)
	}
	first, err := g.Submit(impl.FrameSample{Frame: 6, RenderMicros: 12000})
	if err != nil {
		t.Fatalf("post-resume Submit 1 failed: %v", err)
	}
	if first.ToPercent != 100 {
		t.Fatalf("first post-resume frame changed scale to %d, want hold", first.ToPercent)
	}
	second, err := g.Submit(impl.FrameSample{Frame: 7, RenderMicros: 12000})
	if err != nil {
		t.Fatalf("post-resume Submit 2 failed: %v", err)
	}
	if second.ToPercent != 90 {
		t.Fatalf("second post-resume frame scale = %d, want 90", second.ToPercent)
	}
}

func TestWindowBudgetBlocksRapidChanges(t *testing.T) {
	cfg := testResolutionConfig()
	cfg.DownFrames = 1
	cfg.MaxChangesPerWindow = 1
	g := mustGovernor(t, cfg)
	first, err := g.Submit(impl.FrameSample{Frame: 1, RenderMicros: 12000})
	if err != nil {
		t.Fatalf("Submit(1) failed: %v", err)
	}
	if first.ToPercent != 90 {
		t.Fatalf("first adjustment = %+v, want down to 90", first)
	}
	blocked, err := g.Submit(impl.FrameSample{Frame: 2, RenderMicros: 12000})
	if err != nil {
		t.Fatalf("Submit(2) failed: %v", err)
	}
	if blocked.Reason != "window-budget" || blocked.ToPercent != 90 {
		t.Fatalf("blocked adjustment = %+v, want window-budget at 90", blocked)
	}
	if got := g.Stats().WindowBlocked; got != 1 {
		t.Fatalf("window blocked = %d, want 1", got)
	}
	allowed, err := g.Submit(impl.FrameSample{Frame: 11, RenderMicros: 12000})
	if err != nil {
		t.Fatalf("Submit(11) failed: %v", err)
	}
	if allowed.ToPercent != 80 {
		t.Fatalf("window expiry adjustment = %+v, want down to 80", allowed)
	}
}

func TestBudgetCanOnlyTighten(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	if err := g.SetBudget(12000); !errors.Is(err, impl.ErrBudgetIncrease) {
		t.Fatalf("budget increase error = %v, want ErrBudgetIncrease", err)
	}
	if err := g.SetBudget(10000); err != nil {
		t.Fatalf("equal budget failed: %v", err)
	}
	if err := g.SetBudget(8000); err != nil {
		t.Fatalf("tighten budget failed: %v", err)
	}
	if err := g.SetBudget(0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero budget error = %v, want ErrInvalidConfig", err)
	}
	if _, err := g.Submit(impl.FrameSample{Frame: 1, RenderMicros: 9000}); err != nil {
		t.Fatalf("Submit(1) failed: %v", err)
	}
	second, err := g.Submit(impl.FrameSample{Frame: 2, RenderMicros: 9000})
	if err != nil {
		t.Fatalf("Submit(2) failed: %v", err)
	}
	if second.ToPercent != 90 {
		t.Fatalf("tightened budget adjustment = %+v, want down to 90", second)
	}
}

func TestSnapshotRestoreAndMalformedData(t *testing.T) {
	cfg := testResolutionConfig()
	cfg.DownFrames = 1
	g := mustGovernor(t, cfg)
	if _, err := g.Submit(impl.FrameSample{Frame: 1, RenderMicros: 12000}); err != nil {
		t.Fatalf("down Submit failed: %v", err)
	}
	if err := g.SetBudget(8000); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := mustGovernor(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Current(); got.Percent != 90 || got.Frame != 1 {
		t.Fatalf("restored state = %+v, want percent 90 at frame 1", got)
	}
	adjustment, err := restored.Submit(impl.FrameSample{Frame: 2, RenderMicros: 9000})
	if err != nil {
		t.Fatalf("post-restore Submit failed: %v", err)
	}
	if adjustment.ToPercent != 80 {
		t.Fatalf("post-restore adjustment = %+v, want down to 80 using restored budget", adjustment)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Current().Percent; got != 80 {
		t.Fatalf("bad restore changed percent to %d, want 80", got)
	}
}

func TestConcurrentSubmitAcceptsOneFrame(t *testing.T) {
	g := mustGovernor(t, testResolutionConfig())
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Submit(impl.FrameSample{Frame: 5, RenderMicros: 8000})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	ordered := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrFrameOrder):
			ordered++
		default:
			t.Fatalf("unexpected submit error: %v", err)
		}
	}
	if success != 1 || ordered != workers-1 {
		t.Fatalf("concurrent submit = %d success and %d ordered, want 1 and %d", success, ordered, workers-1)
	}
	if got := g.FrameCount(); got != 1 {
		t.Fatalf("frame count = %d, want 1", got)
	}
}
