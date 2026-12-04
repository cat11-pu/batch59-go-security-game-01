package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch59-go-game-av-07"
)

func mustBridge(t *testing.T, inRate, outRate int) *impl.SampleRateBridge {
	t.Helper()
	b, err := impl.NewSampleRateBridge(inRate, outRate)
	if err != nil {
		t.Fatalf("construct %d -> %d: %v", inRate, outRate, err)
	}
	return b
}

func TestPushRejectsNonFiniteSample(t *testing.T) {
	b := mustBridge(t, 8000, 16000)
	if err := b.Push([]float64{math.NaN()}); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("err = %v, want ErrInvalidSample", err)
	}
}

func TestRatioReduced(t *testing.T) {
	b := mustBridge(t, 48000, 44100)
	num, den := b.Ratio()
	if num != 160 || den != 147 {
		t.Fatalf("ratio = %d/%d, want 160/147", num, den)
	}
}

func TestIdentityRatePassThrough(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.Push([]float64{1, 2, 3}); err != nil {
		t.Fatalf("push: %v", err)
	}
	got := b.Pull(10)
	if !reflect.DeepEqual(got, []float64{1, 2}) {
		t.Fatalf("pull = %v, want [1 2]", got)
	}
}

func TestUpsampleInterpolatesMidpoint(t *testing.T) {
	b := mustBridge(t, 8000, 16000)
	if err := b.Push([]float64{0, 10}); err != nil {
		t.Fatalf("push: %v", err)
	}
	got := b.Pull(10)
	if !reflect.DeepEqual(got, []float64{0, 5}) {
		t.Fatalf("pull = %v, want [0 5]", got)
	}
}

func TestDownsamplePreservesPhase(t *testing.T) {
	b := mustBridge(t, 16000, 8000)
	if err := b.Push([]float64{1, 2, 3, 4, 5}); err != nil {
		t.Fatalf("push: %v", err)
	}
	got := b.Pull(10)
	if !reflect.DeepEqual(got, []float64{1, 3}) {
		t.Fatalf("pull = %v, want [1 3]", got)
	}
}

func TestPullMaxKeepsPhase(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.Push([]float64{1, 2, 3, 4, 5, 6}); err != nil {
		t.Fatalf("push: %v", err)
	}
	if got := b.Pull(2); !reflect.DeepEqual(got, []float64{1, 2}) {
		t.Fatalf("first pull = %v, want [1 2]", got)
	}
	if got := b.Pull(2); !reflect.DeepEqual(got, []float64{3, 4}) {
		t.Fatalf("second pull = %v, want [3 4]", got)
	}
	if got := b.Available(); got != 1 {
		t.Fatalf("available = %d, want 1", got)
	}
}

func TestPullZeroDoesNotAdvance(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.Push([]float64{1, 2, 3}); err != nil {
		t.Fatalf("push: %v", err)
	}
	before := b.Available()
	if got := b.Pull(0); got != nil {
		t.Fatalf("pull zero = %v, want nil", got)
	}
	if got := b.Available(); got != before {
		t.Fatalf("available after zero pull = %d, want %d", got, before)
	}
}

func TestChunkInvariance(t *testing.T) {
	input := []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0}
	whole := mustBridge(t, 48000, 44100)
	if err := whole.Push(input); err != nil {
		t.Fatalf("whole push: %v", err)
	}
	split := mustBridge(t, 48000, 44100)
	if err := split.Push(input[:3]); err != nil {
		t.Fatalf("split push 1: %v", err)
	}
	if err := split.Push(input[3:]); err != nil {
		t.Fatalf("split push 2: %v", err)
	}
	gotWhole := whole.Pull(100)
	gotSplit := split.Pull(100)
	if !reflect.DeepEqual(gotWhole, gotSplit) {
		t.Fatalf("chunked output = %v, want %v", gotSplit, gotWhole)
	}
	if whole.Stats().Pushed != split.Stats().Pushed {
		t.Fatalf("pushed counts = %d and %d", whole.Stats().Pushed, split.Stats().Pushed)
	}
}

func TestAvailableMatchesPullCount(t *testing.T) {
	b := mustBridge(t, 48000, 44100)
	input := make([]float64, 20)
	for i := range input {
		input[i] = float64(i)
	}
	if err := b.Push(input); err != nil {
		t.Fatalf("push: %v", err)
	}
	available := b.Available()
	got := b.Pull(1000)
	if len(got) != available {
		t.Fatalf("pull emitted %d, available said %d", len(got), available)
	}
}

func TestFlushDrainsAndRejectsPush(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.Push([]float64{1, 2, 3}); err != nil {
		t.Fatalf("push: %v", err)
	}
	if got := b.Flush(); !reflect.DeepEqual(got, []float64{1, 2}) {
		t.Fatalf("flush = %v, want [1 2]", got)
	}
	if err := b.Push([]float64{4}); !errors.Is(err, impl.ErrFlushed) {
		t.Fatalf("push after flush err = %v, want ErrFlushed", err)
	}
}

func TestResetAllowsReuse(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.Push([]float64{1, 2, 3}); err != nil {
		t.Fatalf("push: %v", err)
	}
	b.Flush()
	if err := b.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := b.Push([]float64{5, 6}); err != nil {
		t.Fatalf("push after reset: %v", err)
	}
	if got := b.Pull(10); !reflect.DeepEqual(got, []float64{5}) {
		t.Fatalf("pull after reset = %v, want [5]", got)
	}
}

func TestSnapshotRestoreMidStream(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.Push([]float64{1, 2, 3}); err != nil {
		t.Fatalf("push: %v", err)
	}
	if got := b.Pull(1); !reflect.DeepEqual(got, []float64{1}) {
		t.Fatalf("first pull = %v, want [1]", got)
	}
	blob, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	c := mustBridge(t, 8000, 8000)
	if err := c.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	want := b.Pull(10)
	got := c.Pull(10)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored pull = %v, want %v", got, want)
	}
}

func TestSetMaxPullClamps(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.SetMaxPull(3); err != nil {
		t.Fatalf("set max pull: %v", err)
	}
	input := make([]float64, 10)
	for i := range input {
		input[i] = float64(i)
	}
	if err := b.Push(input); err != nil {
		t.Fatalf("push: %v", err)
	}
	if got := b.Pull(10); len(got) != 3 {
		t.Fatalf("pull length = %d, want 3", len(got))
	}
}

func TestStatsCountPushedAndEmitted(t *testing.T) {
	b := mustBridge(t, 8000, 8000)
	if err := b.Push([]float64{1, 2, 3, 4, 5}); err != nil {
		t.Fatalf("push: %v", err)
	}
	if got := b.Pull(2); len(got) != 2 {
		t.Fatalf("pull length = %d, want 2", len(got))
	}
	stats := b.Stats()
	if stats.Pushed != 5 || stats.Emitted != 2 || stats.Pulled != 1 {
		t.Fatalf("stats = %+v, want pushed 5 emitted 2 pulled 1", stats)
	}
}

func TestResetPreservesReducedRatio(t *testing.T) {
	b := mustBridge(t, 48000, 44100)
	if err := b.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	num, den := b.Ratio()
	if num != 160 || den != 147 {
		t.Fatalf("ratio after reset = %d/%d, want 160/147", num, den)
	}
}
