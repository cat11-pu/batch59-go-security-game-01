package task

import "errors"

var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrInvalidConfig   = errors.New("invalid config")
	ErrTickOrder       = errors.New("tick order")
	ErrSealed          = errors.New("sealed")
	ErrConfigLocked    = errors.New("config locked")
	ErrNoSegment       = errors.New("no segment")
	ErrNegativeTick    = errors.New("negative tick")
	ErrRequestConflict = errors.New("request conflict")
)

type CutConfig struct {
	Threshold        uint32
	ConfirmFrames    int
	MinSegmentTicks  int64
	MaxCutsPerWindow int
	WindowTicks      int64
}

type FrameSample struct {
	Tick   int64
	Metric uint32
}

type Segment struct {
	Index     int
	StartTick int64
	EndTick   int64
	Closed    bool
	CutTick   int64
}

type PushResult struct {
	Tick         int64
	Candidate    bool
	Confirmed    bool
	CutTick      int64
	SegmentIndex int
}

type Snapshot struct {
	Version        int
	LastTick       int64
	LastMetric     uint32
	CandidateRun   int
	CandidateStart int64
	Segments       []Segment
	Config         CutConfig
	Sealed         bool
}

type Stats struct {
	Frames     int
	Cuts       int
	Segments   int
	Rejected   int
	Candidates int
}

type SceneCutArbiter struct {
	cfg            CutConfig
	lastTick       int64
	lastMetric     uint32
	hasFrame       bool
	candidateRun   int
	candidateStart int64
	segments       []Segment
	sealed         bool
	stats          Stats
}

func NewSceneCutArbiter(cfg CutConfig) (*SceneCutArbiter, error) {
	return nil, ErrNotImplemented
}

func (a *SceneCutArbiter) Push(sample FrameSample) (PushResult, error) {
	return PushResult{}, ErrNotImplemented
}

func (a *SceneCutArbiter) Flush(endTick int64) ([]Segment, error) {
	return nil, ErrNotImplemented
}

func (a *SceneCutArbiter) Segments() []Segment {
	return nil
}

func (a *SceneCutArbiter) Current() (Segment, error) {
	return Segment{}, ErrNotImplemented
}

func (a *SceneCutArbiter) Pending() (bool, int64) {
	return false, 0
}

func (a *SceneCutArbiter) SetConfig(cfg CutConfig) error {
	return ErrNotImplemented
}

func (a *SceneCutArbiter) Snapshot() Snapshot {
	return Snapshot{}
}

func (a *SceneCutArbiter) Restore(s Snapshot) error {
	return ErrNotImplemented
}

func (a *SceneCutArbiter) Stats() Stats {
	return Stats{}
}
