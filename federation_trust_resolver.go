package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the federation trust resolver.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidStatement  = errors.New("invalid entity statement")
	ErrStatementExists   = errors.New("entity statement already registered")
	ErrStatementLimit    = errors.New("entity statement limit reached")
	ErrStatementNotFound = errors.New("entity statement not found")
	ErrInvalidTrustMark  = errors.New("invalid trust mark")
	ErrTrustMarkExists   = errors.New("trust mark already registered")
	ErrTrustMarkLimit    = errors.New("trust mark limit reached")
	ErrNoTrustPath       = errors.New("no trust path to anchor")
	ErrPolicyConflict    = errors.New("metadata policy has empty intersection")
	ErrRevoked           = errors.New("entity revoked")
	ErrTickRegression    = errors.New("tick regression")
	ErrBadSnapshot       = errors.New("malformed federation snapshot")
)

// FederationConfig carries the trust anchor and hard limits.
type FederationConfig struct {
	Anchor        string
	MaxDepth      int
	MaxStatements int
	MaxTrustMarks int
}

// EntityStatement is one superior-to-subordinate federation statement.
type EntityStatement struct {
	StatementID string
	Issuer      string
	Subject     string
	KeyID       string
	Policy      map[string]string
	IssuedAt    uint64
	ExpiresAt   uint64
}

// TrustMark is one mark issued by the trust anchor for a subject.
type TrustMark struct {
	MarkID    string
	Subject   string
	Issuer    string
	ExpiresAt uint64
}

// TrustChain is the resolved leaf-to-anchor path and its effective policy.
type TrustChain struct {
	Entity       string
	Anchor       string
	StatementIDs []string
	Policy       map[string]string
	ExpiresAt    uint64
}

// FederationStats is a read-only summary of the resolver state.
type FederationStats struct {
	Statements        int
	TrustMarks        int
	RevokedEntities   int
	RevokedStatements int
}

// FederationTrustResolver owns the entity statement graph and tombstones.
type FederationTrustResolver struct {
	cfg FederationConfig
	mu  sync.Mutex
}

// NewFederationTrustResolver builds an empty resolver with the given anchor.
func NewFederationTrustResolver(cfg FederationConfig) *FederationTrustResolver {
	return &FederationTrustResolver{cfg: cfg}
}

// Config returns the limits the resolver was built with.
func (r *FederationTrustResolver) Config() FederationConfig {
	return r.cfg
}

// AdvanceTo moves the logical tick forward.
func (r *FederationTrustResolver) AdvanceTo(tick uint64) error {
	return errNotImplemented
}

// Tick returns the current logical tick.
func (r *FederationTrustResolver) Tick() uint64 {
	return 0
}

// PutStatement registers one entity statement.
func (r *FederationTrustResolver) PutStatement(st EntityStatement) error {
	return errNotImplemented
}

// PutTrustMark registers one trust mark issued by the anchor.
func (r *FederationTrustResolver) PutTrustMark(mark TrustMark) error {
	return errNotImplemented
}

// Resolve returns the unique valid chain from entity to the trust anchor.
func (r *FederationTrustResolver) Resolve(entity string) (TrustChain, error) {
	return TrustChain{}, errNotImplemented
}

// EffectivePolicy returns the intersected policy of the resolved chain.
func (r *FederationTrustResolver) EffectivePolicy(entity string) (map[string]string, error) {
	return nil, errNotImplemented
}

// TrustMarks returns the valid anchor-issued marks of one entity.
func (r *FederationTrustResolver) TrustMarks(entity string) ([]TrustMark, error) {
	return nil, errNotImplemented
}

// RevokeEntity writes an irreversible entity tombstone.
func (r *FederationTrustResolver) RevokeEntity(entity string) error {
	return errNotImplemented
}

// RevokeStatement writes an irreversible statement tombstone.
func (r *FederationTrustResolver) RevokeStatement(statementID string) error {
	return errNotImplemented
}

// LookupStatement returns one statement by identifier.
func (r *FederationTrustResolver) LookupStatement(statementID string) (EntityStatement, bool) {
	return EntityStatement{}, false
}

// Stats returns the current counters of the resolver.
func (r *FederationTrustResolver) Stats() FederationStats {
	return FederationStats{}
}

// Snapshot exports the whole resolver state.
func (r *FederationTrustResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole resolver state from a snapshot.
func (r *FederationTrustResolver) Restore(data []byte) error {
	return errNotImplemented
}
