package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the identity link book.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidConfig     = errors.New("invalid config")
	ErrAccountExists     = errors.New("account already exists")
	ErrUnknownAccount    = errors.New("unknown account")
	ErrIdentityTaken     = errors.New("identity already taken")
	ErrPendingLimit      = errors.New("pending link limit reached")
	ErrLinkLimit         = errors.New("link limit reached")
	ErrUnknownPending    = errors.New("unknown pending link")
	ErrPendingExpired    = errors.New("pending link expired")
	ErrProofMismatch     = errors.New("proof mismatch")
	ErrAttemptsExhausted = errors.New("verification attempts exhausted")
	ErrLinkNotFound      = errors.New("link not found")
	ErrLastLink          = errors.New("last link protected")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// LinkConfig carries the per-account limits and pending lifetime.
type LinkConfig struct {
	MaxLinksPerAccount   int
	MaxPendingPerAccount int
	PendingTTL           time.Duration
	MaxVerifyAttempts    int
}

// AccountInfo is the account view returned by AccountInfo.
type AccountInfo struct {
	AccountID          string
	HasLocalCredential bool
	ActiveLinks        int
	PendingLinks       int
}

// LinkedIdentity is one activated external identity.
type LinkedIdentity struct {
	Issuer  string
	Subject string
}

// PendingLink is one unconfirmed link request.
type PendingLink struct {
	PendingID    string
	AccountID    string
	Issuer       string
	Subject      string
	ExpiresAt    time.Time
	AttemptsLeft int
}

// LinkStats aggregates the book contents.
type LinkStats struct {
	Accounts     int
	ActiveLinks  int
	PendingLinks int
	Completed    int
	Unlinked     int
}

// IdentityLinkBook owns account records, activated links and pending links.
type IdentityLinkBook struct {
	cfg LinkConfig
	now time.Time
	mu  sync.Mutex
}

// NewIdentityLinkBook builds an empty book with the given limits.
func NewIdentityLinkBook(cfg LinkConfig) *IdentityLinkBook {
	return &IdentityLinkBook{cfg: cfg}
}

// Config returns the limits the book was built with.
func (b *IdentityLinkBook) Config() LinkConfig {
	return b.cfg
}

// SetNow moves the injected clock used for pending expiry.
func (b *IdentityLinkBook) SetNow(now time.Time) {
	b.now = now
}

// RegisterAccount creates one local account record.
func (b *IdentityLinkBook) RegisterAccount(accountID string, hasLocalCredential bool) error {
	return errNotImplemented
}

// AccountInfo returns one account view.
func (b *IdentityLinkBook) AccountInfo(accountID string) (AccountInfo, bool) {
	return AccountInfo{}, false
}

// BeginLink opens a pending link for one external identity.
func (b *IdentityLinkBook) BeginLink(accountID, issuer, subject, proof string) (PendingLink, error) {
	return PendingLink{}, errNotImplemented
}

// CompleteLink activates a pending link with the confirmation proof.
func (b *IdentityLinkBook) CompleteLink(pendingID, proof string) (LinkedIdentity, error) {
	return LinkedIdentity{}, errNotImplemented
}

// CancelLink cancels one pending link and frees its identity.
func (b *IdentityLinkBook) CancelLink(pendingID string) error {
	return errNotImplemented
}

// Unlink removes one activated identity from an account.
func (b *IdentityLinkBook) Unlink(accountID, issuer, subject string) error {
	return errNotImplemented
}

// Resolve maps an activated external identity to its account.
func (b *IdentityLinkBook) Resolve(issuer, subject string) (string, bool) {
	return "", false
}

// Links lists the activated identities of one account.
func (b *IdentityLinkBook) Links(accountID string) []LinkedIdentity {
	return nil
}

// SweepExpired removes every pending link whose expiry has passed.
func (b *IdentityLinkBook) SweepExpired() int {
	return 0
}

// Stats counts the current book contents.
func (b *IdentityLinkBook) Stats() LinkStats {
	return LinkStats{}
}

// Snapshot exports accounts, links and pending links.
func (b *IdentityLinkBook) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole book state from a snapshot.
func (b *IdentityLinkBook) Restore(data []byte) error {
	return errNotImplemented
}
