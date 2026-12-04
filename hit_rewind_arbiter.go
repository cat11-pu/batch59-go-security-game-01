package task

import "errors"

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
	cfg RewindConfig
}

func NewHitRewindArbiter(cfg RewindConfig) (*HitRewindArbiter, error) {
	return &HitRewindArbiter{cfg: cfg}, nil
}

func (a *HitRewindArbiter) Config() RewindConfig {
	return a.cfg
}

func (a *HitRewindArbiter) RegisterTarget(spec TargetSpec) error {
	return ErrNotImplemented
}

func (a *HitRewindArbiter) RemoveTarget(targetID string) error {
	return ErrNotImplemented
}

func (a *HitRewindArbiter) TargetInfo(targetID string) (TargetInfo, bool) {
	return TargetInfo{}, false
}

func (a *HitRewindArbiter) RecordPose(pose Pose) error {
	return ErrNotImplemented
}

func (a *HitRewindArbiter) AdvanceTick(tick uint64) (int, error) {
	return 0, ErrNotImplemented
}

func (a *HitRewindArbiter) CurrentTick() uint64 {
	return 0
}

func (a *HitRewindArbiter) ResolveShot(shot Shot) (ShotResult, error) {
	return ShotResult{}, ErrNotImplemented
}

func (a *HitRewindArbiter) ShotInfo(shotID string) (ShotResult, bool) {
	return ShotResult{}, false
}

func (a *HitRewindArbiter) HistoryDepth(targetID string) int {
	return 0
}

func (a *HitRewindArbiter) Stats() RewindStats {
	return RewindStats{}
}

func (a *HitRewindArbiter) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

func (a *HitRewindArbiter) Restore(data []byte) error {
	return ErrNotImplemented
}
