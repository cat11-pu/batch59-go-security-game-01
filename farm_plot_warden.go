package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrInvalidPlot     = errors.New("invalid plot")
	ErrUnknownCrop     = errors.New("unknown crop")
	ErrUnknownCare     = errors.New("unknown care")
	ErrPlotBusy        = errors.New("plot busy")
	ErrPlotEmpty       = errors.New("plot empty")
	ErrPlotLimit       = errors.New("plot limit")
	ErrStageLocked     = errors.New("stage locked")
	ErrPlotWithered    = errors.New("plot withered")
	ErrRequestConflict = errors.New("request conflict")
	ErrInvalidTick     = errors.New("invalid tick")
	ErrSnapshotVersion = errors.New("snapshot version")
)

// snapshotVersion is the only snapshot layout accepted by Restore.
const snapshotVersion = 1

// Plot lifecycle states exposed through PlotView.State and Stats.
const (
	stateEmpty    = "empty"
	stateGrowing  = "growing"
	stateMature   = "mature"
	stateWithered = "withered"
)

type StageSpec struct {
	Name       string
	Ticks      int64
	CareNeeded int
}

type CropSpec struct {
	Key         string
	Stages      []StageSpec
	WitherTicks int64
	BaseYield   int
	CareBonus   int
}

type PlotView struct {
	ID          string
	CropKey     string
	StageIndex  int
	StageName   string
	PlantedTick int64
	NextDueTick int64
	CareCount   int
	TotalCare   int
	State       string
}

type StageEvent struct {
	PlotID    string
	FromStage int
	ToStage   int
	StageName string
	Tick      int64
	Withered  bool
}

type PlantResult struct {
	PlotID      string
	CropKey     string
	StageIndex  int
	NextDueTick int64
	Replayed    bool
}

type CareResult struct {
	PlotID  string
	CareKey string
	Count   int
	Applied bool
}

type HarvestResult struct {
	PlotID   string
	CropKey  string
	Amount   int
	Replayed bool
}

type Snapshot struct {
	Version  int
	LastTick int64
	Plots    []PlotView
	Requests []string
	Stats    Stats

	// Lossless ledger state used by Restore to keep idempotency and per-stage
	// care deduplication identical across a snapshot boundary.
	PlantRequests  []SnapshotPlantRequest
	HarvestRecords []SnapshotHarvestRecord
	CareSets       []SnapshotCareSet
	MatureTicks    map[string]int64
}

// SnapshotPlantRequest records a settled planting request for replay.
type SnapshotPlantRequest struct {
	RequestID string
	PlotID    string
	CropKey   string
	Tick      int64
}

// SnapshotHarvestRecord records a settled harvest result for replay.
type SnapshotHarvestRecord struct {
	RequestID string
	PlotID    string
	Result    HarvestResult
}

// SnapshotCareSet records the distinct care keys applied within one stage.
type SnapshotCareSet struct {
	PlotID     string
	StageIndex int
	CareKeys   []string
}

type Stats struct {
	Plots    int
	Growing  int
	Mature   int
	Withered int
	Harvests int
	Advances int
}

type plotState struct {
	view       PlotView
	careKeys   map[int]map[string]struct{}
	matureTick int64
	matureSet  bool
}

type plantRecord struct {
	PlotID  string
	CropKey string
	Tick    int64
}

type harvestRecord struct {
	plotID string
	result HarvestResult
}

type FarmPlotWarden struct {
	mu        sync.Mutex
	plotLimit int
	crops     map[string]CropSpec
	plots     map[string]*plotState
	requests  map[string]plantRecord
	harvests  map[string]harvestRecord
	lastTick  int64
	stats     Stats
}

func NewFarmPlotWarden(plotLimit int, crops []CropSpec) *FarmPlotWarden {
	m := make(map[string]CropSpec, len(crops))
	for _, c := range crops {
		m[c.Key] = c
	}
	return &FarmPlotWarden{
		plotLimit: plotLimit,
		crops:     m,
		plots:     make(map[string]*plotState),
		requests:  make(map[string]plantRecord),
		harvests:  make(map[string]harvestRecord),
	}
}

// prefixTicks returns the cumulative duration of stages 0..stageIndex inclusive.
// The stage timeline is anchored at the planting tick and never shifts when a
// care gate stalls progression.
func prefixTicks(crop CropSpec, stageIndex int) int64 {
	var total int64
	for i := 0; i <= stageIndex && i < len(crop.Stages); i++ {
		total += crop.Stages[i].Ticks
	}
	return total
}

func validateTick(tick int64) error {
	if tick < 0 {
		return ErrInvalidTick
	}
	return nil
}

func (w *FarmPlotWarden) bumpLastTickLocked(tick int64) {
	if tick > w.lastTick {
		w.lastTick = tick
	}
}

// occupiedCountLocked counts non-empty plots; retained empty records do not
// consume a quota slot.
func (w *FarmPlotWarden) occupiedCountLocked() int {
	count := 0
	for _, plot := range w.plots {
		if plot.view.CropKey != "" {
			count++
		}
	}
	return count
}

// refreshStatsLocked recomputes the current state distribution while preserving
// cumulative counters (harvests and advance calls).
func (w *FarmPlotWarden) refreshStatsLocked() {
	stats := Stats{Harvests: w.stats.Harvests, Advances: w.stats.Advances}
	for _, plot := range w.plots {
		switch plot.view.State {
		case stateGrowing:
			stats.Growing++
			stats.Plots++
		case stateMature:
			stats.Mature++
			stats.Plots++
		case stateWithered:
			stats.Withered++
			stats.Plots++
		}
	}
	w.stats = stats
}

func newEmptyPlotView(plotID string) PlotView {
	return PlotView{ID: plotID, State: stateEmpty}
}

func (w *FarmPlotWarden) Plant(plotID, cropKey string, tick int64, requestID string) (PlantResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateTick(tick); err != nil {
		return PlantResult{}, err
	}
	if plotID == "" {
		return PlantResult{}, ErrInvalidPlot
	}
	crop, ok := w.crops[cropKey]
	if !ok || len(crop.Stages) == 0 {
		return PlantResult{}, ErrUnknownCrop
	}

	// Request dedup is part of the same critical section as the quota check
	// and the plot record, so a retried plant is exactly-once.
	if requestID != "" {
		if record, seen := w.requests[requestID]; seen {
			if record.PlotID != plotID || record.CropKey != cropKey {
				return PlantResult{}, ErrRequestConflict
			}
			return PlantResult{
				PlotID:      record.PlotID,
				CropKey:     record.CropKey,
				StageIndex:  0,
				NextDueTick: record.Tick + crop.Stages[0].Ticks,
				Replayed:    true,
			}, nil
		}
	}

	// Growing, mature and withered plots are all occupied and reject a new
	// sowing; only a retained empty record may be reused.
	if plot, exists := w.plots[plotID]; exists && plot.view.CropKey != "" {
		return PlantResult{}, ErrPlotBusy
	}

	if w.occupiedCountLocked() >= w.plotLimit {
		return PlantResult{}, ErrPlotLimit
	}

	nextDue := tick + crop.Stages[0].Ticks
	view := PlotView{
		ID:          plotID,
		CropKey:     cropKey,
		StageIndex:  0,
		StageName:   crop.Stages[0].Name,
		PlantedTick: tick,
		NextDueTick: nextDue,
		CareCount:   0,
		TotalCare:   0,
		State:       stateGrowing,
	}
	plot := &plotState{
		view:     view,
		careKeys: make(map[int]map[string]struct{}),
	}
	if len(crop.Stages) == 1 {
		// A single-stage crop is already at its final (mature) stage.
		view.State = stateMature
		plot.view = view
		plot.matureTick = tick
		plot.matureSet = true
	}

	w.plots[plotID] = plot
	if requestID != "" {
		w.requests[requestID] = plantRecord{PlotID: plotID, CropKey: cropKey, Tick: tick}
	}
	w.bumpLastTickLocked(tick)
	w.refreshStatsLocked()

	return PlantResult{
		PlotID:      plotID,
		CropKey:     cropKey,
		StageIndex:  0,
		NextDueTick: nextDue,
		Replayed:    false,
	}, nil
}

func (w *FarmPlotWarden) Care(plotID, careKey string, tick int64) (CareResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateTick(tick); err != nil {
		return CareResult{}, err
	}
	plot, ok := w.plots[plotID]
	if !ok {
		return CareResult{}, ErrInvalidPlot
	}
	switch plot.view.State {
	case stateEmpty:
		return CareResult{}, ErrPlotEmpty
	case stateWithered:
		return CareResult{}, ErrPlotWithered
	case stateGrowing, stateMature:
	default:
		return CareResult{}, ErrInvalidPlot
	}
	if careKey == "" {
		return CareResult{}, ErrUnknownCare
	}

	stageIndex := plot.view.StageIndex
	keys, ok := plot.careKeys[stageIndex]
	if !ok {
		keys = make(map[string]struct{})
		plot.careKeys[stageIndex] = keys
	}
	if _, duplicated := keys[careKey]; duplicated {
		// Same stage + same care kind is a no-op and never raises the count.
		return CareResult{PlotID: plotID, CareKey: careKey, Count: len(keys), Applied: false}, nil
	}

	keys[careKey] = struct{}{}
	plot.view.CareCount = len(keys)
	plot.view.TotalCare++
	w.bumpLastTickLocked(tick)

	return CareResult{PlotID: plotID, CareKey: careKey, Count: len(keys), Applied: true}, nil
}

func (w *FarmPlotWarden) Advance(tick int64) ([]StageEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateTick(tick); err != nil {
		return nil, err
	}
	w.stats.Advances++
	w.bumpLastTickLocked(tick)

	plotIDs := make([]string, 0, len(w.plots))
	for plotID := range w.plots {
		plotIDs = append(plotIDs, plotID)
	}
	sort.Strings(plotIDs)

	events := make([]StageEvent, 0)
	for _, plotID := range plotIDs {
		plot := w.plots[plotID]
		view := plot.view

		switch view.State {
		case stateEmpty, stateWithered:
			// Empty records and already-withered plots produce no events.
			continue

		case stateMature:
			crop, ok := w.crops[view.CropKey]
			if !ok || view.StageIndex < 0 || view.StageIndex >= len(crop.Stages) {
				continue
			}
			if tick < plot.matureTick+crop.WitherTicks {
				continue
			}
			events = append(events, StageEvent{
				PlotID:    plotID,
				FromStage: view.StageIndex,
				ToStage:   view.StageIndex,
				StageName: crop.Stages[view.StageIndex].Name,
				Tick:      tick,
				Withered:  true,
			})
			view.State = stateWithered
			plot.view = view

		case stateGrowing:
			crop, ok := w.crops[view.CropKey]
			if !ok || view.StageIndex < 0 || view.StageIndex >= len(crop.Stages) {
				continue
			}
			current := crop.Stages[view.StageIndex]

			// The stage must be due on the fixed planting-anchored timeline.
			if tick < view.NextDueTick {
				continue
			}
			// And its care gate must be satisfied; otherwise the plot stays
			// exactly where it is and no event is emitted.
			if view.CareCount < current.CareNeeded {
				continue
			}

			nextIndex := view.StageIndex + 1
			events = append(events, StageEvent{
				PlotID:    plotID,
				FromStage: view.StageIndex,
				ToStage:   nextIndex,
				StageName: crop.Stages[nextIndex].Name,
				Tick:      tick,
				Withered:  false,
			})

			view.StageIndex = nextIndex
			view.StageName = crop.Stages[nextIndex].Name
			view.NextDueTick = view.PlantedTick + prefixTicks(crop, nextIndex)
			// Current-stage care count resets; the cumulative total is kept
			// for the harvest yield settlement.
			view.CareCount = 0
			if plot.careKeys == nil {
				plot.careKeys = make(map[int]map[string]struct{})
			}
			plot.careKeys[nextIndex] = make(map[string]struct{})

			if nextIndex == len(crop.Stages)-1 {
				view.State = stateMature
				plot.matureTick = tick
				plot.matureSet = true
			} else {
				view.State = stateGrowing
			}
			plot.view = view
		}
	}

	w.refreshStatsLocked()
	return events, nil
}

func (w *FarmPlotWarden) Harvest(plotID string, tick int64, requestID string) (HarvestResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateTick(tick); err != nil {
		return HarvestResult{}, err
	}

	// Replayed harvest requests return the original settlement and never add
	// yield again. The ledger lookup precedes plot state checks so a retry
	// after the plot was emptied still returns the original result.
	if requestID != "" {
		if record, seen := w.harvests[requestID]; seen {
			if record.plotID != plotID {
				return HarvestResult{}, ErrRequestConflict
			}
			result := record.result
			result.Replayed = true
			return result, nil
		}
	}

	plot, ok := w.plots[plotID]
	if !ok {
		return HarvestResult{}, ErrInvalidPlot
	}
	switch plot.view.State {
	case stateEmpty:
		return HarvestResult{}, ErrPlotEmpty
	case stateWithered:
		return HarvestResult{}, ErrPlotWithered
	case stateGrowing:
		return HarvestResult{}, ErrStageLocked
	case stateMature:
	default:
		return HarvestResult{}, ErrStageLocked
	}

	crop, ok := w.crops[plot.view.CropKey]
	if !ok {
		return HarvestResult{}, ErrUnknownCrop
	}

	amount := crop.BaseYield + plot.view.TotalCare*crop.CareBonus
	result := HarvestResult{
		PlotID:   plotID,
		CropKey:  plot.view.CropKey,
		Amount:   amount,
		Replayed: false,
	}
	if requestID != "" {
		w.harvests[requestID] = harvestRecord{plotID: plotID, result: result}
	}

	// Settlement empties the plot record (retained as a tombstone) and frees
	// the quota slot.
	plot.view = newEmptyPlotView(plotID)
	plot.careKeys = make(map[int]map[string]struct{})
	plot.matureTick = 0
	plot.matureSet = false

	w.stats.Harvests++
	w.bumpLastTickLocked(tick)
	w.refreshStatsLocked()

	return result, nil
}

func (w *FarmPlotWarden) Clear(plotID string, tick int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateTick(tick); err != nil {
		return err
	}
	plot, ok := w.plots[plotID]
	if !ok {
		return ErrInvalidPlot
	}

	switch plot.view.State {
	case stateEmpty, stateWithered:
		plot.view = newEmptyPlotView(plotID)
		plot.careKeys = make(map[int]map[string]struct{})
		plot.matureTick = 0
		plot.matureSet = false
		w.bumpLastTickLocked(tick)
		w.refreshStatsLocked()
		return nil
	case stateGrowing, stateMature:
		// Active crops must be harvested first.
		return ErrPlotBusy
	default:
		return ErrInvalidPlot
	}
}

func (w *FarmPlotWarden) Plot(plotID string) (PlotView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	plot, ok := w.plots[plotID]
	if !ok {
		return PlotView{}, ErrInvalidPlot
	}
	return plot.view, nil
}

func (w *FarmPlotWarden) SetPlotLimit(limit int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	// Lowering the quota is only allowed when current non-empty occupancy fits
	// the new limit; otherwise the existing limit stays in force. Raising the
	// limit (or keeping it) takes effect immediately.
	if limit < w.plotLimit && w.occupiedCountLocked() > limit {
		return ErrPlotLimit
	}
	w.plotLimit = limit
	return nil
}

func (w *FarmPlotWarden) Snapshot() Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()

	plotIDs := make([]string, 0, len(w.plots))
	for plotID := range w.plots {
		plotIDs = append(plotIDs, plotID)
	}
	sort.Strings(plotIDs)

	views := make([]PlotView, 0, len(plotIDs))
	careSets := make([]SnapshotCareSet, 0)
	matureTicks := make(map[string]int64)
	for _, plotID := range plotIDs {
		plot := w.plots[plotID]
		views = append(views, plot.view)
		if plot.matureSet {
			matureTicks[plotID] = plot.matureTick
		}

		stageIndexes := make([]int, 0, len(plot.careKeys))
		for stageIndex := range plot.careKeys {
			stageIndexes = append(stageIndexes, stageIndex)
		}
		sort.Ints(stageIndexes)
		for _, stageIndex := range stageIndexes {
			keys := plot.careKeys[stageIndex]
			careKeys := make([]string, 0, len(keys))
			for careKey := range keys {
				careKeys = append(careKeys, careKey)
			}
			sort.Strings(careKeys)
			careSets = append(careSets, SnapshotCareSet{
				PlotID:     plotID,
				StageIndex: stageIndex,
				CareKeys:   careKeys,
			})
		}
	}

	requestIDs := make([]string, 0, len(w.requests))
	plantRequests := make([]SnapshotPlantRequest, 0, len(w.requests))
	for requestID, record := range w.requests {
		requestIDs = append(requestIDs, requestID)
		plantRequests = append(plantRequests, SnapshotPlantRequest{
			RequestID: requestID,
			PlotID:    record.PlotID,
			CropKey:   record.CropKey,
			Tick:      record.Tick,
		})
	}
	sort.Strings(requestIDs)
	sort.Slice(plantRequests, func(i, j int) bool {
		return plantRequests[i].RequestID < plantRequests[j].RequestID
	})

	harvestRecords := make([]SnapshotHarvestRecord, 0, len(w.harvests))
	for requestID, record := range w.harvests {
		harvestRecords = append(harvestRecords, SnapshotHarvestRecord{
			RequestID: requestID,
			PlotID:    record.plotID,
			Result:    record.result,
		})
	}
	sort.Slice(harvestRecords, func(i, j int) bool {
		return harvestRecords[i].RequestID < harvestRecords[j].RequestID
	})

	return Snapshot{
		Version:        snapshotVersion,
		LastTick:       w.lastTick,
		Plots:          views,
		Requests:       requestIDs,
		Stats:          w.stats,
		PlantRequests:  plantRequests,
		HarvestRecords: harvestRecords,
		CareSets:       careSets,
		MatureTicks:    matureTicks,
	}
}

func (w *FarmPlotWarden) Restore(snapshot Snapshot) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if snapshot.Version != snapshotVersion {
		return ErrSnapshotVersion
	}

	plots := make(map[string]*plotState, len(snapshot.Plots))
	for _, view := range snapshot.Plots {
		restoredView := view
		if crop, ok := w.crops[restoredView.CropKey]; ok &&
			restoredView.StageIndex >= 0 && restoredView.StageIndex < len(crop.Stages) {
			// Re-anchor the absolute due time on the planting tick so the
			// cumulative timeline is reconstructed deterministically.
			restoredView.NextDueTick = restoredView.PlantedTick + prefixTicks(crop, restoredView.StageIndex)
			if restoredView.StageName == "" {
				restoredView.StageName = crop.Stages[restoredView.StageIndex].Name
			}
			if restoredView.State == "" {
				if restoredView.StageIndex == len(crop.Stages)-1 {
					restoredView.State = stateMature
				} else {
					restoredView.State = stateGrowing
				}
			}
		} else if restoredView.State == "" {
			restoredView.State = stateEmpty
		}

		plots[restoredView.ID] = &plotState{
			view:     restoredView,
			careKeys: make(map[int]map[string]struct{}),
		}
	}

	for _, careSet := range snapshot.CareSets {
		plot, ok := plots[careSet.PlotID]
		if !ok {
			continue
		}
		keys := make(map[string]struct{}, len(careSet.CareKeys))
		for _, careKey := range careSet.CareKeys {
			keys[careKey] = struct{}{}
		}
		plot.careKeys[careSet.StageIndex] = keys
		if careSet.StageIndex == plot.view.StageIndex {
			plot.view.CareCount = len(keys)
		}
	}

	for plotID, matureTick := range snapshot.MatureTicks {
		if plot, ok := plots[plotID]; ok {
			plot.matureTick = matureTick
			plot.matureSet = true
		}
	}
	for _, plot := range plots {
		if plot.view.State == stateMature && !plot.matureSet {
			// Minimal snapshots do not carry the maturity anchor; fall back to
			// the snapshot high-water tick so wither evaluation stays bounded.
			plot.matureTick = snapshot.LastTick
			plot.matureSet = true
		}
	}

	requests := make(map[string]plantRecord, len(snapshot.PlantRequests))
	for _, request := range snapshot.PlantRequests {
		requests[request.RequestID] = plantRecord{
			PlotID:  request.PlotID,
			CropKey: request.CropKey,
			Tick:    request.Tick,
		}
	}

	harvests := make(map[string]harvestRecord, len(snapshot.HarvestRecords))
	for _, record := range snapshot.HarvestRecords {
		harvests[record.RequestID] = harvestRecord{
			plotID: record.PlotID,
			result: record.Result,
		}
	}

	w.plots = plots
	w.requests = requests
	w.harvests = harvests
	w.lastTick = snapshot.LastTick
	w.stats = snapshot.Stats
	w.refreshStatsLocked()
	return nil
}

func (w *FarmPlotWarden) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.refreshStatsLocked()
	return w.stats
}
