package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-render-09"
)

func newPlanner(maxSlots, maxBytes int) *impl.TransientAliasPlanner {
	return impl.NewTransientAliasPlanner(impl.Config{MaxSlots: maxSlots, MaxBytesPerSlot: maxBytes})
}

func startFrame(t *testing.T, p *impl.TransientAliasPlanner, frame uint64) {
	t.Helper()
	if err := p.BeginFrame(frame); err != nil {
		t.Fatalf("begin frame %d: %v", frame, err)
	}
}

func addPasses(t *testing.T, p *impl.TransientAliasPlanner, ids ...string) {
	t.Helper()
	for i, id := range ids {
		if err := p.DeclarePass(id, i); err != nil {
			t.Fatalf("declare pass %s: %v", id, err)
		}
	}
}

func addAttachment(t *testing.T, p *impl.TransientAliasPlanner, id string, bytes int, first, last string) {
	t.Helper()
	if err := p.DeclareAttachment(id, bytes, first, last); err != nil {
		t.Fatalf("declare attachment %s: %v", id, err)
	}
}

func TestBeginFrameAdvancesAndRejectsBackward(t *testing.T) {
	p := newPlanner(4, 1024)
	if p.Frame() != 0 {
		t.Fatalf("initial frame = %d, want 0", p.Frame())
	}
	startFrame(t, p, 2)
	if p.Frame() != 2 {
		t.Fatalf("frame = %d, want 2", p.Frame())
	}
	if err := p.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame err = %v, want ErrFrameOrder", err)
	}
	if p.Frame() != 2 {
		t.Fatalf("frame changed after rejection: %d", p.Frame())
	}
}

func TestDeclarePassValidatesIDsAndOrder(t *testing.T) {
	p := newPlanner(4, 1024)
	startFrame(t, p, 1)
	if err := p.DeclarePass("", 0); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("empty pass err = %v, want ErrInvalidPass", err)
	}
	if err := p.DeclarePass("main", -1); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("negative order err = %v, want ErrInvalidPass", err)
	}
	if err := p.DeclarePass("main", 0); err != nil {
		t.Fatalf("declare main: %v", err)
	}
	if err := p.DeclarePass("main", 1); !errors.Is(err, impl.ErrPassExists) {
		t.Fatalf("duplicate pass err = %v, want ErrPassExists", err)
	}
}

func TestDeclareAttachmentValidatesRangeAndPasses(t *testing.T) {
	p := newPlanner(4, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1")
	if err := p.DeclareAttachment("", 10, "p0", "p0"); !errors.Is(err, impl.ErrInvalidAttachment) {
		t.Fatalf("empty attachment err = %v, want ErrInvalidAttachment", err)
	}
	if err := p.DeclareAttachment("a", -1, "p0", "p0"); !errors.Is(err, impl.ErrInvalidAttachment) {
		t.Fatalf("negative bytes err = %v, want ErrInvalidAttachment", err)
	}
	if err := p.DeclareAttachment("a", 10, "ghost", "p0"); !errors.Is(err, impl.ErrPassNotFound) {
		t.Fatalf("unknown pass err = %v, want ErrPassNotFound", err)
	}
	if err := p.DeclareAttachment("a", 10, "p1", "p0"); !errors.Is(err, impl.ErrPassRange) {
		t.Fatalf("reversed range err = %v, want ErrPassRange", err)
	}
	addAttachment(t, p, "a", 10, "p0", "p1")
	if err := p.DeclareAttachment("a", 20, "p0", "p0"); !errors.Is(err, impl.ErrAttachmentExists) {
		t.Fatalf("duplicate attachment err = %v, want ErrAttachmentExists", err)
	}
}

func TestDeclareAttachmentEnforcesPerSlotBytes(t *testing.T) {
	p := newPlanner(2, 100)
	startFrame(t, p, 1)
	addPasses(t, p, "p0")
	if err := p.DeclareAttachment("big", 101, "p0", "p0"); !errors.Is(err, impl.ErrSlotBytes) {
		t.Fatalf("oversized attachment err = %v, want ErrSlotBytes", err)
	}
	if err := p.DeclareAttachment("exact", 100, "p0", "p0"); err != nil {
		t.Fatalf("exact size attachment: %v", err)
	}
}

func TestBuildAliasesDisjointAttachments(t *testing.T) {
	p := newPlanner(4, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1", "p2", "p3")
	addAttachment(t, p, "A", 100, "p0", "p0")
	addAttachment(t, p, "B", 50, "p1", "p1")
	addAttachment(t, p, "C", 80, "p0", "p1")
	addAttachment(t, p, "D", 120, "p2", "p3")
	addAttachment(t, p, "E", 60, "p3", "p3")
	summary, err := p.Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if summary.Attachments != 5 || summary.SlotsUsed != 2 || summary.Aliased != 3 {
		t.Fatalf("summary = %+v", summary)
	}
	want := map[string]int{"A": 0, "B": 0, "C": 1, "D": 0, "E": 1}
	for id, slot := range want {
		got, ok := p.Assignment(id)
		if !ok || got.Slot != slot {
			t.Fatalf("assignment %s = %+v,%v, want slot %d", id, got, ok, slot)
		}
	}
}

func TestBuildSeparatesOverlappingAttachments(t *testing.T) {
	p := newPlanner(4, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1", "p2")
	addAttachment(t, p, "A", 10, "p0", "p2")
	addAttachment(t, p, "B", 10, "p1", "p1")
	addAttachment(t, p, "C", 10, "p2", "p2")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	a, _ := p.Assignment("A")
	b, _ := p.Assignment("B")
	c, _ := p.Assignment("C")
	if a.Slot == b.Slot {
		t.Fatalf("A and B overlap but share slot %d", a.Slot)
	}
	if b.Slot != c.Slot {
		t.Fatalf("B and C are disjoint but use %d and %d", b.Slot, c.Slot)
	}
}

func TestBuildDeterministicAcrossDeclarationOrder(t *testing.T) {
	decl := func(reverse bool) *impl.TransientAliasPlanner {
		p := newPlanner(4, 1024)
		startFrame(t, p, 1)
		addPasses(t, p, "p0", "p1", "p2")
		if reverse {
			addAttachment(t, p, "C", 40, "p2", "p2")
			addAttachment(t, p, "B", 30, "p1", "p1")
			addAttachment(t, p, "A", 20, "p0", "p0")
		} else {
			addAttachment(t, p, "A", 20, "p0", "p0")
			addAttachment(t, p, "B", 30, "p1", "p1")
			addAttachment(t, p, "C", 40, "p2", "p2")
		}
		if _, err := p.Build(); err != nil {
			t.Fatalf("build: %v", err)
		}
		return p
	}
	first := decl(false)
	second := decl(true)
	for _, id := range []string{"A", "B", "C"} {
		a, _ := first.Assignment(id)
		b, _ := second.Assignment(id)
		if a != b {
			t.Fatalf("assignment %s differs: %+v vs %+v", id, a, b)
		}
	}
}

func TestBuildSlotBudgetFailure(t *testing.T) {
	p := newPlanner(1, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1", "p2")
	addAttachment(t, p, "A", 10, "p0", "p1")
	addAttachment(t, p, "B", 10, "p1", "p2")
	if _, err := p.Build(); !errors.Is(err, impl.ErrSlotBudget) {
		t.Fatalf("budget err = %v, want ErrSlotBudget", err)
	}
	if _, ok := p.Assignment("A"); ok {
		t.Fatal("failed build left an assignment")
	}
}

func TestBuildIsIdempotent(t *testing.T) {
	p := newPlanner(2, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1")
	addAttachment(t, p, "A", 10, "p0", "p0")
	addAttachment(t, p, "B", 20, "p1", "p1")
	first, err := p.Build()
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	second, err := p.Build()
	if err != nil {
		t.Fatalf("second build: %v", err)
	}
	if first != second {
		t.Fatalf("summary changed: %+v vs %+v", first, second)
	}
	if st := p.Stats(); st.Builds != 1 {
		t.Fatalf("build count = %d, want 1", st.Builds)
	}
}

func TestDeclarationsSealedAfterBuild(t *testing.T) {
	p := newPlanner(2, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0")
	addAttachment(t, p, "A", 10, "p0", "p0")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := p.DeclarePass("late", 1); !errors.Is(err, impl.ErrFrameSealed) {
		t.Fatalf("late pass err = %v, want ErrFrameSealed", err)
	}
	if err := p.DeclareAttachment("late", 10, "p0", "p0"); !errors.Is(err, impl.ErrFrameSealed) {
		t.Fatalf("late attachment err = %v, want ErrFrameSealed", err)
	}
	startFrame(t, p, 2)
	addPasses(t, p, "p0")
	addAttachment(t, p, "A", 10, "p0", "p0")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build next frame: %v", err)
	}
}

func TestAliasesAndSlotsViews(t *testing.T) {
	p := newPlanner(3, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1", "p2")
	addAttachment(t, p, "A", 10, "p0", "p0")
	addAttachment(t, p, "B", 20, "p1", "p1")
	addAttachment(t, p, "C", 30, "p0", "p1")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	aliases := p.Aliases(0)
	if len(aliases) != 2 || aliases[0] != "A" || aliases[1] != "B" {
		t.Fatalf("aliases = %+v, want [A B]", aliases)
	}
	if got := p.Aliases(2); len(got) != 0 {
		t.Fatalf("unused slot aliases = %+v", got)
	}
	slots := p.Slots()
	if len(slots) != 2 || slots[0].Index != 0 || slots[1].Index != 1 {
		t.Fatalf("slots = %+v", slots)
	}
	if len(slots[0].Attachments) != 2 || len(slots[1].Attachments) != 1 {
		t.Fatalf("slot attachments = %+v", slots)
	}
}

func TestSlotsPeakBytes(t *testing.T) {
	p := newPlanner(2, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1", "p2", "p3")
	addAttachment(t, p, "A", 100, "p0", "p0")
	addAttachment(t, p, "B", 220, "p1", "p1")
	addAttachment(t, p, "C", 90, "p2", "p2")
	addAttachment(t, p, "D", 120, "p0", "p1")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	slots := p.Slots()
	if len(slots) != 2 {
		t.Fatalf("slots = %d, want 2", len(slots))
	}
	if slots[0].PeakBytes != 120 || slots[1].PeakBytes != 220 {
		t.Fatalf("peaks = %d,%d, want 120,220", slots[0].PeakBytes, slots[1].PeakBytes)
	}
}

func TestStats(t *testing.T) {
	p := newPlanner(1, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0", "p1")
	addAttachment(t, p, "A", 10, "p0", "p1")
	addAttachment(t, p, "B", 10, "p0", "p0")
	if _, err := p.Build(); !errors.Is(err, impl.ErrSlotBudget) {
		t.Fatalf("build err = %v, want ErrSlotBudget", err)
	}
	st := p.Stats()
	if st.Frames != 1 || st.Failures != 1 || st.Builds != 0 || st.Attachments != 2 {
		t.Fatalf("stats after failure = %+v", st)
	}
	startFrame(t, p, 2)
	addPasses(t, p, "p0")
	addAttachment(t, p, "A", 10, "p0", "p0")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build frame 2: %v", err)
	}
	st = p.Stats()
	if st.Frames != 2 || st.Builds != 1 || st.Attachments != 1 || st.Aliased != 0 {
		t.Fatalf("stats after success = %+v", st)
	}
}

func TestSnapshotRestorePreservesPlan(t *testing.T) {
	p := newPlanner(2, 1024)
	startFrame(t, p, 3)
	addPasses(t, p, "p0", "p1")
	addAttachment(t, p, "A", 10, "p0", "p0")
	addAttachment(t, p, "B", 20, "p1", "p1")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	startFrame(t, p, 4)
	addPasses(t, p, "p0")
	if _, err := p.Build(); err != nil {
		t.Fatalf("build frame 4: %v", err)
	}
	if err := p.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if p.Frame() != 3 {
		t.Fatalf("restored frame = %d, want 3", p.Frame())
	}
	a, ok := p.Assignment("A")
	if !ok || a.Slot != 0 || a.FirstOrder != 0 {
		t.Fatalf("restored assignment = %+v,%v", a, ok)
	}
	if _, ok := p.Assignment("missing"); ok {
		t.Fatal("unexpected assignment after restore")
	}
}

func TestBadSnapshotKeepsState(t *testing.T) {
	p := newPlanner(2, 1024)
	startFrame(t, p, 1)
	addPasses(t, p, "p0")
	addAttachment(t, p, "A", 10, "p0", "p0")
	if err := p.Restore([]byte("{bad")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	if p.Frame() != 1 {
		t.Fatalf("frame changed after bad restore: %d", p.Frame())
	}
	if _, err := p.Build(); err != nil {
		t.Fatalf("build after bad restore: %v", err)
	}
	if _, ok := p.Assignment("A"); !ok {
		t.Fatal("attachment lost after bad restore")
	}
}
