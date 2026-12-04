package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-03"
)

func newGrid(radius, hysteresis float64, budget int) *impl.InterestGridArbiter {
	return impl.NewInterestGridArbiter(impl.GridConfig{
		ViewRadius:        radius,
		Hysteresis:        hysteresis,
		MaxEventsPerFrame: budget,
	})
}

func mustObserver(t *testing.T, a *impl.InterestGridArbiter, id string, x, y float64) {
	t.Helper()
	if err := a.AddObserver(id, x, y); err != nil {
		t.Fatalf("AddObserver(%q) failed: %v", id, err)
	}
}

func mustEntity(t *testing.T, a *impl.InterestGridArbiter, id string, x, y float64) {
	t.Helper()
	if err := a.AddEntity(id, x, y); err != nil {
		t.Fatalf("AddEntity(%q) failed: %v", id, err)
	}
}

func mustFrame(t *testing.T, a *impl.InterestGridArbiter, frame uint64) []impl.InterestEvent {
	t.Helper()
	events, err := a.AdvanceFrame(frame)
	if err != nil {
		t.Fatalf("AdvanceFrame(%d) failed: %v", frame, err)
	}
	return events
}

func eventLabels(events []impl.InterestEvent) []string {
	out := make([]string, 0, len(events))
	for _, event := range events {
		out = append(out, event.ObserverID+":"+event.EntityID+":"+event.Kind)
	}
	return out
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAddAndMoveValidation(t *testing.T) {
	a := newGrid(5, 2, 8)
	if err := a.AddObserver("", 0, 0); !errors.Is(err, impl.ErrInvalidObserver) {
		t.Fatalf("blank observer error = %v, want ErrInvalidObserver", err)
	}
	if err := a.AddObserver("o", math.NaN(), 0); !errors.Is(err, impl.ErrInvalidObserver) {
		t.Fatalf("nan observer error = %v, want ErrInvalidObserver", err)
	}
	mustObserver(t, a, "o", 0, 0)
	if err := a.AddObserver("o", 1, 1); !errors.Is(err, impl.ErrObserverExists) {
		t.Fatalf("duplicate observer error = %v, want ErrObserverExists", err)
	}
	if err := a.AddEntity("", 0, 0); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("blank entity error = %v, want ErrInvalidEntity", err)
	}
	if err := a.AddEntity("e", 0, math.Inf(1)); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("inf entity error = %v, want ErrInvalidEntity", err)
	}
	mustEntity(t, a, "e", 1, 1)
	if err := a.AddEntity("e", 2, 2); !errors.Is(err, impl.ErrEntityExists) {
		t.Fatalf("duplicate entity error = %v, want ErrEntityExists", err)
	}
	if err := a.MoveObserver("missing", 0, 0); !errors.Is(err, impl.ErrObserverNotFound) {
		t.Fatalf("missing observer move error = %v, want ErrObserverNotFound", err)
	}
	if err := a.MoveEntity("missing", 0, 0); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("missing entity move error = %v, want ErrEntityNotFound", err)
	}
	if err := a.RemoveObserver("missing"); !errors.Is(err, impl.ErrObserverNotFound) {
		t.Fatalf("missing observer remove error = %v, want ErrObserverNotFound", err)
	}
	if err := a.RemoveEntity("missing"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("missing entity remove error = %v, want ErrEntityNotFound", err)
	}
	if _, err := a.Visible("missing"); !errors.Is(err, impl.ErrObserverNotFound) {
		t.Fatalf("missing visible error = %v, want ErrObserverNotFound", err)
	}
}

func TestEnterOnRadiusBoundary(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e", 3, 4)
	events := mustFrame(t, a, 1)
	if labels := eventLabels(events); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("boundary events = %v, want enter", labels)
	}
	if events[0].Frame != 1 || events[0].Kind != impl.EventEnter {
		t.Fatalf("boundary event = %+v", events[0])
	}
	visible, err := a.Visible("o")
	if err != nil || !equalStrings(visible, []string{"e"}) {
		t.Fatalf("visible = %v err=%v, want [e]", visible, err)
	}
}

func TestNoEnterOutsideRadius(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "far", 5.001, 0)
	mustEntity(t, a, "band", 6, 0)
	if events := mustFrame(t, a, 1); len(events) != 0 {
		t.Fatalf("outside events = %v, want none", eventLabels(events))
	}
	if visible, err := a.Visible("o"); err != nil || len(visible) != 0 {
		t.Fatalf("visible = %v err=%v, want empty", visible, err)
	}
}

func TestHysteresisKeepsVisible(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e", 4, 0)
	if labels := eventLabels(mustFrame(t, a, 1)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("enter labels = %v", labels)
	}
	if err := a.MoveEntity("e", 6, 0); err != nil {
		t.Fatalf("MoveEntity band failed: %v", err)
	}
	if events := mustFrame(t, a, 2); len(events) != 0 {
		t.Fatalf("band events = %v, want none", eventLabels(events))
	}
	if err := a.MoveEntity("e", 7, 0); err != nil {
		t.Fatalf("MoveEntity boundary failed: %v", err)
	}
	if events := mustFrame(t, a, 3); len(events) != 0 {
		t.Fatalf("boundary events = %v, want none", eventLabels(events))
	}
	if err := a.MoveEntity("e", 7.001, 0); err != nil {
		t.Fatalf("MoveEntity outside failed: %v", err)
	}
	if labels := eventLabels(mustFrame(t, a, 4)); !equalStrings(labels, []string{"o:e:leave"}) {
		t.Fatalf("leave labels = %v, want leave", labels)
	}
}

func TestMoveObserverChangesVisibility(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e", 4, 0)
	if labels := eventLabels(mustFrame(t, a, 1)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("enter labels = %v", labels)
	}
	if err := a.MoveObserver("o", 10, 0); err != nil {
		t.Fatalf("MoveObserver away failed: %v", err)
	}
	if labels := eventLabels(mustFrame(t, a, 2)); !equalStrings(labels, []string{"o:e:leave"}) {
		t.Fatalf("leave labels = %v", labels)
	}
	if err := a.MoveObserver("o", 0, 0); err != nil {
		t.Fatalf("MoveObserver back failed: %v", err)
	}
	if labels := eventLabels(mustFrame(t, a, 3)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("re-enter labels = %v", labels)
	}
}

func TestFrameOrderMustIncrease(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	if _, err := a.AdvanceFrame(1); err != nil {
		t.Fatalf("frame 1 failed: %v", err)
	}
	if _, err := a.AdvanceFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := a.AdvanceFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := a.AdvanceFrame(2); err != nil {
		t.Fatalf("frame 2 failed: %v", err)
	}
}

func TestEventBudgetCarriesPending(t *testing.T) {
	a := newGrid(5, 2, 2)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e1", 1, 0)
	mustEntity(t, a, "e2", 2, 0)
	mustEntity(t, a, "e3", 3, 0)

	first := mustFrame(t, a, 1)
	if labels := eventLabels(first); !equalStrings(labels, []string{"o:e1:enter", "o:e2:enter"}) {
		t.Fatalf("first frame = %v, want e1,e2", labels)
	}
	if visible, err := a.Visible("o"); err != nil || !equalStrings(visible, []string{"e1", "e2"}) {
		t.Fatalf("visible after first = %v err=%v", visible, err)
	}
	second := mustFrame(t, a, 2)
	if labels := eventLabels(second); !equalStrings(labels, []string{"o:e3:enter"}) {
		t.Fatalf("second frame = %v, want e3", labels)
	}
	if visible, err := a.Visible("o"); err != nil || !equalStrings(visible, []string{"e1", "e2", "e3"}) {
		t.Fatalf("visible after second = %v err=%v", visible, err)
	}
	stats := a.Stats()
	if stats.Events != 3 || stats.PendingEvents != 0 || stats.Frames != 2 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestEventsAreSortedByObserverThenEntity(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o-b", 0, 0)
	mustObserver(t, a, "o-a", 0, 0)
	mustEntity(t, a, "e-b", 0, 0)
	mustEntity(t, a, "e-a", 0, 0)
	events := mustFrame(t, a, 1)
	want := []string{
		"o-a:e-a:enter",
		"o-a:e-b:enter",
		"o-b:e-a:enter",
		"o-b:e-b:enter",
	}
	if labels := eventLabels(events); !equalStrings(labels, want) {
		t.Fatalf("sorted events = %v, want %v", labels, want)
	}
}

func TestRemoveEntityEmitsLeave(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e", 1, 1)
	if labels := eventLabels(mustFrame(t, a, 1)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("enter labels = %v", labels)
	}
	if err := a.RemoveEntity("e"); err != nil {
		t.Fatalf("RemoveEntity failed: %v", err)
	}
	if labels := eventLabels(mustFrame(t, a, 2)); !equalStrings(labels, []string{"o:e:leave"}) {
		t.Fatalf("leave labels = %v", labels)
	}
	if visible, err := a.Visible("o"); err != nil || len(visible) != 0 {
		t.Fatalf("visible after removal = %v err=%v, want empty", visible, err)
	}
	mustEntity(t, a, "e", 1, 1)
	if labels := eventLabels(mustFrame(t, a, 3)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("re-add labels = %v", labels)
	}
}

func TestRemoveObserverEmitsLeave(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e", 1, 1)
	if labels := eventLabels(mustFrame(t, a, 1)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("enter labels = %v", labels)
	}
	if err := a.RemoveObserver("o"); err != nil {
		t.Fatalf("RemoveObserver failed: %v", err)
	}
	if labels := eventLabels(mustFrame(t, a, 2)); !equalStrings(labels, []string{"o:e:leave"}) {
		t.Fatalf("leave labels = %v", labels)
	}
	if _, err := a.Visible("o"); !errors.Is(err, impl.ErrObserverNotFound) {
		t.Fatalf("visible removed observer error = %v, want ErrObserverNotFound", err)
	}
	mustObserver(t, a, "o", 0, 0)
	if labels := eventLabels(mustFrame(t, a, 3)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("re-add observer labels = %v", labels)
	}
}

func TestSnapshotRestoreKeepsPendingEvents(t *testing.T) {
	a := newGrid(5, 2, 1)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e1", 1, 0)
	mustEntity(t, a, "e2", 2, 0)
	if labels := eventLabels(mustFrame(t, a, 1)); !equalStrings(labels, []string{"o:e1:enter"}) {
		t.Fatalf("first frame = %v", labels)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if labels := eventLabels(mustFrame(t, a, 100)); !equalStrings(labels, []string{"o:e2:enter"}) {
		t.Fatalf("restored pending frame = %v, want e2 enter", labels)
	}
	if visible, err := a.Visible("o"); err != nil || !equalStrings(visible, []string{"e1", "e2"}) {
		t.Fatalf("visible after restore = %v err=%v", visible, err)
	}
}

func TestBadSnapshotPreservesState(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e", 1, 0)
	if labels := eventLabels(mustFrame(t, a, 1)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("enter labels = %v", labels)
	}
	if err := a.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if visible, err := a.Visible("o"); err != nil || !equalStrings(visible, []string{"e"}) {
		t.Fatalf("visible after bad restore = %v err=%v", visible, err)
	}
	stats := a.Stats()
	if stats.Observers != 1 || stats.Entities != 1 || stats.Events != 1 {
		t.Fatalf("stats after bad restore = %+v", stats)
	}
}

func TestConcurrentAdvanceFrameSingleWinner(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e1", 1, 0)
	mustEntity(t, a, "e2", 2, 0)
	mustEntity(t, a, "e3", 3, 0)

	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	eventCount := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			events, err := a.AdvanceFrame(1)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				successes++
				eventCount += len(events)
				return
			}
			if !errors.Is(err, impl.ErrFrameOrder) {
				t.Errorf("AdvanceFrame error = %v, want ErrFrameOrder", err)
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful frames = %d, want 1", successes)
	}
	if eventCount != 3 {
		t.Fatalf("event count = %d, want 3", eventCount)
	}
	stats := a.Stats()
	if stats.Frames != 1 || stats.Events != 3 {
		t.Fatalf("stats = %+v, want one frame and three events", stats)
	}
}

func TestVisibleCopiesAndStats(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o-a", 0, 0)
	mustObserver(t, a, "o-b", 0, 0)
	mustEntity(t, a, "e-a", 0, 0)
	mustEntity(t, a, "e-b", 0, 0)
	if events := mustFrame(t, a, 1); len(events) != 4 {
		t.Fatalf("events = %v, want four enters", eventLabels(events))
	}
	visible, err := a.Visible("o-a")
	if err != nil || !equalStrings(visible, []string{"e-a", "e-b"}) {
		t.Fatalf("visible = %v err=%v", visible, err)
	}
	visible[0] = "tampered"
	again, err := a.Visible("o-a")
	if err != nil || !equalStrings(again, []string{"e-a", "e-b"}) {
		t.Fatalf("visible mutation leaked: %v err=%v", again, err)
	}
	stats := a.Stats()
	if stats.Observers != 2 || stats.Entities != 2 || stats.VisiblePairs != 4 || stats.Events != 4 || stats.Frames != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestMoveToSamePositionIsIdempotent(t *testing.T) {
	a := newGrid(5, 2, 8)
	mustObserver(t, a, "o", 0, 0)
	mustEntity(t, a, "e", 1, 1)
	if labels := eventLabels(mustFrame(t, a, 1)); !equalStrings(labels, []string{"o:e:enter"}) {
		t.Fatalf("enter labels = %v", labels)
	}
	if err := a.MoveEntity("e", 1, 1); err != nil {
		t.Fatalf("MoveEntity same position failed: %v", err)
	}
	if err := a.MoveObserver("o", 0, 0); err != nil {
		t.Fatalf("MoveObserver same position failed: %v", err)
	}
	if events := mustFrame(t, a, 2); len(events) != 0 {
		t.Fatalf("same position events = %v, want none", eventLabels(events))
	}
	if stats := a.Stats(); stats.Events != 1 {
		t.Fatalf("events = %d, want 1", stats.Events)
	}
}
