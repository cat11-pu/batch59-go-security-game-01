package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-other-01"
)

func tutorialSteps() []impl.StepSpec {
	return []impl.StepSpec{
		{ID: "intro"},
		{ID: "move", Prerequisites: []string{"intro"}},
		{ID: "emote", Prerequisites: []string{"intro"}, Optional: true, Skippable: true},
		{ID: "final", Prerequisites: []string{"move", "emote"}},
	}
}

func newGate(t *testing.T, steps []impl.StepSpec) *impl.TutorialFlowGate {
	t.Helper()
	g, err := impl.NewTutorialFlowGate(steps)
	if err != nil {
		t.Fatalf("new gate: %v", err)
	}
	return g
}

func stepState(t *testing.T, g *impl.TutorialFlowGate, id string) string {
	t.Helper()
	view, err := g.Step(id)
	if err != nil {
		t.Fatalf("step %s: %v", id, err)
	}
	return view.State
}

func TestTutorialDuplicateStepID(t *testing.T) {
	_, err := impl.NewTutorialFlowGate([]impl.StepSpec{{ID: "a"}, {ID: "a"}})
	if !errors.Is(err, impl.ErrInvalidDefinition) {
		t.Fatalf("want ErrInvalidDefinition, got %v", err)
	}
}

func TestTutorialUnknownPrerequisite(t *testing.T) {
	_, err := impl.NewTutorialFlowGate([]impl.StepSpec{{ID: "a", Prerequisites: []string{"missing"}}})
	if !errors.Is(err, impl.ErrInvalidDefinition) {
		t.Fatalf("want ErrInvalidDefinition, got %v", err)
	}
}

func TestTutorialCycleRejected(t *testing.T) {
	_, err := impl.NewTutorialFlowGate([]impl.StepSpec{
		{ID: "a", Prerequisites: []string{"b"}},
		{ID: "b", Prerequisites: []string{"a"}},
	})
	if !errors.Is(err, impl.ErrInvalidDefinition) {
		t.Fatalf("want ErrInvalidDefinition, got %v", err)
	}
}

func TestTutorialInitialAvailableSorted(t *testing.T) {
	g := newGate(t, []impl.StepSpec{{ID: "b-root"}, {ID: "a-root"}})
	got := g.Available()
	if len(got) != 2 || got[0] != "a-root" || got[1] != "b-root" {
		t.Fatalf("unexpected available: %+v", got)
	}
}

func TestTutorialStartRoot(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("intro", "start-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := stepState(t, g, "intro"); got != impl.StepInProgress {
		t.Fatalf("want in_progress, got %s", got)
	}
}

func TestTutorialStartLocked(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("move", "start-1"); !errors.Is(err, impl.ErrStepLocked) {
		t.Fatalf("want ErrStepLocked, got %v", err)
	}
}

func TestTutorialStartSecondWhileActive(t *testing.T) {
	g := newGate(t, []impl.StepSpec{{ID: "a"}, {ID: "b"}})
	if _, err := g.Start("a", "start-a"); err != nil {
		t.Fatalf("start a: %v", err)
	}
	if _, err := g.Start("b", "start-b"); !errors.Is(err, impl.ErrStepActive) {
		t.Fatalf("want ErrStepActive, got %v", err)
	}
}

func TestTutorialCompleteUnlocks(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("intro", "start-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := g.Complete("intro", "done-1"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if got := stepState(t, g, "move"); got != impl.StepAvailable {
		t.Fatalf("want move available, got %s", got)
	}
}

func TestTutorialCompleteNonActive(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Complete("intro", "done-1"); !errors.Is(err, impl.ErrStepNotActive) {
		t.Fatalf("want ErrStepNotActive, got %v", err)
	}
}

func TestTutorialCompleteReplay(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("intro", "start-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := g.Complete("intro", "done-1"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	got, err := g.Complete("intro", "done-1")
	if err != nil {
		t.Fatalf("replay complete: %v", err)
	}
	if !got.Replayed {
		t.Fatalf("want replayed, got %+v", got)
	}
	if progress := g.Progress(); progress.Completed != 1 {
		t.Fatalf("want one completed, got %+v", progress)
	}
}

func TestTutorialSkipOptional(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("intro", "start-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := g.Complete("intro", "done-1"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if _, err := g.Skip("emote", "skip-1"); err != nil {
		t.Fatalf("skip: %v", err)
	}
	if got := stepState(t, g, "emote"); got != impl.StepSkipped {
		t.Fatalf("want skipped, got %s", got)
	}
}

func TestTutorialSkipRequiredRejected(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Skip("intro", "skip-1"); !errors.Is(err, impl.ErrStepNotSkippable) {
		t.Fatalf("want ErrStepNotSkippable, got %v", err)
	}
}

func TestTutorialAbandon(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("intro", "start-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := g.Abandon("intro", "abandon-1"); err != nil {
		t.Fatalf("abandon: %v", err)
	}
	if got := stepState(t, g, "intro"); got != impl.StepAvailable {
		t.Fatalf("want available, got %s", got)
	}
}

func TestTutorialReset(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("intro", "start-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := g.Complete("intro", "done-1"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := g.Reset("reset-1"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if progress := g.Progress(); progress.Completed != 0 || progress.Available != 1 {
		t.Fatalf("unexpected progress after reset: %+v", progress)
	}
	if got := stepState(t, g, "intro"); got != impl.StepAvailable {
		t.Fatalf("want available after reset, got %s", got)
	}
}

func TestTutorialSnapshotRestore(t *testing.T) {
	g := newGate(t, tutorialSteps())
	if _, err := g.Start("intro", "start-1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := g.Complete("intro", "done-1"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	snap := g.Snapshot()
	restored := newGate(t, tutorialSteps())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := stepState(t, restored, "intro"); got != impl.StepCompleted {
		t.Fatalf("want completed, got %s", got)
	}
	if got := stepState(t, restored, "move"); got != impl.StepAvailable {
		t.Fatalf("want move available, got %s", got)
	}
}
