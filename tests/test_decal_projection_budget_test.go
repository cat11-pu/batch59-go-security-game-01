package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-render-01"
)

func submitDecal(t *testing.T, d *impl.DecalProjectionBudget, req impl.DecalRequest) string {
	t.Helper()
	id, err := d.Submit(req)
	if err != nil {
		t.Fatalf("submit %s: %v", req.ID, err)
	}
	return id
}

func TestDecalSubmit(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	req := impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 5, BornTick: 0, LifeTicks: 10, FadeTicks: 2}
	id, err := d.Submit(req)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if id != "d1" || d.Tracked() != 1 {
		t.Fatalf("unexpected submit result: id=%s tracked=%d", id, d.Tracked())
	}
	state, err := d.State("d1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state != impl.DecalPending {
		t.Fatalf("want pending, got %s", state)
	}
}

func TestDecalDuplicateID(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	req := impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 5, BornTick: 0, LifeTicks: 10, FadeTicks: 2}
	if _, err := d.Submit(req); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if _, err := d.Submit(req); !errors.Is(err, impl.ErrDecalExists) {
		t.Fatalf("want ErrDecalExists, got %v", err)
	}
}

func TestDecalBeforeBornTick(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 5, BornTick: 5, LifeTicks: 10, FadeTicks: 2})
	plan, err := d.BeginFrame(4)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 0 {
		t.Fatalf("want empty plan, got %+v", plan.Decals)
	}
	state, err := d.State("d1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state != impl.DecalPending {
		t.Fatalf("want pending, got %s", state)
	}
}

func TestDecalAtBornTick(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 5, BornTick: 5, LifeTicks: 10, FadeTicks: 2})
	plan, err := d.BeginFrame(5)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 1 || plan.Decals[0].ID != "d1" {
		t.Fatalf("unexpected plan: %+v", plan.Decals)
	}
	state, err := d.State("d1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state != impl.DecalActive {
		t.Fatalf("want active, got %s", state)
	}
}

func TestDecalPlanOrder(t *testing.T) {
	d := impl.NewDecalProjectionBudget(3, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "c", ReceiverID: "r1", Layer: 1, Priority: 9, BornTick: 0, LifeTicks: 10})
	submitDecal(t, d, impl.DecalRequest{ID: "b", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	submitDecal(t, d, impl.DecalRequest{ID: "a", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	plan, err := d.BeginFrame(0)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 3 || plan.Decals[0].ID != "a" || plan.Decals[1].ID != "b" || plan.Decals[2].ID != "c" {
		t.Fatalf("unexpected order: %+v", plan.Decals)
	}
}

func TestDecalPerReceiverCap(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	for _, id := range []string{"d1", "d2", "d3"} {
		submitDecal(t, d, impl.DecalRequest{ID: id, ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	}
	plan, err := d.BeginFrame(0)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 2 || plan.Skipped != 1 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
}

func TestDecalGlobalBudget(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 2)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	submitDecal(t, d, impl.DecalRequest{ID: "d2", ReceiverID: "r1", Layer: 0, Priority: 2, BornTick: 0, LifeTicks: 10})
	submitDecal(t, d, impl.DecalRequest{ID: "d3", ReceiverID: "r2", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	submitDecal(t, d, impl.DecalRequest{ID: "d4", ReceiverID: "r2", Layer: 0, Priority: 2, BornTick: 0, LifeTicks: 10})
	plan, err := d.BeginFrame(0)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 2 || plan.Skipped != 2 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if len(d.PlanFor("r2")) != 0 {
		t.Fatalf("want r2 empty, got %+v", d.PlanFor("r2"))
	}
}

func TestDecalFadingStillPlanned(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 5, FadeTicks: 3})
	plan, err := d.BeginFrame(5)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 1 || !plan.Decals[0].Fading {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	state, err := d.State("d1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state != impl.DecalFading {
		t.Fatalf("want fading, got %s", state)
	}
}

func TestDecalRetiredAfterFade(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 5, FadeTicks: 3})
	if _, err := d.BeginFrame(5); err != nil {
		t.Fatalf("begin frame 5: %v", err)
	}
	plan, err := d.BeginFrame(8)
	if err != nil {
		t.Fatalf("begin frame 8: %v", err)
	}
	if len(plan.Decals) != 0 {
		t.Fatalf("want empty plan, got %+v", plan.Decals)
	}
	state, err := d.State("d1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state != impl.DecalRetired {
		t.Fatalf("want retired, got %s", state)
	}
}

func TestDecalRemoveActive(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	if _, err := d.BeginFrame(0); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if err := d.Remove("d1", "rm1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	state, err := d.State("d1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state != impl.DecalRetired {
		t.Fatalf("want retired, got %s", state)
	}
	plan, err := d.BeginFrame(1)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 0 {
		t.Fatalf("want empty plan, got %+v", plan.Decals)
	}
}

func TestDecalRemoveIdempotent(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	if err := d.Remove("d1", "rm1"); err != nil {
		t.Fatalf("first remove: %v", err)
	}
	if err := d.Remove("d1", "rm1"); err != nil {
		t.Fatalf("replay remove: %v", err)
	}
	if err := d.Remove("d1", "rm2"); !errors.Is(err, impl.ErrDecalRetired) {
		t.Fatalf("want ErrDecalRetired, got %v", err)
	}
}

func TestDecalSetBudget(t *testing.T) {
	d := impl.NewDecalProjectionBudget(1, 1)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	submitDecal(t, d, impl.DecalRequest{ID: "d2", ReceiverID: "r1", Layer: 0, Priority: 2, BornTick: 0, LifeTicks: 10})
	if err := d.SetBudget(2, 2); err != nil {
		t.Fatalf("set budget: %v", err)
	}
	plan, err := d.BeginFrame(0)
	if err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if len(plan.Decals) != 2 {
		t.Fatalf("want two decals, got %+v", plan.Decals)
	}
}

func TestDecalTickRegression(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	if _, err := d.BeginFrame(10); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := d.BeginFrame(10); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("want ErrTickOrder, got %v", err)
	}
}

func TestDecalSnapshotRestore(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	if _, err := d.BeginFrame(0); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	snap := d.Snapshot()
	if err := d.Remove("d1", "rm1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := d.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	state, err := d.State("d1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state != impl.DecalActive {
		t.Fatalf("want active, got %s", state)
	}
}

func TestDecalStats(t *testing.T) {
	d := impl.NewDecalProjectionBudget(2, 8)
	submitDecal(t, d, impl.DecalRequest{ID: "d1", ReceiverID: "r1", Layer: 0, Priority: 1, BornTick: 0, LifeTicks: 10})
	submitDecal(t, d, impl.DecalRequest{ID: "d2", ReceiverID: "r1", Layer: 0, Priority: 2, BornTick: 0, LifeTicks: 10})
	if _, err := d.BeginFrame(0); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if err := d.Remove("d1", "rm1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	stats := d.Stats()
	if stats.Tracked != 2 || stats.Active != 1 || stats.Retired != 1 || stats.Frames != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
