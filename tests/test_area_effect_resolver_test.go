package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-19"
)

func newAreaResolver() *impl.AreaEffectResolver {
	return impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       3,
		MaxCastsPerTick:  2,
		MaxResolvedCasts: 4,
	})
}

func areaEntity(id string, x, y int64, faction string, priority int, active bool) impl.AreaEntity {
	return impl.AreaEntity{
		EntityID: id,
		Pos:      impl.Vec2{X: x, Y: y},
		Faction:  faction,
		Priority: priority,
		Active:   active,
	}
}

func mustAddAreaEntity(t *testing.T, r *impl.AreaEffectResolver, entity impl.AreaEntity) {
	t.Helper()
	if err := r.AddEntity(entity); err != nil {
		t.Fatalf("AddEntity(%+v) failed: %v", entity, err)
	}
}

func mustAdvanceAreaTick(t *testing.T, r *impl.AreaEffectResolver, tick uint64) {
	t.Helper()
	if err := r.AdvanceTick(tick); err != nil {
		t.Fatalf("AdvanceTick(%d) failed: %v", tick, err)
	}
}

func circleCast(id string, tick uint64, origin impl.Vec2, radius int64, faction string, maxTargets int) impl.AreaCast {
	return impl.AreaCast{
		CastID:     id,
		Tick:       tick,
		Origin:     origin,
		Shape:      impl.ShapeCircle,
		Radius:     radius,
		Faction:    faction,
		MaxTargets: maxTargets,
	}
}

func mustResolveAreaCast(t *testing.T, r *impl.AreaEffectResolver, cast impl.AreaCast) impl.CastResolution {
	t.Helper()
	resolution, err := r.ResolveCast(cast)
	if err != nil {
		t.Fatalf("ResolveCast(%+v) failed: %v", cast, err)
	}
	return resolution
}

func hitIDs(hits []impl.AreaHit) []string {
	ids := make([]string, len(hits))
	for i := range hits {
		ids[i] = hits[i].EntityID
	}
	return ids
}

func TestAddEntityValidationDuplicateAndLimit(t *testing.T) {
	r := newAreaResolver()
	if err := r.AddEntity(areaEntity("", 0, 0, "enemy", 0, true)); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("blank entity error = %v, want ErrInvalidEntity", err)
	}
	if err := r.AddEntity(areaEntity("e1", 0, 0, "", 0, true)); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("blank faction error = %v, want ErrInvalidEntity", err)
	}
	entity := areaEntity("e1", 2, 3, "enemy", 4, true)
	mustAddAreaEntity(t, r, entity)
	if err := r.AddEntity(entity); !errors.Is(err, impl.ErrEntityExists) {
		t.Fatalf("duplicate entity error = %v, want ErrEntityExists", err)
	}
	got, ok := r.Entity("e1")
	if !ok {
		t.Fatal("Entity(e1) = missing, want found")
	}
	if got.Pos.X != 2 || got.Pos.Y != 3 || got.Priority != 4 || !got.Active {
		t.Fatalf("Entity(e1) = %+v, want stored values", got)
	}
	got.Pos.X = 99
	again, _ := r.Entity("e1")
	if again.Pos.X != 2 {
		t.Fatalf("stored position after mutating copy = %d, want 2", again.Pos.X)
	}

	limited := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      2,
		MaxTargets:       2,
		MaxCastsPerTick:  1,
		MaxResolvedCasts: 2,
	})
	mustAddAreaEntity(t, limited, areaEntity("a", 0, 0, "enemy", 0, true))
	mustAddAreaEntity(t, limited, areaEntity("b", 0, 0, "enemy", 0, true))
	if err := limited.AddEntity(areaEntity("c", 0, 0, "enemy", 0, true)); !errors.Is(err, impl.ErrEntityLimit) {
		t.Fatalf("over-limit entity error = %v, want ErrEntityLimit", err)
	}
}

func TestRemoveAndMoveEntity(t *testing.T) {
	r := newAreaResolver()
	if err := r.MoveEntity("missing", impl.Vec2{X: 1, Y: 1}); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("move missing error = %v, want ErrEntityNotFound", err)
	}
	if err := r.RemoveEntity("missing"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("remove missing error = %v, want ErrEntityNotFound", err)
	}
	mustAddAreaEntity(t, r, areaEntity("e1", 1, 1, "enemy", 0, true))
	if err := r.MoveEntity("e1", impl.Vec2{X: 4, Y: 0}); err != nil {
		t.Fatalf("MoveEntity(e1) failed: %v", err)
	}
	got, _ := r.Entity("e1")
	if got.Pos.X != 4 || got.Pos.Y != 0 {
		t.Fatalf("position after move = %+v, want (4,0)", got.Pos)
	}
	if err := r.RemoveEntity("e1"); err != nil {
		t.Fatalf("RemoveEntity(e1) failed: %v", err)
	}
	resolution := mustResolveAreaCast(t, r, circleCast("after-remove", 0, impl.Vec2{}, 10, "enemy", 0))
	if len(resolution.Hits) != 0 || resolution.Eligible != 0 {
		t.Fatalf("resolution after remove = %+v, want no eligible targets", resolution)
	}
}

func TestInvalidCastDefinitions(t *testing.T) {
	r := newAreaResolver()
	mustAddAreaEntity(t, r, areaEntity("e1", 1, 0, "enemy", 0, true))
	cases := []impl.AreaCast{
		{CastID: "", Tick: 0, Shape: impl.ShapeCircle, Radius: 5, Faction: "enemy"},
		{CastID: "bad-shape", Tick: 0, Shape: "line", Radius: 5, Faction: "enemy"},
		{CastID: "bad-faction", Tick: 0, Shape: impl.ShapeCircle, Radius: 5, Faction: ""},
		{CastID: "negative-targets", Tick: 0, Shape: impl.ShapeCircle, Radius: 5, Faction: "enemy", MaxTargets: -1},
		{CastID: "zero-radius", Tick: 0, Shape: impl.ShapeCircle, Radius: 0, Faction: "enemy"},
		{CastID: "zero-length", Tick: 0, Shape: impl.ShapeBox, Direction: impl.Vec2{X: 1}, HalfWidth: 1, Faction: "enemy"},
		{CastID: "zero-width", Tick: 0, Shape: impl.ShapeBox, Direction: impl.Vec2{X: 1}, Length: 5, Faction: "enemy"},
		{CastID: "zero-direction", Tick: 0, Shape: impl.ShapeBox, Length: 5, HalfWidth: 1, Faction: "enemy"},
	}
	for _, cast := range cases {
		if _, err := r.ResolveCast(cast); !errors.Is(err, impl.ErrInvalidCast) {
			t.Fatalf("ResolveCast(%+v) error = %v, want ErrInvalidCast", cast, err)
		}
	}
}

func TestCastTickMismatchAndAdvanceRegression(t *testing.T) {
	r := newAreaResolver()
	mustAdvanceAreaTick(t, r, 5)
	if got := r.Tick(); got != 5 {
		t.Fatalf("Tick = %d, want 5", got)
	}
	if _, err := r.ResolveCast(circleCast("past", 4, impl.Vec2{}, 5, "enemy", 0)); !errors.Is(err, impl.ErrCastTick) {
		t.Fatalf("past cast tick error = %v, want ErrCastTick", err)
	}
	if _, err := r.ResolveCast(circleCast("future", 6, impl.Vec2{}, 5, "enemy", 0)); !errors.Is(err, impl.ErrCastTick) {
		t.Fatalf("future cast tick error = %v, want ErrCastTick", err)
	}
	if err := r.AdvanceTick(4); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("regressing AdvanceTick error = %v, want ErrTickRegression", err)
	}
	mustAdvanceAreaTick(t, r, 5)
	if got := r.Tick(); got != 5 {
		t.Fatalf("Tick after equal advance = %d, want 5", got)
	}
}

func TestCircleSelectionBoundary(t *testing.T) {
	r := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       8,
		MaxCastsPerTick:  2,
		MaxResolvedCasts: 4,
	})
	for _, entity := range []impl.AreaEntity{
		areaEntity("zero", 0, 0, "enemy", 0, true),
		areaEntity("three", 3, 0, "enemy", 0, true),
		areaEntity("edge", 4, 0, "enemy", 0, true),
		areaEntity("outside", 5, 0, "enemy", 0, true),
	} {
		mustAddAreaEntity(t, r, entity)
	}
	resolution := mustResolveAreaCast(t, r, circleCast("circle", 0, impl.Vec2{}, 4, "enemy", 0))
	ids := hitIDs(resolution.Hits)
	if len(ids) != 3 || ids[0] != "zero" || ids[1] != "three" || ids[2] != "edge" {
		t.Fatalf("circle hits = %v, want [zero three edge]", ids)
	}
	if resolution.Eligible != 3 || resolution.Truncated {
		t.Fatalf("circle resolution = %+v, want 3 eligible and not truncated", resolution)
	}
}

func TestFactionAndActiveFiltering(t *testing.T) {
	r := newAreaResolver()
	mustAddAreaEntity(t, r, areaEntity("enemy", 1, 0, "enemy", 0, true))
	mustAddAreaEntity(t, r, areaEntity("ally", 1, 0, "ally", 0, true))
	mustAddAreaEntity(t, r, areaEntity("dead", 1, 0, "enemy", 0, false))
	mustAddAreaEntity(t, r, areaEntity("far", 50, 0, "enemy", 0, true))
	resolution := mustResolveAreaCast(t, r, circleCast("filter", 0, impl.Vec2{}, 10, "enemy", 0))
	if ids := hitIDs(resolution.Hits); len(ids) != 1 || ids[0] != "enemy" {
		t.Fatalf("filtered hits = %v, want [enemy]", ids)
	}
	if resolution.Eligible != 1 {
		t.Fatalf("Eligible = %d, want 1", resolution.Eligible)
	}
}

func TestBoxSelectionBoundary(t *testing.T) {
	r := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       6,
		MaxCastsPerTick:  2,
		MaxResolvedCasts: 4,
	})
	for _, entity := range []impl.AreaEntity{
		areaEntity("origin", 0, 0, "enemy", 0, true),
		areaEntity("side", 5, 2, "enemy", 0, true),
		areaEntity("lateral", 5, 3, "enemy", 0, true),
		areaEntity("behind", -1, 0, "enemy", 0, true),
		areaEntity("beyond", 11, 0, "enemy", 0, true),
		areaEntity("front", 10, 0, "enemy", 0, true),
	} {
		mustAddAreaEntity(t, r, entity)
	}
	cast := impl.AreaCast{
		CastID:     "box",
		Tick:       0,
		Origin:     impl.Vec2{},
		Shape:      impl.ShapeBox,
		Direction:  impl.Vec2{X: 1, Y: 0},
		Length:     10,
		HalfWidth:  2,
		Faction:    "enemy",
		MaxTargets: 0,
	}
	resolution := mustResolveAreaCast(t, r, cast)
	ids := hitIDs(resolution.Hits)
	if len(ids) != 3 || ids[0] != "origin" || ids[1] != "side" || ids[2] != "front" {
		t.Fatalf("box hits = %v, want [origin side front]", ids)
	}
	if resolution.Truncated {
		t.Fatalf("box resolution unexpectedly truncated: %+v", resolution)
	}
}

func TestPriorityThenDistanceThenIDOrdering(t *testing.T) {
	r := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       8,
		MaxCastsPerTick:  2,
		MaxResolvedCasts: 4,
	})
	mustAddAreaEntity(t, r, areaEntity("a", 1, 0, "enemy", 1, true))
	mustAddAreaEntity(t, r, areaEntity("b", 5, 0, "enemy", 2, true))
	mustAddAreaEntity(t, r, areaEntity("c", -5, 0, "enemy", 2, true))
	mustAddAreaEntity(t, r, areaEntity("d", 0, 2, "enemy", 2, true))
	resolution := mustResolveAreaCast(t, r, circleCast("order", 0, impl.Vec2{}, 10, "enemy", 0))
	ids := hitIDs(resolution.Hits)
	want := []string{"d", "b", "c", "a"}
	if len(ids) != len(want) {
		t.Fatalf("ordered hits = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ordered hits = %v, want %v", ids, want)
		}
	}
}

func TestTargetCapAndTruncated(t *testing.T) {
	r := newAreaResolver()
	for i, id := range []string{"e1", "e2", "e3", "e4", "e5"} {
		mustAddAreaEntity(t, r, areaEntity(id, int64(i+1), 0, "enemy", 0, true))
	}
	resolution := mustResolveAreaCast(t, r, circleCast("cap", 0, impl.Vec2{}, 10, "enemy", 0))
	if ids := hitIDs(resolution.Hits); len(ids) != 3 || ids[0] != "e1" || ids[2] != "e3" {
		t.Fatalf("capped hits = %v, want first three", ids)
	}
	if resolution.Eligible != 5 || !resolution.Truncated {
		t.Fatalf("capped resolution = %+v, want 5 eligible and truncated", resolution)
	}
}

func TestFalloffBands(t *testing.T) {
	r := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       8,
		MaxCastsPerTick:  2,
		MaxResolvedCasts: 4,
	})
	mustAddAreaEntity(t, r, areaEntity("zero", 0, 0, "enemy", 0, true))
	mustAddAreaEntity(t, r, areaEntity("half-edge", 5, 0, "enemy", 0, true))
	mustAddAreaEntity(t, r, areaEntity("half", 6, 0, "enemy", 0, true))
	mustAddAreaEntity(t, r, areaEntity("quarter", 10, 0, "enemy", 0, true))
	resolution := mustResolveAreaCast(t, r, circleCast("falloff", 0, impl.Vec2{}, 10, "enemy", 0))
	want := map[string]int{
		"zero":      100,
		"half-edge": 100,
		"half":      50,
		"quarter":   25,
	}
	if len(resolution.Hits) != len(want) {
		t.Fatalf("falloff hits = %+v, want %d", resolution.Hits, len(want))
	}
	for _, hit := range resolution.Hits {
		if got, ok := want[hit.EntityID]; !ok || got != hit.Multiplier {
			t.Fatalf("multiplier for %q = %d, want %d", hit.EntityID, hit.Multiplier, got)
		}
	}
}

func TestIdempotentResolution(t *testing.T) {
	r := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       8,
		MaxCastsPerTick:  1,
		MaxResolvedCasts: 4,
	})
	mustAddAreaEntity(t, r, areaEntity("e1", 1, 0, "enemy", 0, true))
	cast := circleCast("same", 0, impl.Vec2{}, 10, "enemy", 0)
	first := mustResolveAreaCast(t, r, cast)
	if first.Duplicate || len(first.Hits) != 1 {
		t.Fatalf("first resolution = %+v, want fresh one-hit result", first)
	}
	mustAddAreaEntity(t, r, areaEntity("e2", 2, 0, "enemy", 0, true))
	again := mustResolveAreaCast(t, r, cast)
	if !again.Duplicate || len(again.Hits) != 1 || again.Hits[0].EntityID != "e1" {
		t.Fatalf("replayed resolution = %+v, want duplicate original e1 hit", again)
	}
	if got := r.Stats().RecordedCasts; got != 1 {
		t.Fatalf("RecordedCasts = %d, want 1", got)
	}
	if _, err := r.ResolveCast(circleCast("second", 0, impl.Vec2{}, 10, "enemy", 0)); !errors.Is(err, impl.ErrCastBudget) {
		t.Fatalf("cast after replay error = %v, want ErrCastBudget", err)
	}
}

func TestPerTickCastBudgetResets(t *testing.T) {
	r := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       3,
		MaxCastsPerTick:  2,
		MaxResolvedCasts: 8,
	})
	mustAddAreaEntity(t, r, areaEntity("e1", 1, 0, "enemy", 0, true))
	if _, err := r.ResolveCast(circleCast("c1", 0, impl.Vec2{}, 10, "enemy", 0)); err != nil {
		t.Fatalf("first cast failed: %v", err)
	}
	if _, err := r.ResolveCast(circleCast("c2", 0, impl.Vec2{}, 10, "enemy", 0)); err != nil {
		t.Fatalf("second cast failed: %v", err)
	}
	if _, err := r.ResolveCast(circleCast("c3", 0, impl.Vec2{}, 10, "enemy", 0)); !errors.Is(err, impl.ErrCastBudget) {
		t.Fatalf("over-budget cast error = %v, want ErrCastBudget", err)
	}
	mustAdvanceAreaTick(t, r, 1)
	if _, err := r.ResolveCast(circleCast("c3", 1, impl.Vec2{}, 10, "enemy", 0)); err != nil {
		t.Fatalf("cast after tick advance failed: %v", err)
	}
	if _, err := r.ResolveCast(circleCast("c4", 1, impl.Vec2{}, 10, "enemy", 0)); err != nil {
		t.Fatalf("second cast on next tick failed: %v", err)
	}
	if _, err := r.ResolveCast(circleCast("c5", 1, impl.Vec2{}, 10, "enemy", 0)); !errors.Is(err, impl.ErrCastBudget) {
		t.Fatalf("over-budget cast on next tick error = %v, want ErrCastBudget", err)
	}
}

func TestSnapshotRestorePreservesEntitiesAndResolutions(t *testing.T) {
	r := newAreaResolver()
	mustAddAreaEntity(t, r, areaEntity("e1", 1, 0, "enemy", 3, true))
	resolution := mustResolveAreaCast(t, r, circleCast("c1", 0, impl.Vec2{}, 10, "enemy", 0))
	if len(resolution.Hits) != 1 {
		t.Fatalf("pre-snapshot hits = %d, want 1", len(resolution.Hits))
	}
	mustAdvanceAreaTick(t, r, 1)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAreaResolver()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Tick(); got != 1 {
		t.Fatalf("restored Tick = %d, want 1", got)
	}
	if entity, ok := restored.Entity("e1"); !ok || entity.Priority != 3 {
		t.Fatalf("restored entity = %+v, %v; want e1 priority 3", entity, ok)
	}
	stored, ok := restored.Resolution("c1")
	if !ok || len(stored.Hits) != 1 || stored.Hits[0].EntityID != "e1" {
		t.Fatalf("restored resolution = %+v, %v; want original c1", stored, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Resolution("c1"); !ok {
		t.Fatal("resolution lost after malformed Restore")
	}
}

func TestResolutionCopyAndUnknown(t *testing.T) {
	r := newAreaResolver()
	if _, ok := r.Resolution("missing"); ok {
		t.Fatal("Resolution(missing) = found, want missing")
	}
	mustAddAreaEntity(t, r, areaEntity("e1", 1, 0, "enemy", 0, true))
	first := mustResolveAreaCast(t, r, circleCast("c1", 0, impl.Vec2{}, 10, "enemy", 0))
	if len(first.Hits) != 1 {
		t.Fatalf("first hits = %d, want 1", len(first.Hits))
	}
	first.Hits[0].Multiplier = 999
	stored, ok := r.Resolution("c1")
	if !ok {
		t.Fatal("Resolution(c1) = missing, want found")
	}
	if stored.Hits[0].Multiplier != 100 {
		t.Fatalf("stored multiplier after mutating returned resolution = %d, want 100", stored.Hits[0].Multiplier)
	}
}

func TestConcurrentResolveSameCastSingleWinner(t *testing.T) {
	r := impl.NewAreaEffectResolver(impl.AreaConfig{
		MaxEntities:      8,
		MaxTargets:       8,
		MaxCastsPerTick:  8,
		MaxResolvedCasts: 4,
	})
	mustAddAreaEntity(t, r, areaEntity("e1", 1, 0, "enemy", 0, true))
	cast := circleCast("race", 0, impl.Vec2{}, 10, "enemy", 0)

	const workers = 16
	var wg sync.WaitGroup
	type outcome struct {
		resolution impl.CastResolution
		err        error
	}
	outcomes := make(chan outcome, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resolution, err := r.ResolveCast(cast)
			outcomes <- outcome{resolution: resolution, err: err}
		}()
	}
	wg.Wait()
	close(outcomes)

	winners := 0
	for item := range outcomes {
		if item.err != nil {
			t.Fatalf("concurrent ResolveCast error = %v, want nil", item.err)
		}
		if !item.resolution.Duplicate {
			winners++
			if len(item.resolution.Hits) != 1 || item.resolution.Hits[0].EntityID != "e1" {
				t.Fatalf("winning resolution = %+v, want e1 hit", item.resolution)
			}
		}
	}
	if winners != 1 {
		t.Fatalf("winning resolutions = %d, want exactly 1", winners)
	}
}
