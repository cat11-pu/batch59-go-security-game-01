package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch59-go-game-render-02"
)

func newPlanner(t *testing.T, maxCascades int) *impl.ShadowCascadePlanner {
	t.Helper()
	p, err := impl.NewShadowCascadePlanner(maxCascades)
	if err != nil {
		t.Fatalf("NewShadowCascadePlanner(%d) failed: %v", maxCascades, err)
	}
	return p
}

func defaultCamera() impl.CameraParams {
	return impl.CameraParams{
		Near:          0.1,
		Far:           100,
		Position:      [3]float64{0, 2, 5},
		Forward:       [3]float64{0, 0, -1},
		Up:            [3]float64{0, 1, 0},
		Right:         [3]float64{1, 0, 0},
		FovY:          60,
		Aspect:        16.0 / 9.0,
		ShadowMapSize: 1024,
	}
}

func configuredPlanner(t *testing.T) *impl.ShadowCascadePlanner {
	t.Helper()
	p := newPlanner(t, 4)
	if err := p.ConfigureLight("sun", [3]float64{0, -1, 0}); err != nil {
		t.Fatalf("ConfigureLight failed: %v", err)
	}
	return p
}

func publishPlan(t *testing.T, p *impl.ShadowCascadePlanner, frame uint64, camera impl.CameraParams) impl.CascadePlan {
	t.Helper()
	if err := p.BeginFrame(frame, camera); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
	plan, err := p.Plan()
	if err != nil {
		t.Fatalf("Plan at frame %d failed: %v", frame, err)
	}
	return plan
}

func TestNewPlannerRejectsBudgetOutOfRange(t *testing.T) {
	if _, err := impl.NewShadowCascadePlanner(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("budget 0 error = %v, want ErrInvalidBudget", err)
	}
	if _, err := impl.NewShadowCascadePlanner(9); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("budget 9 error = %v, want ErrInvalidBudget", err)
	}
}

func TestConfigureLightRejectsZeroDirection(t *testing.T) {
	p := newPlanner(t, 4)
	if err := p.ConfigureLight("sun", [3]float64{}); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("zero direction error = %v, want ErrInvalidLight", err)
	}
}

func TestBeginFrameRejectsInvalidCamera(t *testing.T) {
	p := configuredPlanner(t)
	cases := []impl.CameraParams{
		func() impl.CameraParams { c := defaultCamera(); c.Near = 0; return c }(),
		func() impl.CameraParams { c := defaultCamera(); c.Far = c.Near; return c }(),
		func() impl.CameraParams { c := defaultCamera(); c.FovY = 0; return c }(),
		func() impl.CameraParams { c := defaultCamera(); c.FovY = 180; return c }(),
		func() impl.CameraParams { c := defaultCamera(); c.Aspect = 0; return c }(),
		func() impl.CameraParams { c := defaultCamera(); c.ShadowMapSize = 128; return c }(),
		func() impl.CameraParams { c := defaultCamera(); c.ShadowMapSize = 8192; return c }(),
	}
	for i, camera := range cases {
		if err := p.BeginFrame(1, camera); !errors.Is(err, impl.ErrInvalidCamera) {
			t.Fatalf("case %d error = %v, want ErrInvalidCamera", i, err)
		}
	}
}

func TestFrameNumberMustIncrease(t *testing.T) {
	p := configuredPlanner(t)
	publishPlan(t, p, 1, defaultCamera())
	if err := p.BeginFrame(1, defaultCamera()); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.BeginFrame(1, defaultCamera()); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
}

func TestPlanRequiresOpenFrame(t *testing.T) {
	p := configuredPlanner(t)
	if _, err := p.Plan(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Plan without frame error = %v, want ErrNoFrame", err)
	}
}

func TestSecondBeginFrameBeforePlanRejected(t *testing.T) {
	p := configuredPlanner(t)
	if err := p.BeginFrame(1, defaultCamera()); err != nil {
		t.Fatalf("first BeginFrame failed: %v", err)
	}
	if err := p.BeginFrame(2, defaultCamera()); !errors.Is(err, impl.ErrFrameOpen) {
		t.Fatalf("second BeginFrame error = %v, want ErrFrameOpen", err)
	}
}

func TestPlanCoversNearAndFarWithBudget(t *testing.T) {
	p := configuredPlanner(t)
	camera := defaultCamera()
	plan := publishPlan(t, p, 1, camera)
	if len(plan.Cascades) != 4 {
		t.Fatalf("cascade count = %d, want 4", len(plan.Cascades))
	}
	if math.Abs(plan.Cascades[0].Near-camera.Near) > 1e-9 {
		t.Fatalf("first near = %v, want %v", plan.Cascades[0].Near, camera.Near)
	}
	if math.Abs(plan.Cascades[3].Far-camera.Far) > 1e-9 {
		t.Fatalf("last far = %v, want %v", plan.Cascades[3].Far, camera.Far)
	}
	for i, cascade := range plan.Cascades {
		if cascade.Far <= cascade.Near {
			t.Fatalf("cascade %d has non-positive width: %v to %v", i, cascade.Near, cascade.Far)
		}
		if i > 0 && math.Abs(cascade.Near-plan.Cascades[i-1].Far) > 1e-9 {
			t.Fatalf("cascade %d near = %v, want previous far %v", i, cascade.Near, plan.Cascades[i-1].Far)
		}
	}
}

func TestCascadeLookupAndCount(t *testing.T) {
	p := configuredPlanner(t)
	if p.CascadeCount() != 0 {
		t.Fatalf("count before plan = %d, want 0", p.CascadeCount())
	}
	if _, ok := p.CascadeAt(0); ok {
		t.Fatal("CascadeAt succeeded before any plan")
	}
	publishPlan(t, p, 1, defaultCamera())
	if p.CascadeCount() != 4 {
		t.Fatalf("count after plan = %d, want 4", p.CascadeCount())
	}
	if _, ok := p.CascadeAt(0); !ok {
		t.Fatal("CascadeAt(0) failed after plan")
	}
	if _, ok := p.CascadeAt(3); !ok {
		t.Fatal("CascadeAt(3) failed after plan")
	}
	if _, ok := p.CascadeAt(-1); ok {
		t.Fatal("CascadeAt(-1) succeeded")
	}
	if _, ok := p.CascadeAt(4); ok {
		t.Fatal("CascadeAt(4) succeeded")
	}
}

func TestTexelSnappedOrigins(t *testing.T) {
	p := configuredPlanner(t)
	plan := publishPlan(t, p, 1, defaultCamera())
	for i, cascade := range plan.Cascades {
		if cascade.TexelSize <= 0 {
			t.Fatalf("cascade %d texel size = %v, want positive", i, cascade.TexelSize)
		}
		for axis, value := range cascade.Origin {
			units := value / cascade.TexelSize
			if math.Abs(units-math.Round(units)) > 1e-9 {
				t.Fatalf("cascade %d origin axis %d = %v is not a texel multiple (texel %v)", i, axis, value, cascade.TexelSize)
			}
		}
	}
}

func TestBudgetLowerMergesAndRaisesLimited(t *testing.T) {
	p := configuredPlanner(t)
	publishPlan(t, p, 1, defaultCamera())
	if err := p.SetCascadeBudget(5); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("budget above max error = %v, want ErrInvalidBudget", err)
	}
	if err := p.SetCascadeBudget(2); err != nil {
		t.Fatalf("SetCascadeBudget(2) failed: %v", err)
	}
	camera := defaultCamera()
	plan := publishPlan(t, p, 2, camera)
	if len(plan.Cascades) != 2 {
		t.Fatalf("merged cascade count = %d, want 2", len(plan.Cascades))
	}
	if math.Abs(plan.Cascades[0].Near-camera.Near) > 1e-9 || math.Abs(plan.Cascades[1].Far-camera.Far) > 1e-9 {
		t.Fatalf("merged cascades do not cover camera range: %+v", plan.Cascades)
	}
	if _, ok := p.CascadeAt(2); ok {
		t.Fatal("CascadeAt(2) succeeded after merging to two cascades")
	}
}

func TestBudgetChangeAppliesToNextFrame(t *testing.T) {
	p := configuredPlanner(t)
	publishPlan(t, p, 1, defaultCamera())
	if err := p.SetCascadeBudget(2); err != nil {
		t.Fatalf("SetCascadeBudget(2) failed: %v", err)
	}
	if p.CascadeCount() != 4 {
		t.Fatalf("count after budget change = %d, want current plan of 4", p.CascadeCount())
	}
	if _, ok := p.CascadeAt(3); !ok {
		t.Fatal("current plan lost cascade 3 after budget change")
	}
	plan := publishPlan(t, p, 2, defaultCamera())
	if len(plan.Cascades) != 2 {
		t.Fatalf("next frame cascade count = %d, want 2", len(plan.Cascades))
	}
}

func TestSnapshotRestoreKeepsPlanAndFrame(t *testing.T) {
	p := configuredPlanner(t)
	original := publishPlan(t, p, 1, defaultCamera())
	state, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	q := newPlanner(t, 4)
	if err := q.Restore(state); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got, ok := q.CascadeAt(0)
	if !ok {
		t.Fatal("restored planner has no cascade 0")
	}
	if !reflect.DeepEqual(got, original.Cascades[0]) {
		t.Fatalf("restored cascade = %+v, want %+v", got, original.Cascades[0])
	}
	if err := q.BeginFrame(1, defaultCamera()); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame equal to snapshot error = %v, want ErrFrameOrder", err)
	}
	next := publishPlan(t, q, 2, defaultCamera())
	if len(next.Cascades) != 4 {
		t.Fatalf("cascades after restore = %d, want 4", len(next.Cascades))
	}
}

func TestRestoreRejectsUnknownVersion(t *testing.T) {
	p := configuredPlanner(t)
	if err := p.Restore(impl.PlannerState{Version: 99}); !errors.Is(err, impl.ErrSnapshotVersion) {
		t.Fatalf("unknown version error = %v, want ErrSnapshotVersion", err)
	}
}

func TestSameCameraProducesIdenticalGeometry(t *testing.T) {
	p := configuredPlanner(t)
	camera := defaultCamera()
	first := publishPlan(t, p, 1, camera)
	second := publishPlan(t, p, 2, camera)
	if len(first.Cascades) != len(second.Cascades) {
		t.Fatalf("cascade counts differ: %d and %d", len(first.Cascades), len(second.Cascades))
	}
	for i := range first.Cascades {
		if !reflect.DeepEqual(first.Cascades[i], second.Cascades[i]) {
			t.Fatalf("cascade %d differs between frames: %+v and %+v", i, first.Cascades[i], second.Cascades[i])
		}
	}
	if first.Frame == second.Frame {
		t.Fatalf("plan frames are equal: %d", first.Frame)
	}
}

func TestResetClearsPlanAndRestoresBudget(t *testing.T) {
	p := configuredPlanner(t)
	publishPlan(t, p, 1, defaultCamera())
	if err := p.SetCascadeBudget(2); err != nil {
		t.Fatalf("SetCascadeBudget(2) failed: %v", err)
	}
	p.Reset()
	if p.CascadeCount() != 0 {
		t.Fatalf("count after reset = %d, want 0", p.CascadeCount())
	}
	if _, ok := p.CascadeAt(0); ok {
		t.Fatal("CascadeAt(0) succeeded after reset")
	}
	plan := publishPlan(t, p, 2, defaultCamera())
	if len(plan.Cascades) != 4 {
		t.Fatalf("cascade count after reset = %d, want construction budget 4", len(plan.Cascades))
	}
}
