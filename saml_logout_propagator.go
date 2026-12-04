package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering sessions and propagating a single logout.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrSessionExists   = errors.New("session identifier already registered")
	ErrIndexReused     = errors.New("session index already registered")
	ErrSessionBudget   = errors.New("session budget exhausted")
	ErrNoSessions      = errors.New("principal has no active session")
	ErrLogoutInFlight  = errors.New("principal already has an open logout transaction")
	ErrTargetBudget    = errors.New("logout transaction target budget exhausted")
	ErrUnknownTxn      = errors.New("unknown logout transaction")
	ErrUnknownTarget   = errors.New("service is not a target of this transaction")
	ErrInvalidReceipt  = errors.New("receipt must be success or failure")
	ErrTxnClosed       = errors.New("logout transaction is already sealed")
	ErrReceiptConflict = errors.New("target already recorded a different receipt")
	ErrTxnExpired      = errors.New("logout transaction passed its deadline")
	ErrBadSnapshot     = errors.New("malformed logout snapshot")
)

// LogoutConfig carries the logout deadline and the session and target bounds.
type LogoutConfig struct {
	LogoutTTL   time.Duration
	MaxSessions int
	MaxTargets  int
}

// Session is one authenticated session at one service provider.
type Session struct {
	SessionID    string
	Principal    string
	ServiceID    string
	SessionIndex string
	State        string
	CreatedAt    time.Time
	RevokedAt    time.Time
}

// LogoutTarget is one session the transaction must terminate.
type LogoutTarget struct {
	ServiceID string
	SessionID string
	State     string
	Receipt   string
}

// LogoutTxn is one single logout transaction over the sessions of a principal.
type LogoutTxn struct {
	TxnID     string
	Principal string
	State     string
	Outcome   string
	Targets   []LogoutTarget
	StartedAt time.Time
	Deadline  time.Time
}

// ReceiptResult reports the effect of one submitted service receipt.
type ReceiptResult struct {
	TxnID     string
	ServiceID string
	Duplicate bool
	Remaining int
	State     string
	Outcome   string
}

// LogoutStats reports session and transaction counters.
type LogoutStats struct {
	Sessions   int
	Revoked    int
	OpenTxns   int
	SealedTxns int
	Duplicates int
}

// SamlLogoutPropagator owns sessions, session indexes and logout transactions.
type SamlLogoutPropagator struct {
	cfg LogoutConfig
	now time.Time
	mu  sync.Mutex
}

// NewSamlLogoutPropagator builds an empty propagator with the given bounds.
func NewSamlLogoutPropagator(cfg LogoutConfig) *SamlLogoutPropagator {
	return &SamlLogoutPropagator{cfg: cfg}
}

// Config returns the bounds the propagator was built with.
func (p *SamlLogoutPropagator) Config() LogoutConfig {
	return p.cfg
}

// SetNow moves the module clock used for every deadline decision.
func (p *SamlLogoutPropagator) SetNow(now time.Time) {
	p.now = now
}

// RegisterSession records one active session and its session index.
func (p *SamlLogoutPropagator) RegisterSession(session Session) error {
	return errNotImplemented
}

// BeginLogout opens one transaction over the active sessions of a principal.
func (p *SamlLogoutPropagator) BeginLogout(principal string) (LogoutTxn, error) {
	return LogoutTxn{}, errNotImplemented
}

// SubmitReceipt records one service logout receipt against a target.
func (p *SamlLogoutPropagator) SubmitReceipt(txnID, serviceID, receipt string) (ReceiptResult, error) {
	return ReceiptResult{}, errNotImplemented
}

// Seal closes a transaction even when some targets have no receipt yet.
func (p *SamlLogoutPropagator) Seal(txnID string) (LogoutTxn, error) {
	return LogoutTxn{}, errNotImplemented
}

// Txn returns one transaction copy.
func (p *SamlLogoutPropagator) Txn(txnID string) (LogoutTxn, bool) {
	return LogoutTxn{}, false
}

// SessionInfo returns one session copy.
func (p *SamlLogoutPropagator) SessionInfo(sessionID string) (Session, bool) {
	return Session{}, false
}

// PrincipalSessions returns the sessions of one principal ordered by service
// and session identifier.
func (p *SamlLogoutPropagator) PrincipalSessions(principal string) []Session {
	return nil
}

// Stats returns session and transaction counters.
func (p *SamlLogoutPropagator) Stats() LogoutStats {
	return LogoutStats{}
}

// SweepExpired seals transactions whose deadline has passed.
func (p *SamlLogoutPropagator) SweepExpired() int {
	return 0
}

// Snapshot exports sessions, indexes and transactions.
func (p *SamlLogoutPropagator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole propagator state from a snapshot.
func (p *SamlLogoutPropagator) Restore(data []byte) error {
	return errNotImplemented
}
