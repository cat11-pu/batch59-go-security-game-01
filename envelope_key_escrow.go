package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while managing tenants, key versions and envelopes.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrTenantExists      = errors.New("tenant already registered")
	ErrTenantNotFound    = errors.New("tenant not found")
	ErrVersionNotFound   = errors.New("key version not found")
	ErrVersionBudget     = errors.New("key version budget exhausted")
	ErrVersionActive     = errors.New("active key version cannot be destroyed")
	ErrVersionDestroyed  = errors.New("key version destroyed")
	ErrEnvelopeNotFound  = errors.New("envelope not found")
	ErrEnvelopeBudget    = errors.New("envelope budget exhausted")
	ErrEnvelopeDestroyed = errors.New("envelope destroyed")
	ErrRequestConflict   = errors.New("request id reused with another data key")
	ErrBadSnapshot       = errors.New("malformed escrow snapshot")
)

// KekState is the state of one key-encryption-key version.
type KekState string

// Key-encryption-key version states.
const (
	KekActive      KekState = "active"
	KekDecryptOnly KekState = "decrypt-only"
	KekDestroyed   KekState = "destroyed"
)

// EscrowConfig carries the version and live envelope bounds. Non-positive
// values mean no bound.
type EscrowConfig struct {
	MaxVersions  int
	MaxEnvelopes int
}

// KekVersion is one key-encryption-key version of a tenant.
type KekVersion struct {
	Version     int
	State       KekState
	CreatedAt   time.Time
	DestroyedAt time.Time
}

// Envelope is one data key wrapped under one key-encryption-key version.
type Envelope struct {
	EnvelopeID  string
	TenantID    string
	DekDigest   string
	KekVersion  int
	WrappedBlob string
	CreatedAt   time.Time
	RewrapCount int
	Destroyed   bool
}

// EnvelopeRequest asks for one envelope and carries the idempotency key.
type EnvelopeRequest struct {
	TenantID  string
	RequestID string
	DekDigest string
}

// EnvelopeSecret is the material returned by an allowed unwrap.
type EnvelopeSecret struct {
	EnvelopeID  string
	TenantID    string
	DekDigest   string
	KekVersion  int
	WrappedBlob string
}

// EscrowStats reports tenant, version and envelope occupancy.
type EscrowStats struct {
	Tenants            int
	Versions           int
	ActiveVersions     int
	Envelopes          int
	LiveEnvelopes      int
	DestroyedEnvelopes int
	Rewraps            int
}

// EnvelopeKeyEscrow owns tenants, key versions, envelopes and request
// idempotency records.
type EnvelopeKeyEscrow struct {
	cfg EscrowConfig
	now time.Time
	mu  sync.Mutex
}

// NewEnvelopeKeyEscrow builds an empty escrow with the given bounds.
func NewEnvelopeKeyEscrow(cfg EscrowConfig) *EnvelopeKeyEscrow {
	return &EnvelopeKeyEscrow{cfg: cfg}
}

// Config returns the limits the escrow was built with.
func (e *EnvelopeKeyEscrow) Config() EscrowConfig {
	return e.cfg
}

// SetNow moves the module clock used for creation records.
func (e *EnvelopeKeyEscrow) SetNow(now time.Time) {
	e.now = now
}

// RegisterTenant registers one tenant and creates its first active key
// version.
func (e *EnvelopeKeyEscrow) RegisterTenant(tenantID string) error {
	return errNotImplemented
}

// Rotate promotes a fresh key version to active and demotes the previous one
// to decrypt-only.
func (e *EnvelopeKeyEscrow) Rotate(tenantID string) (KekVersion, error) {
	return KekVersion{}, errNotImplemented
}

// Versions returns every key version of one tenant in ascending order.
func (e *EnvelopeKeyEscrow) Versions(tenantID string) ([]KekVersion, error) {
	return nil, errNotImplemented
}

// CreateEnvelope wraps one data key under the current active version.
func (e *EnvelopeKeyEscrow) CreateEnvelope(req EnvelopeRequest) (Envelope, error) {
	return Envelope{}, errNotImplemented
}

// Rewrap moves one envelope to the current active version.
func (e *EnvelopeKeyEscrow) Rewrap(envelopeID string) (Envelope, error) {
	return Envelope{}, errNotImplemented
}

// Unwrap returns the wrapped material of one live envelope.
func (e *EnvelopeKeyEscrow) Unwrap(envelopeID string) (EnvelopeSecret, error) {
	return EnvelopeSecret{}, errNotImplemented
}

// DestroyVersion permanently destroys one non-active key version and every
// live envelope that still references it.
func (e *EnvelopeKeyEscrow) DestroyVersion(tenantID string, version int) (int, error) {
	return 0, errNotImplemented
}

// EnvelopeInfo returns a copy of one envelope.
func (e *EnvelopeKeyEscrow) EnvelopeInfo(envelopeID string) (Envelope, bool) {
	return Envelope{}, false
}

// Stats reports tenants, versions, envelopes and rewrap transitions.
func (e *EnvelopeKeyEscrow) Stats() EscrowStats {
	return EscrowStats{}
}

// Snapshot exports tenants, versions, envelopes, idempotency records and the
// envelope sequence.
func (e *EnvelopeKeyEscrow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole escrow state from a snapshot.
func (e *EnvelopeKeyEscrow) Restore(data []byte) error {
	return errNotImplemented
}
