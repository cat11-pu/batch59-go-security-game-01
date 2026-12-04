package task

import (
	"errors"
	"sync"
)

var (
	ErrInvalid     = errors.New("invalid argument")
	ErrNoVoice     = errors.New("no voice available")
	ErrUnknownNote = errors.New("unknown note")
	ErrClock       = errors.New("clock moved backwards")
	ErrLimit       = errors.New("limit exceeded")
	ErrNotFound    = errors.New("not found")
)

const (
	phaseFree    = "free"
	phaseActive  = "active"
	phaseRelease = "release"

	highPriority = 80
	maxPolyphony = 64
	maxInt64     = int64(^uint64(0) >> 1)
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

type noteKey struct {
	channel int
	note    int
}

// VoiceStealAllocator allocates and steals a bounded pool of voices.
type VoiceStealAllocator struct {
	mu sync.Mutex

	cfg      Config
	voices   []VoiceState
	lastTick int64
	stolen   int
	rejected int

	releasedKeys map[noteKey]struct{}
}

// NewVoiceStealAllocator creates an empty voice pool.
func NewVoiceStealAllocator(cfg Config) *VoiceStealAllocator {
	a := &VoiceStealAllocator{
		cfg:          cfg,
		releasedKeys: make(map[noteKey]struct{}),
	}
	if cfg.Polyphony >= 1 && cfg.Polyphony <= maxPolyphony {
		a.voices = makeFreeVoices(cfg.Polyphony)
	}
	return a
}

// NoteOn starts or retriggers a note and returns its voice identifier.
func (a *VoiceStealAllocator) NoteOn(channel, note, velocity, priority int, tick int64) (int, error) {
	if !validChannel(channel) || !validNote(note) || !validVelocity(velocity) || !validPriority(priority) {
		return 0, ErrInvalid
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	key := noteKey{channel: channel, note: note}
	if id := a.findNonFree(key); id >= 0 {
		a.startVoice(id, channel, note, velocity, priority, tick)
		delete(a.releasedKeys, key)
		a.advanceClock(tick)
		return id, nil
	}

	hasFreeVoice := false
	for id := range a.voices {
		if a.voices[id].Phase != phaseFree {
			continue
		}
		hasFreeVoice = true
		if a.canUseVoice(id, priority) {
			a.startVoice(id, channel, note, velocity, priority, tick)
			delete(a.releasedKeys, key)
			a.advanceClock(tick)
			return id, nil
		}
	}
	if hasFreeVoice {
		a.rejected++
		return 0, ErrNoVoice
	}

	victim := a.stealVictim(priority)
	if victim < 0 || priority < a.voices[victim].Priority {
		a.rejected++
		return 0, ErrNoVoice
	}

	oldKey := noteKey{channel: a.voices[victim].Channel, note: a.voices[victim].Note}
	a.stolen++
	a.startVoice(victim, channel, note, velocity, priority, tick)
	delete(a.releasedKeys, oldKey)
	delete(a.releasedKeys, key)
	a.advanceClock(tick)
	return victim, nil
}

// NoteOff moves the matching active voice into its release phase.
func (a *VoiceStealAllocator) NoteOff(channel, note int, tick int64) error {
	if !validChannel(channel) || !validNote(note) {
		return ErrInvalid
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	key := noteKey{channel: channel, note: note}
	id := a.findNonFree(key)
	if id < 0 {
		if _, ok := a.releasedKeys[key]; ok {
			a.advanceClock(tick)
			return nil
		}
		return ErrUnknownNote
	}

	voice := &a.voices[id]
	if voice.Phase == phaseActive {
		if a.cfg.ReleaseTicks == 0 {
			a.freeVoice(id)
		} else {
			voice.Phase = phaseRelease
			voice.ReleaseAt = addReleaseTicks(tick, a.cfg.ReleaseTicks)
		}
	}
	a.releasedKeys[key] = struct{}{}
	a.advanceClock(tick)
	return nil
}

// Tick advances the logical clock and releases expired voices.
func (a *VoiceStealAllocator) Tick(now int64) ([]Event, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if now < a.lastTick {
		return nil, ErrClock
	}

	events := make([]Event, 0)
	for id := range a.voices {
		voice := &a.voices[id]
		if voice.Phase != phaseRelease || voice.ReleaseAt > now {
			continue
		}
		events = append(events, Event{
			Tick:    now,
			VoiceID: id,
			Channel: voice.Channel,
			Note:    voice.Note,
			Kind:    "released",
		})
		a.freeVoice(id)
	}

	a.lastTick = now
	return events, nil
}

// Voice returns one voice by identifier.
func (a *VoiceStealAllocator) Voice(id int) (VoiceState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if id < 0 || id >= len(a.voices) {
		return VoiceState{}, ErrNotFound
	}
	return a.voices[id], nil
}

// SetPolyphony changes the voice pool size.
func (a *VoiceStealAllocator) SetPolyphony(n int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if n < 1 || n > maxPolyphony || a.cfg.Reserved < 0 || a.cfg.Reserved > n {
		return ErrInvalid
	}

	occupied := a.occupiedVoices()
	if n < occupied {
		return ErrLimit
	}

	if n == len(a.voices) {
		a.cfg.Polyphony = n
		return nil
	}

	if n < len(a.voices) {
		a.shrinkVoices(n)
	} else {
		grown := make([]VoiceState, n)
		copy(grown, a.voices)
		for id := len(a.voices); id < n; id++ {
			grown[id] = newFreeVoice(id)
		}
		a.voices = grown
	}
	a.cfg.Polyphony = n
	return nil
}

// SetReserved changes the number of reserved voices.
func (a *VoiceStealAllocator) SetReserved(n int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if n < 0 || n > a.cfg.Polyphony {
		return ErrInvalid
	}
	a.cfg.Reserved = n
	return nil
}

// SetReleaseTicks changes the release tail length.
func (a *VoiceStealAllocator) SetReleaseTicks(n int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if n < 0 {
		return ErrInvalid
	}
	a.cfg.ReleaseTicks = n
	return nil
}

// Stats returns the current counters.
func (a *VoiceStealAllocator) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := Stats{Stolen: a.stolen, Rejected: a.rejected}
	for id := range a.voices {
		switch a.voices[id].Phase {
		case phaseActive:
			stats.Active++
		case phaseRelease:
			stats.Releasing++
		case phaseFree:
			stats.Free++
		}
	}
	return stats
}

// Snapshot captures the complete state.
func (a *VoiceStealAllocator) Snapshot() (State, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	voices := make([]VoiceState, len(a.voices))
	copy(voices, a.voices)
	return State{
		Config:   a.cfg,
		Voices:   voices,
		LastTick: a.lastTick,
		Stolen:   a.stolen,
		Rejected: a.rejected,
	}, nil
}

// Restore replaces the complete state.
func (a *VoiceStealAllocator) Restore(state State) error {
	if !validConfig(state.Config) || state.Stolen < 0 || state.Rejected < 0 {
		return ErrInvalid
	}
	if len(state.Voices) != state.Config.Polyphony {
		return ErrInvalid
	}

	voices := make([]VoiceState, len(state.Voices))
	for id := range state.Voices {
		voice := state.Voices[id]
		if voice.ID != id || !validRestoredVoice(voice) {
			return ErrInvalid
		}
		voices[id] = voice
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = state.Config
	a.voices = voices
	a.lastTick = state.LastTick
	a.stolen = state.Stolen
	a.rejected = state.Rejected
	a.releasedKeys = make(map[noteKey]struct{})
	return nil
}

// Reset frees all voices while keeping the configuration.
func (a *VoiceStealAllocator) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()

	n := a.cfg.Polyphony
	if n < 0 || n > maxPolyphony {
		n = 0
	}
	a.voices = makeFreeVoices(n)
	a.lastTick = 0
	a.stolen = 0
	a.rejected = 0
	a.releasedKeys = make(map[noteKey]struct{})
}

func makeFreeVoices(n int) []VoiceState {
	if n <= 0 {
		return nil
	}
	voices := make([]VoiceState, n)
	for id := range voices {
		voices[id] = newFreeVoice(id)
	}
	return voices
}

func newFreeVoice(id int) VoiceState {
	return VoiceState{ID: id, Phase: phaseFree}
}

func (a *VoiceStealAllocator) freeVoice(id int) {
	a.voices[id] = newFreeVoice(id)
}

func (a *VoiceStealAllocator) startVoice(id, channel, note, velocity, priority int, tick int64) {
	a.voices[id] = VoiceState{
		ID:        id,
		Channel:   channel,
		Note:      note,
		Velocity:  velocity,
		Priority:  priority,
		StartedAt: tick,
		Phase:     phaseActive,
	}
}

func (a *VoiceStealAllocator) findNonFree(key noteKey) int {
	for id := range a.voices {
		voice := a.voices[id]
		if voice.Phase != phaseFree && voice.Channel == key.channel && voice.Note == key.note {
			return id
		}
	}
	return -1
}

func (a *VoiceStealAllocator) canUseVoice(id, priority int) bool {
	return priority >= highPriority || id >= a.cfg.Reserved
}

func (a *VoiceStealAllocator) stealVictim(priority int) int {
	victim := -1
	for id := range a.voices {
		voice := a.voices[id]
		if voice.Phase == phaseFree || !a.canUseVoice(id, priority) {
			continue
		}
		if victim < 0 || lowerPriorityVictim(voice, a.voices[victim]) {
			victim = id
		}
	}
	return victim
}

func lowerPriorityVictim(candidate, current VoiceState) bool {
	if candidate.Priority != current.Priority {
		return candidate.Priority < current.Priority
	}
	if candidate.StartedAt != current.StartedAt {
		return candidate.StartedAt < current.StartedAt
	}
	return candidate.ID < current.ID
}

func (a *VoiceStealAllocator) occupiedVoices() int {
	occupied := 0
	for id := range a.voices {
		if a.voices[id].Phase != phaseFree {
			occupied++
		}
	}
	return occupied
}

func (a *VoiceStealAllocator) shrinkVoices(n int) {
	if !a.hasOccupiedBeyond(n) {
		shrunk := make([]VoiceState, n)
		copy(shrunk, a.voices[:n])
		a.voices = shrunk
		return
	}

	shrunk := makeFreeVoices(n)
	next := 0
	for oldID := range a.voices {
		voice := a.voices[oldID]
		if voice.Phase == phaseFree {
			continue
		}
		voice.ID = next
		shrunk[next] = voice
		next++
	}
	a.voices = shrunk
}

func (a *VoiceStealAllocator) hasOccupiedBeyond(n int) bool {
	for id := n; id < len(a.voices); id++ {
		if a.voices[id].Phase != phaseFree {
			return true
		}
	}
	return false
}

func (a *VoiceStealAllocator) advanceClock(tick int64) {
	if tick > a.lastTick {
		a.lastTick = tick
	}
}

func addReleaseTicks(tick, releaseTicks int64) int64 {
	if releaseTicks <= 0 {
		return tick
	}
	if tick > maxInt64-releaseTicks {
		return maxInt64
	}
	return tick + releaseTicks
}

func validConfig(cfg Config) bool {
	return cfg.Polyphony >= 1 && cfg.Polyphony <= maxPolyphony &&
		cfg.Reserved >= 0 && cfg.Reserved <= cfg.Polyphony &&
		cfg.ReleaseTicks >= 0
}

func validRestoredVoice(voice VoiceState) bool {
	switch voice.Phase {
	case phaseFree:
		return true
	case phaseActive, phaseRelease:
		return validChannel(voice.Channel) && validNote(voice.Note) &&
			validVelocity(voice.Velocity) && validPriority(voice.Priority)
	default:
		return false
	}
}

func validChannel(channel int) bool {
	return channel >= 0 && channel <= 15
}

func validNote(note int) bool {
	return note >= 0 && note <= 127
}

func validVelocity(velocity int) bool {
	return velocity >= 1 && velocity <= 127
}

func validPriority(priority int) bool {
	return priority >= 0 && priority <= 100
}
