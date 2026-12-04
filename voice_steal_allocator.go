package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalid     = errors.New("invalid argument")
	ErrNoVoice     = errors.New("no voice available")
	ErrUnknownNote = errors.New("unknown note")
	ErrClock       = errors.New("clock moved backwards")
	ErrLimit       = errors.New("limit exceeded")
	ErrNotFound    = errors.New("not found")
)

// Config bounds the polyphonic voice pool.
type Config struct {
	Polyphony    int
	Reserved     int
	ReleaseTicks int64
}

// VoiceState is the state of one voice.
type VoiceState struct {
	ID        int
	Channel   int
	Note      int
	Velocity  int
	Priority  int
	StartedAt int64
	ReleaseAt int64
	Phase     string
}

// Event reports a voice lifecycle change at a logical tick.
type Event struct {
	Tick    int64
	VoiceID int
	Channel int
	Note    int
	Kind    string
}

// Stats is a snapshot of allocator counters.
type Stats struct {
	Active    int
	Releasing int
	Free      int
	Stolen    int
	Rejected  int
}

// State is the complete restorable state of the allocator.
type State struct {
	Config   Config
	Voices   []VoiceState
	LastTick int64
	Stolen   int
	Rejected int
}

// VoiceStealAllocator allocates and steals a bounded pool of voices.
type VoiceStealAllocator struct {
	cfg Config
}

// NewVoiceStealAllocator creates an empty voice pool.
func NewVoiceStealAllocator(cfg Config) *VoiceStealAllocator {
	return &VoiceStealAllocator{cfg: cfg}
}

// NoteOn starts or retriggers a note and returns its voice identifier.
func (a *VoiceStealAllocator) NoteOn(channel, note, velocity, priority int, tick int64) (int, error) {
	return 0, errNotImplemented
}

// NoteOff moves the matching active voice into its release phase.
func (a *VoiceStealAllocator) NoteOff(channel, note int, tick int64) error {
	return errNotImplemented
}

// Tick advances the logical clock and releases expired voices.
func (a *VoiceStealAllocator) Tick(now int64) ([]Event, error) {
	return nil, errNotImplemented
}

// Voice returns one voice by identifier.
func (a *VoiceStealAllocator) Voice(id int) (VoiceState, error) {
	return VoiceState{}, errNotImplemented
}

// SetPolyphony changes the voice pool size.
func (a *VoiceStealAllocator) SetPolyphony(n int) error {
	return errNotImplemented
}

// SetReserved changes the number of reserved voices.
func (a *VoiceStealAllocator) SetReserved(n int) error {
	return errNotImplemented
}

// SetReleaseTicks changes the release tail length.
func (a *VoiceStealAllocator) SetReleaseTicks(n int64) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (a *VoiceStealAllocator) Stats() Stats {
	return Stats{}
}

// Snapshot captures the complete state.
func (a *VoiceStealAllocator) Snapshot() (State, error) {
	return State{}, errNotImplemented
}

// Restore replaces the complete state.
func (a *VoiceStealAllocator) Restore(state State) error {
	return errNotImplemented
}

// Reset frees all voices while keeping the configuration.
func (a *VoiceStealAllocator) Reset() {
}
