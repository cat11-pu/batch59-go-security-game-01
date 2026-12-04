package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the transient target pool.
var (
	ErrFrameActive      = errors.New("frame already active")
	ErrNoActiveFrame    = errors.New("no active frame")
	ErrFrameOrder       = errors.New("frame number is not increasing")
	ErrInvalidPass      = errors.New("invalid pass declaration")
	ErrDuplicatePass    = errors.New("pass already declared")
	ErrDuplicateTarget  = errors.New("target already declared")
	ErrUnknownTarget    = errors.New("unknown target")
	ErrInvalidSpec      = errors.New("invalid target spec")
	ErrBudgetExceeded   = errors.New("frame byte budget exceeded")
	ErrPlanAlreadyBuilt = errors.New("frame plan already built")
	ErrPlanMissing      = errors.New("frame plan missing")
	ErrLeaseExists      = errors.New("target lease already held")
	ErrStaleLease       = errors.New("stale target lease")
	ErrOutstandingLease = errors.New("outstanding target leases")
	ErrBadSnapshot      = errors.New("malformed pool snapshot")
)

// TargetSpec describes one transient render target.
type TargetSpec struct {
	Label   string
	Bytes   int
	Format  string
	Samples int
}

// TargetPlacement is one target placed into a physical slot.
type TargetPlacement struct {
	Pass    string
	Label   string
	Slot    int
	Bytes   int
	Format  string
	Samples int
	Reused  bool
}

// FramePlan is the deterministic placement result of one frame.
type FramePlan struct {
	Frame      uint64
	Placements []TargetPlacement
	PeakBytes  int
	Reused     int
}

// TargetLease is one outstanding use of a placed target.
type TargetLease struct {
	ID         uint64
	Pass       string
	Label      string
	Slot       int
	Generation uint64
}

// PoolStats summarises the pool counters.
type PoolStats struct {
	FramesCompleted uint64
	PeakBytes       int
	AllocatedBytes  int
	SlotCount       int
	ReuseCount      uint64
	PlanFailures    uint64
}

// TransientTargetPool owns physical target slots and the frame-ordered
// placement plan of one renderer.
type TransientTargetPool struct {
	budget int
	mu     sync.Mutex
}

// NewTransientTargetPool builds an empty pool with the given byte budget.
func NewTransientTargetPool(budgetBytes int) *TransientTargetPool {
	return &TransientTargetPool{budget: budgetBytes}
}

// BudgetBytes returns the byte budget the pool was built with.
func (p *TransientTargetPool) BudgetBytes() int {
	return p.budget
}

// BeginFrame opens one frame with a strictly increasing frame number.
func (p *TransientTargetPool) BeginFrame(frame uint64) error {
	return errNotImplemented
}

// DeclarePass appends one pass with its written targets and read labels.
func (p *TransientTargetPool) DeclarePass(name string, writes []TargetSpec, reads []string) error {
	return errNotImplemented
}

// PlanFrame computes the deterministic slot placement of the active frame.
func (p *TransientTargetPool) PlanFrame() (FramePlan, error) {
	return FramePlan{}, errNotImplemented
}

// Acquire returns one lease for a placed target of a declared pass.
func (p *TransientTargetPool) Acquire(passName, label string) (TargetLease, error) {
	return TargetLease{}, errNotImplemented
}

// Release releases one outstanding target lease.
func (p *TransientTargetPool) Release(lease TargetLease) error {
	return errNotImplemented
}

// EndFrame closes the active frame after every lease is released.
func (p *TransientTargetPool) EndFrame() error {
	return errNotImplemented
}

// AbortFrame closes the active frame without completing it.
func (p *TransientTargetPool) AbortFrame() error {
	return errNotImplemented
}

// Snapshot exports the slot table, last frame and counters between frames.
func (p *TransientTargetPool) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pool state from a snapshot.
func (p *TransientTargetPool) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current pool counters.
func (p *TransientTargetPool) Stats() PoolStats {
	return PoolStats{}
}
