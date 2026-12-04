package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the stream reset warden.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidConfig  = errors.New("invalid config")
	ErrStreamIDOrder  = errors.New("stream id out of order")
	ErrStreamLimit    = errors.New("stream limit reached")
	ErrUnknownStream  = errors.New("unknown stream")
	ErrStreamClosed   = errors.New("stream already closed")
	ErrDraining       = errors.New("connection draining")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// ResetConfig carries the stream limits and reset budget.
type ResetConfig struct {
	MaxConcurrentStreams int
	MaxResetsPerWindow   int
	WindowTicks          uint64
	DrainGraceTicks      uint64
}

// StreamInfo is the outward view of one open stream.
type StreamInfo struct {
	StreamID   uint32
	OpenedTick uint64
	Open       bool
}

// ResetVerdict reports the budget effect of one peer reset.
type ResetVerdict struct {
	StreamID        uint32
	WindowResets    int
	BudgetRemaining int
	DrainTriggered  bool
}

// DrainState reports whether the connection is draining.
type DrainState struct {
	Draining        bool
	EndsAtTick      uint64
	LastTriggerTick uint64
}

// ResetStats aggregates the connection stream table.
type ResetStats struct {
	Active         int
	PeakActive     int
	TotalOpened    int
	TotalCompleted int
	TotalResets    int
	DrainEpisodes  int
	WindowResets   int
}

// StreamResetWarden owns one connection's stream table and reset budget.
type StreamResetWarden struct {
	cfg ResetConfig
	mu  sync.Mutex
}

// NewStreamResetWarden builds an empty connection table.
func NewStreamResetWarden(cfg ResetConfig) *StreamResetWarden {
	return &StreamResetWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *StreamResetWarden) Config() ResetConfig {
	return w.cfg
}

// SetTick advances the logical tick used for reset windows.
func (w *StreamResetWarden) SetTick(tick uint64) {
}

// OpenStream registers one locally opened stream.
func (w *StreamResetWarden) OpenStream(streamID uint32) (StreamInfo, error) {
	return StreamInfo{}, errNotImplemented
}

// CompleteStream ends one stream normally without consuming reset budget.
func (w *StreamResetWarden) CompleteStream(streamID uint32) error {
	return errNotImplemented
}

// ResetStream applies one peer reset and charges the window budget.
func (w *StreamResetWarden) ResetStream(streamID uint32) (ResetVerdict, error) {
	return ResetVerdict{}, errNotImplemented
}

// UpdateLimit changes the concurrency limit for future streams.
func (w *StreamResetWarden) UpdateLimit(maxConcurrent int) error {
	return errNotImplemented
}

// StreamInfo returns one open stream copy.
func (w *StreamResetWarden) StreamInfo(streamID uint32) (StreamInfo, bool) {
	return StreamInfo{}, false
}

// ActiveCount returns the number of open streams.
func (w *StreamResetWarden) ActiveCount() int {
	return 0
}

// DrainInfo returns the current draining state.
func (w *StreamResetWarden) DrainInfo() DrainState {
	return DrainState{}
}

// Stats counts the connection activity.
func (w *StreamResetWarden) Stats() ResetStats {
	return ResetStats{}
}

// Snapshot exports the stream table and budget counters.
func (w *StreamResetWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole connection state from a snapshot.
func (w *StreamResetWarden) Restore(data []byte) error {
	return errNotImplemented
}
