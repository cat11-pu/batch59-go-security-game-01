package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-dev-01"
)

func farmCrops() []impl.CropSpec {
	return []impl.CropSpec{
		{Key: "bean", Stages: []impl.StageSpec{{Name: "seed", Ticks: 5}, {Name: "mature"}}, WitherTicks: 10, BaseYield: 2, CareBonus: 1},
		{Key: "wheat", Stages: []impl.StageSpec{{Name: "seed", Ticks: 5}, {Name: "grow", Ticks: 10}, {Name: "mature"}}, WitherTicks: 20, BaseYield: 3, CareBonus: 2},
		{Key: "oats", Stages: []impl.StageSpec{{Name: "seed", Ticks: 5, CareNeeded: 1}, {Name: "grow", Ticks: 6}, {Name: "mature"}}, WitherTicks: 10, BaseYield: 1, CareBonus: 1},
	}
}

func TestFarmPlantKnownCrop(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	got, err := w.Plant("plot-a", "bean", 0, "plant-a")
	if err != nil {
		t.Fatalf("plant: %v", err)
	}
	if got.PlotID != "plot-a" || got.CropKey != "bean" || got.StageIndex != 0 || got.NextDueTick != 5 {
		t.Fatalf("unexpected plant result: %+v", got)
	}
}

func TestFarmPlantUnknownCrop(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	_, err := w.Plant("plot-a", "unknown", 0, "plant-a")
	if !errors.Is(err, impl.ErrUnknownCrop) {
		t.Fatalf("want ErrUnknownCrop, got %v", err)
	}
}

func TestFarmPlantBusyPlot(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("first plant: %v", err)
	}
	_, err := w.Plant("plot-a", "wheat", 1, "plant-b")
	if !errors.Is(err, impl.ErrPlotBusy) {
		t.Fatalf("want ErrPlotBusy, got %v", err)
	}
}

func TestFarmAdvanceBeforeDue(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	events, err := w.Advance(4)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("want no events, got %+v", events)
	}
	view, err := w.Plot("plot-a")
	if err != nil {
		t.Fatalf("plot: %v", err)
	}
	if view.StageIndex != 0 {
		t.Fatalf("want stage 0, got %d", view.StageIndex)
	}
}

func TestFarmAdvanceAtDue(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "wheat", 10, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	events, err := w.Advance(15)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(events) != 1 || events[0].PlotID != "plot-a" || events[0].FromStage != 0 || events[0].ToStage != 1 {
		t.Fatalf("unexpected events: %+v", events)
	}
	view, err := w.Plot("plot-a")
	if err != nil {
		t.Fatalf("plot: %v", err)
	}
	if view.StageIndex != 1 || view.NextDueTick != 25 {
		t.Fatalf("unexpected stage: %+v", view)
	}
}

func TestFarmCareRequirementStalls(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "oats", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	events, err := w.Advance(5)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("want stall, got %+v", events)
	}
	if _, err := w.Care("plot-a", "water", 5); err != nil {
		t.Fatalf("care: %v", err)
	}
	events, err = w.Advance(6)
	if err != nil {
		t.Fatalf("advance after care: %v", err)
	}
	if len(events) != 1 || events[0].Tick != 6 || events[0].ToStage != 1 {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestFarmDuplicateCareNoop(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "oats", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	first, err := w.Care("plot-a", "water", 1)
	if err != nil {
		t.Fatalf("first care: %v", err)
	}
	second, err := w.Care("plot-a", "water", 2)
	if err != nil {
		t.Fatalf("second care: %v", err)
	}
	if !first.Applied || second.Applied || second.Count != 1 {
		t.Fatalf("unexpected care results: %+v %+v", first, second)
	}
}

func TestFarmHarvestBeforeMature(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	_, err := w.Harvest("plot-a", 0, "harvest-a")
	if !errors.Is(err, impl.ErrStageLocked) {
		t.Fatalf("want ErrStageLocked, got %v", err)
	}
}

func TestFarmHarvestMature(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if _, err := w.Care("plot-a", "water", 1); err != nil {
		t.Fatalf("care: %v", err)
	}
	if _, err := w.Advance(5); err != nil {
		t.Fatalf("advance: %v", err)
	}
	got, err := w.Harvest("plot-a", 5, "harvest-a")
	if err != nil {
		t.Fatalf("harvest: %v", err)
	}
	if got.Amount != 3 || got.Replayed {
		t.Fatalf("unexpected harvest: %+v", got)
	}
}

func TestFarmHarvestReplay(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if _, err := w.Advance(5); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := w.Harvest("plot-a", 5, "harvest-a"); err != nil {
		t.Fatalf("harvest: %v", err)
	}
	got, err := w.Harvest("plot-a", 6, "harvest-a")
	if err != nil {
		t.Fatalf("replay harvest: %v", err)
	}
	if !got.Replayed || got.Amount != 2 {
		t.Fatalf("unexpected replay: %+v", got)
	}
}

func TestFarmHarvestEmptyPlot(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if _, err := w.Advance(5); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := w.Harvest("plot-a", 5, "harvest-a"); err != nil {
		t.Fatalf("harvest: %v", err)
	}
	_, err := w.Harvest("plot-a", 6, "harvest-b")
	if !errors.Is(err, impl.ErrPlotEmpty) {
		t.Fatalf("want ErrPlotEmpty, got %v", err)
	}
}

func TestFarmPlotLimitFreedByHarvest(t *testing.T) {
	w := impl.NewFarmPlotWarden(1, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant a: %v", err)
	}
	if _, err := w.Plant("plot-b", "bean", 0, "plant-b"); !errors.Is(err, impl.ErrPlotLimit) {
		t.Fatalf("want ErrPlotLimit, got %v", err)
	}
	if _, err := w.Advance(5); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := w.Harvest("plot-a", 5, "harvest-a"); err != nil {
		t.Fatalf("harvest: %v", err)
	}
	if _, err := w.Plant("plot-b", "bean", 5, "plant-b"); err != nil {
		t.Fatalf("plant b after harvest: %v", err)
	}
}

func TestFarmAdvanceEventOrder(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-b", "bean", 0, "plant-b"); err != nil {
		t.Fatalf("plant b: %v", err)
	}
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant a: %v", err)
	}
	events, err := w.Advance(5)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(events) != 2 || events[0].PlotID != "plot-a" || events[1].PlotID != "plot-b" {
		t.Fatalf("unexpected order: %+v", events)
	}
}

func TestFarmSnapshotRestore(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "oats", 0, "plant-a"); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if _, err := w.Care("plot-a", "water", 1); err != nil {
		t.Fatalf("care: %v", err)
	}
	snap := w.Snapshot()
	restored := impl.NewFarmPlotWarden(2, farmCrops())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	view, err := restored.Plot("plot-a")
	if err != nil {
		t.Fatalf("plot: %v", err)
	}
	if view.StageIndex != 0 || view.CareCount != 1 {
		t.Fatalf("unexpected restored view: %+v", view)
	}
}

func TestFarmSetPlotLimit(t *testing.T) {
	w := impl.NewFarmPlotWarden(2, farmCrops())
	if _, err := w.Plant("plot-a", "bean", 0, "plant-a"); err != nil {
		t.Fatalf("plant a: %v", err)
	}
	if _, err := w.Plant("plot-b", "bean", 0, "plant-b"); err != nil {
		t.Fatalf("plant b: %v", err)
	}
	if err := w.SetPlotLimit(1); !errors.Is(err, impl.ErrPlotLimit) {
		t.Fatalf("want ErrPlotLimit, got %v", err)
	}
	if err := w.SetPlotLimit(3); err != nil {
		t.Fatalf("raise limit: %v", err)
	}
	if _, err := w.Plant("plot-c", "bean", 0, "plant-c"); err != nil {
		t.Fatalf("plant c: %v", err)
	}
}
