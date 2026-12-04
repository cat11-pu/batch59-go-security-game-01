package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the push approval guard.
var (
	ErrInvalidConfig       = errors.New("invalid push config")
	ErrInvalidRequest      = errors.New("invalid push request")
	ErrDeviceExists        = errors.New("device already registered")
	ErrDeviceOwned         = errors.New("device owned by another subject")
	ErrUnknownDevice       = errors.New("unknown device")
	ErrUnknownChallenge    = errors.New("unknown challenge")
	ErrChallengeSuperseded = errors.New("challenge superseded")
	ErrChallengeNotPending = errors.New("challenge not pending")
	ErrChallengeExpired    = errors.New("challenge expired")
	ErrDeviceMismatch      = errors.New("device mismatch")
	ErrNumberMismatch      = errors.New("number mismatch")
	ErrChallengeLocked     = errors.New("challenge locked")
	ErrChallengeUsed       = errors.New("challenge already approved")
	ErrChallengeDenied     = errors.New("challenge denied")
	ErrPendingBudget       = errors.New("pending challenge budget exhausted")
	ErrUnknownGrant        = errors.New("unknown grant")
	ErrGrantUsed           = errors.New("grant already used")
	ErrGrantExpired        = errors.New("grant expired")
	ErrBadSnapshot         = errors.New("malformed push snapshot")
)

// PushConfig carries challenge, grant, attempt and pending limits.
type PushConfig struct {
	ChallengeSeconds     int64
	GrantSeconds         int64
	MaxAttempts          int
	MaxPendingPerSubject int
}

// ChallengeView is the queryable summary of one challenge.
type ChallengeView struct {
	ChallengeID  string
	Subject      string
	DeviceID     string
	State        string
	ExpiresAt    int64
	AttemptsLeft int
	RequestID    string
}

// GrantView is the queryable summary of one one-time grant.
type GrantView struct {
	GrantID     string
	Subject     string
	DeviceID    string
	ChallengeID string
	ExpiresAt   int64
	Used        bool
}

// PushStats aggregates challenge, grant and consumption counters.
type PushStats struct {
	Challenges int
	Pending    int
	Approved   int
	Denied     int
	Locked     int
	Superseded int
	Cancelled  int
	Grants     int
	Consumed   int
}

// PushApprovalGuard owns devices, challenges and one-time grants.
type PushApprovalGuard struct {
	cfg PushConfig
}

// NewPushApprovalGuard builds an empty guard with the given limits.
func NewPushApprovalGuard(cfg PushConfig) (*PushApprovalGuard, error) {
	return &PushApprovalGuard{cfg: cfg}, nil
}

// Config returns the limits the guard was built with.
func (g *PushApprovalGuard) Config() PushConfig {
	return g.cfg
}

// RegisterDevice binds one device to a subject.
func (g *PushApprovalGuard) RegisterDevice(subject, deviceID string) error {
	return errNotImplemented
}

// RevokeDevice removes one device from a subject.
func (g *PushApprovalGuard) RevokeDevice(subject, deviceID string) error {
	return errNotImplemented
}

// Start opens a new approval challenge for one device.
func (g *PushApprovalGuard) Start(subject, deviceID, requestID string, now int64) (ChallengeView, error) {
	return ChallengeView{}, errNotImplemented
}

// Number returns the two-digit number bound to one challenge.
func (g *PushApprovalGuard) Number(challengeID string) (string, error) {
	return "", errNotImplemented
}

// Approve settles one challenge with the number shown to the user.
func (g *PushApprovalGuard) Approve(challengeID, deviceID, number string, now int64) (GrantView, error) {
	return GrantView{}, errNotImplemented
}

// Deny rejects one pending challenge.
func (g *PushApprovalGuard) Deny(challengeID, deviceID string, now int64) error {
	return errNotImplemented
}

// Consume uses one grant exactly once.
func (g *PushApprovalGuard) Consume(grantID string, now int64) (GrantView, error) {
	return GrantView{}, errNotImplemented
}

// Inspect reads one challenge without changing it.
func (g *PushApprovalGuard) Inspect(challengeID string, now int64) (ChallengeView, error) {
	return ChallengeView{}, errNotImplemented
}

// Cancel cancels one pending challenge.
func (g *PushApprovalGuard) Cancel(challengeID string, now int64) error {
	return errNotImplemented
}

// Sweep removes expired challenges and grants.
func (g *PushApprovalGuard) Sweep(now int64) int {
	return 0
}

// Stats reports challenge, grant and consumption counters.
func (g *PushApprovalGuard) Stats() PushStats {
	return PushStats{}
}

// Snapshot exports devices, challenges, grants and request settlements.
func (g *PushApprovalGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *PushApprovalGuard) Restore(data []byte) error {
	return errNotImplemented
}
