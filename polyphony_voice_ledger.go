package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while admitting, preempting and releasing sound instances.
var (
	ErrInvalidRequest = errors.New("invalid voice request")
	ErrVoiceExists    = errors.New("voice identifier already active")
	ErrVoiceNotFound  = errors.New("voice not found")
	ErrVoiceInTail    = errors.New("voice is already releasing")
	ErrNoVoice        = errors.New("no lower priority voice can be preempted")
	ErrGroupBudget    = errors.New("group slot budget exhausted")
	ErrFrameOrder     = errors.New("frame must advance by exactly one")
	ErrBadSnapshot    = errors.New("malformed voice ledger snapshot")
)

// VoiceConfig carries the master voice bound, the group slot bound and the
// budget for simultaneously rendered release tails.
type VoiceConfig struct {
	MaxVoices  int
	MaxGroups  int
	TailBudget int
}

// VoiceRequest asks to start one sound instance in a group.
type VoiceRequest struct {
	VoiceID  string
	Group    string
	Priority int
	Duration int
	Tail     int
	Gain     int
}

// VoiceState is the observable state of one instance.
type VoiceState struct {
	VoiceID    string
	Group      string
	Priority   int
	Phase      string
	StartFrame uint64
	Remaining  int
	TailLeft   int
	Gain       int
}

// StartResult reports the started instance and any instances it displaced.
type StartResult struct {
	Voice   VoiceState
	Evicted []VoiceState
	Frame   uint64
}

// VoiceSlice is one rendered instance in a logical frame.
type VoiceSlice struct {
	VoiceID string
	Group   string
	Gain    int
	Phase   string
}

// TickResult lists the rendered voices and the instances fully reclaimed in
// the current frame.
type TickResult struct {
	Frame  uint64
	Slices []VoiceSlice
	Ended  []string
}

// GroupUsage reports active and tail counts for one group.
type GroupUsage struct {
	Group  string
	Limit  int
	Active int
	Tails  int
}

// VoiceStats reports cumulative counters and the current frame.
type VoiceStats struct {
	Frame     uint64
	Started   int
	Preempted int
	TailCut   int
	Finished  int
	Groups    int
}

// PolyphonyVoiceLedger owns per-frame voice admission, preemption and release
// tails.
type PolyphonyVoiceLedger struct {
	cfg VoiceConfig
	mu  sync.Mutex
}

// NewPolyphonyVoiceLedger builds an empty ledger with the given bounds.
func NewPolyphonyVoiceLedger(cfg VoiceConfig) *PolyphonyVoiceLedger {
	return &PolyphonyVoiceLedger{cfg: cfg}
}

// Config returns the bounds the ledger was built with.
func (l *PolyphonyVoiceLedger) Config() VoiceConfig {
	return l.cfg
}

// SetMasterLimit changes the total active voice bound.
func (l *PolyphonyVoiceLedger) SetMasterLimit(limit int) error {
	return errNotImplemented
}

// SetGroupLimit changes one group bound, registering the group when needed.
func (l *PolyphonyVoiceLedger) SetGroupLimit(group string, limit int) error {
	return errNotImplemented
}

// AdvanceFrame moves the ledger to the next logical frame.
func (l *PolyphonyVoiceLedger) AdvanceFrame(frame uint64) error {
	return errNotImplemented
}

// Start admits one instance, preempting a lower priority voice when needed.
func (l *PolyphonyVoiceLedger) Start(req VoiceRequest) (StartResult, error) {
	return StartResult{}, errNotImplemented
}

// Stop moves an active instance into its release tail.
func (l *PolyphonyVoiceLedger) Stop(voiceID string) error {
	return errNotImplemented
}

// Tick returns the deterministic set of voices rendered in the current frame.
func (l *PolyphonyVoiceLedger) Tick() (TickResult, error) {
	return TickResult{}, errNotImplemented
}

// Voice returns one instance copy.
func (l *PolyphonyVoiceLedger) Voice(voiceID string) (VoiceState, bool) {
	return VoiceState{}, false
}

// GroupUsage returns one group copy.
func (l *PolyphonyVoiceLedger) GroupUsage(group string) (GroupUsage, bool) {
	return GroupUsage{}, false
}

// Stats returns cumulative counters and the current frame.
func (l *PolyphonyVoiceLedger) Stats() VoiceStats {
	return VoiceStats{}
}

// Snapshot exports frame, limits, groups, instances and counters.
func (l *PolyphonyVoiceLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *PolyphonyVoiceLedger) Restore(data []byte) error {
	return errNotImplemented
}
