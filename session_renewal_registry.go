package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the session renewal registry.
var (
	ErrInvalidPolicy  = errors.New("invalid renewal policy")
	ErrInvalidRequest = errors.New("invalid renewal request")
	ErrSessionExists  = errors.New("session already exists")
	ErrUnknownSession = errors.New("unknown session")
	ErrSessionClosed  = errors.New("session closed")
	ErrSessionExpired = errors.New("session expired")
	ErrRenewalBudget  = errors.New("renewal budget exhausted")
	ErrBadSnapshot    = errors.New("malformed renewal snapshot")
)

// RenewalPolicy carries the idle window, the absolute lifetime and the
// number of renewals a session may consume.
type RenewalPolicy struct {
	IdleSeconds     int64
	AbsoluteSeconds int64
	MaxRenewals     int
}

// SessionView is the queryable summary of one session.
type SessionView struct {
	SessionID        string
	Subject          string
	OpenedAt         int64
	IdleDeadline     int64
	AbsoluteDeadline int64
	RenewalsLeft     int
	Closed           bool
	CloseReason      string
}

// RenewalStats aggregates session counts and renewal outcomes.
type RenewalStats struct {
	Active          int
	ExpiredIdle     int
	ExpiredAbsolute int
	Closed          int
	Renewals        int
}

// SessionRenewalRegistry owns sessions bounded by idle, absolute and
// renewal-count limits.
type SessionRenewalRegistry struct {
	policy RenewalPolicy
}

// NewSessionRenewalRegistry builds an empty registry with the given policy.
func NewSessionRenewalRegistry(policy RenewalPolicy) (*SessionRenewalRegistry, error) {
	return &SessionRenewalRegistry{policy: policy}, nil
}

// Policy returns the policy the registry was built with.
func (r *SessionRenewalRegistry) Policy() RenewalPolicy {
	return r.policy
}

// Open registers a new session starting at the logical second now.
func (r *SessionRenewalRegistry) Open(sessionID, subject string, now int64) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Renew settles one renewal request identified by requestID.
func (r *SessionRenewalRegistry) Renew(sessionID, requestID string, now int64) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Inspect reads the current state of one session without extending it.
func (r *SessionRenewalRegistry) Inspect(sessionID string, now int64) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Close closes one session with a reason.
func (r *SessionRenewalRegistry) Close(sessionID, reason string, now int64) error {
	return errNotImplemented
}

// ListBySubject returns the usable sessions of one subject in a stable order.
func (r *SessionRenewalRegistry) ListBySubject(subject string, now int64) []SessionView {
	return nil
}

// Sweep removes expired and closed sessions and reports how many were removed.
func (r *SessionRenewalRegistry) Sweep(now int64) int {
	return 0
}

// Stats reports current session counts and renewal totals.
func (r *SessionRenewalRegistry) Stats() RenewalStats {
	return RenewalStats{}
}

// Snapshot exports every session together with request settlements.
func (r *SessionRenewalRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *SessionRenewalRegistry) Restore(data []byte) error {
	return errNotImplemented
}
