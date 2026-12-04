package task

import (
	"bytes"
	"encoding/gob"
	"errors"
	"math"
	"sync"
)

var (
	ErrInvalidRate   = errors.New("invalid sample rate")
	ErrInvalidSample = errors.New("invalid sample value")
	ErrBufferFull    = errors.New("input buffer full")
	ErrFlushed       = errors.New("bridge already flushed")
	ErrPullLimit     = errors.New("invalid pull limit")
	ErrSnapshot      = errors.New("invalid snapshot")
)

const (
	minSampleRate  = 8000
	maxSampleRate  = 192000
	defaultMaxPull = 4096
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

// snapshotState is the serialized form of a bridge.
type snapshotState struct {
	InRate  int
	OutRate int
	Num     int
	Den     int
	Buf     []float64
	Pos     int
	Frac    int
	MaxPull int
	Flushed bool
}

// NewSampleRateBridge returns a bridge for the supplied input and output rates.
func NewSampleRateBridge(inRate, outRate int) (*SampleRateBridge, error) {
	if inRate < minSampleRate || inRate > maxSampleRate ||
		outRate < minSampleRate || outRate > maxSampleRate {
		return nil, ErrInvalidRate
	}
	num, den := reducedRatio(inRate, outRate)
	return &SampleRateBridge{
		inRate:  inRate,
		outRate: outRate,
		num:     num,
		den:     den,
		maxPull: defaultMaxPull,
		stats:   BridgeStats{PhaseDen: den},
	}, nil
}

// Push appends input samples for later interpolation.
func (b *SampleRateBridge) Push(samples []float64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.flushed {
		return ErrFlushed
	}
	for _, sample := range samples {
		if math.IsNaN(sample) || math.IsInf(sample, 0) {
			return ErrInvalidSample
		}
	}
	b.buf = append(b.buf, samples...)
	b.stats.Pushed += int64(len(samples))
	return nil
}

// Pull emits at most max output samples.
func (b *SampleRateBridge) Pull(max int) []float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stats.Pulled++
	if max <= 0 {
		return nil
	}
	limit := max
	if b.maxPull < limit {
		limit = b.maxPull
	}
	if available := b.emittable(); available < limit {
		limit = available
	}
	out := b.emit(limit)
	b.recordPhase()
	return out
}

// Available reports how many output samples can be emitted right now.
func (b *SampleRateBridge) Available() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.emittable()
}

// Flush emits all remaining interpolated samples and closes the bridge.
func (b *SampleRateBridge) Flush() []float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.flushed {
		return nil
	}
	out := b.emit(b.emittable())
	b.flushed = true
	b.recordPhase()
	return out
}

// Reset clears buffered input, phase and flush state.
func (b *SampleRateBridge) Reset() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = nil
	b.pos = 0
	b.frac = 0
	b.flushed = false
	b.stats.Flushed = false
	b.stats.PhaseNum = 0
	return nil
}

// Ratio returns the reduced input to output sample ratio.
func (b *SampleRateBridge) Ratio() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.num, b.den
}

// PendingInput reports how many buffered samples still participate in interpolation.
func (b *SampleRateBridge) PendingInput() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.buf)
}

// SetMaxPull replaces the hard cap on one Pull call.
func (b *SampleRateBridge) SetMaxPull(n int) error {
	if n <= 0 {
		return ErrPullLimit
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.maxPull = n
	return nil
}

// Snapshot serializes the bridge state.
func (b *SampleRateBridge) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := snapshotState{
		InRate:  b.inRate,
		OutRate: b.outRate,
		Num:     b.num,
		Den:     b.den,
		Buf:     append([]float64(nil), b.buf...),
		Pos:     b.pos,
		Frac:    b.frac,
		MaxPull: b.maxPull,
		Flushed: b.flushed,
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(state); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Restore replaces the bridge state from a snapshot.
func (b *SampleRateBridge) Restore(data []byte) error {
	var state snapshotState
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&state); err != nil {
		return ErrSnapshot
	}
	if state.InRate < minSampleRate || state.InRate > maxSampleRate ||
		state.OutRate < minSampleRate || state.OutRate > maxSampleRate {
		return ErrSnapshot
	}
	num, den := reducedRatio(state.InRate, state.OutRate)
	if state.Num != num || state.Den != den || state.Den == 0 {
		return ErrSnapshot
	}
	if state.Frac < 0 || state.Frac >= state.Den {
		return ErrSnapshot
	}
	if state.MaxPull <= 0 || state.Pos < 0 {
		return ErrSnapshot
	}
	for _, sample := range state.Buf {
		if math.IsNaN(sample) || math.IsInf(sample, 0) {
			return ErrSnapshot
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.inRate = state.InRate
	b.outRate = state.OutRate
	b.num = state.Num
	b.den = state.Den
	b.buf = append([]float64(nil), state.Buf...)
	b.pos = state.Pos
	b.frac = state.Frac
	b.maxPull = state.MaxPull
	b.flushed = state.Flushed
	b.stats.Flushed = state.Flushed
	b.stats.PhaseNum = state.Frac
	b.stats.PhaseDen = state.Den
	return nil
}

// Stats returns a point in time view of the bridge counters.
func (b *SampleRateBridge) Stats() BridgeStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// emit produces up to count output samples, advancing the rational phase only for
// samples actually emitted. buf[0] always holds the sample at absolute position pos.
func (b *SampleRateBridge) emit(count int) []float64 {
	if count <= 0 {
		return nil
	}
	out := make([]float64, 0, count)
	for len(out) < count {
		idx := b.pos
		if idx+1 >= len(b.buf) {
			break
		}
		left := b.buf[idx]
		right := b.buf[idx+1]
		out = append(out, left+(right-left)*float64(b.frac)/float64(b.den))

		b.frac += b.num
		b.pos += b.frac / b.den
		b.frac %= b.den
	}
	if b.pos > 0 {
		remaining := copy(b.buf, b.buf[b.pos:])
		b.buf = b.buf[:remaining]
		b.pos = 0
	}
	b.stats.Emitted += int64(len(out))
	return out
}

// emittable returns the number of outputs the current buffer can interpolate.
func (b *SampleRateBridge) emittable() int {
	if len(b.buf) < 2 {
		return 0
	}
	steps := ((len(b.buf)-1)*b.den - b.frac + b.num - 1) / b.num
	if steps < 0 {
		return 0
	}
	return steps
}

func (b *SampleRateBridge) recordPhase() {
	b.stats.PhaseNum = b.frac
	b.stats.PhaseDen = b.den
	b.stats.Flushed = b.flushed
}

func reducedRatio(inRate, outRate int) (num, den int) {
	g := gcd(inRate, outRate)
	return inRate / g, outRate / g
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
