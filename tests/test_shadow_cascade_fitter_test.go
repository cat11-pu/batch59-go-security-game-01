package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch59-go-game-render-04"
)

func renderMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func renderFitter(t *testing.T) *impl.ShadowCascadeFitter {
	t.Helper()
	f := impl.NewShadowCascadeFitter(impl.Config{
		Resolution:  1024,
		MaxCascades: 4,
		TexelBudget: 100000000,
		Stabilize:   true,
	})
	renderMust(t, f.Configure([]float64{0.25, 0.5, 1.0}))
	return f
}

func renderView() impl.CameraView {
	return impl.CameraView{
		Position: impl.Vector3{X: 0, Y: 3, Z: -5},
		Forward:  impl.Vector3{X: 0, Y: 0, Z: 1},
		Up:       impl.Vector3{X: 0, Y: 1, Z: 0},
		Right:    impl.Vector3{X: 1, Y: 0, Z: 0},
		Near:     0,
		Far:      100,
	}
}

func renderLight() impl.Vector3 {
	return impl.Vector3{X: -0.3, Y: -1, Z: -0.2}
}

func near(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestShadowConfigureValid(t *testing.T) {
	f := renderFitter(t)
	if f.CascadeCount() != 3 {
		t.Fatalf("cascades = %d, want 3", f.CascadeCount())
	}
}

func TestShadowConfigureNonIncreasing(t *testing.T) {
	f := impl.NewShadowCascadeFitter(impl.Config{Resolution: 1024, MaxCascades: 4, TexelBudget: 100000000})
	err := f.Configure([]float64{0.5, 0.5, 1.0})
	if !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("err = %v, want invalid", err)
	}
}

func TestShadowConfigureLastNotOne(t *testing.T) {
	f := impl.NewShadowCascadeFitter(impl.Config{Resolution: 1024, MaxCascades: 4, TexelBudget: 100000000})
	err := f.Configure([]float64{0.3, 0.6})
	if !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("err = %v, want invalid", err)
	}
}

func TestShadowConfigureBadResolution(t *testing.T) {
	f := impl.NewShadowCascadeFitter(impl.Config{Resolution: 1000, MaxCascades: 4, TexelBudget: 100000000})
	err := f.Configure([]float64{0.5, 1.0})
	if !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("err = %v, want invalid", err)
	}
}

func TestShadowConfigureBudget(t *testing.T) {
	f := impl.NewShadowCascadeFitter(impl.Config{Resolution: 1024, MaxCascades: 4, TexelBudget: 1000})
	err := f.Configure([]float64{0.25, 0.5, 1.0})
	if !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("err = %v, want limit", err)
	}
}

func TestShadowBeginFrameStrict(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(2))
	err := f.BeginFrame(2)
	if !errors.Is(err, impl.ErrFrame) {
		t.Fatalf("err = %v, want frame error", err)
	}
}

func TestShadowFitBeforeFrame(t *testing.T) {
	f := renderFitter(t)
	_, err := f.Fit(renderView(), renderLight())
	if !errors.Is(err, impl.ErrFrame) {
		t.Fatalf("err = %v, want frame error", err)
	}
}

func TestShadowFitCascadeRanges(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(1))
	plan, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	if len(plan.Cascades) != 3 {
		t.Fatalf("cascades = %d, want 3", len(plan.Cascades))
	}
	if !near(plan.Cascades[0].Near, 0) {
		t.Fatalf("first near = %v, want 0", plan.Cascades[0].Near)
	}
	if !near(plan.Cascades[2].Far, 100) {
		t.Fatalf("last far = %v, want 100", plan.Cascades[2].Far)
	}
	for i := 1; i < len(plan.Cascades); i++ {
		if !near(plan.Cascades[i].Near, plan.Cascades[i-1].Far) {
			t.Fatalf("cascade %d near does not meet previous far", i)
		}
		if plan.Cascades[i].Far <= plan.Cascades[i].Near {
			t.Fatalf("cascade %d has reversed range", i)
		}
	}
}

func TestShadowFramePlanLocked(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(1))
	first, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	second, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("same-frame plans differ: %#v vs %#v", first, second)
	}
}

func TestShadowSelectBoundaries(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(1))
	_, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	cases := []struct {
		depth float64
		want  int
	}{
		{25, 0},
		{25.1, 1},
		{50, 1},
		{50.1, 2},
	}
	for _, c := range cases {
		got, err := f.Select(c.depth)
		renderMust(t, err)
		if got != c.want {
			t.Fatalf("Select(%v) = %d, want %d", c.depth, got, c.want)
		}
	}
}

func TestShadowSelectBeyondFar(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(1))
	_, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	got, err := f.Select(150)
	renderMust(t, err)
	if got != 2 {
		t.Fatalf("Select(150) = %d, want 2", got)
	}
}

func TestShadowSelectInvalidDepth(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(1))
	_, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	if _, err := f.Select(0); !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("Select(0) err = %v, want invalid", err)
	}
	if _, err := f.Select(-1); !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("Select(-1) err = %v, want invalid", err)
	}
}

func TestShadowSnapshotRestore(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(7))
	plan, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	state, err := f.Snapshot()
	renderMust(t, err)

	restored := impl.NewShadowCascadeFitter(impl.Config{Resolution: 1024, MaxCascades: 4, TexelBudget: 100000000})
	renderMust(t, restored.Restore(state))
	if restored.Stats().Frames != 1 || restored.Stats().Fits != 1 {
		t.Fatalf("stats after restore = %#v", restored.Stats())
	}
	got, err := restored.CascadeBounds(0)
	renderMust(t, err)
	if !near(got.Min.X, plan.Cascades[0].Bounds.Min.X) {
		t.Fatalf("restored bounds differ: %#v vs %#v", got, plan.Cascades[0].Bounds)
	}
}

func TestShadowReset(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(3))
	_, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	f.Reset()
	if f.Stats().Frames != 0 || f.Stats().Fits != 0 {
		t.Fatalf("stats after reset = %#v", f.Stats())
	}
	if _, err := f.Fit(renderView(), renderLight()); !errors.Is(err, impl.ErrFrame) {
		t.Fatalf("fit after reset err = %v, want frame error", err)
	}
	if f.CascadeCount() != 3 {
		t.Fatalf("cascades after reset = %d, want 3", f.CascadeCount())
	}
}

func TestShadowStats(t *testing.T) {
	f := renderFitter(t)
	renderMust(t, f.BeginFrame(1))
	_, err := f.Fit(renderView(), renderLight())
	renderMust(t, err)
	renderMust(t, f.BeginFrame(2))
	_, err = f.Fit(renderView(), renderLight())
	renderMust(t, err)
	stats := f.Stats()
	if stats.Frames != 2 || stats.Fits != 2 || stats.Cascades != 6 {
		t.Fatalf("stats = %#v", stats)
	}
}
