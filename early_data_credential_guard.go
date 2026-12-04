package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the early data guard.
var (
	ErrInvalidConfig      = errors.New("invalid guard configuration")
	ErrInvalidCredential  = errors.New("invalid credential")
	ErrCredentialExists   = errors.New("credential already registered")
	ErrUnknownCredential  = errors.New("unknown credential")
	ErrClockSkew          = errors.New("logical clock is before issuance")
	ErrCredentialExpired  = errors.New("credential expired")
	ErrBudgetExceeded     = errors.New("early data exceeds remaining budget")
	ErrCredentialReplayed = errors.New("credential early data already accepted")
	ErrCredentialRejected = errors.New("credential rejected")
	ErrCredentialAccepted = errors.New("credential already accepted")
	ErrSnapshotVersion    = errors.New("unsupported guard snapshot version")
)

// Credential status values.
const (
	CredentialIssued   = "issued"
	CredentialAccepted = "accepted"
	CredentialRejected = "rejected"
	CredentialExpired  = "expired"
)

// CredentialInfo describes one registered credential.
type CredentialInfo struct {
	CredentialID string
	IssuedAt     int64
	ExpiresAt    int64
	ByteBudget   int
	Remaining    int
	Status       string
}

// Acceptance is the result of one successful early data acceptance.
type Acceptance struct {
	CredentialID  string
	AcceptedBytes int
	Remaining     int
	AcceptedAt    int64
}

// Status is a read-only view of one credential.
type Status struct {
	CredentialID string
	IssuedAt     int64
	ExpiresAt    int64
	Remaining    int
	State        string
	AcceptedAt   int64
}

// CredentialRecord is the serializable state of one credential.
type CredentialRecord struct {
	CredentialID string
	IssuedAt     int64
	ByteBudget   int
	UsedBytes    int
	State        string
	AcceptedAt   int64
	RejectReason string
}

// GuardSnapshot is the serializable state of the guard.
type GuardSnapshot struct {
	Version       int
	DefaultBudget int
	MaxAge        int64
	Credentials   map[string]CredentialRecord
	Stats         GuardStats
}

// GuardStats is a read-only summary of guard activity.
type GuardStats struct {
	Issued        uint64
	Accepted      uint64
	Replays       uint64
	BudgetRejects uint64
	Expired       uint64
	Rejected      uint64
}

// EarlyDataCredentialGuard owns per-credential early data admission.
type EarlyDataCredentialGuard struct {
	mu            sync.Mutex
	defaultBudget int
	maxAge        int64
	credentials   map[string]*CredentialRecord
	stats         GuardStats
}

// NewEarlyDataCredentialGuard builds an empty guard with global limits.
func NewEarlyDataCredentialGuard(defaultBudget int, maxAge int64) (*EarlyDataCredentialGuard, error) {
	return &EarlyDataCredentialGuard{
		defaultBudget: defaultBudget,
		maxAge:        maxAge,
		credentials:   make(map[string]*CredentialRecord),
	}, nil
}

// IssueCredential registers one resumption credential and its byte budget.
func (g *EarlyDataCredentialGuard) IssueCredential(credentialID string, issuedAt int64, byteBudget int) (CredentialInfo, error) {
	return CredentialInfo{}, errNotImplemented
}

// AcceptEarlyData admits early data once for one credential.
func (g *EarlyDataCredentialGuard) AcceptEarlyData(credentialID string, now int64, bytes int) (Acceptance, error) {
	return Acceptance{}, errNotImplemented
}

// RejectEarlyData marks one credential as rejected by policy.
func (g *EarlyDataCredentialGuard) RejectEarlyData(credentialID string, now int64, reason string) error {
	return errNotImplemented
}

// CredentialStatus returns one credential's state at a logical time.
func (g *EarlyDataCredentialGuard) CredentialStatus(credentialID string, now int64) (Status, bool) {
	return Status{}, false
}

// SetMaxAge changes the maximum credential age.
func (g *EarlyDataCredentialGuard) SetMaxAge(maxAge int64) error {
	return errNotImplemented
}

// SetDefaultBudget changes the budget applied to future credentials.
func (g *EarlyDataCredentialGuard) SetDefaultBudget(n int) error {
	return errNotImplemented
}

// Prune removes credential records past retention.
func (g *EarlyDataCredentialGuard) Prune(now int64) int {
	return 0
}

// Snapshot captures all credential records and limits.
func (g *EarlyDataCredentialGuard) Snapshot() (GuardSnapshot, error) {
	return GuardSnapshot{}, errNotImplemented
}

// Restore replaces all credential records and limits from a snapshot.
func (g *EarlyDataCredentialGuard) Restore(s GuardSnapshot) error {
	return errNotImplemented
}

// Stats reports guard counters.
func (g *EarlyDataCredentialGuard) Stats() GuardStats {
	return GuardStats{}
}
