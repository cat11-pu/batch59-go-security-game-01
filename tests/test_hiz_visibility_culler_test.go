package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch59-go-game-render-07"
)

func filled(n int, value float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = value
	}
	return out
}

func TestBeginFrameRejectsWrongDepthCount(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, []float64{0.5}); !errors.Is(err, impl.ErrDepthCount) {
		t.Fatalf("err = %v, want ErrDepthCount", err)
	}
}

func TestBeginFrameBuildsLayers(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	depths := filled(16, 0.25)
	if err := c.BeginFrame(1, depths); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if got := c.LayerCount(); got != 3 {
		t.Fatalf("layer count = %d, want 3", got)
	}
	got, err := c.DepthAt(0, 0, 0)
	if err != nil {
		t.Fatalf("depth: %v", err)
	}
	if got != 0.25 {
		t.Fatalf("layer 0 depth = %v, want 0.25", got)
	}
}

func TestDepthAtLayerIsMaxOfChildren(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	depths := filled(16, 0.1)
	depths[5] = 0.75
	if err := c.BeginFrame(1, depths); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for _, probe := range []struct {
		layer, x, y int
	}{
		{0, 1, 1},
		{1, 0, 0},
		{2, 0, 0},
	} {
		got, err := c.DepthAt(probe.layer, probe.x, probe.y)
		if err != nil {
			t.Fatalf("depth at %+v: %v", probe, err)
		}
		if got != 0.75 {
			t.Fatalf("depth at %+v = %v, want 0.75", probe, got)
		}
	}
}

func TestLayerForSmallRectUsesFinestLayer(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	layer, tile, err := c.LayerFor(impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1})
	if err != nil {
		t.Fatalf("layer for: %v", err)
	}
	if layer != 0 {
		t.Fatalf("layer = %d, want 0", layer)
	}
	if tile != (impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}) {
		t.Fatalf("tile = %+v, want 0,0,1,1", tile)
	}
}

func TestLayerForLargeRectUsesCoarserLayer(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(16, 16, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, filled(256, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	layer, tile, err := c.LayerFor(impl.Rect{X0: 0, Y0: 0, X1: 15, Y1: 15})
	if err != nil {
		t.Fatalf("layer for: %v", err)
	}
	if layer != 3 {
		t.Fatalf("layer = %d, want 3", layer)
	}
	if tile != (impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}) {
		t.Fatalf("tile = %+v, want 0,0,1,1", tile)
	}
}

func TestOccludedWhenNearBeyondMaxDepth(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	got, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.6})
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if got != impl.VerdictOccluded {
		t.Fatalf("verdict = %v, want occluded", got)
	}
}

func TestVisibleWhenNearInFront(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	got, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.4})
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if got != impl.VerdictVisible {
		t.Fatalf("verdict = %v, want visible", got)
	}
}

func TestMultiTileQueryUsesMaxDepth(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	depths := filled(16, 0.1)
	depths[0] = 0.9
	if err := c.BeginFrame(1, depths); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	got, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 0}, NearDepth: 0.5})
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if got != impl.VerdictVisible {
		t.Fatalf("verdict = %v, want visible because covered max depth is 0.9", got)
	}
}

func TestBudgetExhaustionReturnsUndecided(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 1)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.4}); err != nil {
		t.Fatalf("first test: %v", err)
	}
	got, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 2, Y0: 2, X1: 3, Y1: 3}, NearDepth: 0.4})
	if err != nil {
		t.Fatalf("second test: %v", err)
	}
	if got != impl.VerdictUndecided {
		t.Fatalf("verdict = %v, want undecided", got)
	}
	if c.Stats().BudgetReject != 1 {
		t.Fatalf("budget rejects = %d, want 1", c.Stats().BudgetReject)
	}
}

func TestStalePyramidAfterTwoFrameAdvance(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(10, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if err := c.NextFrame(11); err != nil {
		t.Fatalf("next frame 11: %v", err)
	}
	if _, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.3}); err != nil {
		t.Fatalf("test at frame 11: %v", err)
	}
	if err := c.NextFrame(12); err != nil {
		t.Fatalf("next frame 12: %v", err)
	}
	if _, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.3}); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("err = %v, want ErrStalePyramid", err)
	}
}

func TestNextFrameRejectsSkippedFrame(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(10, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if err := c.NextFrame(12); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("err = %v, want ErrFrameOrder", err)
	}
}

func TestBeginFrameRejectsInvalidDepth(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	depths := filled(16, 0.5)
	depths[7] = 1.5
	if err := c.BeginFrame(1, depths); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("err = %v, want ErrInvalidDepth", err)
	}
	if _, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.3}); !errors.Is(err, impl.ErrNoPyramid) {
		t.Fatalf("test after rejected frame err = %v, want ErrNoPyramid", err)
	}
}

func TestInvalidateDropsPyramid(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	c.Invalidate()
	if _, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.3}); !errors.Is(err, impl.ErrNoPyramid) {
		t.Fatalf("err = %v, want ErrNoPyramid", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(5, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	probe := impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.6}
	want, err := c.Test(probe)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	blob, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	d, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct restored: %v", err)
	}
	if err := d.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if d.LayerCount() != c.LayerCount() {
		t.Fatalf("restored layers = %d, want %d", d.LayerCount(), c.LayerCount())
	}
	got, err := d.Test(probe)
	if err != nil {
		t.Fatalf("restored test: %v", err)
	}
	if got != want {
		t.Fatalf("restored verdict = %v, want %v", got, want)
	}
}

func TestStatsCountQueries(t *testing.T) {
	c, err := impl.NewHiZVisibilityCuller(4, 4, 2, 10)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	if err := c.BeginFrame(1, filled(16, 0.5)); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.6}); err != nil {
		t.Fatalf("occluded test: %v", err)
	}
	if _, err := c.Test(impl.Bounds{Rect: impl.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, NearDepth: 0.4}); err != nil {
		t.Fatalf("visible test: %v", err)
	}
	stats := c.Stats()
	if stats.Queries != 2 || stats.Occluded != 1 || stats.Visible != 1 {
		t.Fatalf("stats = %+v, want 2 queries, 1 occluded, 1 visible", stats)
	}
	if !reflect.DeepEqual(stats, c.Stats()) {
		t.Fatal("stats changed between reads")
	}
}
