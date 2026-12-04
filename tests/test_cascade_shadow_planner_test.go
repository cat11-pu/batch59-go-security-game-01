package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch59-go-game-render-06"
)

func newTestPlanner() *impl.CascadeShadowPlanner {
	return impl.NewCascadeShadowPlanner(impl.Config{
		CascadeCount:     3,
		SplitLambda:      0.5,
		FadeRatio:        0.2,
		ShadowResolution: 1024,
	})
}

func testCamera() impl.Camera {
	return impl.Camera{Near: 0.1, Far: 100, FocusU: 0.37, FocusV: -1.23}
}

func TestPlanBasicCascades(t *testing.T) {
	p := newTestPlanner()
	plan, err := p.Plan(0, testCamera())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.Frame != 0 || len(plan.Cascades) != 3 {
		t.Fatalf("unexpected plan shape: %+v", plan)
	}
	if math.Abs(plan.Cascades[0].Start-0.1) > 1e-9 {
		t.Fatalf("first start = %v, want near plane", plan.Cascades[0].Start)
	}
	if math.Abs(plan.Cascades[2].End-100) > 1e-9 {
		t.Fatalf("last end = %v, want far plane", plan.Cascades[2].End)
	}
	for i := 1; i < len(plan.Cascades); i++ {
		if !(plan.Cascades[i].Start >= plan.Cascades[i-1].Start) {
			t.Fatalf("cascades not monotonic: %+v", plan.Cascades)
		}
		if !(plan.Cascades[i].End > plan.Cascades[i].Start) {
			t.Fatalf("cascade %d has empty range: %+v", i, plan.Cascades[i])
		}
	}
	if p.Stats().Plans != 1 {
		t.Fatalf("Plans = %d, want 1", p.Stats().Plans)
	}
}

func TestUniformSplitAtLambdaZero(t *testing.T) {
	p := impl.NewCascadeShadowPlanner(impl.Config{
		CascadeCount: 4, SplitLambda: 0, FadeRatio: 0.1, ShadowResolution: 1024,
	})
	plan, err := p.Plan(0, impl.Camera{Near: 1, Far: 101, FocusU: 0, FocusV: 0})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	first := plan.Cascades[0].End - plan.Cascades[0].Start
	for i := 1; i < len(plan.Cascades); i++ {
		width := plan.Cascades[i].End - plan.Cascades[i].Start
		if math.Abs(width-first) > 1e-9 {
			t.Fatalf("cascade %d width = %v, want uniform %v", i, width, first)
		}
	}
}

func TestLogSplitPullsFirstBoundaryCloser(t *testing.T) {
	p := impl.NewCascadeShadowPlanner(impl.Config{
		CascadeCount: 3, SplitLambda: 1, FadeRatio: 0.1, ShadowResolution: 1024,
	})
	plan, err := p.Plan(0, impl.Camera{Near: 0.1, Far: 200, FocusU: 0, FocusV: 0})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	uniformFirst := 0.1 + (200-0.1)/3
	if !(plan.Cascades[0].End < uniformFirst) {
		t.Fatalf("log first split = %v, want below uniform %v", plan.Cascades[0].End, uniformFirst)
	}
}

func TestInvalidCameraRejected(t *testing.T) {
	p := newTestPlanner()
	if _, err := p.Plan(0, impl.Camera{Near: 0, Far: 10}); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("zero near error = %v, want ErrInvalidCamera", err)
	}
	if _, err := p.Plan(1, impl.Camera{Near: 10, Far: 1}); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("inverted range error = %v, want ErrInvalidCamera", err)
	}
	if _, err := p.Plan(2, impl.Camera{Near: 0.1, Far: math.NaN()}); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("NaN far error = %v, want ErrInvalidCamera", err)
	}
	if _, ok := p.LastPlan(); ok {
		t.Fatal("no plan should be committed for invalid cameras")
	}
	if p.Stats().Rejected == 0 {
		t.Fatal("Rejected should count invalid cameras")
	}
}

func TestFrameOrder(t *testing.T) {
	p := newTestPlanner()
	if _, err := p.Plan(5, testCamera()); err != nil {
		t.Fatalf("Plan(5): %v", err)
	}
	if _, err := p.Plan(5, testCamera()); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := p.Plan(4, testCamera()); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
	plan, err := p.Plan(6, testCamera())
	if err != nil || plan.Frame != 6 {
		t.Fatalf("Plan(6) = %+v, %v", plan, err)
	}
}

func TestSetCascadeCount(t *testing.T) {
	p := newTestPlanner()
	if _, err := p.Plan(0, testCamera()); err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if err := p.SetCascadeCount(0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("count 0 error = %v, want ErrInvalidConfig", err)
	}
	if err := p.SetCascadeCount(5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("count 5 error = %v, want ErrInvalidConfig", err)
	}
	if err := p.SetCascadeCount(2); err != nil {
		t.Fatalf("SetCascadeCount(2): %v", err)
	}
	if _, ok := p.LastPlan(); ok {
		t.Fatal("old plan should be invalidated after cascade count change")
	}
	plan, err := p.Plan(1, testCamera())
	if err != nil || len(plan.Cascades) != 2 {
		t.Fatalf("new plan = %+v, %v", plan, err)
	}
}

func TestSplitLambdaValidation(t *testing.T) {
	p := newTestPlanner()
	if err := p.SetSplitLambda(-0.1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("lambda -0.1 error = %v, want ErrInvalidConfig", err)
	}
	if err := p.SetSplitLambda(1.1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("lambda 1.1 error = %v, want ErrInvalidConfig", err)
	}
	if err := p.SetSplitLambda(0.25); err != nil {
		t.Fatalf("SetSplitLambda(0.25): %v", err)
	}
}

func TestFadeRatioValidation(t *testing.T) {
	p := newTestPlanner()
	if err := p.SetFadeRatio(-0.1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("fade -0.1 error = %v, want ErrInvalidConfig", err)
	}
	if err := p.SetFadeRatio(0.6); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("fade 0.6 error = %v, want ErrInvalidConfig", err)
	}
	if err := p.SetFadeRatio(0.1); err != nil {
		t.Fatalf("SetFadeRatio(0.1): %v", err)
	}
}

func TestFadeWeight(t *testing.T) {
	p := newTestPlanner()
	plan, err := p.Plan(0, testCamera())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	c := plan.Cascades[0]
	if got := p.FadeWeight(0, (c.Start+c.FadeStart)/2); math.Abs(got-1) > 1e-9 {
		t.Fatalf("weight before fade = %v, want 1", got)
	}
	if got := p.FadeWeight(0, c.FadeStart); math.Abs(got-1) > 1e-9 {
		t.Fatalf("weight at fade start = %v, want 1", got)
	}
	if got := p.FadeWeight(0, (c.FadeStart+c.End)/2); !(got > 0 && got < 1) {
		t.Fatalf("weight inside fade = %v, want between 0 and 1", got)
	}
	if got := p.FadeWeight(0, c.End); got != 0 {
		t.Fatalf("weight at end = %v, want 0", got)
	}
	if got := p.FadeWeight(0, c.Start-0.001); got != 0 {
		t.Fatalf("weight before start = %v, want 0", got)
	}
	if got := p.FadeWeight(0, c.End+0.001); got != 0 {
		t.Fatalf("weight after end = %v, want 0", got)
	}
}

func TestCascadeAt(t *testing.T) {
	p := newTestPlanner()
	plan, err := p.Plan(0, testCamera())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	for i, c := range plan.Cascades {
		if got, ok := p.CascadeAt((c.Start + c.End) / 2); !ok || got != i {
			t.Fatalf("CascadeAt(mid %d) = %d,%v, want %d,true", i, got, ok, i)
		}
	}
	if _, ok := p.CascadeAt(0); ok {
		t.Fatal("depth below near plane should not resolve")
	}
	if _, ok := p.CascadeAt(1000); ok {
		t.Fatal("depth beyond far plane should not resolve")
	}
}

func TestTexelSnapGrid(t *testing.T) {
	p := newTestPlanner()
	plan, err := p.Plan(0, testCamera())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	for i, c := range plan.Cascades {
		if c.TexelWorld <= 0 {
			t.Fatalf("cascade %d texel = %v, want positive", i, c.TexelWorld)
		}
		for _, pair := range []struct {
			value float64
			focus float64
		}{
			{c.SnapU, testCamera().FocusU},
			{c.SnapV, testCamera().FocusV},
		} {
			q := pair.value / c.TexelWorld
			if math.Abs(q-math.Round(q)) > 1e-9 {
				t.Fatalf("cascade %d snap %v is not on a texel grid of %v", i, pair.value, c.TexelWorld)
			}
			if math.Abs(pair.value-pair.focus) > c.TexelWorld/2+1e-9 {
				t.Fatalf("cascade %d snap drifts more than half a texel", i)
			}
		}
	}
}

func TestTexelSnapStability(t *testing.T) {
	p := newTestPlanner()
	cam := impl.Camera{Near: 0.1, Far: 100}
	plan, err := p.Plan(0, cam)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	texel := plan.Cascades[0].TexelWorld
	if texel <= 0 {
		t.Fatalf("texel = %v, want positive", texel)
	}
	cam.FocusU += texel * 0.2
	plan2, err := p.Plan(1, cam)
	if err != nil {
		t.Fatalf("Plan small shift: %v", err)
	}
	if plan2.Cascades[0].SnapU != plan.Cascades[0].SnapU {
		t.Fatalf("small shift changed snap: %v -> %v", plan.Cascades[0].SnapU, plan2.Cascades[0].SnapU)
	}
	cam.FocusU = texel * 0.8
	plan3, err := p.Plan(2, cam)
	if err != nil {
		t.Fatalf("Plan large shift: %v", err)
	}
	if plan3.Cascades[0].SnapU == plan.Cascades[0].SnapU {
		t.Fatalf("large shift did not change snap: %v", plan3.Cascades[0].SnapU)
	}
	delta := (plan3.Cascades[0].SnapU - plan.Cascades[0].SnapU) / texel
	if math.Abs(delta-math.Round(delta)) > 1e-9 {
		t.Fatalf("snap jump = %v texels, want an integer", delta)
	}
}

func TestTexelGrowsPerCascade(t *testing.T) {
	p := newTestPlanner()
	plan, err := p.Plan(0, testCamera())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	for i := 1; i < len(plan.Cascades); i++ {
		if !(plan.Cascades[i].TexelWorld > plan.Cascades[i-1].TexelWorld) {
			t.Fatalf("cascade %d texel %v not larger than previous %v",
				i, plan.Cascades[i].TexelWorld, plan.Cascades[i-1].TexelWorld)
		}
	}
}

func TestFailedPlanKeepsPrevious(t *testing.T) {
	p := newTestPlanner()
	good, err := p.Plan(1, testCamera())
	if err != nil {
		t.Fatalf("Plan good: %v", err)
	}
	if _, err := p.Plan(2, impl.Camera{Near: -1, Far: 10}); !errors.Is(err, impl.ErrInvalidCamera) {
		t.Fatalf("bad camera error = %v, want ErrInvalidCamera", err)
	}
	last, ok := p.LastPlan()
	if !ok || last.Frame != good.Frame {
		t.Fatalf("LastPlan = %+v,%v, want frame %d", last, ok, good.Frame)
	}
}

func TestSnapshotRestore(t *testing.T) {
	p := newTestPlanner()
	plan, err := p.Plan(3, testCamera())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	snap := p.Snapshot()
	if !snap.HasPlan || snap.LastFrame != 3 || len(snap.Plan.Cascades) != len(plan.Cascades) {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	p.Reset()
	if _, ok := p.LastPlan(); ok {
		t.Fatal("Reset should clear the plan")
	}
	if err := p.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	last, ok := p.LastPlan()
	if !ok || last.Frame != 3 || len(last.Cascades) != len(plan.Cascades) {
		t.Fatalf("restored plan = %+v,%v", last, ok)
	}
	bad := snap
	bad.Plan.Cascades = nil
	if err := p.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("invalid Restore error = %v, want ErrInvalidSnapshot", err)
	}
}
