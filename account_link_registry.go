package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the identity link registry.
var (
	ErrBadConfig       = errors.New("invalid link registry config")
	ErrInvalidRequest  = errors.New("invalid link request")
	ErrAccountExists   = errors.New("account already exists")
	ErrUnknownAccount  = errors.New("account not found")
	ErrIdentityBound   = errors.New("identity is bound to another account")
	ErrAlreadyLinked   = errors.New("identity is already linked to this account")
	ErrIdentityBudget  = errors.New("account identity budget exceeded")
	ErrTenantMismatch  = errors.New("identity tenant does not match the account tenant")
	ErrGrantNotFound   = errors.New("link grant not found")
	ErrGrantUsed       = errors.New("link grant was already used")
	ErrGrantExpired    = errors.New("link grant is expired")
	ErrGrantLocked     = errors.New("link grant is locked")
	ErrBadProof        = errors.New("link proof does not match")
	ErrNotLinked       = errors.New("identity is not linked to the account")
	ErrPrimaryIdentity = errors.New("primary identity cannot be unlinked")
	ErrLastIdentity    = errors.New("last identity of the account cannot be unlinked")
	ErrBadSnapshot     = errors.New("malformed link registry snapshot")
)

// AccountLinkConfig carries the identity and proof budgets.
type AccountLinkConfig struct {
	MaxIdentitiesPerAccount int
	MaxProofAttempts        int
	DefaultGrantTTL         time.Duration
}

// Identity is one external identity presented for linking.
type Identity struct {
	Provider string
	Subject  string
	TenantID string
}

// LinkGrant is one pending link authorization.
type LinkGrant struct {
	GrantID   string
	AccountID string
	Identity  Identity
	ExpiresAt time.Time
	Attempts  int
	Locked    bool
	Used      bool
}

// LinkRecord is one confirmed identity binding.
type LinkRecord struct {
	AccountID string
	Identity  Identity
	LinkedAt  time.Time
}

// AccountInfo is the public view of one local account.
type AccountInfo struct {
	AccountID  string
	TenantID   string
	Identities []Identity
	Primary    Identity
	HasPrimary bool
}

// LinkStats reports cumulative counters.
type LinkStats struct {
	Accounts      int
	Linked        int
	GrantsIssued  int
	Confirmations int
	Unlinks       int
	Sweeps        int
}

// AccountLinkRegistry owns accounts, identity bindings and pending grants.
type AccountLinkRegistry struct {
	cfg AccountLinkConfig
	mu  sync.Mutex
}

// NewAccountLinkRegistry builds an empty registry.
func NewAccountLinkRegistry(cfg AccountLinkConfig) *AccountLinkRegistry {
	return &AccountLinkRegistry{cfg: cfg}
}

// Config returns the budgets the registry was built with.
func (r *AccountLinkRegistry) Config() AccountLinkConfig {
	return r.cfg
}

// SetNow sets the logical time used for expiry decisions.
func (r *AccountLinkRegistry) SetNow(now time.Time) {
}

// CreateAccount registers one local account inside a tenant.
func (r *AccountLinkRegistry) CreateAccount(accountID, tenantID string) error {
	return errNotImplemented
}

// StartLink issues a one-time grant to bind an external identity.
func (r *AccountLinkRegistry) StartLink(accountID string, id Identity, proof string) (LinkGrant, error) {
	return LinkGrant{}, errNotImplemented
}

// ConfirmLink consumes a grant and creates the identity binding.
func (r *AccountLinkRegistry) ConfirmLink(grantID, proof string) (LinkRecord, error) {
	return LinkRecord{}, errNotImplemented
}

// LinkGrantInfo returns one grant by id.
func (r *AccountLinkRegistry) LinkGrantInfo(grantID string) (LinkGrant, bool) {
	return LinkGrant{}, false
}

// Unlink removes one identity binding from an account.
func (r *AccountLinkRegistry) Unlink(accountID string, id Identity) error {
	return errNotImplemented
}

// SetPrimary promotes one linked identity to primary.
func (r *AccountLinkRegistry) SetPrimary(accountID string, id Identity) error {
	return errNotImplemented
}

// Primary returns the primary identity of an account.
func (r *AccountLinkRegistry) Primary(accountID string) (Identity, bool) {
	return Identity{}, false
}

// AccountInfo returns the identities and primary identity of an account.
func (r *AccountLinkRegistry) AccountInfo(accountID string) (AccountInfo, bool) {
	return AccountInfo{}, false
}

// Stats returns cumulative counters.
func (r *AccountLinkRegistry) Stats() LinkStats {
	return LinkStats{}
}

// SweepExpired drops expired grants and returns how many were removed.
func (r *AccountLinkRegistry) SweepExpired() int {
	return 0
}

// Snapshot exports accounts, bindings, grants and the logical time.
func (r *AccountLinkRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (r *AccountLinkRegistry) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears every account, binding, grant and counter while keeping the config.
func (r *AccountLinkRegistry) Reset() {
}
