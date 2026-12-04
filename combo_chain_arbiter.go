package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the combo chain arbiter.
var (
	ErrInvalidConfig  = errors.New("invalid combo config")
	ErrInvalidRequest = errors.New("invalid combo request")
	ErrInvalidChain   = errors.New("invalid chain definition")
	ErrChainExists    = errors.New("chain already registered")
	ErrChainBudget    = errors.New("chain budget exhausted")
	ErrUnknownChain   = errors.New("unknown chain")
	ErrChainActive    = errors.New("player already has an active chain")
	ErrNoActiveChain  = errors.New("no active chain")
	ErrUnknownMove    = errors.New("unknown move")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrSequenceOrder  = errors.New("sequence order violated")
	ErrBufferFull     = errors.New("input buffer full")
	ErrBadSnapshot    = errors.New("malformed combo snapshot")
)

// ComboConfig carries the buffer, chain and step limits.
type ComboConfig struct {
	BufferEntries int
	MaxChains     int
	MaxSteps      int
}

// StepSpec describes one step of a registered chain.
type StepSpec struct {
	MoveID   string
	Startup  int64
	Active   int64
	Recovery int64
	CancelAt int64
	Next     []string
}

// ChainSpec is one registered chain definition.
type ChainSpec struct {
	ChainID string
	Steps   []StepSpec
}

// ChainView is the queryable summary of one player's chain.
type ChainView struct {
	Player      string
	ChainID     string
	StepIndex   int
	StepStart   int64
	CancelFrom  int64
	StepEnd     int64
	Buffered    int
	Misses      int
	Transitions int
}

// PressResult reports how one input was settled.
type PressResult struct {
	Accepted bool
	Frame    int64
	Sequence int64
	Buffered int
}

// Transition is one step change caused by buffered input.
type Transition struct {
	Player   string
	FromStep int
	ToStep   int
	MoveID   string
	Frame    int64
}

// AdvanceResult reports transitions and expiry for one advance call.
type AdvanceResult struct {
	Frame       int64
	Transitions []Transition
	Ended       bool
	EndReason   string
}

// ComboStats aggregates chain and buffer counters.
type ComboStats struct {
	Chains      int
	Active      int
	Buffered    int
	Transitions int
	Misses      int
	Rejected    int
}

// ComboChainArbiter owns chain definitions and per-player frame progress.
type ComboChainArbiter struct {
	cfg ComboConfig
}

// NewComboChainArbiter builds an empty arbiter with the given limits.
func NewComboChainArbiter(cfg ComboConfig) (*ComboChainArbiter, error) {
	return &ComboChainArbiter{cfg: cfg}, nil
}

// Config returns the limits the arbiter was built with.
func (a *ComboChainArbiter) Config() ComboConfig {
	return a.cfg
}

// RegisterChain registers one chain definition.
func (a *ComboChainArbiter) RegisterChain(spec ChainSpec) error {
	return errNotImplemented
}

// Begin starts a chain for one player at the given frame.
func (a *ComboChainArbiter) Begin(player, chainID string, frame int64) (ChainView, error) {
	return ChainView{}, errNotImplemented
}

// Press submits one input at a frame with a per-player sequence number.
func (a *ComboChainArbiter) Press(player, moveID string, frame int64, seq int64) (PressResult, error) {
	return PressResult{}, errNotImplemented
}

// Advance processes buffered input up to the target frame.
func (a *ComboChainArbiter) Advance(player string, frame int64) (AdvanceResult, error) {
	return AdvanceResult{}, errNotImplemented
}

// Current reads the active chain of one player.
func (a *ComboChainArbiter) Current(player string) (ChainView, error) {
	return ChainView{}, errNotImplemented
}

// Abort ends the active chain of one player with a reason.
func (a *ComboChainArbiter) Abort(player, reason string) error {
	return errNotImplemented
}

// Reset clears one player's chain, buffer and miss counters.
func (a *ComboChainArbiter) Reset(player string) {
}

// ChainCount returns the number of registered chains.
func (a *ComboChainArbiter) ChainCount() int {
	return 0
}

// Stats reports chain, buffer and transition counters.
func (a *ComboChainArbiter) Stats() ComboStats {
	return ComboStats{}
}

// Snapshot exports chain definitions and per-player progress.
func (a *ComboChainArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ComboChainArbiter) Restore(data []byte) error {
	return errNotImplemented
}
