package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the sealed memfd warden.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidConfig    = errors.New("invalid config")
	ErrUnknownSegment   = errors.New("unknown segment")
	ErrBudgetExceeded   = errors.New("owner budget exceeded")
	ErrWritableMappings = errors.New("writable mappings present")
	ErrSealedWrite      = errors.New("segment sealed against writes")
	ErrOutOfRange       = errors.New("range outside segment")
	ErrSealedGrow       = errors.New("segment sealed against growth")
	ErrSealedShrink     = errors.New("segment sealed against shrink")
	ErrUnknownMapping   = errors.New("unknown mapping")
	ErrMapped           = errors.New("segment still mapped")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// MemfdConfig carries the per-owner and per-segment limits.
type MemfdConfig struct {
	MaxBytesPerOwner    int64
	MaxSegmentsPerOwner int
	MaxSegmentBytes     int64
}

// SealSet is the additive set of seals held by a segment.
type SealSet struct {
	Write       bool
	FutureWrite bool
	Shrink      bool
	Grow        bool
}

// Segment is the outward view of one sealed memory segment.
type Segment struct {
	ID               string
	Owner            string
	Size             int64
	Seals            SealSet
	WritableMappings int
}

// Mapping identifies one writable mapping of a segment.
type Mapping struct {
	ID        string
	SegmentID string
}

// BudgetUsage is one owner's current consumption.
type BudgetUsage struct {
	Bytes    int64
	Segments int
}

// MemfdStats aggregates the live segments and cumulative counters.
type MemfdStats struct {
	Segments         int
	Bytes            int64
	WritableMappings int
	SealAdds         int
	Released         int
}

// SealedMemfdWarden owns segments, seals and owner budgets.
type SealedMemfdWarden struct {
	cfg MemfdConfig
	mu  sync.Mutex
}

// NewSealedMemfdWarden builds an empty warden with the given limits.
func NewSealedMemfdWarden(cfg MemfdConfig) *SealedMemfdWarden {
	return &SealedMemfdWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *SealedMemfdWarden) Config() MemfdConfig {
	return w.cfg
}

// Create allocates one segment under an owner budget.
func (w *SealedMemfdWarden) Create(owner string, size int64, seals SealSet) (Segment, error) {
	return Segment{}, errNotImplemented
}

// AddSeal adds seals to one segment.
func (w *SealedMemfdWarden) AddSeal(segmentID string, seals SealSet) (Segment, error) {
	return Segment{}, errNotImplemented
}

// Write checks one direct write against the segment seals and bounds.
func (w *SealedMemfdWarden) Write(segmentID string, offset, length int64) error {
	return errNotImplemented
}

// Truncate resizes one segment subject to seals and budget.
func (w *SealedMemfdWarden) Truncate(segmentID string, size int64) error {
	return errNotImplemented
}

// MapWritable opens one writable mapping on a segment.
func (w *SealedMemfdWarden) MapWritable(segmentID string) (Mapping, error) {
	return Mapping{}, errNotImplemented
}

// UnmapWritable closes one writable mapping.
func (w *SealedMemfdWarden) UnmapWritable(segmentID, mappingID string) error {
	return errNotImplemented
}

// Release frees one segment and returns its budget.
func (w *SealedMemfdWarden) Release(segmentID string) error {
	return errNotImplemented
}

// SegmentInfo returns one segment copy.
func (w *SealedMemfdWarden) SegmentInfo(segmentID string) (Segment, bool) {
	return Segment{}, false
}

// Usage returns one owner's current consumption.
func (w *SealedMemfdWarden) Usage(owner string) BudgetUsage {
	return BudgetUsage{}
}

// Stats counts the live segments and cumulative activity.
func (w *SealedMemfdWarden) Stats() MemfdStats {
	return MemfdStats{}
}

// Snapshot exports segments, mappings and counters.
func (w *SealedMemfdWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *SealedMemfdWarden) Restore(data []byte) error {
	return errNotImplemented
}
