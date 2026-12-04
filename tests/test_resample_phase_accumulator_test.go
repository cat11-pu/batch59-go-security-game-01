package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch59-go-game-av-02"
)

func newAccumulator(t *testing.T, maxBlockOut int) *impl.ResamplePhaseAccumulator {
	t.Helper()
	a, err := impl.NewResamplePhaseAccumulator(maxBlockOut)
	if err != nil {
		t.Fatalf("NewResamplePhaseAccumulator(%d) failed: %v", maxBlockOut, err)
	}
	return a
}

func registerStream(t *testing.T, a *impl.ResamplePhaseAccumulator, id string, inRate, outRate, channels int) {
	t.Helper()
	if err := a.RegisterStream(id, inRate, outRate, channels); err != nil {
		t.Fatalf("RegisterStream(%q) failed: %v", id, err)
	}
}

func submitBlock(t *testing.T, a *impl.ResamplePhaseAccumulator, id string, seq uint64, inFrames int) impl.BlockResult {
	t.Helper()
	result, err := a.SubmitBlock(id, seq, inFrames)
	if err != nil {
		t.Fatalf("SubmitBlock(%q, %d, %d) failed: %v", id, seq, inFrames, err)
	}
	return result
}

func TestNewAccumulatorRejectsBudget(t *testing.T) {
	if _, err := impl.NewResamplePhaseAccumulator(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("budget 0 error = %v, want ErrInvalidBudget", err)
	}
	if _, err := impl.NewResamplePhaseAccumulator(65537); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("budget 65537 error = %v, want ErrInvalidBudget", err)
	}
}

func TestRegisterStreamRejectsInvalidParams(t *testing.T) {
	a := newAccumulator(t, 4096)
	cases := []struct {
		id       string
		inRate   int
		outRate  int
		channels int
	}{
		{"", 48000, 44100, 2},
		{"s1", 7999, 44100, 2},
		{"s1", 48000, 192001, 2},
		{"s1", 48000, 44100, 0},
		{"s1", 48000, 44100, 9},
	}
	for i, tc := range cases {
		if err := a.RegisterStream(tc.id, tc.inRate, tc.outRate, tc.channels); !errors.Is(err, impl.ErrInvalidStream) {
			t.Fatalf("case %d error = %v, want ErrInvalidStream", i, err)
		}
	}
}

func TestRegisterStreamRejectsDuplicate(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 44100, 2)
	if err := a.RegisterStream("s1", 48000, 48000, 2); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("duplicate register error = %v, want ErrStreamExists", err)
	}
}

func TestFirstBlockCarriesPhaseRemainder(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 44100, 2)
	result := submitBlock(t, a, "s1", 1, 1024)
	if result.OutputFrames != 940 {
		t.Fatalf("output frames = %d, want 940", result.OutputFrames)
	}
	if result.Residual != 38400 {
		t.Fatalf("residual = %d, want 38400", result.Residual)
	}
	if result.TotalOutput != 940 {
		t.Fatalf("total output = %d, want 940", result.TotalOutput)
	}
	if result.InputFrames != 1024 || result.BlockSeq != 1 {
		t.Fatalf("block echo = %+v, want input 1024 at seq 1", result)
	}
}

func TestSecondBlockUsesCarriedRemainder(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 44100, 2)
	submitBlock(t, a, "s1", 1, 1024)
	second := submitBlock(t, a, "s1", 2, 1024)
	if second.OutputFrames != 941 {
		t.Fatalf("second block output = %d, want 941", second.OutputFrames)
	}
	if second.Residual != 28800 {
		t.Fatalf("second residual = %d, want 28800", second.Residual)
	}
	if second.TotalOutput != 1881 {
		t.Fatalf("second total = %d, want 1881", second.TotalOutput)
	}
}

func TestRepeatedBlockReturnsFirstResult(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 44100, 2)
	first := submitBlock(t, a, "s1", 1, 1024)
	repeated := submitBlock(t, a, "s1", 1, 1024)
	if !reflect.DeepEqual(first, repeated) {
		t.Fatalf("repeated result = %+v, want first result %+v", repeated, first)
	}
	if repeated.TotalOutput != 940 {
		t.Fatalf("total after repeated block = %d, want 940", repeated.TotalOutput)
	}
	next := submitBlock(t, a, "s1", 2, 1024)
	if next.TotalOutput != 1881 {
		t.Fatalf("total after next block = %d, want 1881", next.TotalOutput)
	}
}

func TestChangedRepeatedBlockConflicts(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 44100, 2)
	submitBlock(t, a, "s1", 1, 1024)
	if _, err := a.SubmitBlock("s1", 1, 512); !errors.Is(err, impl.ErrBlockConflict) {
		t.Fatalf("conflicting repeat error = %v, want ErrBlockConflict", err)
	}
}

func TestBlockSequenceMustBeContiguous(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 48000, 2)
	if _, err := a.SubmitBlock("s1", 0, 1000); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("seq 0 error = %v, want ErrBlockOrder", err)
	}
	submitBlock(t, a, "s1", 1, 1000)
	if _, err := a.SubmitBlock("s1", 3, 1000); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("skipped seq error = %v, want ErrBlockOrder", err)
	}
}

func TestBudgetExceededLeavesStateUnchanged(t *testing.T) {
	a := newAccumulator(t, 1000)
	registerStream(t, a, "s1", 24000, 48000, 2)
	if _, err := a.SubmitBlock("s1", 1, 600); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("over budget error = %v, want ErrBudgetExceeded", err)
	}
	state, ok := a.StreamState("s1")
	if !ok {
		t.Fatal("StreamState failed after rejected block")
	}
	if state.LastSeq != 0 || state.Residual != 0 || state.TotalOutput != 0 {
		t.Fatalf("state changed by rejected block: %+v", state)
	}
	result := submitBlock(t, a, "s1", 1, 400)
	if result.OutputFrames != 800 || result.TotalOutput != 800 {
		t.Fatalf("accepted block = %+v, want 800 output and total", result)
	}
}

func TestRateSwitchAppliesAtBlockBoundary(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 48000, 2)
	submitBlock(t, a, "s1", 1, 1000)
	if err := a.SwitchOutputRate("s1", 24000, 2); err != nil {
		t.Fatalf("SwitchOutputRate failed: %v", err)
	}
	result := submitBlock(t, a, "s1", 2, 1000)
	if result.OutputFrames != 500 {
		t.Fatalf("switched block output = %d, want 500", result.OutputFrames)
	}
	state, ok := a.StreamState("s1")
	if !ok || state.OutRate != 24000 || state.TotalOutput != 1500 {
		t.Fatalf("state after switch = %+v, want out rate 24000 and total 1500", state)
	}
}

func TestRateSwitchRejectsLateAndEarly(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 48000, 2)
	submitBlock(t, a, "s1", 1, 1000)
	if err := a.SwitchOutputRate("s1", 24000, 1); !errors.Is(err, impl.ErrSwitchLate) {
		t.Fatalf("late switch error = %v, want ErrSwitchLate", err)
	}
	if err := a.SwitchOutputRate("s1", 24000, 3); !errors.Is(err, impl.ErrSwitchEarly) {
		t.Fatalf("early switch error = %v, want ErrSwitchEarly", err)
	}
	if err := a.SwitchOutputRate("s1", 24000, 2); err != nil {
		t.Fatalf("valid switch failed: %v", err)
	}
}

func TestPendingSwitchBlocksSecondSwitchAndFinish(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 48000, 2)
	submitBlock(t, a, "s1", 1, 1000)
	if err := a.SwitchOutputRate("s1", 24000, 2); err != nil {
		t.Fatalf("first switch failed: %v", err)
	}
	if err := a.SwitchOutputRate("s1", 12000, 2); !errors.Is(err, impl.ErrSwitchPending) {
		t.Fatalf("second switch error = %v, want ErrSwitchPending", err)
	}
	if _, err := a.FinishStream("s1"); !errors.Is(err, impl.ErrSwitchPending) {
		t.Fatalf("finish with pending switch error = %v, want ErrSwitchPending", err)
	}
}

func TestFinishAddsTailAndClosesStream(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 44100, 2)
	submitBlock(t, a, "s1", 1, 1024)
	tail, err := a.FinishStream("s1")
	if err != nil {
		t.Fatalf("FinishStream failed: %v", err)
	}
	if tail.TailFrames != 1 || tail.TotalOutput != 941 {
		t.Fatalf("tail = %+v, want 1 tail frame and total 941", tail)
	}
	if _, err := a.FinishStream("s1"); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("second finish error = %v, want ErrStreamClosed", err)
	}
	if _, err := a.SubmitBlock("s1", 2, 1024); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("submit after finish error = %v, want ErrStreamClosed", err)
	}
}

func TestSnapshotRestoreContinuesPhase(t *testing.T) {
	a := newAccumulator(t, 4096)
	registerStream(t, a, "s1", 48000, 44100, 2)
	first := submitBlock(t, a, "s1", 1, 1024)
	snapshot, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	b := newAccumulator(t, 4096)
	if err := b.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	replayed := submitBlock(t, b, "s1", 1, 1024)
	if !reflect.DeepEqual(replayed, first) {
		t.Fatalf("replayed block = %+v, want %+v", replayed, first)
	}
	second := submitBlock(t, b, "s1", 2, 1024)
	if second.OutputFrames != 941 || second.TotalOutput != 1881 {
		t.Fatalf("second block after restore = %+v, want 941 output and total 1881", second)
	}
}

func TestStatsCountsAcceptedRejectedAndTailFrames(t *testing.T) {
	a := newAccumulator(t, 1000)
	registerStream(t, a, "s1", 24000, 48000, 1)
	if _, err := a.SubmitBlock("s1", 1, 600); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("over budget error = %v, want ErrBudgetExceeded", err)
	}
	submitBlock(t, a, "s1", 1, 400)
	if _, err := a.FinishStream("s1"); err != nil {
		t.Fatalf("FinishStream failed: %v", err)
	}
	stats := a.Stats()
	if stats.Streams != 1 || stats.Blocks != 1 || stats.OutputFrames != 800 || stats.Rejected != 1 || stats.TailFrames != 0 {
		t.Fatalf("stats = %+v, want streams 1, blocks 1, output 800, rejected 1, tails 0", stats)
	}
}
