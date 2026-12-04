package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the decal compositor.
var (
	ErrBadConfig     = errors.New("invalid decal config")
	ErrBadDecal      = errors.New("invalid decal")
	ErrDecalExists   = errors.New("decal already registered")
	ErrDecalNotFound = errors.New("decal not found")
	ErrReceiverFull  = errors.New("receiver decal budget exceeded")
	ErrTotalBudget   = errors.New("total decal budget exceeded")
	ErrFrameOrder    = errors.New("frame id is not increasing")
	ErrBadSnapshot   = errors.New("malformed decal snapshot")
)

// DecalConfig carries the receiver and total decal budgets.
type DecalConfig struct {
	MaxDecalsPerReceiver int
	MaxDecalsTotal       int
	DefaultLifeFrames    int
}

// DecalSpec is one decal projection submitted for registration.
type DecalSpec struct {
	DecalID    string
	ReceiverID string
	Priority   int
	Projection [4]float64
	LifeFrames int
}

// DecalInfo is the retained state of one decal.
type DecalInfo struct {
	DecalID         string
	ReceiverID      string
	Priority        int
	Projection      [4]float64
	Sequence        uint64
	ExpiresAtFrame  uint64
	RemainingFrames int
}

// ReceiverLayers is the ordered decal stack of one receiving surface.
type ReceiverLayers struct {
	ReceiverID string
	Decals     []DecalInfo
}

// AdvanceResult reports one frame advance.
type AdvanceResult struct {
	Frame   uint64
	Frames  int
	Expired int
	Active  int
}

// DecalStats reports cumulative counters.
type DecalStats struct {
	FramesAdvanced uint64
	Registrations  int
	Rejections     int
	Evictions      int
	Expirations    int
	Removals       int
}

// DecalCompositor owns decal stacks per receiving surface.
type DecalCompositor struct {
	cfg DecalConfig
	mu  sync.Mutex
}

// NewDecalCompositor builds an empty compositor with the given budgets.
func NewDecalCompositor(cfg DecalConfig) *DecalCompositor {
	return &DecalCompositor{cfg: cfg}
}

// Config returns the budgets the compositor was built with.
func (c *DecalCompositor) Config() DecalConfig {
	return c.cfg
}

// Register adds one decal to a receiving surface.
func (c *DecalCompositor) Register(spec DecalSpec) (DecalInfo, error) {
	return DecalInfo{}, errNotImplemented
}

// Remove drops one decal by id.
func (c *DecalCompositor) Remove(decalID string) error {
	return errNotImplemented
}

// Advance moves the compositor to a later logical frame.
func (c *DecalCompositor) Advance(frameID uint64) (AdvanceResult, error) {
	return AdvanceResult{}, errNotImplemented
}

// ReceiverLayers returns the ordered decal stack of one receiver.
func (c *DecalCompositor) ReceiverLayers(receiverID string) (ReceiverLayers, bool) {
	return ReceiverLayers{}, false
}

// DecalInfo returns one decal by id.
func (c *DecalCompositor) DecalInfo(decalID string) (DecalInfo, bool) {
	return DecalInfo{}, false
}

// DecalCount returns the number of retained decals.
func (c *DecalCompositor) DecalCount() int {
	return 0
}

// ReceiverCount returns the number of receivers that hold decals.
func (c *DecalCompositor) ReceiverCount() int {
	return 0
}

// Stats returns cumulative counters.
func (c *DecalCompositor) Stats() DecalStats {
	return DecalStats{}
}

// Snapshot exports every decal together with the logical frame.
func (c *DecalCompositor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole compositor from a snapshot.
func (c *DecalCompositor) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears every decal, the frame and the counters while keeping the config.
func (c *DecalCompositor) Reset() {
}
