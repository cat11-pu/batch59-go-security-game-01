package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-dev-11"
)

func registerCast(t *testing.T, a *impl.CastChannelArbiter, spec impl.CastSpec) {
	t.Helper()
	if err := a.RegisterAbility(spec); err != nil {
		t.Fatalf("RegisterAbility(%+v) failed: %v", spec, err)
	}
}

func TestRegisterAbilityValidatesAndRejectsDuplicates(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	if err := a.RegisterAbility(impl.CastSpec{Ability: "", WindupTicks: 1}); !errors.Is(err, impl.ErrInvalidAbility) {
		t.Fatalf("empty ability error = %v, want ErrInvalidAbility", err)
	}
	if err := a.RegisterAbility(impl.CastSpec{Ability: "bolt", WindupTicks: 1, ChannelTicks: 2, ChannelInterval: 0}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("bad channel spec error = %v, want ErrInvalidSpec", err)
	}
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 1, Interruptible: true})
	if err := a.RegisterAbility(impl.CastSpec{Ability: "bolt", WindupTicks: 2}); !errors.Is(err, impl.ErrAbilityExists) {
		t.Fatalf("duplicate ability error = %v, want ErrAbilityExists", err)
	}
}

func TestBeginCastChecksAbilityAndTarget(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 1, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "missing", 0); !errors.Is(err, impl.ErrUnknownAbility) {
		t.Fatalf("unknown ability error = %v, want ErrUnknownAbility", err)
	}
	if err := a.SetTargetAlive(50, false); err != nil {
		t.Fatalf("SetTargetAlive failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 0); !errors.Is(err, impl.ErrTargetDead) {
		t.Fatalf("dead target error = %v, want ErrTargetDead", err)
	}
	if err := a.SetTargetAlive(50, true); err != nil {
		t.Fatalf("SetTargetAlive failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
}

func TestBeginCastDeductsResourceAndRejectsShortfall(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 1, Cost: 4, Interruptible: true})
	if err := a.SetResource(1, 3); err != nil {
		t.Fatalf("SetResource failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 0); !errors.Is(err, impl.ErrNotEnoughResource) {
		t.Fatalf("short resource error = %v, want ErrNotEnoughResource", err)
	}
	if err := a.SetResource(1, 10); err != nil {
		t.Fatalf("SetResource failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if got, err := a.ResourceOf(1); err != nil || got != 6 {
		t.Fatalf("ResourceOf(1) = %d, %v; want 6, nil", got, err)
	}
}

func TestBeginCastRejectsActiveCastAndCooldown(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 1, CooldownTicks: 5, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if _, err := a.BeginCast(1, 51, "bolt", 0); !errors.Is(err, impl.ErrCastActive) {
		t.Fatalf("second BeginCast error = %v, want ErrCastActive", err)
	}
	if _, err := a.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 3); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("cooldown BeginCast error = %v, want ErrCooldown", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 6); err != nil {
		t.Fatalf("BeginCast after cooldown failed: %v", err)
	}
}

func TestWindupCompletesAtExactTick(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 2, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	events, err := a.AdvanceTick(1)
	if err != nil {
		t.Fatalf("AdvanceTick(1) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("AdvanceTick(1) events = %v, want none", events)
	}
	events, err = a.AdvanceTick(2)
	if err != nil {
		t.Fatalf("AdvanceTick(2) failed: %v", err)
	}
	if len(events) != 1 || events[0].Kind != "completed" || events[0].Caster != 1 {
		t.Fatalf("AdvanceTick(2) events = %+v, want one completed event", events)
	}
	if _, err := a.StateOf(1); !errors.Is(err, impl.ErrNoCast) {
		t.Fatalf("StateOf after completion error = %v, want ErrNoCast", err)
	}
}

func TestChannelTicksFireAtIntervalAndComplete(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "beam", WindupTicks: 2, ChannelTicks: 3, ChannelInterval: 2, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "beam", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	events, err := a.AdvanceTick(2)
	if err != nil {
		t.Fatalf("AdvanceTick(2) failed: %v", err)
	}
	if len(events) != 1 || events[0].Kind != "channel" {
		t.Fatalf("AdvanceTick(2) events = %+v, want one channel event", events)
	}
	state, err := a.StateOf(1)
	if err != nil || state.ChannelDone != 1 {
		t.Fatalf("StateOf = %+v, %v; want ChannelDone 1", state, err)
	}
	if _, err := a.AdvanceTick(4); err != nil {
		t.Fatalf("AdvanceTick(4) failed: %v", err)
	}
	events, err = a.AdvanceTick(6)
	if err != nil {
		t.Fatalf("AdvanceTick(6) failed: %v", err)
	}
	if len(events) != 2 || events[0].Kind != "channel" || events[1].Kind != "completed" {
		t.Fatalf("AdvanceTick(6) events = %+v, want channel then completed", events)
	}
}

func TestInterruptStopsInterruptibleWindup(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 5, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	event, err := a.Interrupt(1, 1, 2)
	if err != nil {
		t.Fatalf("Interrupt failed: %v", err)
	}
	if event.Kind != "interrupted" || event.Caster != 1 {
		t.Fatalf("Interrupt event = %+v, want interrupted", event)
	}
	if _, err := a.StateOf(1); !errors.Is(err, impl.ErrNoCast) {
		t.Fatalf("StateOf after interrupt error = %v, want ErrNoCast", err)
	}
	events, err := a.AdvanceTick(5)
	if err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events after interrupt = %+v, want none", events)
	}
	if _, err := a.Interrupt(1, 1, 6); !errors.Is(err, impl.ErrNoCast) {
		t.Fatalf("Interrupt without cast error = %v, want ErrNoCast", err)
	}
}

func TestNonInterruptibleCastResistsInterrupt(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "steady", WindupTicks: 5, Interruptible: false})
	if _, err := a.BeginCast(1, 50, "steady", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	event, err := a.Interrupt(1, 5, 1)
	if err != nil {
		t.Fatalf("Interrupt failed: %v", err)
	}
	if event.Kind != "resisted" {
		t.Fatalf("Interrupt event = %+v, want resisted", event)
	}
	state, err := a.StateOf(1)
	if err != nil || state.Phase != "winding" {
		t.Fatalf("StateOf = %+v, %v; want winding", state, err)
	}
	events, err := a.AdvanceTick(5)
	if err != nil || len(events) != 1 || events[0].Kind != "completed" {
		t.Fatalf("AdvanceTick(5) = %+v, %v; want completed", events, err)
	}
}

func TestMovementInterruptsInterruptibleCast(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 5, Interruptible: true})
	registerCast(t, a, impl.CastSpec{Ability: "steady", WindupTicks: 5, Interruptible: false})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if err := a.NotifyMove(1, 3, 1); err != nil {
		t.Fatalf("NotifyMove failed: %v", err)
	}
	if _, err := a.StateOf(1); !errors.Is(err, impl.ErrNoCast) {
		t.Fatalf("StateOf after move error = %v, want ErrNoCast", err)
	}
	if _, err := a.BeginCast(2, 50, "steady", 2); err != nil {
		t.Fatalf("BeginCast steady failed: %v", err)
	}
	if err := a.NotifyMove(2, 3, 3); err != nil {
		t.Fatalf("NotifyMove steady failed: %v", err)
	}
	if _, err := a.StateOf(2); err != nil {
		t.Fatalf("StateOf steady failed: %v", err)
	}
	if err := a.NotifyMove(2, -1, 4); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative move error = %v, want ErrInvalidAmount", err)
	}
}

func TestTargetDeathInterruptsCastsOnTarget(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 5, Interruptible: true})
	registerCast(t, a, impl.CastSpec{Ability: "steady", WindupTicks: 5, Interruptible: false})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast 1 failed: %v", err)
	}
	if _, err := a.BeginCast(2, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast 2 failed: %v", err)
	}
	if _, err := a.BeginCast(3, 50, "steady", 0); err != nil {
		t.Fatalf("BeginCast 3 failed: %v", err)
	}
	if err := a.SetTargetAlive(50, false); err != nil {
		t.Fatalf("SetTargetAlive failed: %v", err)
	}
	for _, caster := range []int{1, 2} {
		if _, err := a.StateOf(caster); !errors.Is(err, impl.ErrNoCast) {
			t.Fatalf("StateOf(%d) error = %v, want ErrNoCast", caster, err)
		}
	}
	if _, err := a.StateOf(3); err != nil {
		t.Fatalf("StateOf(3) failed: %v", err)
	}
}

func TestCancelRefundsOnlyBeforeChanneling(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "beam", WindupTicks: 2, ChannelTicks: 2, ChannelInterval: 2, Cost: 5, Interruptible: true})
	if err := a.SetResource(1, 10); err != nil {
		t.Fatalf("SetResource failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "beam", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if got, err := a.ResourceOf(1); err != nil || got != 5 {
		t.Fatalf("ResourceOf after begin = %d, %v; want 5", got, err)
	}
	if err := a.Cancel(1, 0); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if got, err := a.ResourceOf(1); err != nil || got != 10 {
		t.Fatalf("ResourceOf after cancel = %d, %v; want 10", got, err)
	}
	if _, err := a.BeginCast(1, 50, "beam", 0); err != nil {
		t.Fatalf("BeginCast again failed: %v", err)
	}
	if _, err := a.AdvanceTick(2); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if err := a.Cancel(1, 2); err != nil {
		t.Fatalf("Cancel during channel failed: %v", err)
	}
	if got, err := a.ResourceOf(1); err != nil || got != 5 {
		t.Fatalf("ResourceOf after channel cancel = %d, %v; want 5", got, err)
	}
}

func TestCooldownStartsOnlyAfterCompletion(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 1, CooldownTicks: 5, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if _, err := a.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 5); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("BeginCast at tick 5 error = %v, want ErrCooldown", err)
	}
	if _, err := a.BeginCast(1, 50, "bolt", 6); err != nil {
		t.Fatalf("BeginCast at tick 6 failed: %v", err)
	}
	if _, err := a.AdvanceTick(7); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	stats, err := a.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Completed != 2 {
		t.Fatalf("Stats.Completed = %d, want 2", stats.Completed)
	}
}

func TestSnapshotRestorePreservesActiveCast(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "beam", WindupTicks: 5, ChannelTicks: 2, ChannelInterval: 2, Cost: 3, Interruptible: true})
	if err := a.SetResource(1, 5); err != nil {
		t.Fatalf("SetResource failed: %v", err)
	}
	if err := a.SetPower(1, 9); err != nil {
		t.Fatalf("SetPower failed: %v", err)
	}
	if _, err := a.BeginCast(1, 50, "beam", 0); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if _, err := a.AdvanceTick(5); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, err := a.AdvanceTick(7); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if _, err := a.StateOf(1); !errors.Is(err, impl.ErrNoCast) {
		t.Fatalf("StateOf after completion error = %v, want ErrNoCast", err)
	}
	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, err := a.StateOf(1)
	if err != nil {
		t.Fatalf("StateOf after restore failed: %v", err)
	}
	if state.Phase != "channeling" || state.ChannelDone != 1 || state.SnapshotPower != 9 {
		t.Fatalf("StateOf after restore = %+v, want channeling with one channel tick and power 9", state)
	}
}

func TestAdvanceTickRejectsBackwardsAndRepeatsSafely(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "beam", WindupTicks: 2, ChannelTicks: 2, ChannelInterval: 2, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "beam", 5); err != nil {
		t.Fatalf("BeginCast failed: %v", err)
	}
	if _, err := a.AdvanceTick(4); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("backwards AdvanceTick error = %v, want ErrInvalidTick", err)
	}
	events, err := a.AdvanceTick(5)
	if err != nil {
		t.Fatalf("AdvanceTick(5) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("same tick events = %+v, want none", events)
	}
	if _, err := a.AdvanceTick(7); err != nil {
		t.Fatalf("AdvanceTick(7) failed: %v", err)
	}
	if _, err := a.AdvanceTick(7); err != nil {
		t.Fatalf("repeated AdvanceTick(7) failed: %v", err)
	}
}

func TestStatsCountsLifecycleOutcomes(t *testing.T) {
	a := impl.NewCastChannelArbiter()
	registerCast(t, a, impl.CastSpec{Ability: "bolt", WindupTicks: 1, Interruptible: true})
	registerCast(t, a, impl.CastSpec{Ability: "beam", WindupTicks: 5, ChannelTicks: 2, ChannelInterval: 1, Interruptible: true})
	registerCast(t, a, impl.CastSpec{Ability: "longcast", WindupTicks: 3, ChannelTicks: 2, ChannelInterval: 1, Interruptible: true})
	if _, err := a.BeginCast(1, 50, "bolt", 0); err != nil {
		t.Fatalf("BeginCast bolt failed: %v", err)
	}
	if _, err := a.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if _, err := a.BeginCast(2, 50, "beam", 1); err != nil {
		t.Fatalf("BeginCast beam failed: %v", err)
	}
	if _, err := a.Interrupt(2, 1, 2); err != nil {
		t.Fatalf("Interrupt failed: %v", err)
	}
	if _, err := a.BeginCast(3, 50, "longcast", 2); err != nil {
		t.Fatalf("BeginCast longcast failed: %v", err)
	}
	if err := a.Cancel(3, 2); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	stats, err := a.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Started != 3 || stats.Completed != 1 || stats.Interrupted != 1 || stats.Cancelled != 1 || stats.ChannelTicks != 0 {
		t.Fatalf("Stats = %+v, want started 3 completed 1 interrupted 1 cancelled 1 channel 0", stats)
	}
}
