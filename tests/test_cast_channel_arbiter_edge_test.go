package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-11"
)

func registerEdgeCast(t *testing.T, a *impl.CastChannelArbiter, spec impl.CastSpec) {
	t.Helper()
	if err := a.RegisterAbility(spec); err != nil {
		t.Fatalf("RegisterAbility(%+v) failed: %v", spec, err)
	}
}

func TestAdvanceTickFillsSkippedChannelSegmentsWithSnapshotPower(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerEdgeCast(t, a, impl.CastSpec{
		Ability:         "beam",
		WindupTicks:     2,
		ChannelTicks:    3,
		ChannelInterval: 2,
		Interruptible:   true,
	})
	if err := a.SetPower(1, 10); err != nil {
		t.Fatalf("SetPower failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "beam", 1); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if err := a.SetPower(1, 99); err != nil {
		t.Fatalf("SetPower during cast failed: %v", err)
	}

	events, err := a.AdvanceTick(7)
	if err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("events = %+v, want three channels and one completion", events)
	}
	if events[0].Kind != "channel" || events[0].Tick != 3 || events[0].Amount != 10 ||
		events[1].Kind != "channel" || events[1].Tick != 5 || events[1].Amount != 10 ||
		events[2].Kind != "channel" || events[2].Tick != 7 || events[2].Amount != 10 ||
		events[3].Kind != "completed" || events[3].Tick != 7 {
		t.Fatalf("events = %+v, want ordered channel events at 3/5/7 then completion", events)
	}
	stats, err := a.Stats()
	if err != nil || stats.ChannelTicks != 3 || stats.Completed != 1 {
		t.Fatalf("Stats = %+v, %v; want 3 channel ticks and 1 completion", stats, err)
	}
}

func TestSnapshotRestoreKeepsCooldownAndIsAtomicOnFailure(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerEdgeCast(t, a, impl.CastSpec{
		Ability:       "bolt",
		WindupTicks:   1,
		CooldownTicks: 5,
		Interruptible: true,
	})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if _, err := a.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	snapshot, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if _, err := a.BeginCast(2, 50, "bolt", 10); err != nil {
		t.Fatalf("BeginCast after cooldown failed: %v", err)
	}

	if err := a.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 5); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("BeginCast at tick 5 error = %v, want ErrCooldown", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 6); err != nil {
		t.Fatalf("BeginCast at tick 6 failed: %v", err)
	}

	before, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	bad := before
	bad.Resource = map[int]int64{1: -1}
	if err := a.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	after, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after failed restore failed: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed Restore changed state: before=%+v after=%+v", before, after)
	}
}

func TestConcurrentBeginAllowsExactlyOneTransition(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerEdgeCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 5, Interruptible: true})

	const workers = 32
	var wg sync.WaitGroup
	wg.Add(workers)
	start := make(chan struct{})
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			_, err := a.BeginCast(1, 50, "bolt", 0)
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrCastActive):
		default:
			t.Fatalf("BeginCast unexpected error = %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful BeginCast calls = %d, want 1", successes)
	}
}

func TestConcurrentInterruptAndAdvanceSettleOnce(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerEdgeCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 5, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	start := make(chan struct{})
	var interruptErr, advanceErr error
	var advanceEvents []impl.CastEvent
	go func() {
		defer wg.Done()
		<-start
		_, interruptErr = a.Interrupt(1, 1, 5)
	}()
	go func() {
		defer wg.Done()
		<-start
		advanceEvents, advanceErr = a.AdvanceTick(5)
	}()
	close(start)
	wg.Wait()

	if interruptErr != nil && !errors.Is(interruptErr, impl.ErrNoCast) {
		t.Fatalf("Interrupt unexpected error = %v", interruptErr)
	}
	if advanceErr != nil {
		t.Fatalf("AdvanceTick error = %v", advanceErr)
	}
	if len(advanceEvents) > 1 || (len(advanceEvents) == 1 && advanceEvents[0].Kind != "completed") {
		t.Fatalf("AdvanceTick events = %+v, want at most one completion", advanceEvents)
	}
	stats, err := a.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Interrupted+stats.Completed != 1 {
		t.Fatalf("Stats = %+v, want exactly one interrupted/completed outcome", stats)
	}
}
