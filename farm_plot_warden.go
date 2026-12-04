package task

import "errors"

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
	view PlotView
}

type plantRecord struct {
	PlotID  string
	CropKey string
	Tick    int64
}

type FarmPlotWarden struct {
	plotLimit int
	crops     map[string]CropSpec
	plots     map[string]*plotState
	requests  map[string]plantRecord
	harvests  map[string]HarvestResult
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
		harvests:  make(map[string]HarvestResult),
	}
}

func (w *FarmPlotWarden) Plant(plotID, cropKey string, tick int64, requestID string) (PlantResult, error) {
	return PlantResult{}, ErrNotImplemented
}

func (w *FarmPlotWarden) Care(plotID, careKey string, tick int64) (CareResult, error) {
	return CareResult{}, ErrNotImplemented
}

func (w *FarmPlotWarden) Advance(tick int64) ([]StageEvent, error) {
	return nil, ErrNotImplemented
}

func (w *FarmPlotWarden) Harvest(plotID string, tick int64, requestID string) (HarvestResult, error) {
	return HarvestResult{}, ErrNotImplemented
}

func (w *FarmPlotWarden) Clear(plotID string, tick int64) error {
	return ErrNotImplemented
}

func (w *FarmPlotWarden) Plot(plotID string) (PlotView, error) {
	return PlotView{}, ErrNotImplemented
}

func (w *FarmPlotWarden) SetPlotLimit(limit int) error {
	return ErrNotImplemented
}

func (w *FarmPlotWarden) Snapshot() Snapshot {
	return Snapshot{}
}

func (w *FarmPlotWarden) Restore(s Snapshot) error {
	return ErrNotImplemented
}

func (w *FarmPlotWarden) Stats() Stats {
	return Stats{}
}
