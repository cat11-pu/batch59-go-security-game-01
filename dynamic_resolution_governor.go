package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

// snapshotPayload is the serialized state of a governor.
type snapshotPayload struct {
	Percent      int
	LastFrame    uint64
	Frozen       bool
	UpStreak     int
	DownStreak   int
	Changes      []uint64
	History      []Adjustment
	BudgetMicros int64
	Stats        ResolutionStats
}

// NewDynamicResolutionGovernor validates the config and starts at max scale.
func NewDynamicResolutionGovernor(cfg ResolutionConfig) (*DynamicResolutionGovernor, error) {
	if cfg.MinPercent <= 0 || cfg.MinPercent >= cfg.MaxPercent {
		return nil, ErrInvalidConfig
	}
	if cfg.MaxPercent > 100 {
		return nil, ErrInvalidConfig
	}
	if cfg.StepPercent <= 0 || (cfg.MaxPercent-cfg.MinPercent)%cfg.StepPercent != 0 {
		return nil, ErrInvalidConfig
	}
	if cfg.BudgetMicros <= 0 {
		return nil, ErrInvalidConfig
	}
	if cfg.DownFrames <= 0 || cfg.UpFrames <= 0 {
		return nil, ErrInvalidConfig
	}
	if cfg.MaxChangesPerWindow < 0 || cfg.MaxHistory <= 0 {
		return nil, ErrInvalidConfig
	}
	return &DynamicResolutionGovernor{
		cfg:          cfg,
		budgetMicros: cfg.BudgetMicros,
		percent:      cfg.MaxPercent,
		changes:      make([]uint64, 0),
		history:      make([]Adjustment, 0, cfg.MaxHistory),
	}, nil
}

// Config returns the limits the governor was created with.
func (g *DynamicResolutionGovernor) Config() ResolutionConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Submit consumes one frame sample and returns the resulting decision.
func (g *DynamicResolutionGovernor) Submit(sample FrameSample) (Adjustment, error) {
	if sample.Frame == 0 || sample.RenderMicros < 0 {
		return Adjustment{}, ErrInvalidSample
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if sample.Frame <= g.lastFrame {
		return Adjustment{}, ErrFrameOrder
	}

	g.lastFrame = sample.Frame
	g.stats.Frames++

	if g.frozen {
		g.stats.FrozenFrames++
		return Adjustment{Frame: sample.Frame, FromPercent: g.percent, ToPercent: g.percent, Reason: "frozen"}, nil
	}

	// Emergency path: a single frame over twice the budget drops straight to
	// the floor. It ignores the streak thresholds but still uses the window.
	if sample.RenderMicros > 2*g.budgetMicros {
		if g.windowFull(sample.Frame) {
			g.stats.WindowBlocked++
			return Adjustment{Frame: sample.Frame, FromPercent: g.percent, ToPercent: g.percent, Reason: "window-budget"}, nil
		}
		from := g.percent
		if from == g.cfg.MinPercent {
			g.downStreak = 0
			g.upStreak = 0
			g.stats.Held++
			return Adjustment{Frame: sample.Frame, FromPercent: from, ToPercent: from, Reason: "steady"}, nil
		}
		g.recordChange(sample.Frame)
		g.percent = g.cfg.MinPercent
		g.downStreak = 0
		g.upStreak = 0
		g.stats.DownSteps++
		adjustment := Adjustment{Frame: sample.Frame, FromPercent: from, ToPercent: g.percent, Reason: "emergency"}
		g.appendHistory(adjustment)
		return adjustment, nil
	}

	comfortableLimit := g.budgetMicros - g.budgetMicros/4
	switch {
	case sample.RenderMicros > g.budgetMicros:
		g.downStreak++
		g.upStreak = 0
	case sample.RenderMicros <= comfortableLimit:
		g.upStreak++
		g.downStreak = 0
	default:
		// Neither over budget nor comfortably under it: restart both counters.
		g.downStreak = 0
		g.upStreak = 0
	}

	if g.downStreak >= g.cfg.DownFrames && g.percent > g.cfg.MinPercent {
		from := g.percent
		next := g.percent - g.cfg.StepPercent
		if next < g.cfg.MinPercent {
			next = g.cfg.MinPercent
		}
		// A step landing on the floor is the terminal bound, not an oscillating
		// change, so it is allowed even when the window quota is spent.
		if next > g.cfg.MinPercent && g.windowFull(sample.Frame) {
			g.stats.WindowBlocked++
			return Adjustment{Frame: sample.Frame, FromPercent: g.percent, ToPercent: g.percent, Reason: "window-budget"}, nil
		}
		g.percent = next
		g.downStreak = 0
		g.upStreak = 0
		g.stats.DownSteps++
		adjustment := Adjustment{Frame: sample.Frame, FromPercent: from, ToPercent: next, Reason: "down"}
		if next > g.cfg.MinPercent {
			g.recordChange(sample.Frame)
		}
		g.appendHistory(adjustment)
		return adjustment, nil
	}

	if g.upStreak >= g.cfg.UpFrames && g.percent < g.cfg.MaxPercent {
		from := g.percent
		next := g.percent + g.cfg.StepPercent
		if next > g.cfg.MaxPercent {
			next = g.cfg.MaxPercent
		}
		if next < g.cfg.MaxPercent && g.windowFull(sample.Frame) {
			g.stats.WindowBlocked++
			return Adjustment{Frame: sample.Frame, FromPercent: g.percent, ToPercent: g.percent, Reason: "window-budget"}, nil
		}
		g.percent = next
		g.upStreak = 0
		g.downStreak = 0
		g.stats.UpSteps++
		adjustment := Adjustment{Frame: sample.Frame, FromPercent: from, ToPercent: next, Reason: "up"}
		if next < g.cfg.MaxPercent {
			g.recordChange(sample.Frame)
		}
		g.appendHistory(adjustment)
		return adjustment, nil
	}

	g.stats.Held++
	return Adjustment{Frame: sample.Frame, FromPercent: g.percent, ToPercent: g.percent, Reason: "steady"}, nil
}

// windowFull reports whether the change quota for the current window is spent.
func (g *DynamicResolutionGovernor) windowFull(frame uint64) bool {
	g.pruneWindow(frame)
	if g.cfg.WindowFrames == 0 || g.cfg.MaxChangesPerWindow == 0 {
		return false
	}
	return len(g.changes) >= g.cfg.MaxChangesPerWindow
}

// pruneWindow drops change frames that fell out of the rolling window.
func (g *DynamicResolutionGovernor) pruneWindow(frame uint64) {
	if g.cfg.WindowFrames == 0 {
		g.changes = g.changes[:0]
		return
	}
	cutoff := uint64(0)
	if frame > g.cfg.WindowFrames {
		cutoff = frame - g.cfg.WindowFrames
	}
	kept := g.changes[:0]
	for _, changedAt := range g.changes {
		if changedAt > cutoff {
			kept = append(kept, changedAt)
		}
	}
	g.changes = kept
}

// recordChange marks that an actual scale change happened on this frame.
func (g *DynamicResolutionGovernor) recordChange(frame uint64) {
	g.pruneWindow(frame)
	g.changes = append(g.changes, frame)
}

// appendHistory retains only the most recent MaxHistory changes.
func (g *DynamicResolutionGovernor) appendHistory(adjustment Adjustment) {
	g.history = append(g.history, adjustment)
	if len(g.history) > g.cfg.MaxHistory {
		extra := len(g.history) - g.cfg.MaxHistory
		copy(g.history, g.history[extra:])
		g.history = g.history[:g.cfg.MaxHistory]
	}
}

// Current returns the current scale and hysteresis state.
func (g *DynamicResolutionGovernor) Current() ResolutionState {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneWindow(g.lastFrame)
	return ResolutionState{
		Percent:         g.percent,
		Frame:           g.lastFrame,
		Frozen:          g.frozen,
		UpStreak:        g.upStreak,
		DownStreak:      g.downStreak,
		ChangesInWindow: len(g.changes),
	}
}

// EffectiveSize scales a base render size by the current percent.
func (g *DynamicResolutionGovernor) EffectiveSize(width, height int) (int, int, error) {
	if width <= 0 || height <= 0 {
		return 0, 0, ErrInvalidSize
	}
	g.mu.Lock()
	percent := g.percent
	g.mu.Unlock()
	scaledWidth := width * percent / 100
	if scaledWidth < 1 {
		scaledWidth = 1
	}
	scaledHeight := height * percent / 100
	if scaledHeight < 1 {
		scaledHeight = 1
	}
	return scaledWidth, scaledHeight, nil
}

// Freeze stops scale changes from the given frame.
func (g *DynamicResolutionGovernor) Freeze(frame uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.frozen = true
	g.lastFrame = frame
	return nil
}

// Resume restarts scale decisions after a freeze.
func (g *DynamicResolutionGovernor) Resume(frame uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.frozen {
		return ErrNotFrozen
	}
	g.frozen = false
	g.lastFrame = frame
	g.upStreak = 0
	g.downStreak = 0
	return nil
}

// SetBudget tightens the per-frame render budget and never raises it.
func (g *DynamicResolutionGovernor) SetBudget(micros int64) error {
	if micros <= 0 {
		return ErrInvalidConfig
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if micros > g.budgetMicros {
		return ErrBudgetIncrease
	}
	g.budgetMicros = micros
	return nil
}

// Reset returns to max scale at the given frame and clears history.
func (g *DynamicResolutionGovernor) Reset(frame uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.percent = g.cfg.MaxPercent
	g.lastFrame = frame
	g.frozen = false
	g.upStreak = 0
	g.downStreak = 0
	g.changes = g.changes[:0]
	g.history = g.history[:0]
	g.stats = ResolutionStats{}
	return nil
}

// History returns the retained adjustments, oldest first.
func (g *DynamicResolutionGovernor) History() []Adjustment {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]Adjustment, len(g.history))
	copy(out, g.history)
	return out
}

// WindowUsage returns the number of changes inside the rolling window.
func (g *DynamicResolutionGovernor) WindowUsage() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneWindow(g.lastFrame)
	return len(g.changes)
}

// FrameCount returns the number of accepted frame samples.
func (g *DynamicResolutionGovernor) FrameCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats.Frames
}

// Stats returns the counters of the governor.
func (g *DynamicResolutionGovernor) Stats() ResolutionStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot exports scale state, history, budget and counters.
func (g *DynamicResolutionGovernor) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneWindow(g.lastFrame)
	payload := snapshotPayload{
		Percent:      g.percent,
		LastFrame:    g.lastFrame,
		Frozen:       g.frozen,
		UpStreak:     g.upStreak,
		DownStreak:   g.downStreak,
		Changes:      append([]uint64(nil), g.changes...),
		History:      append([]Adjustment(nil), g.history...),
		BudgetMicros: g.budgetMicros,
		Stats:        g.stats,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole governor state from a snapshot.
func (g *DynamicResolutionGovernor) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Percent < g.cfg.MinPercent || payload.Percent > g.cfg.MaxPercent {
		return ErrBadSnapshot
	}
	if (payload.Percent-g.cfg.MinPercent)%g.cfg.StepPercent != 0 {
		return ErrBadSnapshot
	}
	if payload.BudgetMicros <= 0 {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.percent = payload.Percent
	g.lastFrame = payload.LastFrame
	g.frozen = payload.Frozen
	g.upStreak = payload.UpStreak
	g.downStreak = payload.DownStreak
	if payload.Changes == nil {
		g.changes = make([]uint64, 0)
	} else {
		g.changes = append([]uint64(nil), payload.Changes...)
	}
	if payload.History == nil {
		g.history = make([]Adjustment, 0)
	} else {
		g.history = append([]Adjustment(nil), payload.History...)
	}
	g.budgetMicros = payload.BudgetMicros
	g.stats = payload.Stats
	return nil
}
