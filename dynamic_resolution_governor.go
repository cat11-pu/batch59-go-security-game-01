package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the resolution governor.
var (
	ErrInvalidConfig  = errors.New("invalid resolution config")
	ErrInvalidSample  = errors.New("invalid frame sample")
	ErrInvalidSize    = errors.New("invalid base size")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrBudgetIncrease = errors.New("frame budget may only tighten")
	ErrNotFrozen      = errors.New("governor is not frozen")
	ErrBadSnapshot    = errors.New("malformed resolution snapshot")
)

// ResolutionConfig carries the scale steps, budget and hysteresis windows.
type ResolutionConfig struct {
	MinPercent          int
	MaxPercent          int
	StepPercent         int
	BudgetMicros        int64
	DownFrames          int
	UpFrames            int
	WindowFrames        uint64
	MaxChangesPerWindow int
	MaxHistory          int
}

// FrameSample is one rendered frame measurement.
type FrameSample struct {
	Frame        uint64
	RenderMicros int64
}

// ResolutionState is the public state of the governor.
type ResolutionState struct {
	Percent         int
	Frame           uint64
	Frozen          bool
	UpStreak        int
	DownStreak      int
	ChangesInWindow int
}

// Adjustment reports one scale decision for a frame.
type Adjustment struct {
	Frame       uint64
	FromPercent int
	ToPercent   int
	Reason      string
}

// ResolutionStats counts frames, steps and blocked decisions.
type ResolutionStats struct {
	Frames        int
	UpSteps       int
	DownSteps     int
	Held          int
	FrozenFrames  int
	WindowBlocked int
}

// DynamicResolutionGovernor adjusts the render scale from frame timings.
type DynamicResolutionGovernor struct {
	cfg          ResolutionConfig
	budgetMicros int64
	percent      int
	lastFrame    uint64
	frozen       bool
	upStreak     int
	downStreak   int
	changes      []uint64
	history      []Adjustment
	stats        ResolutionStats
	mu           sync.Mutex
}

// NewDynamicResolutionGovernor validates the config and starts at max scale.
func NewDynamicResolutionGovernor(cfg ResolutionConfig) (*DynamicResolutionGovernor, error) {
	return &DynamicResolutionGovernor{cfg: cfg}, errNotImplemented
}

// Config returns the limits the governor was created with.
func (g *DynamicResolutionGovernor) Config() ResolutionConfig {
	return g.cfg
}

// Submit consumes one frame sample and returns the resulting decision.
func (g *DynamicResolutionGovernor) Submit(sample FrameSample) (Adjustment, error) {
	return Adjustment{}, errNotImplemented
}

// Current returns the current scale and hysteresis state.
func (g *DynamicResolutionGovernor) Current() ResolutionState {
	return ResolutionState{}
}

// EffectiveSize scales a base render size by the current percent.
func (g *DynamicResolutionGovernor) EffectiveSize(width, height int) (int, int, error) {
	return 0, 0, errNotImplemented
}

// Freeze stops scale changes from the given frame.
func (g *DynamicResolutionGovernor) Freeze(frame uint64) error {
	return errNotImplemented
}

// Resume restarts scale decisions after a freeze.
func (g *DynamicResolutionGovernor) Resume(frame uint64) error {
	return errNotImplemented
}

// SetBudget tightens the per-frame render budget and never raises it.
func (g *DynamicResolutionGovernor) SetBudget(micros int64) error {
	return errNotImplemented
}

// Reset returns to max scale at the given frame and clears history.
func (g *DynamicResolutionGovernor) Reset(frame uint64) error {
	return errNotImplemented
}

// History returns the retained adjustments, oldest first.
func (g *DynamicResolutionGovernor) History() []Adjustment {
	return nil
}

// WindowUsage returns the number of changes inside the rolling window.
func (g *DynamicResolutionGovernor) WindowUsage() int {
	return 0
}

// FrameCount returns the number of accepted frame samples.
func (g *DynamicResolutionGovernor) FrameCount() int {
	return 0
}

// Stats returns the counters of the governor.
func (g *DynamicResolutionGovernor) Stats() ResolutionStats {
	return ResolutionStats{}
}

// Snapshot exports scale state, history, budget and counters.
func (g *DynamicResolutionGovernor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole governor state from a snapshot.
func (g *DynamicResolutionGovernor) Restore(data []byte) error {
	return errNotImplemented
}
