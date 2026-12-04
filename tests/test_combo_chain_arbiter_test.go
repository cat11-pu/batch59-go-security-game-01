package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-16"
)

const comboFrame int64 = 100

func newComboArbiter(t *testing.T, buffer, chains, steps int) *impl.ComboChainArbiter {
	t.Helper()
	a, err := impl.NewComboChainArbiter(impl.ComboConfig{BufferEntries: buffer, MaxChains: chains, MaxSteps: steps})
	if err != nil {
		t.Fatalf("NewComboChainArbiter failed: %v", err)
	}
	return a
}

func twoStepChain() impl.ChainSpec {
	return impl.ChainSpec{
		ChainID: "slash",
		Steps: []impl.StepSpec{
			{MoveID: "jab", Startup: 3, Active: 2, Recovery: 5, CancelAt: 4, Next: []string{"hook"}},
			{MoveID: "hook", Startup: 4, Active: 2, Recovery: 4, CancelAt: 2},
		},
	}
}

func branchChain() impl.ChainSpec {
	return impl.ChainSpec{
		ChainID: "branch",
		Steps: []impl.StepSpec{
			{MoveID: "starter", Startup: 2, Active: 4, Recovery: 4, CancelAt: 2, Next: []string{"left", "right"}},
			{MoveID: "left", Startup: 2, Active: 4, Recovery: 4, CancelAt: 0},
			{MoveID: "right", Startup: 2, Active: 4, Recovery: 4, CancelAt: 0},
		},
	}
}

func mustRegisterChain(t *testing.T, a *impl.ComboChainArbiter, spec impl.ChainSpec) {
	t.Helper()
	if err := a.RegisterChain(spec); err != nil {
		t.Fatalf("RegisterChain(%q) failed: %v", spec.ChainID, err)
	}
}

func mustBeginChain(t *testing.T, a *impl.ComboChainArbiter, player, chainID string, frame int64) impl.ChainView {
	t.Helper()
	view, err := a.Begin(player, chainID, frame)
	if err != nil {
		t.Fatalf("Begin(%q, %q) failed: %v", player, chainID, err)
	}
	return view
}

func TestNewComboChainArbiterRejectsInvalidConfig(t *testing.T) {
	cases := []impl.ComboConfig{
		{BufferEntries: 0, MaxChains: 1, MaxSteps: 1},
		{BufferEntries: 1, MaxChains: 0, MaxSteps: 1},
		{BufferEntries: 1, MaxChains: 1, MaxSteps: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewComboChainArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestRegisterChainRejectsInvalidDefinitions(t *testing.T) {
	a := newComboArbiter(t, 4, 4, 2)
	validStep := impl.StepSpec{MoveID: "a", Startup: 1, Active: 1, Recovery: 1, CancelAt: 1}
	cases := []impl.ChainSpec{
		{ChainID: "", Steps: []impl.StepSpec{validStep}},
		{ChainID: "empty", Steps: nil},
		{ChainID: "long", Steps: []impl.StepSpec{validStep, {MoveID: "b", Startup: 1, Active: 1, Recovery: 1, CancelAt: 1}, {MoveID: "c", Startup: 1, Active: 1, Recovery: 1, CancelAt: 1}}},
		{ChainID: "negative", Steps: []impl.StepSpec{{MoveID: "a", Startup: -1, Active: 1, Recovery: 1, CancelAt: 1}}},
		{ChainID: "zero", Steps: []impl.StepSpec{{MoveID: "a", CancelAt: 0}}},
		{ChainID: "window", Steps: []impl.StepSpec{{MoveID: "a", Startup: 1, Active: 1, Recovery: 1, CancelAt: 3}}},
		{ChainID: "unknown-next", Steps: []impl.StepSpec{{MoveID: "a", Startup: 1, Active: 1, Recovery: 1, CancelAt: 1, Next: []string{"ghost"}}}},
		{ChainID: "backward-next", Steps: []impl.StepSpec{{MoveID: "a", Startup: 1, Active: 1, Recovery: 1, CancelAt: 1, Next: []string{"a"}}}},
	}
	for i, spec := range cases {
		if err := a.RegisterChain(spec); !errors.Is(err, impl.ErrInvalidChain) {
			t.Fatalf("invalid chain %d error = %v, want ErrInvalidChain", i, err)
		}
	}
	if got := a.ChainCount(); got != 0 {
		t.Fatalf("ChainCount after invalid registrations = %d, want 0", got)
	}
}

func TestRegisterChainDuplicateAndBudget(t *testing.T) {
	a := newComboArbiter(t, 4, 1, 2)
	mustRegisterChain(t, a, twoStepChain())
	if err := a.RegisterChain(twoStepChain()); !errors.Is(err, impl.ErrChainExists) {
		t.Fatalf("duplicate chain error = %v, want ErrChainExists", err)
	}
	other := impl.ChainSpec{ChainID: "single", Steps: []impl.StepSpec{{MoveID: "kick", Startup: 1, Active: 1, Recovery: 1, CancelAt: 1}}}
	if err := a.RegisterChain(other); !errors.Is(err, impl.ErrChainBudget) {
		t.Fatalf("chain budget error = %v, want ErrChainBudget", err)
	}
	if got := a.ChainCount(); got != 1 {
		t.Fatalf("ChainCount = %d, want 1", got)
	}
}

func TestBeginValidation(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	if _, err := a.Begin("", "slash", comboFrame); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Begin("p1", "missing", comboFrame); !errors.Is(err, impl.ErrUnknownChain) {
		t.Fatalf("unknown chain error = %v, want ErrUnknownChain", err)
	}
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	if _, err := a.Begin("p1", "slash", comboFrame); !errors.Is(err, impl.ErrChainActive) {
		t.Fatalf("duplicate begin error = %v, want ErrChainActive", err)
	}
}

func TestBeginComputesWindows(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	view := mustBeginChain(t, a, "p1", "slash", comboFrame)
	if view.Player != "p1" || view.ChainID != "slash" || view.StepIndex != 0 {
		t.Fatalf("begin view = %+v, want p1 slash step 0", view)
	}
	if view.StepStart != comboFrame || view.CancelFrom != comboFrame+4 || view.StepEnd != comboFrame+10 {
		t.Fatalf("windows = start %d cancel %d end %d, want %d/%d/%d", view.StepStart, view.CancelFrom, view.StepEnd, comboFrame, comboFrame+4, comboFrame+10)
	}
	if view.Buffered != 0 {
		t.Fatalf("buffered = %d, want 0", view.Buffered)
	}
}

func TestPressValidation(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	if _, err := a.Press("p1", "jab", comboFrame, 1); !errors.Is(err, impl.ErrNoActiveChain) {
		t.Fatalf("press without chain error = %v, want ErrNoActiveChain", err)
	}
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	if _, err := a.Press("p1", "kick", comboFrame+5, 1); !errors.Is(err, impl.ErrUnknownMove) {
		t.Fatalf("unknown move error = %v, want ErrUnknownMove", err)
	}
	if _, err := a.Press("p1", "jab", comboFrame+5, 1); err != nil {
		t.Fatalf("valid press failed: %v", err)
	}
	if _, err := a.Press("p1", "jab", comboFrame+4, 2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame rollback error = %v, want ErrFrameOrder", err)
	}
	if _, err := a.Press("p1", "jab", comboFrame+5, 1); !errors.Is(err, impl.ErrSequenceOrder) {
		t.Fatalf("duplicate sequence error = %v, want ErrSequenceOrder", err)
	}
}

func TestPressRejectsWhenBufferFull(t *testing.T) {
	a := newComboArbiter(t, 2, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	first, err := a.Press("p1", "jab", comboFrame+1, 1)
	if err != nil {
		t.Fatalf("first press failed: %v", err)
	}
	if !first.Accepted || first.Buffered != 1 {
		t.Fatalf("first press = %+v, want accepted with one buffered entry", first)
	}
	second, err := a.Press("p1", "hook", comboFrame+1, 2)
	if err != nil {
		t.Fatalf("second press failed: %v", err)
	}
	if second.Buffered != 2 {
		t.Fatalf("second buffered = %d, want 2", second.Buffered)
	}
	if _, err := a.Press("p1", "jab", comboFrame+1, 3); !errors.Is(err, impl.ErrBufferFull) {
		t.Fatalf("full buffer error = %v, want ErrBufferFull", err)
	}
	view, err := a.Current("p1")
	if err != nil {
		t.Fatalf("Current failed: %v", err)
	}
	if view.Buffered != 2 {
		t.Fatalf("buffered after rejection = %d, want 2", view.Buffered)
	}
}

func TestAdvanceKeepsInputBeforeCancelWindow(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	if _, err := a.Press("p1", "hook", comboFrame+3, 1); err != nil {
		t.Fatalf("Press failed: %v", err)
	}
	result, err := a.Advance("p1", comboFrame+3)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(result.Transitions) != 0 || result.Ended {
		t.Fatalf("advance result = %+v, want no transition and no ending", result)
	}
	view, err := a.Current("p1")
	if err != nil {
		t.Fatalf("Current failed: %v", err)
	}
	if view.Buffered != 1 || view.StepIndex != 0 {
		t.Fatalf("view = %+v, want one buffered entry on step 0", view)
	}
}

func TestAdvanceTransitionsInsideCancelWindow(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	if _, err := a.Press("p1", "hook", comboFrame+5, 1); err != nil {
		t.Fatalf("Press failed: %v", err)
	}
	result, err := a.Advance("p1", comboFrame+5)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(result.Transitions) != 1 {
		t.Fatalf("transitions = %+v, want one", result.Transitions)
	}
	transition := result.Transitions[0]
	if transition.FromStep != 0 || transition.ToStep != 1 || transition.MoveID != "hook" || transition.Frame != comboFrame+5 {
		t.Fatalf("transition = %+v, want 0 -> 1 by hook at %d", transition, comboFrame+5)
	}
	view, err := a.Current("p1")
	if err != nil {
		t.Fatalf("Current failed: %v", err)
	}
	if view.StepIndex != 1 || view.StepStart != comboFrame+5 || view.CancelFrom != comboFrame+7 || view.StepEnd != comboFrame+15 {
		t.Fatalf("view = %+v, want step 1 at %d with window %d and end %d", view, comboFrame+5, comboFrame+7, comboFrame+15)
	}
	if view.Buffered != 0 {
		t.Fatalf("buffered = %d, want 0", view.Buffered)
	}
}

func TestAdvanceRejectsDisallowedMove(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	if _, err := a.Press("p1", "jab", comboFrame+6, 1); err != nil {
		t.Fatalf("Press failed: %v", err)
	}
	result, err := a.Advance("p1", comboFrame+6)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(result.Transitions) != 0 || result.Ended {
		t.Fatalf("advance result = %+v, want no transition and no ending", result)
	}
	view, err := a.Current("p1")
	if err != nil {
		t.Fatalf("Current failed: %v", err)
	}
	if view.StepIndex != 0 || view.Misses != 1 || view.Buffered != 0 {
		t.Fatalf("view = %+v, want step 0 with one miss and empty buffer", view)
	}
}

func TestAdvanceEndsOnStepExpiry(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	result, err := a.Advance("p1", comboFrame+15)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if !result.Ended || result.EndReason == "" {
		t.Fatalf("advance result = %+v, want ended with a reason", result)
	}
	if _, err := a.Current("p1"); !errors.Is(err, impl.ErrNoActiveChain) {
		t.Fatalf("current after end error = %v, want ErrNoActiveChain", err)
	}
	if _, err := a.Press("p1", "jab", comboFrame+16, 1); !errors.Is(err, impl.ErrNoActiveChain) {
		t.Fatalf("press after end error = %v, want ErrNoActiveChain", err)
	}
}

func TestAdvanceOrdersSameFrameBySequence(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 3)
	mustRegisterChain(t, a, branchChain())
	mustBeginChain(t, a, "p1", "branch", comboFrame)
	if _, err := a.Press("p1", "right", comboFrame+3, 1); err != nil {
		t.Fatalf("right press failed: %v", err)
	}
	if _, err := a.Press("p1", "left", comboFrame+3, 2); err != nil {
		t.Fatalf("left press failed: %v", err)
	}
	result, err := a.Advance("p1", comboFrame+3)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(result.Transitions) != 1 || result.Transitions[0].MoveID != "right" {
		t.Fatalf("transitions = %+v, want the seq-1 right input first", result.Transitions)
	}
	view, err := a.Current("p1")
	if err != nil {
		t.Fatalf("Current failed: %v", err)
	}
	if view.Misses != 1 || view.StepIndex != 2 {
		t.Fatalf("view = %+v, want step 2 with one miss", view)
	}
}

func TestConcurrentPressHonorsBufferCap(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(seq int) {
			defer wg.Done()
			_, err := a.Press("p1", "jab", comboFrame+1, int64(seq))
			errs <- err
		}(i + 1)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrBufferFull):
			rejected++
		default:
			t.Fatalf("unexpected concurrent press error = %v", err)
		}
	}
	if accepted != 4 || rejected != workers-4 {
		t.Fatalf("concurrent outcomes = %d accepted / %d full, want 4 / %d", accepted, rejected, workers-4)
	}
	view, err := a.Current("p1")
	if err != nil {
		t.Fatalf("Current failed: %v", err)
	}
	if view.Buffered != 4 {
		t.Fatalf("buffered = %d, want 4", view.Buffered)
	}
}

func TestAbortAndReset(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	if err := a.Abort("p1", "manual"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if _, err := a.Current("p1"); !errors.Is(err, impl.ErrNoActiveChain) {
		t.Fatalf("current after abort error = %v, want ErrNoActiveChain", err)
	}
	if err := a.Abort("p1", "again"); !errors.Is(err, impl.ErrNoActiveChain) {
		t.Fatalf("second abort error = %v, want ErrNoActiveChain", err)
	}
	mustBeginChain(t, a, "p1", "slash", comboFrame+20)
	if _, err := a.Press("p1", "jab", comboFrame+21, 1); err != nil {
		t.Fatalf("Press failed: %v", err)
	}
	a.Reset("p1")
	if _, err := a.Current("p1"); !errors.Is(err, impl.ErrNoActiveChain) {
		t.Fatalf("current after reset error = %v, want ErrNoActiveChain", err)
	}
	if got := a.Stats().Active; got != 0 {
		t.Fatalf("active after reset = %d, want 0", got)
	}
}

func TestSnapshotRestoreKeepsFrameState(t *testing.T) {
	a := newComboArbiter(t, 4, 2, 2)
	mustRegisterChain(t, a, twoStepChain())
	mustBeginChain(t, a, "p1", "slash", comboFrame)
	if _, err := a.Press("p1", "hook", comboFrame+5, 1); err != nil {
		t.Fatalf("first press failed: %v", err)
	}
	if _, err := a.Advance("p1", comboFrame+5); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if _, err := a.Press("p1", "jab", comboFrame+8, 2); err != nil {
		t.Fatalf("second press failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newComboArbiter(t, 4, 2, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.Current("p1")
	if err != nil {
		t.Fatalf("Current after restore failed: %v", err)
	}
	if view.StepIndex != 1 || view.Buffered != 1 || view.StepStart != comboFrame+5 || view.CancelFrom != comboFrame+7 {
		t.Fatalf("restored view = %+v, want step 1 with one buffered entry", view)
	}
	result, err := restored.Advance("p1", comboFrame+8)
	if err != nil {
		t.Fatalf("Advance after restore failed: %v", err)
	}
	if len(result.Transitions) != 0 {
		t.Fatalf("transitions = %+v, want none", result.Transitions)
	}
	after, err := restored.Current("p1")
	if err != nil {
		t.Fatalf("Current failed: %v", err)
	}
	if after.Misses != 1 {
		t.Fatalf("misses = %d, want 1", after.Misses)
	}
	if err := restored.Restore([]byte("broken-combo-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if ok, err := restored.Current("p1"); err != nil || ok.Misses != 1 {
		t.Fatalf("state after bad restore = %+v, %v; want preserved misses", ok, err)
	}
}
