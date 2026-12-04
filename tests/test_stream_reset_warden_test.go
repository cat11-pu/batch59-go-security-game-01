package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-net-13"
)

func newResetWarden() *impl.StreamResetWarden {
	return impl.NewStreamResetWarden(impl.ResetConfig{
		MaxConcurrentStreams: 3,
		MaxResetsPerWindow:   2,
		WindowTicks:          10,
		DrainGraceTicks:      5,
	})
}

func mustOpen(t *testing.T, w *impl.StreamResetWarden, id uint32) impl.StreamInfo {
	t.Helper()
	info, err := w.OpenStream(id)
	if err != nil {
		t.Fatalf("OpenStream(%d) failed: %v", id, err)
	}
	return info
}

func TestOpenStreamValidatesAndCounts(t *testing.T) {
	w := newResetWarden()
	info := mustOpen(t, w, 1)
	if info.StreamID != 1 || !info.Open || info.OpenedTick != 0 {
		t.Fatalf("stream info = %+v, want open stream 1 at tick 0", info)
	}
	mustOpen(t, w, 3)
	if got := w.ActiveCount(); got != 2 {
		t.Fatalf("active count = %d, want 2", got)
	}
	if _, err := w.OpenStream(0); !errors.Is(err, impl.ErrStreamIDOrder) {
		t.Fatalf("zero stream id error = %v, want ErrStreamIDOrder", err)
	}
	broken := impl.NewStreamResetWarden(impl.ResetConfig{})
	if _, err := broken.OpenStream(1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
}

func TestOpenStreamRejectsNonIncreasingIDs(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 3)
	if _, err := w.OpenStream(2); !errors.Is(err, impl.ErrStreamIDOrder) {
		t.Fatalf("decreasing id error = %v, want ErrStreamIDOrder", err)
	}
	if _, err := w.OpenStream(3); !errors.Is(err, impl.ErrStreamIDOrder) {
		t.Fatalf("reused id error = %v, want ErrStreamIDOrder", err)
	}
	mustOpen(t, w, 5)
	if got := w.ActiveCount(); got != 2 {
		t.Fatalf("active count after rejected ids = %d, want 2", got)
	}
}

func TestConcurrencyLimitAndRelease(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	mustOpen(t, w, 5)
	if _, err := w.OpenStream(7); !errors.Is(err, impl.ErrStreamLimit) {
		t.Fatalf("fourth stream error = %v, want ErrStreamLimit", err)
	}
	if err := w.CompleteStream(3); err != nil {
		t.Fatalf("CompleteStream(3) failed: %v", err)
	}
	mustOpen(t, w, 7)
	if got := w.ActiveCount(); got != 3 {
		t.Fatalf("active after reopen = %d, want 3", got)
	}
}

func TestLoweringLimitKeepsExisting(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	mustOpen(t, w, 5)
	if err := w.UpdateLimit(2); err != nil {
		t.Fatalf("UpdateLimit(2) failed: %v", err)
	}
	if got := w.ActiveCount(); got != 3 {
		t.Fatalf("active after lowering limit = %d, want existing 3 kept", got)
	}
	if _, err := w.OpenStream(7); !errors.Is(err, impl.ErrStreamLimit) {
		t.Fatalf("open above lowered limit error = %v, want ErrStreamLimit", err)
	}
	if err := w.CompleteStream(1); err != nil {
		t.Fatalf("complete 1 failed: %v", err)
	}
	if err := w.CompleteStream(3); err != nil {
		t.Fatalf("complete 3 failed: %v", err)
	}
	mustOpen(t, w, 7)
	if got := w.ActiveCount(); got != 2 {
		t.Fatalf("active after reopen under limit = %d, want 2", got)
	}
	if err := w.UpdateLimit(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero limit error = %v, want ErrInvalidRequest", err)
	}
}

func TestCompleteStreamStates(t *testing.T) {
	w := newResetWarden()
	if err := w.CompleteStream(9); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("unknown complete error = %v, want ErrUnknownStream", err)
	}
	mustOpen(t, w, 1)
	if err := w.CompleteStream(1); err != nil {
		t.Fatalf("first complete failed: %v", err)
	}
	if err := w.CompleteStream(1); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("second complete error = %v, want ErrStreamClosed", err)
	}
	if got := w.ActiveCount(); got != 0 {
		t.Fatalf("active after complete = %d, want 0", got)
	}
	if stats := w.Stats(); stats.TotalCompleted != 1 || stats.TotalResets != 0 {
		t.Fatalf("stats after complete = %+v, want one completion no reset", stats)
	}
}

func TestResetConsumesWindowBudget(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	mustOpen(t, w, 5)
	verdict, err := w.ResetStream(1)
	if err != nil {
		t.Fatalf("first reset failed: %v", err)
	}
	if verdict.WindowResets != 1 || verdict.BudgetRemaining != 1 || verdict.DrainTriggered {
		t.Fatalf("first verdict = %+v, want budget 1 remaining", verdict)
	}
	verdict, err = w.ResetStream(3)
	if err != nil {
		t.Fatalf("second reset failed: %v", err)
	}
	if verdict.WindowResets != 2 || verdict.BudgetRemaining != 0 || verdict.DrainTriggered {
		t.Fatalf("second verdict = %+v, want budget exhausted without drain", verdict)
	}
	verdict, err = w.ResetStream(5)
	if err != nil {
		t.Fatalf("third reset failed: %v", err)
	}
	if !verdict.DrainTriggered || verdict.WindowResets != 3 {
		t.Fatalf("third verdict = %+v, want drain trigger on third reset", verdict)
	}
	if drain := w.DrainInfo(); !drain.Draining || drain.EndsAtTick != 5 || drain.LastTriggerTick != 0 {
		t.Fatalf("drain info = %+v, want draining until tick 5", drain)
	}
	if stats := w.Stats(); stats.TotalResets != 3 || stats.DrainEpisodes != 1 {
		t.Fatalf("stats = %+v, want three resets one drain", stats)
	}
}

func TestDrainingBlocksOpenAndCountsResets(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	if _, err := w.ResetStream(1); err != nil {
		t.Fatalf("reset 1 failed: %v", err)
	}
	if _, err := w.ResetStream(3); err != nil {
		t.Fatalf("reset 3 failed: %v", err)
	}
	mustOpen(t, w, 5)
	mustOpen(t, w, 7)
	if _, err := w.ResetStream(5); err != nil {
		t.Fatalf("trigger reset failed: %v", err)
	}
	if _, err := w.OpenStream(9); !errors.Is(err, impl.ErrDraining) {
		t.Fatalf("open while draining error = %v, want ErrDraining", err)
	}
	verdict, err := w.ResetStream(7)
	if err != nil {
		t.Fatalf("reset while draining failed: %v", err)
	}
	if verdict.DrainTriggered {
		t.Fatal("reset while draining triggered a second drain")
	}
	if stats := w.Stats(); stats.DrainEpisodes != 1 || stats.TotalResets != 4 {
		t.Fatalf("stats while draining = %+v, want one drain and four resets", stats)
	}
}

func TestDrainEndsAfterGrace(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	if _, err := w.ResetStream(1); err != nil {
		t.Fatalf("reset 1 failed: %v", err)
	}
	mustOpen(t, w, 5)
	if _, err := w.ResetStream(3); err != nil {
		t.Fatalf("reset 3 failed: %v", err)
	}
	if _, err := w.ResetStream(5); err != nil {
		t.Fatalf("trigger reset failed: %v", err)
	}
	w.SetTick(4)
	if _, err := w.OpenStream(7); !errors.Is(err, impl.ErrDraining) {
		t.Fatalf("open at grace-1 error = %v, want ErrDraining", err)
	}
	w.SetTick(5)
	if drain := w.DrainInfo(); drain.Draining {
		t.Fatalf("drain state at grace end = %+v, want open", drain)
	}
	mustOpen(t, w, 7)
	if got := w.ActiveCount(); got != 1 {
		t.Fatalf("active after drain end = %d, want 1", got)
	}
}

func TestWindowBoundaryRefillsBudget(t *testing.T) {
	w := newResetWarden()
	w.SetTick(9)
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	mustOpen(t, w, 5)
	if _, err := w.ResetStream(1); err != nil {
		t.Fatalf("reset 1 failed: %v", err)
	}
	if _, err := w.ResetStream(3); err != nil {
		t.Fatalf("reset 3 failed: %v", err)
	}
	w.SetTick(10)
	verdict, err := w.ResetStream(5)
	if err != nil {
		t.Fatalf("reset 5 failed: %v", err)
	}
	if verdict.WindowResets != 1 || verdict.DrainTriggered {
		t.Fatalf("first verdict in new window = %+v, want fresh window count", verdict)
	}
	mustOpen(t, w, 7)
	mustOpen(t, w, 9)
	verdict, err = w.ResetStream(7)
	if err != nil {
		t.Fatalf("reset 7 failed: %v", err)
	}
	if verdict.WindowResets != 2 || verdict.DrainTriggered {
		t.Fatalf("second verdict in new window = %+v, want two resets no drain", verdict)
	}
	verdict, err = w.ResetStream(9)
	if err != nil {
		t.Fatalf("reset 9 failed: %v", err)
	}
	if !verdict.DrainTriggered || verdict.WindowResets != 3 {
		t.Fatalf("verdict = %+v, want drain after third reset in window", verdict)
	}
}

func TestResetUnknownAndClosedStreams(t *testing.T) {
	w := newResetWarden()
	if _, err := w.ResetStream(9); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("unknown reset error = %v, want ErrUnknownStream", err)
	}
	mustOpen(t, w, 1)
	if _, err := w.ResetStream(1); err != nil {
		t.Fatalf("first reset failed: %v", err)
	}
	if _, err := w.ResetStream(1); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("second reset error = %v, want ErrStreamClosed", err)
	}
	if stats := w.Stats(); stats.TotalResets != 1 || stats.WindowResets != 1 {
		t.Fatalf("stats = %+v, want one charged reset", stats)
	}
}

func TestConcurrentOpenRespectsLimit(t *testing.T) {
	w := impl.NewStreamResetWarden(impl.ResetConfig{
		MaxConcurrentStreams: 5,
		MaxResetsPerWindow:   2,
		WindowTicks:          10,
		DrainGraceTicks:      5,
	})
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := w.OpenStream(uint32(2*i + 1))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrStreamLimit):
		default:
			t.Fatalf("concurrent open error = %v, want nil or ErrStreamLimit", err)
		}
	}
	if accepted != 5 {
		t.Fatalf("accepted opens = %d, want exactly 5", accepted)
	}
	if got := w.ActiveCount(); got != 5 {
		t.Fatalf("active after race = %d, want 5", got)
	}
	if stats := w.Stats(); stats.PeakActive != 5 {
		t.Fatalf("peak active = %d, want 5", stats.PeakActive)
	}
}

func TestConcurrentResetSameStreamSingleWinner(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.ResetStream(1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrStreamClosed):
		default:
			t.Fatalf("concurrent reset error = %v, want nil or ErrStreamClosed", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted resets = %d, want exactly 1", accepted)
	}
	if stats := w.Stats(); stats.TotalResets != 1 {
		t.Fatalf("total resets = %d, want 1", stats.TotalResets)
	}
}

func TestConcurrentOverBudgetSingleDrainTrigger(t *testing.T) {
	w := impl.NewStreamResetWarden(impl.ResetConfig{
		MaxConcurrentStreams: 3,
		MaxResetsPerWindow:   1,
		WindowTicks:          10,
		DrainGraceTicks:      5,
	})
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	var wg sync.WaitGroup
	verdicts := make(chan impl.ResetVerdict, 2)
	errs := make(chan error, 2)
	for _, id := range []uint32{1, 3} {
		wg.Add(1)
		go func(id uint32) {
			defer wg.Done()
			verdict, err := w.ResetStream(id)
			verdicts <- verdict
			errs <- err
		}(id)
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent reset failed: %v", err)
		}
	}
	triggers := 0
	for verdict := range verdicts {
		if verdict.DrainTriggered {
			triggers++
		}
	}
	if triggers != 1 {
		t.Fatalf("drain triggers = %d, want exactly 1", triggers)
	}
	if stats := w.Stats(); stats.DrainEpisodes != 1 || stats.TotalResets != 2 {
		t.Fatalf("stats = %+v, want one drain and two resets", stats)
	}
}

func TestSnapshotRestorePreservesBudget(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	mustOpen(t, w, 3)
	if _, err := w.ResetStream(1); err != nil {
		t.Fatalf("reset failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResetWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ActiveCount(); got != 1 {
		t.Fatalf("restored active = %d, want 1", got)
	}
	if _, ok := restored.StreamInfo(3); !ok {
		t.Fatal("StreamInfo(3) after restore = missing, want open")
	}
	if _, ok := restored.StreamInfo(1); ok {
		t.Fatal("StreamInfo(1) after restore = found, want closed")
	}
	if _, err := restored.ResetStream(3); err != nil {
		t.Fatalf("reset 3 after restore failed: %v", err)
	}
	mustOpen(t, restored, 5)
	if _, err := restored.ResetStream(5); err != nil {
		t.Fatalf("reset 5 failed: %v", err)
	}
	if drain := restored.DrainInfo(); !drain.Draining {
		t.Fatalf("drain info = %+v, want drain after preserved window count", drain)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newResetWarden()
	mustOpen(t, w, 1)
	if _, err := w.Snapshot(); err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := w.ActiveCount(); got != 1 {
		t.Fatalf("active after bad restore = %d, want 1", got)
	}
	if stats := w.Stats(); stats.TotalOpened != 1 {
		t.Fatalf("stats after bad restore = %+v, want one opened stream", stats)
	}
}
