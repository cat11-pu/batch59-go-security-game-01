package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the authorization request registry.
var (
	ErrInvalidConfig    = errors.New("invalid registry limits")
	ErrInvalidRequest   = errors.New("invalid authorization request")
	ErrInvalidClock     = errors.New("invalid logical clock")
	ErrStateExists      = errors.New("state is already known")
	ErrStateConflict    = errors.New("state is registered with different parameters")
	ErrClientCap        = errors.New("per-client pending limit reached")
	ErrGlobalCap        = errors.New("global pending limit reached")
	ErrStateUnknown     = errors.New("unknown state")
	ErrStateExpired     = errors.New("state expired")
	ErrClientMismatch   = errors.New("client does not match registration")
	ErrRedirectMismatch = errors.New("redirect address does not match registration")
	ErrNonceMismatch    = errors.New("nonce does not match registration")
	ErrStateConsumed    = errors.New("state was consumed with different bindings")
	ErrSnapshotVersion  = errors.New("unsupported registry snapshot version")
)

// Record status values.
const (
	StatePending  = "pending"
	StateConsumed = "consumed"
	StateExpired  = "expired"
)

// AuthRequest is one authorization request to register.
type AuthRequest struct {
	State       string
	Nonce       string
	ClientID    string
	RedirectURI string
	TTL         int64
}

// Registered is the result of one registration.
type Registered struct {
	State     string
	ClientID  string
	ExpiresAt int64
}

// Consumed is the result of one successful or replayed callback.
type Consumed struct {
	State      string
	ClientID   string
	Nonce      string
	SessionRef string
	Replay     bool
}

// PendingInfo is a read-only view of one pending request.
type PendingInfo struct {
	State     string
	ClientID  string
	ExpiresAt int64
}

// Record is the serializable state of one authorization request.
type Record struct {
	State       string
	Nonce       string
	ClientID    string
	RedirectURI string
	ExpiresAt   int64
	Status      string
	Consumed    Consumed
	RetainUntil int64
}

// RegistrySnapshot is the serializable state of the registry.
type RegistrySnapshot struct {
	Version      int
	GlobalCap    int
	PerClientCap int
	Records      map[string]Record
	Stats        RegistryStats
}

// RegistryStats is a read-only summary of registry activity.
type RegistryStats struct {
	Pending  int
	Consumed uint64
	Expired  uint64
	Rejected uint64
}

// OidcStateRegistry owns one-time state and nonce registrations.
type OidcStateRegistry struct {
	mu           sync.Mutex
	globalCap    int
	perClientCap int
	records      map[string]*Record
	stats        RegistryStats
}

// NewOidcStateRegistry builds an empty registry with two pending limits.
func NewOidcStateRegistry(globalCap, perClientCap int) (*OidcStateRegistry, error) {
	return &OidcStateRegistry{
		globalCap:    globalCap,
		perClientCap: perClientCap,
		records:      make(map[string]*Record),
	}, nil
}

// Register stores one authorization request and its expiry.
func (r *OidcStateRegistry) Register(req AuthRequest, now int64) (Registered, error) {
	return Registered{}, errNotImplemented
}

// Consume validates one callback and consumes the state exactly once.
func (r *OidcStateRegistry) Consume(state, clientID, redirectURI, nonce string, now int64) (Consumed, error) {
	return Consumed{}, errNotImplemented
}

// Lookup returns one pending request that has not expired.
func (r *OidcStateRegistry) Lookup(state string, now int64) (PendingInfo, bool) {
	return PendingInfo{}, false
}

// RevokeClient removes all pending requests for one client.
func (r *OidcStateRegistry) RevokeClient(clientID string) int {
	return 0
}

// Prune removes expired pending requests and records past retention.
func (r *OidcStateRegistry) Prune(now int64) int {
	return 0
}

// SetCaps changes the two pending limits.
func (r *OidcStateRegistry) SetCaps(globalCap, perClientCap int) error {
	return errNotImplemented
}

// Snapshot captures all records, limits and stats.
func (r *OidcStateRegistry) Snapshot() (RegistrySnapshot, error) {
	return RegistrySnapshot{}, errNotImplemented
}

// Restore replaces all records, limits and stats from a snapshot.
func (r *OidcStateRegistry) Restore(s RegistrySnapshot) error {
	return errNotImplemented
}

// Stats reports registry counters.
func (r *OidcStateRegistry) Stats() RegistryStats {
	return RegistryStats{}
}

// Reset clears all records and counters.
func (r *OidcStateRegistry) Reset() {
}
