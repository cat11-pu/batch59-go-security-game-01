package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRate   = errors.New("invalid sample rate")
	ErrInvalidSample = errors.New("invalid sample value")
	ErrBufferFull    = errors.New("input buffer full")
	ErrFlushed       = errors.New("bridge already flushed")
	ErrPullLimit     = errors.New("invalid pull limit")
	ErrSnapshot      = errors.New("invalid snapshot")
)

// BridgeStats is a point in time view of the bridge counters.
type BridgeStats struct {
	Pushed   int64
	Pulled   int64
	Emitted  int64
	Flushed  bool
	PhaseNum int
	PhaseDen int
}

// SampleRateBridge converts audio between two sample rates with a rational phase.
type SampleRateBridge struct {
	mu      sync.Mutex
	inRate  int
	outRate int
	num     int
	den     int
	buf     []float64
	pos     int
	frac    int
	maxPull int
	flushed bool
	stats   BridgeStats
}

// NewSampleRateBridge returns a bridge for the supplied input and output rates.
func NewSampleRateBridge(inRate, outRate int) (*SampleRateBridge, error) {
	if inRate < 8000 || inRate > 192000 || outRate < 8000 || outRate > 192000 {
		return nil, ErrInvalidRate
	}
	return &SampleRateBridge{
		inRate:  inRate,
		outRate: outRate,
		maxPull: 4096,
	}, nil
}

// Push appends input samples for later interpolation.
func (b *SampleRateBridge) Push(samples []float64) error {
	return errNotImplemented
}

// Pull emits at most max output samples.
func (b *SampleRateBridge) Pull(max int) []float64 {
	return nil
}

// Available reports how many output samples can be emitted right now.
func (b *SampleRateBridge) Available() int {
	return 0
}

// Flush emits all remaining interpolated samples and closes the bridge.
func (b *SampleRateBridge) Flush() []float64 {
	return nil
}

// Reset clears buffered input, phase and flush state.
func (b *SampleRateBridge) Reset() error {
	return errNotImplemented
}

// Ratio returns the reduced input to output sample ratio.
func (b *SampleRateBridge) Ratio() (int, int) {
	return 0, 0
}

// PendingInput reports how many buffered samples still participate in interpolation.
func (b *SampleRateBridge) PendingInput() int {
	return 0
}

// SetMaxPull replaces the hard cap on one Pull call.
func (b *SampleRateBridge) SetMaxPull(n int) error {
	return errNotImplemented
}

// Snapshot serializes the bridge state.
func (b *SampleRateBridge) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the bridge state from a snapshot.
func (b *SampleRateBridge) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a point in time view of the bridge counters.
func (b *SampleRateBridge) Stats() BridgeStats {
	return BridgeStats{}
}
