package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// LeaseMode is the access mode granted by one file lease.
type LeaseMode string

// Supported lease modes.
const (
	LeaseRead  LeaseMode = "read"
	LeaseWrite LeaseMode = "write"
)

// Lease states.
const (
	LeaseActive   = "active"
	LeaseBreaking = "breaking"
	LeaseRevoked  = "revoked"
	LeaseExpired  = "expired"
)

// Sentinel errors reported by the file lease arbiter.
var (
	ErrInvalidConfig = errors.New("invalid lease configuration")
	ErrInvalidFile   = errors.New("invalid leased file")
	ErrFileExists    = errors.New("leased file already registered")
	ErrFileLimit     = errors.New("leased file budget reached")
	ErrUnknownFile   = errors.New("leased file not registered")
	ErrInvalidLease  = errors.New("invalid lease request")
	ErrLeaseBusy     = errors.New("file already has a live lease")
	ErrLeaseLimit    = errors.New("lease budget reached")
	ErrUnknownLease  = errors.New("lease not found or no longer live")
	ErrLeaseExpired  = errors.New("lease already expired")
	ErrNotBreaking   = errors.New("lease is not waiting for a break response")
	ErrInvalidAction = errors.New("invalid break response action")
	ErrBreakExpired  = errors.New("break grace period already elapsed")
	ErrBadSnapshot   = errors.New("malformed lease snapshot")
)

// LeaseRecord is one file lease and its break state.
type LeaseRecord struct {
	ID            string
	FileID        string
	Holder        string
	Mode          LeaseMode
	ExpiresAt     uint64
	State         string
	BreakHolder   string
	BreakWrite    bool
	BreakDeadline uint64
}

// AccessOutcome is the deterministic verdict of one access request.
type AccessOutcome struct {
	Granted       bool
	LeaseID       string
	BreakDeadline uint64
	Reason        string
}

// LeaseConfig carries the hard limits of one arbiter.
type LeaseConfig struct {
	MaxFiles  int
	MaxLeases int
	Grace     uint64
}

// FileLeaseStats reports arbiter counters.
type FileLeaseStats struct {
	Files    int
	Active   int
	Breaking int
	Revoked  int
	Expired  int
	Grants   int
	Breaks   int
	Forced   int
}

// FileLeaseArbiter owns leased files and the break protocol that makes
// conflicting access wait for a bounded grace period.
type FileLeaseArbiter struct {
	cfg LeaseConfig
	mu  sync.Mutex
}

// NewFileLeaseArbiter validates cfg and returns an empty arbiter.
func NewFileLeaseArbiter(cfg LeaseConfig) (*FileLeaseArbiter, error) {
	return nil, errNotImplemented
}

// Config returns the limits the arbiter was built with.
func (a *FileLeaseArbiter) Config() LeaseConfig {
	return LeaseConfig{}
}

// RegisterFile registers one file that can be leased.
func (a *FileLeaseArbiter) RegisterFile(id string) error {
	return errNotImplemented
}

// Acquire takes the single live lease of one file.
func (a *FileLeaseArbiter) Acquire(fileID, holder string, mode LeaseMode, tick, ttl uint64) (LeaseRecord, error) {
	return LeaseRecord{}, errNotImplemented
}

// Renew extends one live lease without changing its break deadline.
func (a *FileLeaseArbiter) Renew(leaseID string, tick, ttl uint64) error {
	return errNotImplemented
}

// Release yields one live lease immediately.
func (a *FileLeaseArbiter) Release(leaseID string) error {
	return errNotImplemented
}

// RequestAccess asks whether one holder may access a file and starts the
// break protocol when a conflicting lease exists.
func (a *FileLeaseArbiter) RequestAccess(fileID, holder string, write bool, tick uint64) (AccessOutcome, error) {
	return AccessOutcome{}, errNotImplemented
}

// Respond answers a pending break with either release or downgrade.
func (a *FileLeaseArbiter) Respond(leaseID, action string, tick uint64) error {
	return errNotImplemented
}

// Tick advances logical time, expiring leases and forcing overdue breaks.
func (a *FileLeaseArbiter) Tick(tick uint64) int {
	return 0
}

// Lease returns one lease by id.
func (a *FileLeaseArbiter) Lease(id string) (LeaseRecord, bool) {
	return LeaseRecord{}, false
}

// Snapshot exports the complete arbiter state.
func (a *FileLeaseArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the complete arbiter state from a snapshot.
func (a *FileLeaseArbiter) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports arbiter counters.
func (a *FileLeaseArbiter) Stats() FileLeaseStats {
	return FileLeaseStats{}
}
