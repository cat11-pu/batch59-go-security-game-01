package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the keyframe planner.
var (
	ErrInvalidConfig  = errors.New("invalid gop configuration")
	ErrFrameOrder     = errors.New("logical frame order violated")
	ErrInvalidRequest = errors.New("invalid keyframe request")
	ErrRequestExists  = errors.New("keyframe request already pending with different content")
	ErrRequestDone    = errors.New("keyframe request already completed")
	ErrUnknownRequest = errors.New("keyframe request not pending")
	ErrRequestLimit   = errors.New("pending keyframe request budget reached")
	ErrBadSnapshot    = errors.New("malformed gop planner snapshot")
)

// GopConfig carries the hard limits of one planner.
type GopConfig struct {
	MinInterval  int
	MaxInterval  int
	MaxPending   int
	Window       int
	ForcedBudget int
}

// KeyframeRequest asks for an early keyframe at or after AtFrame.
type KeyframeRequest struct {
	ID       string
	AtFrame  uint64
	ExpireAt uint64
	Reason   string
}

// FrameDecision is the deterministic verdict for one logical frame.
type FrameDecision struct {
	Frame    uint64
	Keyframe bool
	Forced   bool
	Reason   string
}

// GopStats reports planner counters.
type GopStats struct {
	Frames    uint64
	Keyframes int
	Forced    int
	Deferred  int
	Dropped   int
	Pending   int
}

// GopKeyframePlanner schedules keyframes over strictly increasing logical
// frames under an interval window, a pending-request budget and an early
// keyframe budget.
type GopKeyframePlanner struct {
	cfg GopConfig
	mu  sync.Mutex
}

// NewGopKeyframePlanner validates cfg and returns an empty planner.
func NewGopKeyframePlanner(cfg GopConfig) (*GopKeyframePlanner, error) {
	return nil, errNotImplemented
}

// Config returns the limits the planner was built with.
func (p *GopKeyframePlanner) Config() GopConfig {
	return GopConfig{}
}

// RequestKeyframe registers one early keyframe request.
func (p *GopKeyframePlanner) RequestKeyframe(req KeyframeRequest) error {
	return errNotImplemented
}

// CancelRequest removes one still pending keyframe request.
func (p *GopKeyframePlanner) CancelRequest(id string) error {
	return errNotImplemented
}

// Pending returns pending requests ordered by AtFrame then ID.
func (p *GopKeyframePlanner) Pending() []KeyframeRequest {
	return nil
}

// Advance moves the planner to the next logical frame and decides whether it
// is a keyframe.
func (p *GopKeyframePlanner) Advance(frame uint64) (FrameDecision, error) {
	return FrameDecision{}, errNotImplemented
}

// LastDecision returns the decision of the most recently advanced frame.
func (p *GopKeyframePlanner) LastDecision() (FrameDecision, bool) {
	return FrameDecision{}, false
}

// Snapshot exports the complete planner state.
func (p *GopKeyframePlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the complete planner state from a snapshot.
func (p *GopKeyframePlanner) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports planner counters.
func (p *GopKeyframePlanner) Stats() GopStats {
	return GopStats{}
}
