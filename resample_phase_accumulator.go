package task

import (
	"errors"
	"sync"
)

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

const (
	minRate      = 8000
	maxRate      = 192000
	minChannels  = 1
	maxChannels  = 8
	minBudget    = 1
	maxBudget    = 65536
	snapshotVers = 1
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
	hasPending  bool
}

// ResamplePhaseAccumulator owns per-stream phase accounting.
type ResamplePhaseAccumulator struct {
	mu            sync.Mutex
	blockBudget   int
	initialBudget int
	streams       map[string]*streamState
	blocks        uint64
	outputFrames  int64
	rejected      uint64
	tailFrames    int64
}

// NewResamplePhaseAccumulator builds an empty accumulator with an output budget.
func NewResamplePhaseAccumulator(maxBlockOut int) (*ResamplePhaseAccumulator, error) {
	if maxBlockOut < minBudget || maxBlockOut > maxBudget {
		return nil, ErrInvalidBudget
	}
	return &ResamplePhaseAccumulator{
		blockBudget:   maxBlockOut,
		initialBudget: maxBlockOut,
		streams:       make(map[string]*streamState),
	}, nil
}

// RegisterStream adds one stream with its input and output rates.
func (a *ResamplePhaseAccumulator) RegisterStream(streamID string, inRate, outRate, channels int) error {
	if streamID == "" || !validRate(inRate) || !validRate(outRate) || channels < minChannels || channels > maxChannels {
		return ErrInvalidStream
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.streams[streamID]; ok {
		return ErrStreamExists
	}
	a.streams[streamID] = &streamState{
		inRate:   inRate,
		outRate:  outRate,
		channels: channels,
		status:   StreamActive,
	}
	return nil
}

// SubmitBlock advances one stream by one block of input frames.
func (a *ResamplePhaseAccumulator) SubmitBlock(streamID string, blockSeq uint64, inFrames int) (BlockResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	stream, ok := a.streams[streamID]
	if !ok {
		return BlockResult{}, ErrUnknownStream
	}
	if stream.status == StreamFinished {
		return BlockResult{}, ErrStreamClosed
	}

	if blockSeq == 0 || blockSeq < stream.lastSeq {
		return BlockResult{}, ErrBlockOrder
	}
	if blockSeq == stream.lastSeq {
		if inFrames == stream.lastResult.InputFrames {
			return stream.lastResult, nil
		}
		return BlockResult{}, ErrBlockConflict
	}
	if blockSeq != stream.lastSeq+1 {
		return BlockResult{}, ErrBlockOrder
	}

	if inFrames <= 0 {
		return BlockResult{}, ErrInvalidBlock
	}

	if stream.hasPending && stream.pendingSeq == blockSeq {
		stream.outRate = stream.pendingRate
		stream.hasPending = false
		stream.pendingRate = 0
		stream.pendingSeq = 0
	}

	accumulated := stream.residual + int64(inFrames)*int64(stream.outRate)
	output := int(accumulated / int64(stream.inRate))
	residual := accumulated % int64(stream.inRate)

	if output > a.blockBudget {
		a.rejected++
		return BlockResult{}, ErrBudgetExceeded
	}

	stream.residual = residual
	stream.lastSeq = blockSeq
	stream.totalOutput += int64(output)
	stream.lastResult = BlockResult{
		StreamID:     streamID,
		BlockSeq:     blockSeq,
		InputFrames:  inFrames,
		OutputFrames: output,
		Residual:     residual,
		TotalOutput:  stream.totalOutput,
	}

	a.blocks++
	a.outputFrames += int64(output)
	return stream.lastResult, nil
}

// SwitchOutputRate schedules an output rate change at a block boundary.
func (a *ResamplePhaseAccumulator) SwitchOutputRate(streamID string, newRate int, atSeq uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	stream, ok := a.streams[streamID]
	if !ok {
		return ErrUnknownStream
	}
	if stream.status == StreamFinished {
		return ErrStreamClosed
	}
	if !validRate(newRate) {
		return ErrInvalidStream
	}
	if stream.hasPending {
		return ErrSwitchPending
	}
	switch {
	case atSeq <= stream.lastSeq:
		return ErrSwitchLate
	case atSeq != stream.lastSeq+1:
		return ErrSwitchEarly
	}

	stream.hasPending = true
	stream.pendingRate = newRate
	stream.pendingSeq = atSeq
	return nil
}

// FinishStream closes a stream and reports any tail frame.
func (a *ResamplePhaseAccumulator) FinishStream(streamID string) (TailResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	stream, ok := a.streams[streamID]
	if !ok {
		return TailResult{}, ErrUnknownStream
	}
	if stream.status == StreamFinished {
		return TailResult{}, ErrStreamClosed
	}
	if stream.lastSeq == 0 {
		return TailResult{}, ErrInvalidBlock
	}
	if stream.hasPending {
		return TailResult{}, ErrSwitchPending
	}

	tail := 0
	if stream.residual != 0 {
		tail = 1
	}
	stream.totalOutput += int64(tail)
	stream.status = StreamFinished
	a.tailFrames += int64(tail)

	return TailResult{
		StreamID:    streamID,
		TailFrames:  tail,
		TotalOutput: stream.totalOutput,
	}, nil
}

// StreamState returns a read-only view of one stream.
func (a *ResamplePhaseAccumulator) StreamState(streamID string) (StreamState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	stream, ok := a.streams[streamID]
	if !ok {
		return StreamState{}, false
	}
	return StreamState{
		StreamID:    streamID,
		InRate:      stream.inRate,
		OutRate:     stream.outRate,
		Channels:    stream.channels,
		LastSeq:     stream.lastSeq,
		Residual:    stream.residual,
		Status:      stream.status,
		TotalOutput: stream.totalOutput,
	}, true
}

// SetBlockBudget changes the per-block output budget for future blocks.
func (a *ResamplePhaseAccumulator) SetBlockBudget(n int) error {
	if n < minBudget || n > maxBudget {
		return ErrInvalidBudget
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.blockBudget = n
	return nil
}

// Snapshot captures all stream phases and the block budget.
func (a *ResamplePhaseAccumulator) Snapshot() (AccumulatorSnapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	streams := make(map[string]StreamSnapshot, len(a.streams))
	for id, stream := range a.streams {
		streams[id] = StreamSnapshot{
			InRate:      stream.inRate,
			OutRate:     stream.outRate,
			Channels:    stream.channels,
			LastSeq:     stream.lastSeq,
			Residual:    stream.residual,
			Status:      stream.status,
			TotalOutput: stream.totalOutput,
			LastResult:  stream.lastResult,
			PendingRate: stream.pendingRate,
			PendingSeq:  stream.pendingSeq,
		}
	}
	return AccumulatorSnapshot{
		Version:     snapshotVers,
		BlockBudget: a.blockBudget,
		Streams:     streams,
	}, nil
}

// Restore replaces all stream state from a snapshot.
func (a *ResamplePhaseAccumulator) Restore(s AccumulatorSnapshot) error {
	if s.Version != snapshotVers {
		return ErrSnapshotVersion
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	streams := make(map[string]*streamState, len(s.Streams))
	for id, snap := range s.Streams {
		streams[id] = &streamState{
			inRate:      snap.InRate,
			outRate:     snap.OutRate,
			channels:    snap.Channels,
			lastSeq:     snap.LastSeq,
			residual:    snap.Residual,
			status:      snap.Status,
			totalOutput: snap.TotalOutput,
			lastResult:  snap.LastResult,
			pendingRate: snap.PendingRate,
			pendingSeq:  snap.PendingSeq,
			hasPending:  snap.PendingSeq != 0,
		}
	}
	a.streams = streams
	a.blockBudget = s.BlockBudget
	a.blocks = 0
	a.outputFrames = 0
	a.rejected = 0
	a.tailFrames = 0
	return nil
}

// Stats reports accumulator counters.
func (a *ResamplePhaseAccumulator) Stats() AccumulatorStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return AccumulatorStats{
		Streams:      len(a.streams),
		Blocks:       a.blocks,
		OutputFrames: a.outputFrames,
		Rejected:     a.rejected,
		TailFrames:   a.tailFrames,
	}
}

// Reset clears all streams and restores the construction budget.
func (a *ResamplePhaseAccumulator) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.blockBudget = a.initialBudget
	a.streams = make(map[string]*streamState)
	a.blocks = 0
	a.outputFrames = 0
	a.rejected = 0
	a.tailFrames = 0
}

func validRate(rate int) bool {
	return rate >= minRate && rate <= maxRate
}
