package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the combo command sequencer.
var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrInvalidCombo    = errors.New("invalid combo definition")
	ErrComboExists     = errors.New("combo already registered")
	ErrComboLimit      = errors.New("combo limit reached")
	ErrFrameRegression = errors.New("frame regression")
	ErrStaleInput      = errors.New("stale input frame")
	ErrNotReady        = errors.New("combo not ready")
	ErrBadRequest      = errors.New("invalid consume request")
	ErrConsumeBudget   = errors.New("consume record budget exhausted")
	ErrBadSnapshot     = errors.New("malformed sequencer snapshot")
)

// SequencerConfig carries the hard limits of the sequencer.
type SequencerConfig struct {
	MaxCombos          int
	MaxTokensPerPlayer int
	MaxGapFrames       uint64
	ConsumeLogLimit    int
}

// ComboDef defines one command sequence and its per-step frame gap.
type ComboDef struct {
	ComboID string
	Tokens  []string
	MaxGap  uint64
}

// ComboMatch is the ready result for one player at a frame boundary.
type ComboMatch struct {
	PlayerID       string
	ComboID        string
	TokenFrames    []uint64
	TokenSeqs      []uint64
	EvaluatedFrame uint64
}

// ConsumeResult is the outcome of one consume request.
type ConsumeResult struct {
	RequestID   string
	PlayerID    string
	ComboID     string
	TokenFrames []uint64
	ConsumedAt  uint64
	Duplicate   bool
}

// SequencerStats is a read-only summary of the sequencer state.
type SequencerStats struct {
	Combos         int
	Players        int
	BufferedTokens int
	Consumed       int
}

// ComboCommandSequencer owns combo definitions and per-player input tokens.
type ComboCommandSequencer struct {
	cfg SequencerConfig
	mu  sync.Mutex
}

// NewComboCommandSequencer builds an empty sequencer with the given limits.
func NewComboCommandSequencer(cfg SequencerConfig) *ComboCommandSequencer {
	return &ComboCommandSequencer{cfg: cfg}
}

// Config returns the limits the sequencer was built with.
func (s *ComboCommandSequencer) Config() SequencerConfig {
	return s.cfg
}

// RegisterCombo adds one combo definition.
func (s *ComboCommandSequencer) RegisterCombo(def ComboDef) error {
	return errNotImplemented
}

// ComboCount returns the number of registered combos.
func (s *ComboCommandSequencer) ComboCount() int {
	return 0
}

// Submit records one input token for a player at an explicit frame.
func (s *ComboCommandSequencer) Submit(playerID string, frame uint64, token string) error {
	return errNotImplemented
}

// AdvanceTo moves the logical frame forward and evaluates frame boundaries.
func (s *ComboCommandSequencer) AdvanceTo(frame uint64) error {
	return errNotImplemented
}

// Frame returns the current logical frame.
func (s *ComboCommandSequencer) Frame() uint64 {
	return 0
}

// Match returns the ready combo of one player, if any.
func (s *ComboCommandSequencer) Match(playerID string) (ComboMatch, bool) {
	return ComboMatch{}, false
}

// Consume settles the ready combo of one player under a request identifier.
func (s *ComboCommandSequencer) Consume(playerID, requestID string) (ConsumeResult, error) {
	return ConsumeResult{}, errNotImplemented
}

// ResetPlayer clears one player's buffered tokens and ready combo.
func (s *ComboCommandSequencer) ResetPlayer(playerID string) {
}

// Snapshot exports the whole sequencer state.
func (s *ComboCommandSequencer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sequencer state from a snapshot.
func (s *ComboCommandSequencer) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current counters of the sequencer.
func (s *ComboCommandSequencer) Stats() SequencerStats {
	return SequencerStats{}
}
