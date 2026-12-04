package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

var (
	ErrNotImplemented = errors.New("not implemented")
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadConfig      = errors.New("bad config")
	ErrTargetExists   = errors.New("target exists")
	ErrUnknownTarget  = errors.New("unknown target")
	ErrTargetBudget   = errors.New("target budget exceeded")
	ErrPoseExists     = errors.New("pose exists")
	ErrPoseExpired    = errors.New("pose expired")
	ErrFutureTick     = errors.New("future tick")
	ErrTickRegress    = errors.New("tick regress")
	ErrRewindBudget   = errors.New("rewind budget exceeded")
	ErrShotBudget     = errors.New("shot budget exceeded")
	ErrShotConflict   = errors.New("shot conflict")
	ErrNoHistory      = errors.New("no history pose")
	ErrBadSnapshot    = errors.New("bad snapshot")
)

type RewindConfig struct {
	MaxRewindTicks  uint64
	HistoryTicks    uint64
	MaxTargets      int
	MaxShotsPerTick int
}

type TargetSpec struct {
	TargetID string
	Radius   float64
}

type Pose struct {
	TargetID string
	Tick     uint64
	X        float64
	Y        float64
	Z        float64
	Visible  bool
}

type Shot struct {
	ShotID     string
	ShooterID  string
	TargetID   string
	ClientTick uint64
	ServerTick uint64
	X          float64
	Y          float64
	Z          float64
}

type ShotResult struct {
	ShotID   string
	TargetID string
	Outcome  string
	Reason   string
	Tick     uint64
	Distance float64
}

type TargetInfo struct {
	TargetID   string
	Radius     float64
	Poses      int
	LatestTick uint64
}

type RewindStats struct {
	Targets  int
	Poses    int
	Shots    int
	Hits     int
	Misses   int
	Evicted  int
	Rejected int
}

type HitRewindArbiter struct {
	mu           sync.Mutex
	cfg          RewindConfig
	currentTick  uint64
	targets      map[string]*targetState
	shotResults  map[string]ShotResult
	shotInputs   map[string]Shot
	shotsPerTick map[uint64]int
	stats        RewindStats
}

type targetState struct {
	Spec  TargetSpec
	Poses []Pose
}

type arbiterSnapshot struct {
	Version      int                     `json:"version"`
	CurrentTick  uint64                  `json:"current_tick"`
	Targets      map[string]*targetState `json:"targets"`
	ShotResults  map[string]ShotResult   `json:"shot_results"`
	ShotInputs   map[string]Shot         `json:"shot_inputs"`
	ShotsPerTick map[uint64]int          `json:"shots_per_tick"`
	Stats        RewindStats             `json:"stats"`
}

func NewHitRewindArbiter(cfg RewindConfig) (*HitRewindArbiter, error) {
	if cfg.MaxRewindTicks == 0 || cfg.HistoryTicks == 0 ||
		cfg.MaxTargets <= 0 || cfg.MaxShotsPerTick <= 0 ||
		cfg.HistoryTicks <= cfg.MaxRewindTicks {
		return nil, ErrBadConfig
	}
	return &HitRewindArbiter{
		cfg:          cfg,
		targets:      make(map[string]*targetState),
		shotResults:  make(map[string]ShotResult),
		shotInputs:   make(map[string]Shot),
		shotsPerTick: make(map[uint64]int),
	}, nil
}

func (a *HitRewindArbiter) Config() RewindConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func (a *HitRewindArbiter) RegisterTarget(spec TargetSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if spec.TargetID == "" || spec.Radius <= 0 {
		a.stats.Rejected++
		return ErrInvalidRequest
	}
	if _, ok := a.targets[spec.TargetID]; ok {
		a.stats.Rejected++
		return ErrTargetExists
	}
	if len(a.targets) >= a.cfg.MaxTargets {
		a.stats.Rejected++
		return ErrTargetBudget
	}
	a.targets[spec.TargetID] = &targetState{Spec: spec}
	return nil
}

func (a *HitRewindArbiter) RemoveTarget(targetID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.targets[targetID]; !ok {
		a.stats.Rejected++
		return ErrUnknownTarget
	}
	delete(a.targets, targetID)
	return nil
}

func (a *HitRewindArbiter) TargetInfo(targetID string) (TargetInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.targets[targetID]
	if !ok {
		return TargetInfo{}, false
	}
	info := TargetInfo{
		TargetID: t.Spec.TargetID,
		Radius:   t.Spec.Radius,
		Poses:    len(t.Poses),
	}
	if len(t.Poses) > 0 {
		info.LatestTick = t.Poses[len(t.Poses)-1].Tick
	}
	return info, true
}

func (a *HitRewindArbiter) RecordPose(pose Pose) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.targets[pose.TargetID]
	if !ok {
		a.stats.Rejected++
		return ErrUnknownTarget
	}
	if pose.Tick == 0 {
		a.stats.Rejected++
		return ErrInvalidRequest
	}
	if pose.Tick > a.currentTick {
		a.stats.Rejected++
		return ErrFutureTick
	}
	if pose.Tick+a.cfg.HistoryTicks < a.currentTick {
		a.stats.Rejected++
		return ErrPoseExpired
	}
	idx := sort.Search(len(t.Poses), func(i int) bool {
		return t.Poses[i].Tick >= pose.Tick
	})
	if idx < len(t.Poses) && t.Poses[idx].Tick == pose.Tick {
		a.stats.Rejected++
		return ErrPoseExists
	}
	t.Poses = append(t.Poses, Pose{})
	copy(t.Poses[idx+1:], t.Poses[idx:])
	t.Poses[idx] = pose
	return nil
}

func (a *HitRewindArbiter) AdvanceTick(tick uint64) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if tick < a.currentTick {
		a.stats.Rejected++
		return 0, ErrTickRegress
	}
	a.currentTick = tick
	evicted := 0
	if tick > a.cfg.HistoryTicks {
		lowerBound := tick - a.cfg.HistoryTicks
		for _, t := range a.targets {
			idx := sort.Search(len(t.Poses), func(i int) bool {
				return t.Poses[i].Tick >= lowerBound
			})
			if idx > 0 {
				evicted += idx
				t.Poses = t.Poses[idx:]
			}
		}
	}
	a.stats.Evicted += evicted
	return evicted, nil
}

func (a *HitRewindArbiter) CurrentTick() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentTick
}

func (a *HitRewindArbiter) ResolveShot(shot Shot) (ShotResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if shot.ShotID == "" || shot.ShooterID == "" || shot.TargetID == "" {
		a.stats.Rejected++
		return ShotResult{}, ErrInvalidRequest
	}
	if prior, ok := a.shotResults[shot.ShotID]; ok {
		if a.shotInputs[shot.ShotID] != shot {
			a.stats.Rejected++
			return ShotResult{}, ErrShotConflict
		}
		return prior, nil
	}
	t, ok := a.targets[shot.TargetID]
	if !ok {
		a.stats.Rejected++
		return ShotResult{}, ErrUnknownTarget
	}
	if shot.ServerTick != a.currentTick || shot.ClientTick > shot.ServerTick {
		a.stats.Rejected++
		return ShotResult{}, ErrInvalidRequest
	}
	if shot.ClientTick+a.cfg.MaxRewindTicks < shot.ServerTick {
		a.stats.Rejected++
		return ShotResult{}, ErrRewindBudget
	}
	if a.shotsPerTick[shot.ServerTick] >= a.cfg.MaxShotsPerTick {
		a.stats.Rejected++
		return ShotResult{}, ErrShotBudget
	}
	idx := sort.Search(len(t.Poses), func(i int) bool {
		return t.Poses[i].Tick >= shot.ClientTick
	})
	if idx >= len(t.Poses) || t.Poses[idx].Tick != shot.ClientTick {
		a.stats.Rejected++
		return ShotResult{}, ErrNoHistory
	}
	pose := t.Poses[idx]
	distance := math.Sqrt(
		(shot.X-pose.X)*(shot.X-pose.X) +
			(shot.Y-pose.Y)*(shot.Y-pose.Y) +
			(shot.Z-pose.Z)*(shot.Z-pose.Z),
	)
	result := ShotResult{
		ShotID:   shot.ShotID,
		TargetID: shot.TargetID,
		Tick:     shot.ServerTick,
		Distance: distance,
	}
	switch {
	case !pose.Visible:
		result.Outcome = "miss"
		result.Reason = "occluded"
	case distance <= t.Spec.Radius:
		result.Outcome = "hit"
	default:
		result.Outcome = "miss"
		result.Reason = "distance"
	}
	a.shotResults[shot.ShotID] = result
	a.shotInputs[shot.ShotID] = shot
	a.shotsPerTick[shot.ServerTick]++
	a.stats.Shots++
	if result.Outcome == "hit" {
		a.stats.Hits++
	} else {
		a.stats.Misses++
	}
	return result, nil
}

func (a *HitRewindArbiter) ShotInfo(shotID string) (ShotResult, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	result, ok := a.shotResults[shotID]
	return result, ok
}

func (a *HitRewindArbiter) HistoryDepth(targetID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.targets[targetID]
	if !ok {
		return 0
	}
	return len(t.Poses)
}

func (a *HitRewindArbiter) Stats() RewindStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsLocked()
}

func (a *HitRewindArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := arbiterSnapshot{
		Version:      1,
		CurrentTick:  a.currentTick,
		Targets:      a.targets,
		ShotResults:  a.shotResults,
		ShotInputs:   a.shotInputs,
		ShotsPerTick: a.shotsPerTick,
		Stats:        a.statsLocked(),
	}
	return json.Marshal(snap)
}

func (a *HitRewindArbiter) Restore(data []byte) error {
	var snap arbiterSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != 1 || snap.Targets == nil ||
		snap.ShotResults == nil || snap.ShotInputs == nil ||
		snap.ShotsPerTick == nil {
		return ErrBadSnapshot
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.currentTick = snap.CurrentTick
	a.targets = snap.Targets
	a.shotResults = snap.ShotResults
	a.shotInputs = snap.ShotInputs
	a.shotsPerTick = snap.ShotsPerTick
	a.stats = snap.Stats
	return nil
}

func (a *HitRewindArbiter) statsLocked() RewindStats {
	stats := a.stats
	stats.Targets = len(a.targets)
	stats.Poses = 0
	for _, t := range a.targets {
		stats.Poses += len(t.Poses)
	}
	return stats
}
