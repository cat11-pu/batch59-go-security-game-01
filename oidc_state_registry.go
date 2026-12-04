package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"
)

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
	TTL         int64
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
	pendingBy    map[string]int
	pendingCount int
	stats        RegistryStats
}

const (
	minRegistryCap    = 1
	maxRegistryCap    = 1000000
	minTokenLength    = 16
	maxTokenLength    = 128
	maxClientLength   = 64
	maxRedirectLength = 512
	minTTL            = 30
	maxTTL            = 600
	retentionSeconds  = 300
	snapshotVersion   = 1

	maxInt64 = int64(1<<63 - 1)
)

// NewOidcStateRegistry builds an empty registry with two pending limits.
func NewOidcStateRegistry(globalCap, perClientCap int) (*OidcStateRegistry, error) {
	if !validCap(globalCap) || !validCap(perClientCap) {
		return nil, ErrInvalidConfig
	}
	return &OidcStateRegistry{
		globalCap:    globalCap,
		perClientCap: perClientCap,
		records:      make(map[string]*Record),
		pendingBy:    make(map[string]int),
	}, nil
}

// Register stores one authorization request and its expiry.
func (r *OidcStateRegistry) Register(req AuthRequest, now int64) (Registered, error) {
	if !validAuthRequest(req) {
		r.recordRejection()
		return Registered{}, ErrInvalidRequest
	}
	if now < 0 {
		r.recordRejection()
		return Registered{}, ErrInvalidClock
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if rec, ok := r.records[req.State]; ok {
		if rec.Status == StatePending && sameRequest(rec, req) {
			return Registered{State: rec.State, ClientID: rec.ClientID, ExpiresAt: rec.ExpiresAt}, nil
		}
		if rec.Status != StatePending {
			r.stats.Rejected++
			return Registered{}, ErrStateExists
		}
		if now >= rec.ExpiresAt {
			r.markExpiredLocked(rec)
			r.stats.Rejected++
			return Registered{}, ErrStateExists
		}
		r.stats.Rejected++
		return Registered{}, ErrStateConflict
	}

	if r.pendingBy[req.ClientID] >= r.perClientCap {
		r.stats.Rejected++
		return Registered{}, ErrClientCap
	}
	if r.pendingCount >= r.globalCap {
		r.stats.Rejected++
		return Registered{}, ErrGlobalCap
	}

	expiresAt := saturatingAdd(now, req.TTL)
	rec := &Record{
		State:       req.State,
		Nonce:       req.Nonce,
		ClientID:    req.ClientID,
		RedirectURI: req.RedirectURI,
		TTL:         req.TTL,
		ExpiresAt:   expiresAt,
		Status:      StatePending,
		RetainUntil: saturatingAdd(expiresAt, retentionSeconds),
	}
	r.records[req.State] = rec
	r.pendingBy[req.ClientID]++
	r.pendingCount++
	r.stats.Pending = r.pendingCount

	return Registered{State: rec.State, ClientID: rec.ClientID, ExpiresAt: rec.ExpiresAt}, nil
}

// Consume validates one callback and consumes the state exactly once.
func (r *OidcStateRegistry) Consume(state, clientID, redirectURI, nonce string, now int64) (Consumed, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.records[state]
	if !ok {
		return Consumed{}, ErrStateUnknown
	}

	if rec.Status == StateConsumed {
		if err := bindingMismatch(rec, clientID, redirectURI, nonce); err != nil {
			return Consumed{}, err
		}
		result := rec.Consumed
		result.Replay = true
		return result, nil
	}
	if rec.Status == StateExpired {
		return Consumed{}, ErrStateExpired
	}
	if rec.Status != StatePending {
		return Consumed{}, ErrStateUnknown
	}
	if now >= rec.ExpiresAt {
		r.markExpiredLocked(rec)
		return Consumed{}, ErrStateExpired
	}
	if err := bindingMismatch(rec, clientID, redirectURI, nonce); err != nil {
		return Consumed{}, err
	}

	result := Consumed{
		State:      rec.State,
		ClientID:   rec.ClientID,
		Nonce:      rec.Nonce,
		SessionRef: makeSessionRef(rec.State, rec.ClientID, rec.RedirectURI, rec.Nonce),
	}
	rec.Status = StateConsumed
	rec.Consumed = result
	r.removePendingLocked(rec)
	r.stats.Pending = r.pendingCount
	r.stats.Consumed++

	return result, nil
}

// Lookup returns one pending request that has not expired.
func (r *OidcStateRegistry) Lookup(state string, now int64) (PendingInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.records[state]
	if !ok || rec.Status != StatePending || now >= rec.ExpiresAt {
		return PendingInfo{}, false
	}
	return PendingInfo{State: rec.State, ClientID: rec.ClientID, ExpiresAt: rec.ExpiresAt}, true
}

// RevokeClient removes all pending requests for one client.
func (r *OidcStateRegistry) RevokeClient(clientID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for state, rec := range r.records {
		if rec.ClientID == clientID && rec.Status == StatePending {
			delete(r.records, state)
			removed++
		}
	}
	if removed > 0 {
		r.pendingBy[clientID] -= removed
		if r.pendingBy[clientID] <= 0 {
			delete(r.pendingBy, clientID)
		}
		r.pendingCount -= removed
		r.stats.Pending = r.pendingCount
	}
	return removed
}

// Prune removes expired pending requests and records past retention.
func (r *OidcStateRegistry) Prune(now int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for state, rec := range r.records {
		switch rec.Status {
		case StatePending:
			if now >= rec.ExpiresAt {
				delete(r.records, state)
				r.removePendingLocked(rec)
				r.stats.Expired++
				removed++
			}
		case StateConsumed, StateExpired:
			if now >= rec.RetainUntil {
				delete(r.records, state)
				removed++
			}
		}
	}
	r.stats.Pending = r.pendingCount
	return removed
}

// SetCaps changes the two pending limits.
func (r *OidcStateRegistry) SetCaps(globalCap, perClientCap int) error {
	if !validCap(globalCap) || !validCap(perClientCap) {
		return ErrInvalidConfig
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.globalCap = globalCap
	r.perClientCap = perClientCap
	return nil
}

// Snapshot captures all records, limits and stats.
func (r *OidcStateRegistry) Snapshot() (RegistrySnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	records := make(map[string]Record, len(r.records))
	for state, rec := range r.records {
		records[state] = *rec
	}
	return RegistrySnapshot{
		Version:      snapshotVersion,
		GlobalCap:    r.globalCap,
		PerClientCap: r.perClientCap,
		Records:      records,
		Stats:        r.stats,
	}, nil
}

// Restore replaces all records, limits and stats from a snapshot.
func (r *OidcStateRegistry) Restore(s RegistrySnapshot) error {
	if s.Version != snapshotVersion {
		return ErrSnapshotVersion
	}
	if !validCap(s.GlobalCap) || !validCap(s.PerClientCap) {
		return ErrInvalidConfig
	}

	records := make(map[string]*Record, len(s.Records))
	pendingBy := make(map[string]int)
	pendingCount := 0
	for state, rec := range s.Records {
		copied := rec
		records[state] = &copied
		if copied.Status == StatePending {
			pendingBy[copied.ClientID]++
			pendingCount++
		}
	}
	stats := s.Stats
	stats.Pending = pendingCount

	r.mu.Lock()
	defer r.mu.Unlock()
	r.globalCap = s.GlobalCap
	r.perClientCap = s.PerClientCap
	r.records = records
	r.pendingBy = pendingBy
	r.pendingCount = pendingCount
	r.stats = stats
	return nil
}

// Stats reports registry counters.
func (r *OidcStateRegistry) Stats() RegistryStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Reset clears all records and counters.
func (r *OidcStateRegistry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = make(map[string]*Record)
	r.pendingBy = make(map[string]int)
	r.pendingCount = 0
	r.stats = RegistryStats{}
}

func validCap(cap int) bool {
	return cap >= minRegistryCap && cap <= maxRegistryCap
}

func validAuthRequest(req AuthRequest) bool {
	return validToken(req.State) &&
		validToken(req.Nonce) &&
		utf8.RuneCountInString(req.ClientID) > 0 &&
		utf8.RuneCountInString(req.ClientID) <= maxClientLength &&
		utf8.RuneCountInString(req.RedirectURI) <= maxRedirectLength &&
		strings.HasPrefix(req.RedirectURI, "https://") &&
		!strings.Contains(req.RedirectURI, "#") &&
		req.TTL >= minTTL &&
		req.TTL <= maxTTL
}

func validToken(token string) bool {
	if len(token) < minTokenLength || len(token) > maxTokenLength {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 0x21 || token[i] > 0x7e {
			return false
		}
	}
	return true
}

func sameRequest(rec *Record, req AuthRequest) bool {
	return rec.State == req.State &&
		rec.Nonce == req.Nonce &&
		rec.ClientID == req.ClientID &&
		rec.RedirectURI == req.RedirectURI &&
		rec.TTL == req.TTL
}

func bindingMismatch(rec *Record, clientID, redirectURI, nonce string) error {
	if rec.ClientID != clientID {
		return ErrClientMismatch
	}
	if rec.RedirectURI != redirectURI {
		return ErrRedirectMismatch
	}
	if rec.Nonce != nonce {
		return ErrNonceMismatch
	}
	return nil
}

func (r *OidcStateRegistry) markExpiredLocked(rec *Record) {
	if rec.Status != StatePending {
		return
	}
	rec.Status = StateExpired
	r.removePendingLocked(rec)
	r.stats.Pending = r.pendingCount
	r.stats.Expired++
}

func (r *OidcStateRegistry) removePendingLocked(rec *Record) {
	if r.pendingBy[rec.ClientID] > 1 {
		r.pendingBy[rec.ClientID]--
	} else {
		delete(r.pendingBy, rec.ClientID)
	}
	if r.pendingCount > 0 {
		r.pendingCount--
	}
}

func (r *OidcStateRegistry) recordRejection() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Rejected++
}

func saturatingAdd(base, delta int64) int64 {
	if delta > 0 && base > maxInt64-delta {
		return maxInt64
	}
	return base + delta
}

func makeSessionRef(state, clientID, redirectURI, nonce string) string {
	digest := sha256.Sum256([]byte(state + "\x00" + clientID + "\x00" + redirectURI + "\x00" + nonce))
	return "session-" + hex.EncodeToString(digest[:])
}
