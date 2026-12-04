package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-20"
)

func newInterestBoard() *impl.InterestReplicationBoard {
	return impl.NewInterestReplicationBoard(impl.InterestConfig{
		MaxObservers:      4,
		MaxEntities:       8,
		EnterRadius:       5,
		KeepRadius:        8,
		MaxEventsPerFrame: 8,
	})
}

func interestObserver(id string, x, y int64) impl.InterestObserver {
	return impl.InterestObserver{ObserverID: id, Pos: impl.Vec2{X: x, Y: y}}
}

func interestEntity(id string, x, y int64, priority int, active bool) impl.InterestEntity {
	return impl.InterestEntity{
		EntityID: id,
		Pos:      impl.Vec2{X: x, Y: y},
		Priority: priority,
		Active:   active,
	}
}

func mustAddInterestObserver(t *testing.T, b *impl.InterestReplicationBoard, observer impl.InterestObserver) {
	t.Helper()
	if err := b.AddObserver(observer); err != nil {
		t.Fatalf("AddObserver(%+v) failed: %v", observer, err)
	}
}

func mustAddInterestEntity(t *testing.T, b *impl.InterestReplicationBoard, entity impl.InterestEntity) {
	t.Helper()
	if err := b.AddEntity(entity); err != nil {
		t.Fatalf("AddEntity(%+v) failed: %v", entity, err)
	}
}

func mustCommitInterestFrame(t *testing.T, b *impl.InterestReplicationBoard, frame uint64) []impl.InterestEvent {
	t.Helper()
	events, err := b.CommitFrame(frame)
	if err != nil {
		t.Fatalf("CommitFrame(%d) failed: %v", frame, err)
	}
	return events
}

func eventPairs(events []impl.InterestEvent) []string {
	pairs := make([]string, len(events))
	for i := range events {
		pairs[i] = events[i].Kind + ":" + events[i].ObserverID + ":" + events[i].EntityID
	}
	return pairs
}

func TestObserverAddValidationDuplicateAndLimit(t *testing.T) {
	b := newInterestBoard()
	if err := b.AddObserver(interestObserver("", 0, 0)); !errors.Is(err, impl.ErrInvalidObserver) {
		t.Fatalf("blank observer error = %v, want ErrInvalidObserver", err)
	}
	mustAddInterestObserver(t, b, interestObserver("o1", 1, 2))
	if err := b.AddObserver(interestObserver("o1", 3, 4)); !errors.Is(err, impl.ErrObserverExists) {
		t.Fatalf("duplicate observer error = %v, want ErrObserverExists", err)
	}
	got, ok := b.Observer("o1")
	if !ok || got.Pos.X != 1 || got.Pos.Y != 2 {
		t.Fatalf("Observer(o1) = %+v, %v; want (1,2)", got, ok)
	}
	got.Pos.X = 99
	again, _ := b.Observer("o1")
	if again.Pos.X != 1 {
		t.Fatalf("stored observer changed by mutating copy: %+v", again)
	}

	limited := impl.NewInterestReplicationBoard(impl.InterestConfig{
		MaxObservers:      2,
		MaxEntities:       4,
		EnterRadius:       5,
		KeepRadius:        8,
		MaxEventsPerFrame: 4,
	})
	mustAddInterestObserver(t, limited, interestObserver("a", 0, 0))
	mustAddInterestObserver(t, limited, interestObserver("b", 0, 0))
	if err := limited.AddObserver(interestObserver("c", 0, 0)); !errors.Is(err, impl.ErrObserverLimit) {
		t.Fatalf("over-limit observer error = %v, want ErrObserverLimit", err)
	}
}

func TestObserverRemoveMoveAndLookup(t *testing.T) {
	b := newInterestBoard()
	if err := b.MoveObserver("missing", impl.Vec2{X: 1}); !errors.Is(err, impl.ErrObserverNotFound) {
		t.Fatalf("move missing observer error = %v, want ErrObserverNotFound", err)
	}
	if err := b.RemoveObserver("missing"); !errors.Is(err, impl.ErrObserverNotFound) {
		t.Fatalf("remove missing observer error = %v, want ErrObserverNotFound", err)
	}
	mustAddInterestObserver(t, b, interestObserver("o1", 1, 1))
	if err := b.MoveObserver("o1", impl.Vec2{X: 2, Y: 3}); err != nil {
		t.Fatalf("MoveObserver(o1) failed: %v", err)
	}
	got, _ := b.Observer("o1")
	if got.Pos.X != 2 || got.Pos.Y != 3 {
		t.Fatalf("observer position = %+v, want (2,3)", got.Pos)
	}
	if err := b.RemoveObserver("o1"); err != nil {
		t.Fatalf("RemoveObserver(o1) failed: %v", err)
	}
	if _, ok := b.Observer("o1"); ok {
		t.Fatal("Observer(o1) after remove = found, want missing")
	}
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 0 {
		t.Fatalf("events after observer removal = %v, want none", eventPairs(events))
	}
}

func TestEntityAddValidationDuplicateAndLimit(t *testing.T) {
	b := newInterestBoard()
	if err := b.AddEntity(interestEntity("", 0, 0, 0, true)); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("blank entity error = %v, want ErrInvalidEntity", err)
	}
	mustAddInterestEntity(t, b, interestEntity("e1", 1, 1, 2, true))
	if err := b.AddEntity(interestEntity("e1", 2, 2, 2, true)); !errors.Is(err, impl.ErrEntityExists) {
		t.Fatalf("duplicate entity error = %v, want ErrEntityExists", err)
	}
	got, ok := b.Entity("e1")
	if !ok || got.Priority != 2 || !got.Active || got.Pos.X != 1 {
		t.Fatalf("Entity(e1) = %+v, %v; want active priority 2 at x=1", got, ok)
	}
	got.Pos.X = 99
	again, _ := b.Entity("e1")
	if again.Pos.X != 1 {
		t.Fatalf("stored entity changed by mutating copy: %+v", again)
	}

	limited := impl.NewInterestReplicationBoard(impl.InterestConfig{
		MaxObservers:      2,
		MaxEntities:       2,
		EnterRadius:       5,
		KeepRadius:        8,
		MaxEventsPerFrame: 4,
	})
	mustAddInterestEntity(t, limited, interestEntity("a", 0, 0, 0, true))
	mustAddInterestEntity(t, limited, interestEntity("b", 0, 0, 0, true))
	if err := limited.AddEntity(interestEntity("c", 0, 0, 0, true)); !errors.Is(err, impl.ErrEntityLimit) {
		t.Fatalf("over-limit entity error = %v, want ErrEntityLimit", err)
	}
}

func TestEntityRemoveMoveAndLookup(t *testing.T) {
	b := newInterestBoard()
	if err := b.MoveEntity("missing", impl.Vec2{X: 1}); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("move missing entity error = %v, want ErrEntityNotFound", err)
	}
	if err := b.RemoveEntity("missing"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("remove missing entity error = %v, want ErrEntityNotFound", err)
	}
	mustAddInterestEntity(t, b, interestEntity("e1", 1, 1, 0, true))
	if err := b.MoveEntity("e1", impl.Vec2{X: 4, Y: 2}); err != nil {
		t.Fatalf("MoveEntity(e1) failed: %v", err)
	}
	got, _ := b.Entity("e1")
	if got.Pos.X != 4 || got.Pos.Y != 2 {
		t.Fatalf("entity position = %+v, want (4,2)", got.Pos)
	}
	if err := b.RemoveEntity("e1"); err != nil {
		t.Fatalf("RemoveEntity(e1) failed: %v", err)
	}
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 0 {
		t.Fatalf("events for never-visible removed entity = %v, want none", eventPairs(events))
	}
}

func TestEnterEventAtRadiusBoundary(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("near", 5, 0, 0, true))
	mustAddInterestEntity(t, b, interestEntity("far", 6, 0, 0, true))
	events := mustCommitInterestFrame(t, b, 1)
	if len(events) != 1 || events[0].Kind != impl.EventEnter || events[0].EntityID != "near" {
		t.Fatalf("enter events = %v, want only enter:near", eventPairs(events))
	}
	visible := b.Visible("o1")
	if len(visible) != 1 || visible[0] != "near" {
		t.Fatalf("Visible(o1) = %v, want [near]", visible)
	}
}

func TestHysteresisKeepsVisibleInsideKeepRadius(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("e1", 5, 0, 0, true))
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 1 {
		t.Fatalf("initial enter events = %v, want one", eventPairs(events))
	}
	if err := b.MoveEntity("e1", impl.Vec2{X: 7, Y: 0}); err != nil {
		t.Fatalf("MoveEntity(e1) failed: %v", err)
	}
	if events := mustCommitInterestFrame(t, b, 2); len(events) != 0 {
		t.Fatalf("events inside keep radius = %v, want none", eventPairs(events))
	}
	visible := b.Visible("o1")
	if len(visible) != 1 || visible[0] != "e1" {
		t.Fatalf("Visible(o1) = %v, want [e1]", visible)
	}
}

func TestLeaveBeyondKeepRadiusAndReenter(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("e1", 5, 0, 0, true))
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 1 {
		t.Fatalf("initial enter events = %v, want one", eventPairs(events))
	}
	if err := b.MoveEntity("e1", impl.Vec2{X: 9, Y: 0}); err != nil {
		t.Fatalf("MoveEntity(e1) failed: %v", err)
	}
	events := mustCommitInterestFrame(t, b, 2)
	if len(events) != 1 || events[0].Kind != impl.EventLeave || events[0].EntityID != "e1" {
		t.Fatalf("leave events = %v, want only leave:e1", eventPairs(events))
	}
	if visible := b.Visible("o1"); len(visible) != 0 {
		t.Fatalf("Visible(o1) after leave = %v, want empty", visible)
	}
	if err := b.MoveEntity("e1", impl.Vec2{X: 4, Y: 0}); err != nil {
		t.Fatalf("MoveEntity(e1) reenter failed: %v", err)
	}
	events = mustCommitInterestFrame(t, b, 3)
	if len(events) != 1 || events[0].Kind != impl.EventEnter || events[0].EntityID != "e1" {
		t.Fatalf("reenter events = %v, want only enter:e1", eventPairs(events))
	}
}

func TestEventOrderingByKindPriorityDistanceAndID(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("old", 1, 0, 0, true))
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 1 {
		t.Fatalf("seed enter events = %v, want one", eventPairs(events))
	}
	mustAddInterestEntity(t, b, interestEntity("fresh-high", 1, 0, 3, true))
	mustAddInterestEntity(t, b, interestEntity("fresh-a", 2, 0, 1, true))
	mustAddInterestEntity(t, b, interestEntity("fresh-b", 2, 0, 1, true))
	mustAddInterestEntity(t, b, interestEntity("fresh-low", 4, 0, 0, true))
	if err := b.MoveEntity("old", impl.Vec2{X: 20, Y: 0}); err != nil {
		t.Fatalf("MoveEntity(old) failed: %v", err)
	}
	events := mustCommitInterestFrame(t, b, 2)
	want := []string{"enter:o1:fresh-high", "enter:o1:fresh-a", "enter:o1:fresh-b", "enter:o1:fresh-low", "leave:o1:old"}
	got := eventPairs(events)
	if len(got) != len(want) {
		t.Fatalf("ordered events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ordered events = %v, want %v", got, want)
		}
	}
}

func TestPerFrameEventBudgetAndCarryOver(t *testing.T) {
	b := impl.NewInterestReplicationBoard(impl.InterestConfig{
		MaxObservers:      2,
		MaxEntities:       8,
		EnterRadius:       5,
		KeepRadius:        8,
		MaxEventsPerFrame: 2,
	})
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	for i, id := range []string{"e1", "e2", "e3", "e4"} {
		mustAddInterestEntity(t, b, interestEntity(id, int64(i+1), 0, 0, true))
	}
	first := mustCommitInterestFrame(t, b, 1)
	if got := eventPairs(first); len(got) != 2 || got[0] != "enter:o1:e1" || got[1] != "enter:o1:e2" {
		t.Fatalf("first budgeted events = %v, want e1,e2", got)
	}
	if visible := b.Visible("o1"); len(visible) != 2 {
		t.Fatalf("visible after first budget = %v, want two", visible)
	}
	second := mustCommitInterestFrame(t, b, 2)
	if got := eventPairs(second); len(got) != 2 || got[0] != "enter:o1:e3" || got[1] != "enter:o1:e4" {
		t.Fatalf("second budgeted events = %v, want e3,e4", got)
	}
	if visible := b.Visible("o1"); len(visible) != 4 {
		t.Fatalf("visible after second budget = %v, want four", visible)
	}
}

func TestCommitFrameRegressionAndEqualNoop(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("e1", 1, 0, 0, true))
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 1 {
		t.Fatalf("first commit events = %v, want one", eventPairs(events))
	}
	if _, err := b.CommitFrame(0); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("regressing CommitFrame error = %v, want ErrFrameRegression", err)
	}
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 0 {
		t.Fatalf("equal-frame commit events = %v, want none", eventPairs(events))
	}
	if visible := b.Visible("o1"); len(visible) != 1 {
		t.Fatalf("visible after equal commit = %v, want one", visible)
	}
	stats := b.Stats()
	if stats.LastFrame != 1 || stats.EmittedEvents != 1 {
		t.Fatalf("stats = %+v, want last frame 1 and one emitted event", stats)
	}
}

func TestMultipleObserversIndependent(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestObserver(t, b, interestObserver("o2", 100, 0))
	mustAddInterestEntity(t, b, interestEntity("near-one", 1, 0, 0, true))
	mustAddInterestEntity(t, b, interestEntity("near-two", 99, 0, 0, true))
	events := mustCommitInterestFrame(t, b, 1)
	want := []string{"enter:o1:near-one", "enter:o2:near-two"}
	got := eventPairs(events)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("observer events = %v, want %v", got, want)
	}
	if visible := b.Visible("o1"); len(visible) != 1 || visible[0] != "near-one" {
		t.Fatalf("Visible(o1) = %v, want [near-one]", visible)
	}
	if visible := b.Visible("o2"); len(visible) != 1 || visible[0] != "near-two" {
		t.Fatalf("Visible(o2) = %v, want [near-two]", visible)
	}
}

func TestRemovedEntityProducesLeave(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("e1", 1, 0, 0, true))
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 1 {
		t.Fatalf("enter events = %v, want one", eventPairs(events))
	}
	if err := b.RemoveEntity("e1"); err != nil {
		t.Fatalf("RemoveEntity(e1) failed: %v", err)
	}
	events := mustCommitInterestFrame(t, b, 2)
	if len(events) != 1 || events[0].Kind != impl.EventLeave || events[0].EntityID != "e1" {
		t.Fatalf("removed entity events = %v, want leave:e1", eventPairs(events))
	}
	if visible := b.Visible("o1"); len(visible) != 0 {
		t.Fatalf("Visible(o1) after removal = %v, want empty", visible)
	}
}

func TestVisibleCopyAndStats(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("e1", 1, 0, 0, true))
	mustAddInterestEntity(t, b, interestEntity("e2", 2, 0, 0, true))
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 2 {
		t.Fatalf("enter events = %v, want two", eventPairs(events))
	}
	visible := b.Visible("o1")
	if len(visible) != 2 || visible[0] != "e1" || visible[1] != "e2" {
		t.Fatalf("Visible(o1) = %v, want [e1 e2]", visible)
	}
	visible[0] = "mutated"
	again := b.Visible("o1")
	if again[0] != "e1" {
		t.Fatalf("stored visibility changed by mutating copy: %v", again)
	}
	stats := b.Stats()
	if stats.Observers != 1 || stats.Entities != 2 || stats.VisibleRelations != 2 || stats.LastFrame != 1 || stats.EmittedEvents != 2 {
		t.Fatalf("stats = %+v, want 1 observer, 2 entities, 2 relations, frame 1, 2 events", stats)
	}
}

func TestSnapshotRestorePreservesRelations(t *testing.T) {
	b := newInterestBoard()
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	mustAddInterestEntity(t, b, interestEntity("e1", 1, 0, 0, true))
	if events := mustCommitInterestFrame(t, b, 1); len(events) != 1 {
		t.Fatalf("enter events = %v, want one", eventPairs(events))
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newInterestBoard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats().LastFrame; got != 1 {
		t.Fatalf("restored LastFrame = %d, want 1", got)
	}
	if visible := restored.Visible("o1"); len(visible) != 1 || visible[0] != "e1" {
		t.Fatalf("restored Visible(o1) = %v, want [e1]", visible)
	}
	if err := restored.MoveEntity("e1", impl.Vec2{X: 20, Y: 0}); err != nil {
		t.Fatalf("restored MoveEntity failed: %v", err)
	}
	if events := mustCommitInterestFrame(t, restored, 2); len(events) != 1 || events[0].Kind != impl.EventLeave {
		t.Fatalf("restored leave events = %v, want one leave", eventPairs(events))
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if visible := restored.Visible("o1"); len(visible) != 0 {
		t.Fatalf("visibility after malformed Restore = %v, want empty", visible)
	}
}

func TestConcurrentCommitSingleFrameWinner(t *testing.T) {
	b := impl.NewInterestReplicationBoard(impl.InterestConfig{
		MaxObservers:      2,
		MaxEntities:       8,
		EnterRadius:       5,
		KeepRadius:        8,
		MaxEventsPerFrame: 1,
	})
	mustAddInterestObserver(t, b, interestObserver("o1", 0, 0))
	for i, id := range []string{"e1", "e2", "e3", "e4"} {
		mustAddInterestEntity(t, b, interestEntity(id, int64(i+1), 0, 0, true))
	}

	const workers = 16
	var wg sync.WaitGroup
	eventCounts := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			events, err := b.CommitFrame(1)
			eventCounts <- len(events)
			errs <- err
		}()
	}
	wg.Wait()
	close(eventCounts)
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent CommitFrame error = %v, want nil", err)
		}
	}
	withEvents := 0
	for count := range eventCounts {
		if count > 0 {
			withEvents++
			if count != 1 {
				t.Fatalf("winning commit events = %d, want 1", count)
			}
		}
	}
	if withEvents != 1 {
		t.Fatalf("commits emitting events = %d, want exactly 1", withEvents)
	}
	if visible := b.Visible("o1"); len(visible) != 1 {
		t.Fatalf("Visible(o1) after race = %v, want one", visible)
	}
	if got := b.Stats().EmittedEvents; got != 1 {
		t.Fatalf("EmittedEvents = %d, want 1", got)
	}
}
