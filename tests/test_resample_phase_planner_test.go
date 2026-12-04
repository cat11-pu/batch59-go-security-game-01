package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-av-06"
)

func mustPlan(t *testing.T, p *impl.ResamplePhasePlanner, available int, seq int64, wantOut, wantConsumed, wantPhase int) impl.BlockPlan {
	t.Helper()
	bp, err := p.PlanBlock(available, seq)
	if err != nil {
		t.Fatalf("PlanBlock(%d,%d): %v", available, seq, err)
	}
	if bp.OutFrames != wantOut || bp.Consumed != wantConsumed {
		t.Fatalf("PlanBlock(%d,%d) = out %d consumed %d, want %d/%d",
			available, seq, bp.OutFrames, bp.Consumed, wantOut, wantConsumed)
	}
	phase, den := p.Phase()
	if den != p.Snapshot().DstRate && den != 0 {
		t.Fatalf("phase denominator = %d", den)
	}
	if wantPhase >= 0 && phase != wantPhase {
		t.Fatalf("phase = %d, want %d", phase, wantPhase)
	}
	return bp
}

func TestSameRateBlock(t *testing.T) {
	p := impl.NewResamplePhasePlanner(48000, 48000, 2, 4096)
	mustPlan(t, p, 1024, 0, 1024, 1024, 0)
	if got := p.Consumed(); got != 1024 {
		t.Fatalf("Consumed = %d, want 1024", got)
	}
	if got := p.Stats().Outputs; got != 1024 {
		t.Fatalf("Outputs = %d, want 1024", got)
	}
}

func TestDownsampleByTwo(t *testing.T) {
	p := impl.NewResamplePhasePlanner(48000, 24000, 2, 4096)
	mustPlan(t, p, 1024, 0, 512, 1024, 0)
}

func TestUpsampleByTwo(t *testing.T) {
	p := impl.NewResamplePhasePlanner(24000, 48000, 2, 4096)
	mustPlan(t, p, 512, 0, 1024, 512, 0)
}

func TestFortyFourOneToFortyEightExact(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 4096)
	mustPlan(t, p, 441, 0, 480, 441, 0)
}

func TestFortyEightToFortyFourOneExact(t *testing.T) {
	p := impl.NewResamplePhasePlanner(48000, 44100, 2, 4096)
	mustPlan(t, p, 480, 0, 441, 480, 0)
}

func TestFractionalPhaseCarry(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 4096)
	mustPlan(t, p, 1000, 0, 1089, 1000, 24900)
}

func TestPhaseCarriesAcrossBlocks(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 4096)
	mustPlan(t, p, 1000, 0, 1089, 1000, 24900)
	mustPlan(t, p, 1000, 1, 1088, 1000, 5700)
	if got := p.Consumed(); got != 2000 {
		t.Fatalf("Consumed = %d, want 2000", got)
	}
	if got := p.Stats().Outputs; got != 2177 {
		t.Fatalf("Outputs = %d, want 2177", got)
	}
}

func TestBlockBudgetRejected(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 100)
	_, err := p.PlanBlock(1000, 0)
	if !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("PlanBlock error = %v, want ErrBudget", err)
	}
	phase, _ := p.Phase()
	if phase != 0 || p.Consumed() != 0 {
		t.Fatalf("rejected block advanced state: phase=%d consumed=%d", phase, p.Consumed())
	}
	if got := p.Stats().Rejections; got != 1 {
		t.Fatalf("Rejections = %d, want 1", got)
	}
}

func TestBlockBudgetExactBoundary(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 1089)
	mustPlan(t, p, 1000, 0, 1089, 1000, 24900)
}

func TestBlockSequenceOrder(t *testing.T) {
	p := impl.NewResamplePhasePlanner(48000, 48000, 2, 4096)
	mustPlan(t, p, 1024, 7, 1024, 1024, 0)
	if _, err := p.PlanBlock(1024, 7); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("repeat seq error = %v, want ErrBlockOrder", err)
	}
	if _, err := p.PlanBlock(1024, 6); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("backward seq error = %v, want ErrBlockOrder", err)
	}
	if got := p.Consumed(); got != 1024 {
		t.Fatalf("Consumed = %d, want 1024", got)
	}
	mustPlan(t, p, 1024, 8, 1024, 1024, 0)
}

func TestRatioSwitchRequiresZeroPhase(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 4096)
	mustPlan(t, p, 1000, 0, 1089, 1000, 24900)
	if err := p.SetRatio(48000, 44100); !errors.Is(err, impl.ErrPhasePending) {
		t.Fatalf("SetRatio with pending phase error = %v, want ErrPhasePending", err)
	}
	phase, _ := p.Phase()
	if phase != 24900 {
		t.Fatalf("phase changed after rejected switch: %d", phase)
	}

	q := impl.NewResamplePhasePlanner(48000, 48000, 2, 4096)
	mustPlan(t, q, 1024, 0, 1024, 1024, 0)
	if err := q.SetRatio(48000, 24000); err != nil {
		t.Fatalf("SetRatio at zero phase: %v", err)
	}
	mustPlan(t, q, 1000, 1, 500, 1000, 0)
}

func TestRateAndChannelValidation(t *testing.T) {
	p := impl.NewResamplePhasePlanner(48000, 48000, 2, 4096)
	for _, rates := range [][2]int{{0, 48000}, {48000, 0}, {-1, 48000}} {
		if err := p.SetRatio(rates[0], rates[1]); !errors.Is(err, impl.ErrInvalidRate) {
			t.Fatalf("SetRatio(%d,%d) error = %v, want ErrInvalidRate", rates[0], rates[1], err)
		}
	}
	for _, n := range []int{0, 9} {
		if err := p.SetChannels(n); !errors.Is(err, impl.ErrInvalidChannels) {
			t.Fatalf("SetChannels(%d) error = %v, want ErrInvalidChannels", n, err)
		}
	}
	if err := p.SetChannels(6); err != nil {
		t.Fatalf("SetChannels(6): %v", err)
	}
	mustPlan(t, p, 100, 0, 100, 100, 0)
}

func TestDrainAndReset(t *testing.T) {
	p := impl.NewResamplePhasePlanner(48000, 48000, 2, 4096)
	mustPlan(t, p, 1024, 0, 1024, 1024, 0)
	if err := p.Drain(); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if p.State() != impl.StateDrained {
		t.Fatalf("State = %v, want StateDrained", p.State())
	}
	if _, err := p.PlanBlock(100, 1); !errors.Is(err, impl.ErrDrained) {
		t.Fatalf("PlanBlock after drain error = %v, want ErrDrained", err)
	}
	p.Reset()
	if p.State() != impl.StateRunning || p.Consumed() != 0 {
		t.Fatalf("Reset left state=%v consumed=%d", p.State(), p.Consumed())
	}
	phase, _ := p.Phase()
	if phase != 0 {
		t.Fatalf("phase after Reset = %d, want 0", phase)
	}
	mustPlan(t, p, 1024, 0, 1024, 1024, 0)
}

func TestSnapshotRestore(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 4096)
	mustPlan(t, p, 1000, 0, 1089, 1000, 24900)
	snap := p.Snapshot()
	if snap.PhaseNum != 24900 || snap.ConsumedTotal != 1000 || !snap.HasSeq {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	p.Reset()
	if err := p.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	phase, _ := p.Phase()
	if phase != 24900 || p.Consumed() != 1000 {
		t.Fatalf("restored phase=%d consumed=%d", phase, p.Consumed())
	}
	if got := p.Stats().Outputs; got != 1089 {
		t.Fatalf("restored Outputs = %d, want 1089", got)
	}
	bad := snap
	bad.DstRate = 0
	if err := p.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("invalid Restore error = %v, want ErrInvalidSnapshot", err)
	}
}

func TestZeroAvailableAdvancesSequence(t *testing.T) {
	p := impl.NewResamplePhasePlanner(44100, 48000, 2, 4096)
	bp, err := p.PlanBlock(0, 0)
	if err != nil {
		t.Fatalf("PlanBlock(0,0): %v", err)
	}
	if bp.OutFrames != 0 || bp.Consumed != 0 {
		t.Fatalf("zero block = %+v, want zero output", bp)
	}
	if got := p.Stats().Blocks; got != 1 {
		t.Fatalf("Blocks = %d, want 1", got)
	}
	mustPlan(t, p, 1000, 1, 1089, 1000, 24900)
}
