package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the resampling accumulator.
var (
	ErrInvalidBudget   = errors.New("invalid block output budget")
	ErrInvalidStream   = errors.New("invalid stream parameters")
	ErrStreamExists    = errors.New("stream already registered")
	ErrUnknownStream   = errors.New("unknown stream")
	ErrInvalidBlock    = errors.New("invalid input block")
	ErrBlockOrder      = errors.New("block sequence is not contiguous")
	ErrBlockConflict   = errors.New("block sequence reused with different size")
	ErrBudgetExceeded  = errors.New("block output exceeds budget")
	ErrSwitchEarly     = errors.New("rate switch targets a future block")
	ErrSwitchLate      = errors.New("rate switch targets a submitted block")
	ErrSwitchPending   = errors.New("a rate switch is already pending")
	ErrStreamClosed    = errors.New("stream is finished")
	ErrSnapshotVersion = errors.New("unsupported accumulator snapshot version")
)

// Stream status values.
const (
	StreamActive   = "active"
	StreamFinished = "finished"
)

// BlockResult is the outcome of one submitted input block.
type BlockResult struct {
	StreamID     string
	BlockSeq     uint64
	InputFrames  int
	OutputFrames int
	Residual     int64
	TotalOutput  int64
}

// TailResult is the outcome of finishing one stream.
type TailResult struct {
	StreamID    string
	TailFrames  int
	TotalOutput int64
}

// StreamState is a read-only view of one stream.
type StreamState struct {
	StreamID    string
	InRate      int
	OutRate     int
	Channels    int
	LastSeq     uint64
	Residual    int64
	Status      string
	TotalOutput int64
}

// StreamSnapshot is the serializable state of one stream.
type StreamSnapshot struct {
	InRate      int
	OutRate     int
	Channels    int
	LastSeq     uint64
	Residual    int64
	Status      string
	TotalOutput int64
	LastResult  BlockResult
	PendingRate int
	PendingSeq  uint64
}

// AccumulatorSnapshot is the serializable state of the accumulator.
type AccumulatorSnapshot struct {
	Version     int
	BlockBudget int
	Streams     map[string]StreamSnapshot
}

// AccumulatorStats is a read-only summary of accumulator activity.
type AccumulatorStats struct {
	Streams      int
	Blocks       uint64
	OutputFrames int64
	Rejected     uint64
	TailFrames   int64
}

type streamState struct {
	inRate      int
	outRate     int
	channels    int
	lastSeq     uint64
	residual    int64
	status      string
	totalOutput int64
	lastResult  BlockResult
	pendingRate int
	pendingSeq  uint64
}

// ResamplePhaseAccumulator owns per-stream phase accounting.
type ResamplePhaseAccumulator struct {
	mu          sync.Mutex
	blockBudget int
	streams     map[string]*streamState
	stats       AccumulatorStats
}

// NewResamplePhaseAccumulator builds an empty accumulator with an output budget.
func NewResamplePhaseAccumulator(maxBlockOut int) (*ResamplePhaseAccumulator, error) {
	return &ResamplePhaseAccumulator{blockBudget: maxBlockOut, streams: make(map[string]*streamState)}, nil
}

// RegisterStream adds one stream with its input and output rates.
func (a *ResamplePhaseAccumulator) RegisterStream(streamID string, inRate, outRate, channels int) error {
	return errNotImplemented
}

// SubmitBlock advances one stream by one block of input frames.
func (a *ResamplePhaseAccumulator) SubmitBlock(streamID string, blockSeq uint64, inFrames int) (BlockResult, error) {
	return BlockResult{}, errNotImplemented
}

// SwitchOutputRate schedules an output rate change at a block boundary.
func (a *ResamplePhaseAccumulator) SwitchOutputRate(streamID string, newRate int, atSeq uint64) error {
	return errNotImplemented
}

// FinishStream closes a stream and reports any tail frame.
func (a *ResamplePhaseAccumulator) FinishStream(streamID string) (TailResult, error) {
	return TailResult{}, errNotImplemented
}

// StreamState returns a read-only view of one stream.
func (a *ResamplePhaseAccumulator) StreamState(streamID string) (StreamState, bool) {
	return StreamState{}, false
}

// SetBlockBudget changes the per-block output budget for future blocks.
func (a *ResamplePhaseAccumulator) SetBlockBudget(n int) error {
	return errNotImplemented
}

// Snapshot captures all stream phases and the block budget.
func (a *ResamplePhaseAccumulator) Snapshot() (AccumulatorSnapshot, error) {
	return AccumulatorSnapshot{}, errNotImplemented
}

// Restore replaces all stream state from a snapshot.
func (a *ResamplePhaseAccumulator) Restore(s AccumulatorSnapshot) error {
	return errNotImplemented
}

// Stats reports accumulator counters.
func (a *ResamplePhaseAccumulator) Stats() AccumulatorStats {
	return AccumulatorStats{}
}

// Reset clears all streams and restores the construction budget.
func (a *ResamplePhaseAccumulator) Reset() {
}
