package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-sys-03"
)

func newWarden(maxMounts, maxDepth, maxDeliveries int) *impl.MountPropagationWarden {
	return impl.NewMountPropagationWarden(impl.PropagationConfig{
		MaxMounts:     maxMounts,
		MaxDepth:      maxDepth,
		MaxDeliveries: maxDeliveries,
	})
}

func mustAddMount(t *testing.T, w *impl.MountPropagationWarden, spec impl.MountSpec) {
	t.Helper()
	if err := w.AddMount(spec); err != nil {
		t.Fatalf("AddMount(%+v) failed: %v", spec, err)
	}
}

func deliveryIDs(items []impl.PropagationDelivery) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.MountID)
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

func TestAddMountStoresRootAndRejectsInvalid(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	rec, ok := w.Lookup("root")
	if !ok || rec.ID != "root" || rec.ParentID != "" || rec.Depth != 0 || rec.Mode != impl.ModePrivate {
		t.Fatalf("root record = %+v, ok=%v", rec, ok)
	}
	if err := w.AddMount(impl.MountSpec{ID: "root", Mode: impl.ModePrivate}); !errors.Is(err, impl.ErrDuplicateMount) {
		t.Fatalf("duplicate root error = %v, want ErrDuplicateMount", err)
	}
	if err := w.AddMount(impl.MountSpec{ID: "child", ParentID: "missing", Mode: impl.ModePrivate}); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("missing parent error = %v, want ErrMountNotFound", err)
	}
	if err := w.AddMount(impl.MountSpec{ID: "child", ParentID: "root", Mode: "detached"}); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidMode", err)
	}
	if err := w.AddMount(impl.MountSpec{ID: "", ParentID: "root", Mode: impl.ModePrivate}); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("blank id error = %v, want ErrInvalidMount", err)
	}
	if err := w.AddMount(impl.MountSpec{ID: "s1", ParentID: "root", Mode: impl.ModeShared}); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("shared without group error = %v, want ErrInvalidMount", err)
	}
	if err := w.AddMount(impl.MountSpec{ID: "p1", ParentID: "root", Mode: impl.ModePrivate, PeerGroup: "g1"}); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("private with group error = %v, want ErrInvalidMount", err)
	}
	if err := w.AddMount(impl.MountSpec{ID: "u1", ParentID: "root", Mode: impl.ModeUnbindable, PeerGroup: "g1"}); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("unbindable with group error = %v, want ErrInvalidMount", err)
	}
	mustAddMount(t, w, impl.MountSpec{ID: "s1", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "l1", ParentID: "root", Mode: impl.ModeSlave, PeerGroup: "g1"})
	if rec, ok := w.Lookup("l1"); !ok || rec.PeerGroup != "g1" {
		t.Fatalf("slave record = %+v, ok=%v", rec, ok)
	}
}

func TestAddMountEnforcesDepthAndCount(t *testing.T) {
	deep := newWarden(8, 2, 8)
	mustAddMount(t, deep, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, deep, impl.MountSpec{ID: "a", ParentID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, deep, impl.MountSpec{ID: "b", ParentID: "a", Mode: impl.ModePrivate})
	if err := deep.AddMount(impl.MountSpec{ID: "c", ParentID: "b", Mode: impl.ModePrivate}); !errors.Is(err, impl.ErrMountDepth) {
		t.Fatalf("depth error = %v, want ErrMountDepth", err)
	}

	small := newWarden(2, 4, 8)
	mustAddMount(t, small, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, small, impl.MountSpec{ID: "child", ParentID: "root", Mode: impl.ModePrivate})
	if err := small.AddMount(impl.MountSpec{ID: "extra", ParentID: "root", Mode: impl.ModePrivate}); !errors.Is(err, impl.ErrMountLimit) {
		t.Fatalf("limit error = %v, want ErrMountLimit", err)
	}
}

func TestTriggerIncludesSourceAndPrivateStops(t *testing.T) {
	w := newWarden(8, 4, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "child", ParentID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "grand", ParentID: "child", Mode: impl.ModePrivate})

	got, err := w.Trigger("root")
	if err != nil {
		t.Fatalf("Trigger(root) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"root"}) {
		t.Fatalf("private root deliveries = %v, want [root]", ids)
	}
	got, err = w.Trigger("child")
	if err != nil {
		t.Fatalf("Trigger(child) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"child"}) {
		t.Fatalf("private child deliveries = %v, want [child]", ids)
	}
}

func TestSharedTriggerReachesPeers(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "peer-a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "peer-b", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "other", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g2"})

	got, err := w.Trigger("peer-a")
	if err != nil {
		t.Fatalf("Trigger(peer-a) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"peer-a", "peer-b"}) {
		t.Fatalf("shared deliveries = %v, want [peer-a peer-b]", ids)
	}
}

func TestSlaveReceivesFromGroupButDoesNotPropagateBack(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "shared-a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "slave-a", ParentID: "root", Mode: impl.ModeSlave, PeerGroup: "g1"})

	got, err := w.Trigger("shared-a")
	if err != nil {
		t.Fatalf("Trigger(shared-a) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"shared-a", "slave-a"}) {
		t.Fatalf("shared deliveries = %v, want [shared-a slave-a]", ids)
	}
	got, err = w.Trigger("slave-a")
	if err != nil {
		t.Fatalf("Trigger(slave-a) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"slave-a"}) {
		t.Fatalf("slave deliveries = %v, want [slave-a]", ids)
	}
}

func TestSharedTriggerReachesChildren(t *testing.T) {
	w := newWarden(8, 4, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "child", ParentID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "grand", ParentID: "child", Mode: impl.ModePrivate})

	got, err := w.Trigger("root")
	if err != nil {
		t.Fatalf("Trigger(root) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"child", "root"}) {
		t.Fatalf("shared root deliveries = %v, want [child root]", ids)
	}
	got, err = w.Trigger("child")
	if err != nil {
		t.Fatalf("Trigger(child) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"child"}) {
		t.Fatalf("private child deliveries = %v, want [child]", ids)
	}
}

func TestUnbindableStopsDelivery(t *testing.T) {
	w := newWarden(8, 4, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "blocked", ParentID: "root", Mode: impl.ModeUnbindable})
	mustAddMount(t, w, impl.MountSpec{ID: "under", ParentID: "blocked", Mode: impl.ModePrivate})

	got, err := w.Trigger("root")
	if err != nil {
		t.Fatalf("Trigger(root) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"root"}) {
		t.Fatalf("unbindable child deliveries = %v, want [root]", ids)
	}
	got, err = w.Trigger("blocked")
	if err != nil {
		t.Fatalf("Trigger(blocked) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"blocked"}) {
		t.Fatalf("unbindable source deliveries = %v, want [blocked]", ids)
	}
}

func TestTriggerOrdersDeliveries(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "m-c", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "m-a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "m-b", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})

	got, err := w.Trigger("m-c")
	if err != nil {
		t.Fatalf("Trigger(m-c) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"m-a", "m-b", "m-c"}) {
		t.Fatalf("ordered deliveries = %v, want [m-a m-b m-c]", ids)
	}
	if len(got) != 3 || got[0].Depth != 1 || got[0].Via == "" {
		t.Fatalf("delivery detail = %+v", got)
	}
}

func TestTriggerBudgetIsAtomic(t *testing.T) {
	w := newWarden(8, 3, 2)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "b", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "c", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})

	if _, err := w.Trigger("a"); !errors.Is(err, impl.ErrPropagationBudget) {
		t.Fatalf("budget error = %v, want ErrPropagationBudget", err)
	}
	if stats := w.Stats(); stats.Events != 0 || stats.Deliveries != 0 {
		t.Fatalf("stats after budget error = %+v, want zero events and deliveries", stats)
	}
	if rec, ok := w.Lookup("b"); !ok || rec.PeerGroup != "g1" {
		t.Fatalf("state changed after budget error: %+v ok=%v", rec, ok)
	}

	roomy := newWarden(8, 3, 3)
	mustAddMount(t, roomy, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, roomy, impl.MountSpec{ID: "a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, roomy, impl.MountSpec{ID: "b", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, roomy, impl.MountSpec{ID: "c", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	got, err := roomy.Trigger("a")
	if err != nil || len(got) != 3 {
		t.Fatalf("roomy trigger = %v, %v; want 3 deliveries", deliveryIDs(got), err)
	}
}

func TestJoinPeerGroupMerges(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "b", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "c", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g2"})
	mustAddMount(t, w, impl.MountSpec{ID: "d", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g2"})

	if err := w.JoinPeerGroup("a", "c"); err != nil {
		t.Fatalf("JoinPeerGroup(a,c) failed: %v", err)
	}
	got, err := w.Trigger("b")
	if err != nil {
		t.Fatalf("Trigger(b) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"a", "b", "c", "d"}) {
		t.Fatalf("merged peer deliveries = %v, want [a b c d]", ids)
	}
	if err := w.JoinPeerGroup("a", "a"); err != nil {
		t.Fatalf("same group join failed: %v", err)
	}
	if err := w.JoinPeerGroup("a", "root"); !errors.Is(err, impl.ErrNotShared) {
		t.Fatalf("non-shared join error = %v, want ErrNotShared", err)
	}
	if err := w.JoinPeerGroup("a", "missing"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("missing join error = %v, want ErrMountNotFound", err)
	}
}

func TestSetPropagationChangesModeAndGroup(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "b", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})

	if err := w.SetPropagation("a", impl.ModePrivate, ""); err != nil {
		t.Fatalf("SetPropagation(private) failed: %v", err)
	}
	got, err := w.Trigger("a")
	if err != nil {
		t.Fatalf("Trigger(a) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"a"}) {
		t.Fatalf("private deliveries = %v, want [a]", ids)
	}
	if err := w.SetPropagation("a", impl.ModeShared, "g1"); err != nil {
		t.Fatalf("SetPropagation(shared) failed: %v", err)
	}
	got, err = w.Trigger("b")
	if err != nil {
		t.Fatalf("Trigger(b) failed: %v", err)
	}
	if ids := deliveryIDs(got); !equalStrings(ids, []string{"a", "b"}) {
		t.Fatalf("rejoined deliveries = %v, want [a b]", ids)
	}
	if err := w.SetPropagation("a", impl.ModeShared, "g1"); err != nil {
		t.Fatalf("idempotent SetPropagation failed: %v", err)
	}
	if err := w.SetPropagation("a", "detached", ""); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidMode", err)
	}
	if err := w.SetPropagation("missing", impl.ModePrivate, ""); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("missing mount error = %v, want ErrMountNotFound", err)
	}
}

func TestRemoveMountIsLeafOnly(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "child", ParentID: "root", Mode: impl.ModePrivate})

	if err := w.RemoveMount("root"); !errors.Is(err, impl.ErrHasChildren) {
		t.Fatalf("remove parent error = %v, want ErrHasChildren", err)
	}
	if err := w.RemoveMount("child"); err != nil {
		t.Fatalf("RemoveMount(child) failed: %v", err)
	}
	if _, ok := w.Lookup("child"); ok {
		t.Fatal("child still present after removal")
	}
	if _, err := w.Trigger("child"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("trigger removed mount error = %v, want ErrMountNotFound", err)
	}
	if err := w.RemoveMount("child"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("remove twice error = %v, want ErrMountNotFound", err)
	}
}

func TestLookupAndMountsReturnCopies(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "b", ParentID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "a", ParentID: "root", Mode: impl.ModePrivate})

	all := w.Mounts()
	if ids := deliveryIDsFromRecords(all); !equalStrings(ids, []string{"a", "b", "root"}) {
		t.Fatalf("mounts order = %v, want [a b root]", ids)
	}
	all[0].ID = "tampered"
	if rec, ok := w.Lookup("a"); !ok || rec.ID != "a" {
		t.Fatalf("mutation leaked: %+v ok=%v", rec, ok)
	}
	if stats := w.Stats(); stats.Mounts != 3 || stats.Private != 3 {
		t.Fatalf("stats = %+v, want 3 mounts and 3 private", stats)
	}
}

func deliveryIDsFromRecords(items []impl.MountRecord) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	return out
}

func TestSnapshotRestorePreservesTree(t *testing.T) {
	w := newWarden(8, 4, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "shared", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "child", ParentID: "shared", Mode: impl.ModePrivate})

	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := w.RemoveMount("child"); err != nil {
		t.Fatalf("RemoveMount(child) failed: %v", err)
	}
	if err := w.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if rec, ok := w.Lookup("child"); !ok || rec.ParentID != "shared" {
		t.Fatalf("restored child = %+v ok=%v", rec, ok)
	}
	if rec, ok := w.Lookup("shared"); !ok || rec.Mode != impl.ModeShared || rec.PeerGroup != "g1" {
		t.Fatalf("restored shared = %+v ok=%v", rec, ok)
	}
	if err := w.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if stats := w.Stats(); stats.Mounts != 3 {
		t.Fatalf("state changed after bad restore: %+v", stats)
	}
}

func TestConcurrentTriggersAreSerialized(t *testing.T) {
	w := newWarden(8, 3, 8)
	mustAddMount(t, w, impl.MountSpec{ID: "root", Mode: impl.ModePrivate})
	mustAddMount(t, w, impl.MountSpec{ID: "a", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})
	mustAddMount(t, w, impl.MountSpec{ID: "b", ParentID: "root", Mode: impl.ModeShared, PeerGroup: "g1"})

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := w.Trigger("a")
			if err != nil {
				errs <- err
				return
			}
			if ids := deliveryIDs(got); !equalStrings(ids, []string{"a", "b"}) {
				errs <- errors.New("unstable delivery set")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent trigger failed: %v", err)
	}
	stats := w.Stats()
	if stats.Events != workers || stats.Deliveries != workers*2 {
		t.Fatalf("stats = %+v, want events=%d deliveries=%d", stats, workers, workers*2)
	}
}
