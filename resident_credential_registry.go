package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the resident credential registry.
var (
	ErrInvalidConfig      = errors.New("invalid registry config")
	ErrInvalidRequest     = errors.New("invalid request")
	ErrCredentialExists   = errors.New("credential already exists")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrCredentialMismatch = errors.New("credential binding mismatch")
	ErrSlotBudget         = errors.New("resident slot budget exhausted")
	ErrExcluded           = errors.New("credential id excluded")
	ErrUVRequired         = errors.New("user verification required")
	ErrRequestConflict    = errors.New("request id reused for different payload")
	ErrBadSnapshot        = errors.New("malformed registry snapshot")
)

// Config carries the hard limits of one registry.
type Config struct {
	MaxResidentSlots int
	RequireUV        bool
}

// Credential is one resident credential record.
type Credential struct {
	ID              string
	AuthenticatorID string
	RPID            string
	UserHandle      string
	UserVerified    bool
	Generation      uint64
	UseCount        int
}

// RegisterRequest asks to store one resident credential.
type RegisterRequest struct {
	RequestID       string
	AuthenticatorID string
	RPID            string
	UserHandle      string
	CredentialID    string
	UserVerified    bool
}

// RegisterResult is the verdict of one registration.
type RegisterResult struct {
	Credential Credential
	Replaced   bool
	Duplicate  bool
	SlotsUsed  int
}

// AssertionRequest asks to authenticate with a resident credential.
type AssertionRequest struct {
	RequestID    string
	CredentialID string
	RPID         string
	UserHandle   string
	UserVerified bool
}

// AssertionResult is the verdict of one assertion.
type AssertionResult struct {
	Credential Credential
	Duplicate  bool
	UseCount   int
}

// RegistryStats summarizes the registry.
type RegistryStats struct {
	Authenticators int
	Credentials    int
	Registrations  int
	Replacements   int
	Assertions     int
	Denials        int
	Exclusions     int
}

// ResidentCredentialRegistry owns per-authenticator resident slots.
type ResidentCredentialRegistry struct {
	mu  sync.Mutex
	cfg Config
}

// NewResidentCredentialRegistry creates an empty registry.
func NewResidentCredentialRegistry(cfg Config) *ResidentCredentialRegistry {
	return &ResidentCredentialRegistry{cfg: cfg}
}

// Config returns the configured limits.
func (r *ResidentCredentialRegistry) Config() Config {
	return r.cfg
}

// Register stores or replaces one resident credential.
func (r *ResidentCredentialRegistry) Register(req RegisterRequest) (RegisterResult, error) {
	return RegisterResult{}, errNotImplemented
}

// Authenticate checks one assertion against a resident credential.
func (r *ResidentCredentialRegistry) Authenticate(req AssertionRequest) (AssertionResult, error) {
	return AssertionResult{}, errNotImplemented
}

// Remove deletes every credential of one user handle for one relying party.
func (r *ResidentCredentialRegistry) Remove(rpID, userHandle string) error {
	return errNotImplemented
}

// Revoke deletes one credential by id.
func (r *ResidentCredentialRegistry) Revoke(credentialID string) error {
	return errNotImplemented
}

// AddExclusion blocks one credential id from future registration.
func (r *ResidentCredentialRegistry) AddExclusion(credentialID string) error {
	return errNotImplemented
}

// RemoveExclusion lifts one credential id exclusion.
func (r *ResidentCredentialRegistry) RemoveExclusion(credentialID string) error {
	return errNotImplemented
}

// Excluded reports whether a credential id is excluded.
func (r *ResidentCredentialRegistry) Excluded(credentialID string) bool {
	return false
}

// Discoverable returns the active credentials of one relying party.
func (r *ResidentCredentialRegistry) Discoverable(rpID string) []Credential {
	return nil
}

// SlotsUsed returns the resident slots used by one authenticator.
func (r *ResidentCredentialRegistry) SlotsUsed(authenticatorID string) int {
	return 0
}

// Lookup returns one credential by id.
func (r *ResidentCredentialRegistry) Lookup(credentialID string) (Credential, bool) {
	return Credential{}, false
}

// Stats returns registry counters.
func (r *ResidentCredentialRegistry) Stats() RegistryStats {
	return RegistryStats{}
}

// Snapshot serializes the whole registry.
func (r *ResidentCredentialRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (r *ResidentCredentialRegistry) Restore(data []byte) error {
	return errNotImplemented
}
