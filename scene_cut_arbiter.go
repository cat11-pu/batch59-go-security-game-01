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

const snapshotVersion = 1

func validateConfig(cfg CutConfig) error {
	if cfg.ConfirmFrames <= 0 {
		return ErrInvalidConfig
	}
	if cfg.MinSegmentTicks < 0 || cfg.MaxCutsPerWindow < 0 || cfg.WindowTicks < 0 {
		return ErrInvalidConfig
	}
	return nil
}

func NewSceneCutArbiter(cfg CutConfig) (*SceneCutArbiter, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &SceneCutArbiter{cfg: cfg}, nil
}

func (a *SceneCutArbiter) Push(sample FrameSample) (PushResult, error) {
	if a.sealed {
		return PushResult{}, ErrSealed
	}
	if sample.Tick < 0 {
		a.stats.Rejected++
		return PushResult{}, ErrNegativeTick
	}
	if a.hasFrame && sample.Tick <= a.lastTick {
		a.stats.Rejected++
		return PushResult{}, ErrTickOrder
	}

	res := PushResult{Tick: sample.Tick}

	if !a.hasFrame {
		a.hasFrame = true
		a.lastTick = sample.Tick
		a.lastMetric = sample.Metric
		a.segments = append(a.segments, Segment{Index: 0, StartTick: sample.Tick})
		a.stats.Frames++
		res.SegmentIndex = 0
		return res, nil
	}

	var diff uint32
	if sample.Metric >= a.lastMetric {
		diff = sample.Metric - a.lastMetric
	} else {
		diff = a.lastMetric - sample.Metric
	}
	a.lastTick = sample.Tick
	a.lastMetric = sample.Metric
	a.stats.Frames++

	if diff >= a.cfg.Threshold {
		res.Candidate = true
		a.stats.Candidates++
		if a.candidateRun == 0 {
			a.candidateStart = sample.Tick
		}
		a.candidateRun++
		if a.candidateRun >= a.cfg.ConfirmFrames {
			if a.canCut(sample.Tick) {
				cutTick := sample.Tick
				cur := &a.segments[len(a.segments)-1]
				cur.EndTick = cutTick - 1
				cur.Closed = true
				cur.CutTick = cutTick
				a.segments = append(a.segments, Segment{
					Index:     len(a.segments),
					StartTick: cutTick,
				})
				a.stats.Cuts++
				res.Confirmed = true
				res.CutTick = cutTick
			}
			a.candidateRun = 0
			a.candidateStart = 0
		}
	} else {
		a.candidateRun = 0
		a.candidateStart = 0
	}

	res.SegmentIndex = len(a.segments) - 1
	return res, nil
}

func (a *SceneCutArbiter) canCut(tick int64) bool {
	cur := a.segments[len(a.segments)-1]
	if tick-cur.StartTick < a.cfg.MinSegmentTicks {
		return false
	}
	limit := tick - a.cfg.WindowTicks
	count := 0
	for i := 1; i < len(a.segments); i++ {
		if a.segments[i].StartTick > limit {
			count++
		}
	}
	return count < a.cfg.MaxCutsPerWindow
}

func (a *SceneCutArbiter) Flush(endTick int64) ([]Segment, error) {
	if a.sealed {
		return nil, ErrSealed
	}
	if endTick < 0 {
		return nil, ErrNegativeTick
	}
	if !a.hasFrame {
		return nil, ErrNoSegment
	}
	if endTick < a.lastTick {
		return nil, ErrTickOrder
	}
	cur := &a.segments[len(a.segments)-1]
	cur.EndTick = endTick
	cur.Closed = true
	a.sealed = true
	a.candidateRun = 0
	a.candidateStart = 0
	return a.Segments(), nil
}

func (a *SceneCutArbiter) Segments() []Segment {
	segs := make([]Segment, len(a.segments))
	copy(segs, a.segments)
	return segs
}

func (a *SceneCutArbiter) Current() (Segment, error) {
	if !a.hasFrame || a.sealed || len(a.segments) == 0 {
		return Segment{}, ErrNoSegment
	}
	return a.segments[len(a.segments)-1], nil
}

func (a *SceneCutArbiter) Pending() (bool, int64) {
	return a.candidateRun > 0, a.candidateStart
}

func (a *SceneCutArbiter) SetConfig(cfg CutConfig) error {
	if err := validateConfig(cfg); err != nil {
		return err
	}
	if a.hasFrame {
		return ErrConfigLocked
	}
	a.cfg = cfg
	return nil
}

func (a *SceneCutArbiter) Snapshot() Snapshot {
	segs := make([]Segment, len(a.segments))
	copy(segs, a.segments)
	return Snapshot{
		Version:        snapshotVersion,
		LastTick:       a.lastTick,
		LastMetric:     a.lastMetric,
		CandidateRun:   a.candidateRun,
		CandidateStart: a.candidateStart,
		Segments:       segs,
		Config:         a.cfg,
		Sealed:         a.sealed,
	}
}

func (a *SceneCutArbiter) Restore(s Snapshot) error {
	if s.Version != snapshotVersion {
		return ErrRequestConflict
	}
	if err := validateConfig(s.Config); err != nil {
		return err
	}
	segs := make([]Segment, len(s.Segments))
	copy(segs, s.Segments)
	a.cfg = s.Config
	a.lastTick = s.LastTick
	a.lastMetric = s.LastMetric
	a.hasFrame = len(segs) > 0
	a.candidateRun = s.CandidateRun
	a.candidateStart = s.CandidateStart
	a.segments = segs
	a.sealed = s.Sealed
	a.stats = Stats{}
	return nil
}

func (a *SceneCutArbiter) Stats() Stats {
	st := a.stats
	st.Segments = len(a.segments)
	return st
}
