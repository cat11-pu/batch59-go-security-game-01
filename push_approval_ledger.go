package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the push approval ledger.
var (
	ErrInvalidRequest    = errors.New("invalid push approval request")
	ErrInvalidConfig     = errors.New("invalid push approval config")
	ErrDeviceEnrolled    = errors.New("device already enrolled")
	ErrDeviceNotFound    = errors.New("device not found")
	ErrDeviceRevoked     = errors.New("device revoked")
	ErrDeviceCompromised = errors.New("device marked compromised")
	ErrDeviceQuota       = errors.New("device quota exceeded")
	ErrChallengeNotFound = errors.New("challenge not found")
	ErrChallengeClosed   = errors.New("challenge already closed")
	ErrChallengeExpired  = errors.New("challenge expired")
	ErrMatchCodeMismatch = errors.New("match code mismatch")
	ErrAttemptsExhausted = errors.New("match attempt budget exhausted")
	ErrBadSnapshot       = errors.New("malformed push approval snapshot")
)

// Challenge and device states.
const (
	ChallengePending    = "pending"
	ChallengeLocked     = "locked"
	ChallengeApproved   = "approved"
	ChallengeDenied     = "denied"
	ChallengeExpired    = "expired"
	ChallengeSuperseded = "superseded"
	ChallengeRevoked    = "revoked"

	DeviceActive      = "active"
	DeviceRevoked     = "revoked"
	DeviceCompromised = "compromised"
)

// ApprovalConfig carries the per-account device cap, challenge lifetime and
// match attempt budget.
type ApprovalConfig struct {
	MaxDevicesPerAccount int
	ChallengeTTL         time.Duration
	MaxMatchAttempts     int
}

// DeviceEnrollment is the receipt of one device enrollment.
type DeviceEnrollment struct {
	AccountID  string
	DeviceID   string
	Generation int
	State      string
}

// PushChallenge is one issued login approval challenge.
type PushChallenge struct {
	ChallengeID string
	AccountID   string
	DeviceID    string
	MatchCode   string
	IssuedAt    time.Time
	ExpiresAt   time.Time
}

// ChallengeStatus is the queryable state of one challenge.
type ChallengeStatus struct {
	ChallengeID  string
	AccountID    string
	DeviceID     string
	State        string
	AttemptsUsed int
	AttemptsLeft int
	IssuedAt     time.Time
	ExpiresAt    time.Time
}

// ApprovalResult describes the terminal outcome of one approve or deny call.
type ApprovalResult struct {
	ChallengeID string
	AccountID   string
	DeviceID    string
	State       string
}

// DeviceStatus is the queryable state of one enrolled device.
type DeviceStatus struct {
	AccountID   string
	DeviceID    string
	Generation  int
	State       string
	ChallengeID string
}

// PushApprovalLedger owns device enrollments and login approval challenges.
type PushApprovalLedger struct {
	cfg ApprovalConfig
	now time.Time
	mu  sync.Mutex
}

// NewPushApprovalLedger builds an empty ledger with the given limits.
func NewPushApprovalLedger(cfg ApprovalConfig) *PushApprovalLedger {
	return &PushApprovalLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *PushApprovalLedger) Config() ApprovalConfig {
	return l.cfg
}

// SetNow moves the module clock used for challenge expiry decisions.
func (l *PushApprovalLedger) SetNow(now time.Time) {
	l.now = now
}

// EnrollDevice enrolls a device for one account and returns its generation.
func (l *PushApprovalLedger) EnrollDevice(accountID, deviceID string) (DeviceEnrollment, error) {
	return DeviceEnrollment{}, errNotImplemented
}

// RevokeDevice revokes an active device and reports closed challenges.
func (l *PushApprovalLedger) RevokeDevice(accountID, deviceID string) (int, error) {
	return 0, errNotImplemented
}

// ClearCompromise moves a compromised device back to revoked.
func (l *PushApprovalLedger) ClearCompromise(accountID, deviceID string) error {
	return errNotImplemented
}

// Challenge issues a new login approval challenge for an active device.
func (l *PushApprovalLedger) Challenge(accountID, deviceID string) (PushChallenge, error) {
	return PushChallenge{}, errNotImplemented
}

// Approve accepts a pending challenge when the match code is correct.
func (l *PushApprovalLedger) Approve(challengeID, matchCode string) (ApprovalResult, error) {
	return ApprovalResult{}, errNotImplemented
}

// Deny rejects a pending challenge and optionally reports the device.
func (l *PushApprovalLedger) Deny(challengeID string, reportFraud bool) (ApprovalResult, error) {
	return ApprovalResult{}, errNotImplemented
}

// Status returns one challenge by identifier.
func (l *PushApprovalLedger) Status(challengeID string) (ChallengeStatus, bool) {
	return ChallengeStatus{}, false
}

// ActiveChallenge returns the newest unclosed challenge of one account.
func (l *PushApprovalLedger) ActiveChallenge(accountID string) (ChallengeStatus, bool) {
	return ChallengeStatus{}, false
}

// DeviceState returns the enrollment state of one device.
func (l *PushApprovalLedger) DeviceState(accountID, deviceID string) (DeviceStatus, bool) {
	return DeviceStatus{}, false
}

// SweepExpired expires due challenges and reports how many were swept.
func (l *PushApprovalLedger) SweepExpired() int {
	return 0
}

// Snapshot exports devices, challenges and sequence state.
func (l *PushApprovalLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *PushApprovalLedger) Restore(data []byte) error {
	return errNotImplemented
}
