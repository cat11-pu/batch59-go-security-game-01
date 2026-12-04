package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-05"
)

func newAuraArbiter(maxPerUnit, maxStacks int) *impl.AuraStackArbiter {
	return impl.NewAuraStackArbiter(impl.AuraConfig{
		MaxAurasPerUnit:  maxPerUnit,
		MaxStacksPerAura: maxStacks,
	})
}

func testSpec(id, category, mode string, maxStacks, duration, priority int, dispellable bool) impl.AuraSpec {
	return impl.AuraSpec{
		ID:             id,
		Category:       category,
		StackMode:      mode,
		MaxStacks:      maxStacks,
		DurationFrames: duration,
		Priority:       priority,
		Dispellable:    dispellable,
	}
}

func auraApply(unit, aura, source string, frame uint64, stacks int) impl.ApplyRequest {
	return impl.ApplyRequest{UnitID: unit, AuraID: aura, SourceID: source, Frame: frame, Stacks: stacks}
}

func TestRegisterAuraRejectsInvalidSpecs(t *testing.T) {
	a := newAuraArbiter(4, 5)
	cases := []impl.AuraSpec{
		testSpec("", impl.CategoryBuff, impl.StackModeStack, 1, 10, 0, true),
		testSpec("a", "", impl.StackModeStack, 1, 10, 0, true),
		testSpec("a", impl.CategoryBuff, "repeat", 1, 10, 0, true),
		testSpec("a", impl.CategoryBuff, impl.StackModeStack, 0, 10, 0, true),
		testSpec("a", impl.CategoryBuff, impl.StackModeStack, 1, 0, 0, true),
	}
	for i, spec := range cases {
		if err := a.RegisterAura(spec); !errors.Is(err, impl.ErrInvalidAura) {
			t.Fatalf("case %d error = %v, want ErrInvalidAura", i, err)
		}
	}
}

func TestRegisterAuraIdempotentAndConflict(t *testing.T) {
	a := newAuraArbiter(4, 5)
	spec := testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 10, 5, true)
	if err := a.RegisterAura(spec); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if err := a.RegisterAura(spec); err != nil {
		t.Fatalf("idempotent RegisterAura failed: %v", err)
	}
	changed := spec
	changed.DurationFrames = 20
	if err := a.RegisterAura(changed); !errors.Is(err, impl.ErrAuraExists) {
		t.Fatalf("conflicting definition error = %v, want ErrAuraExists", err)
	}
	stored, ok := a.LookupAura("burn")
	if !ok || stored.DurationFrames != 10 {
		t.Fatalf("stored spec = %+v/%v, want original duration 10", stored, ok)
	}
}

func TestApplyRejectsUnknownAuraAndBadRequest(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if _, err := a.Apply(auraApply("unit-1", "ghost", "src", 10, 1)); !errors.Is(err, impl.ErrUnknownAura) {
		t.Fatalf("unknown aura error = %v, want ErrUnknownAura", err)
	}
	if err := a.RegisterAura(testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 10, 5, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "", 10, 1)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty source error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src", 10, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero stacks error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src", 0, 1)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero frame error = %v, want ErrInvalidRequest", err)
	}
}

func TestApplyRejectsEarlierFrame(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 10, 5, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src", 100, 1)); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src", 99, 1)); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("earlier frame error = %v, want ErrFrameOrder", err)
	}
	if got := a.StackCount("unit-1", "burn"); got != 1 {
		t.Fatalf("stack count after rejected frame = %d, want 1", got)
	}
}

func TestStackModeAccumulatesAndCaps(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 10, 5, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src-a", 100, 2)); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	instances := a.Auras("unit-1")
	if len(instances) != 1 || instances[0].Stacks != 2 || instances[0].ExpiresFrame != 110 {
		t.Fatalf("after first apply = %+v, want stacks 2 expiry 110", instances)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src-a", 105, 2)); err != nil {
		t.Fatalf("second Apply failed: %v", err)
	}
	instances = a.Auras("unit-1")
	if instances[0].Stacks != 3 || instances[0].ExpiresFrame != 115 {
		t.Fatalf("after capped apply = %+v, want stacks 3 expiry 115", instances[0])
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src-a", 106, 1)); err != nil {
		t.Fatalf("third Apply failed: %v", err)
	}
	instances = a.Auras("unit-1")
	if instances[0].Stacks != 3 || instances[0].ExpiresFrame != 116 {
		t.Fatalf("after overflow apply = %+v, want stacks 3 expiry 116", instances[0])
	}
}

func TestRefreshModeKeepsOneStack(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("chill", impl.CategoryDebuff, impl.StackModeRefresh, 5, 10, 4, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "chill", "src-a", 100, 3)); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	first := a.Auras("unit-1")[0]
	if first.Stacks != 1 || first.ExpiresFrame != 110 {
		t.Fatalf("refresh first apply = %+v, want stacks 1 expiry 110", first)
	}
	if _, err := a.Apply(auraApply("unit-1", "chill", "src-a", 105, 1)); err != nil {
		t.Fatalf("refresh Apply failed: %v", err)
	}
	second := a.Auras("unit-1")[0]
	if second.Stacks != 1 || second.ExpiresFrame != 115 {
		t.Fatalf("refreshed instance = %+v, want stacks 1 expiry 115", second)
	}
}

func TestReplaceModeSwitchesSource(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("mark", impl.CategoryBuff, impl.StackModeReplace, 3, 10, 2, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "mark", "src-a", 100, 1)); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "mark", "src-b", 105, 2)); err != nil {
		t.Fatalf("replace Apply failed: %v", err)
	}
	instances := a.Auras("unit-1")
	if len(instances) != 1 || instances[0].SourceID != "src-b" || instances[0].Stacks != 1 || instances[0].ExpiresFrame != 115 {
		t.Fatalf("replaced instance = %+v, want src-b stacks 1 expiry 115", instances)
	}
}

func TestUniqueModeLocksFirstSource(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("oath", impl.CategoryBuff, impl.StackModeUnique, 1, 10, 3, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "oath", "src-a", 100, 1)); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "oath", "src-a", 105, 1)); err != nil {
		t.Fatalf("same-source Apply failed: %v", err)
	}
	result, err := a.Apply(auraApply("unit-1", "oath", "src-b", 106, 1))
	if err != nil {
		t.Fatalf("other-source Apply returned error: %v", err)
	}
	if result.Applied || result.Reason != "already-present" {
		t.Fatalf("other-source result = %+v, want already-present", result)
	}
	instances := a.Auras("unit-1")
	if len(instances) != 1 || instances[0].SourceID != "src-a" || instances[0].ExpiresFrame != 115 {
		t.Fatalf("unique instance = %+v, want src-a expiry 115", instances)
	}
}

func TestUnitAuraLimit(t *testing.T) {
	a := newAuraArbiter(1, 5)
	if err := a.RegisterAura(testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 10, 5, true)); err != nil {
		t.Fatalf("RegisterAura(burn) failed: %v", err)
	}
	if err := a.RegisterAura(testSpec("haste", impl.CategoryBuff, impl.StackModeStack, 2, 10, 4, true)); err != nil {
		t.Fatalf("RegisterAura(haste) failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src-a", 100, 1)); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "haste", "src-a", 100, 1)); !errors.Is(err, impl.ErrUnitAuraLimit) {
		t.Fatalf("unit limit error = %v, want ErrUnitAuraLimit", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src-a", 105, 1)); err != nil {
		t.Fatalf("refresh at unit limit failed: %v", err)
	}
}

func TestAurasAreOrderedByPriority(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("alpha", impl.CategoryBuff, impl.StackModeStack, 3, 20, 1, true)); err != nil {
		t.Fatalf("RegisterAura(alpha) failed: %v", err)
	}
	if err := a.RegisterAura(testSpec("beta", impl.CategoryBuff, impl.StackModeStack, 3, 20, 9, true)); err != nil {
		t.Fatalf("RegisterAura(beta) failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "alpha", "src-a", 100, 2)); err != nil {
		t.Fatalf("Apply(alpha) failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "beta", "src-a", 100, 1)); err != nil {
		t.Fatalf("Apply(beta) failed: %v", err)
	}
	instances := a.Auras("unit-1")
	if len(instances) != 2 || instances[0].AuraID != "beta" || instances[1].AuraID != "alpha" {
		t.Fatalf("ordered instances = %+v, want beta then alpha", instances)
	}
	if got := a.StackCount("unit-1", "alpha"); got != 2 {
		t.Fatalf("alpha stack count = %d, want 2", got)
	}
}

func TestTickExpiresInstances(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 5, 5, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src-a", 100, 1)); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if got := a.Tick(104); got != 0 {
		t.Fatalf("Tick(104) = %d, want 0", got)
	}
	if got := len(a.Auras("unit-1")); got != 1 {
		t.Fatalf("instances before expiry = %d, want 1", got)
	}
	if got := a.Tick(106); got != 1 {
		t.Fatalf("Tick(106) = %d, want 1", got)
	}
	if got := len(a.Auras("unit-1")); got != 0 {
		t.Fatalf("instances after expiry = %d, want 0", got)
	}
	if got := a.UnitCount(); got != 0 {
		t.Fatalf("unit count after expiry = %d, want 0", got)
	}
}

func TestDispelRemovesLowestPriorityFirst(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("weak", impl.CategoryDebuff, impl.StackModeStack, 3, 20, 1, true)); err != nil {
		t.Fatalf("RegisterAura(weak) failed: %v", err)
	}
	if err := a.RegisterAura(testSpec("strong", impl.CategoryDebuff, impl.StackModeStack, 3, 20, 9, true)); err != nil {
		t.Fatalf("RegisterAura(strong) failed: %v", err)
	}
	for _, id := range []string{"weak", "strong"} {
		if _, err := a.Apply(auraApply("unit-1", id, "src-a", 100, 1)); err != nil {
			t.Fatalf("Apply(%s) failed: %v", id, err)
		}
	}
	result, err := a.Dispel(impl.DispelRequest{UnitID: "unit-1", Category: impl.CategoryDebuff, Count: 1, Frame: 101})
	if err != nil {
		t.Fatalf("Dispel failed: %v", err)
	}
	if len(result.Removed) != 1 || result.Removed[0].AuraID != "weak" {
		t.Fatalf("dispel result = %+v, want weak removed first", result)
	}
	instances := a.Auras("unit-1")
	if len(instances) != 1 || instances[0].AuraID != "strong" {
		t.Fatalf("remaining instances = %+v, want strong", instances)
	}
}

func TestDispelSkipsIneligibleEffects(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("cursed", impl.CategoryDebuff, impl.StackModeStack, 3, 20, 1, true)); err != nil {
		t.Fatalf("RegisterAura(cursed) failed: %v", err)
	}
	if err := a.RegisterAura(testSpec("anchored", impl.CategoryDebuff, impl.StackModeStack, 3, 20, 1, false)); err != nil {
		t.Fatalf("RegisterAura(anchored) failed: %v", err)
	}
	if err := a.RegisterAura(testSpec("blessed", impl.CategoryBuff, impl.StackModeStack, 3, 20, 1, true)); err != nil {
		t.Fatalf("RegisterAura(blessed) failed: %v", err)
	}
	for _, id := range []string{"cursed", "anchored", "blessed"} {
		if _, err := a.Apply(auraApply("unit-1", id, "src-a", 100, 1)); err != nil {
			t.Fatalf("Apply(%s) failed: %v", id, err)
		}
	}
	result, err := a.Dispel(impl.DispelRequest{UnitID: "unit-1", Category: impl.CategoryDebuff, Count: 5, Frame: 101})
	if err != nil {
		t.Fatalf("Dispel failed: %v", err)
	}
	if len(result.Removed) != 1 || result.Removed[0].AuraID != "cursed" {
		t.Fatalf("dispel result = %+v, want only cursed removed", result)
	}
	if got := len(a.Auras("unit-1")); got != 2 {
		t.Fatalf("remaining instances = %d, want 2", got)
	}
}

func TestRemoveClearAndSnapshot(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 10, 5, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	if _, err := a.Apply(auraApply("unit-1", "burn", "src-a", 100, 1)); err != nil {
		t.Fatalf("Apply(src-a) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuraArbiter(4, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := len(restored.Auras("unit-1")); got != 1 {
		t.Fatalf("restored instances = %d, want 1", got)
	}
	if err := restored.Restore([]byte("corrupted")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.Auras("unit-1")); got != 1 {
		t.Fatalf("bad restore changed instances = %d, want 1", got)
	}
	if _, err := restored.Apply(auraApply("unit-1", "burn", "src-b", 101, 1)); err != nil {
		t.Fatalf("Apply(src-b) failed: %v", err)
	}
	if !restored.Remove("unit-1", "burn", "src-a") {
		t.Fatal("Remove(src-a) = false, want true")
	}
	if restored.Remove("unit-1", "burn", "src-a") {
		t.Fatal("second Remove(src-a) = true, want false")
	}
	if got := restored.ClearUnit("unit-1"); got != 1 {
		t.Fatalf("ClearUnit = %d, want 1", got)
	}
	if got := restored.UnitCount(); got != 0 {
		t.Fatalf("unit count after clear = %d, want 0", got)
	}
}

func TestConcurrentStackingRespectsCap(t *testing.T) {
	a := newAuraArbiter(4, 5)
	if err := a.RegisterAura(testSpec("burn", impl.CategoryDebuff, impl.StackModeStack, 3, 10, 5, true)); err != nil {
		t.Fatalf("RegisterAura failed: %v", err)
	}
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Apply(auraApply("unit-1", "burn", "src-a", 100, 1))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Apply failed: %v", err)
		}
	}
	if got := a.StackCount("unit-1", "burn"); got != 3 {
		t.Fatalf("stack count after concurrent applies = %d, want cap 3", got)
	}
	if got := len(a.Auras("unit-1")); got != 1 {
		t.Fatalf("instance count = %d, want 1", got)
	}
}
