package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the alias planner.
var (
	ErrInvalidConfig     = errors.New("invalid planner config")
	ErrFrameOrder        = errors.New("frame order violation")
	ErrInvalidPass       = errors.New("invalid pass id")
	ErrInvalidAttachment = errors.New("invalid attachment")
	ErrPassExists        = errors.New("pass already declared")
	ErrAttachmentExists  = errors.New("attachment already declared")
	ErrPassNotFound      = errors.New("pass not found")
	ErrPassRange         = errors.New("attachment pass range reversed")
	ErrSlotBytes         = errors.New("attachment exceeds per-slot bytes")
	ErrFrameSealed       = errors.New("frame already built")
	ErrSlotBudget        = errors.New("slot budget exhausted")
	ErrBadSnapshot       = errors.New("malformed planner snapshot")
)

// Config carries the hard limits of one planner.
type Config struct {
	MaxSlots        int
	MaxBytesPerSlot int
}

// PlanSummary describes one successful build.
type PlanSummary struct {
	Frame       uint64
	Attachments int
	SlotsUsed   int
	Aliased     int
	PeakBytes   int
}

// SlotAssignment is the placement of one transient attachment.
type SlotAssignment struct {
	AttachmentID string
	Slot         int
	Bytes        int
	FirstOrder   int
	LastOrder    int
}

// SlotView is one used alias slot.
type SlotView struct {
	Index       int
	Attachments []string
	PeakBytes   int
}

// PlannerStats summarizes declarations and builds.
type PlannerStats struct {
	Frames      uint64
	Builds      int
	Failures    int
	Attachments int
	Aliased     int
}

// TransientAliasPlanner assigns transient attachments to alias slots.
type TransientAliasPlanner struct {
	mu  sync.Mutex
	cfg Config
}

// NewTransientAliasPlanner creates an empty planner.
func NewTransientAliasPlanner(cfg Config) *TransientAliasPlanner {
	return &TransientAliasPlanner{cfg: cfg}
}

// Config returns the configured limits.
func (p *TransientAliasPlanner) Config() Config {
	return p.cfg
}

// BeginFrame starts a later logical frame.
func (p *TransientAliasPlanner) BeginFrame(frame uint64) error {
	return errNotImplemented
}

// Frame returns the current logical frame.
func (p *TransientAliasPlanner) Frame() uint64 {
	return 0
}

// DeclarePass adds one render pass to the frame.
func (p *TransientAliasPlanner) DeclarePass(passID string, order int) error {
	return errNotImplemented
}

// DeclareAttachment adds one transient attachment with its pass range.
func (p *TransientAliasPlanner) DeclareAttachment(attID string, bytes int, firstPass, lastPass string) error {
	return errNotImplemented
}

// Build computes the deterministic alias plan.
func (p *TransientAliasPlanner) Build() (PlanSummary, error) {
	return PlanSummary{}, errNotImplemented
}

// Assignment returns the placement of one attachment.
func (p *TransientAliasPlanner) Assignment(attID string) (SlotAssignment, bool) {
	return SlotAssignment{}, false
}

// Aliases returns attachments sharing one slot.
func (p *TransientAliasPlanner) Aliases(slot int) []string {
	return nil
}

// Slots returns the used slots in ascending order.
func (p *TransientAliasPlanner) Slots() []SlotView {
	return nil
}

// Stats returns planner counters.
func (p *TransientAliasPlanner) Stats() PlannerStats {
	return PlannerStats{}
}

// Snapshot serializes the whole planner.
func (p *TransientAliasPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner from a snapshot.
func (p *TransientAliasPlanner) Restore(data []byte) error {
	return errNotImplemented
}
