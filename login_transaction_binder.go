package task

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"sync"
)

// Sentinel errors reported by the login transaction binder.
var (
	ErrInvalidBinding   = errors.New("invalid login binding")
	ErrStateExists      = errors.New("login state already used")
	ErrPendingLimit     = errors.New("pending login transaction limit reached")
	ErrUnknownState     = errors.New("unknown login state")
	ErrExpired          = errors.New("login transaction expired")
	ErrConsumed         = errors.New("login transaction already consumed")
	ErrBurned           = errors.New("login transaction burned")
	ErrIssuerMismatch   = errors.New("issuer does not match the transaction")
	ErrBindingMismatch  = errors.New("client or redirect does not match the transaction")
	ErrNonceMismatch    = errors.New("nonce does not match the transaction")
	ErrAudienceMismatch = errors.New("audience does not match the client")
	ErrStaleAuth        = errors.New("authentication time is stale or in the future")
	ErrUnknownSession   = errors.New("unknown login session")
	ErrBadSnapshot      = errors.New("malformed binder snapshot")
)

// LoginBinding is one pending authorization transaction.
type LoginBinding struct {
	State       string
	ClientID    string
	Issuer      string
	RedirectURI string
	Nonce       string
	Scopes      []string
	ExpiresAt   int64
}

// LoginClaims is the verified response payload of one identity provider.
type LoginClaims struct {
	Issuer   string
	Audience string
	Nonce    string
	Subject  string
	AuthTime int64
}

// LoginSession is one issued login session.
type LoginSession struct {
	SessionID string
	Subject   string
	ClientID  string
	Issuer    string
	Scopes    []string
	IssuedAt  int64
}

// BinderStats is the aggregate view of the binder.
type BinderStats struct {
	Begun    int
	Verified int
	Consumed int
	Burned   int
	Expired  int
	Rejected int
	Sessions int
}

// BinderSnapshot is the complete restorable state of the binder.
type BinderSnapshot struct {
	MaxPending  int
	Lifetime    int64
	MaxAuthAge  int64
	NextSession int
	Pending     []LoginBinding
	Consumed    []string
	Burned      []string
	Expired     []string
	Sessions    []LoginSession
	Stats       BinderStats
}

// LoginTransactionBinder owns pending authorization transactions, one-time
// response verification, issuer binding, session issuance and tombstones.
type LoginTransactionBinder struct {
	mu sync.Mutex

	maxPending int
	lifetime   int64
	maxAuthAge int64

	nextSession int
	pending     map[string]LoginBinding
	consumed    map[string]struct{}
	burned      map[string]struct{}
	expired     map[string]struct{}
	sessions    map[string]LoginSession
	stats       BinderStats
}

// NewLoginTransactionBinder builds an empty binder with its policy values.
func NewLoginTransactionBinder(maxPending int, lifetime int64, maxAuthAge int64) *LoginTransactionBinder {
	return &LoginTransactionBinder{
		maxPending:  maxPending,
		lifetime:    lifetime,
		maxAuthAge:  maxAuthAge,
		nextSession: 1,
		pending:     make(map[string]LoginBinding),
		consumed:    make(map[string]struct{}),
		burned:      make(map[string]struct{}),
		expired:     make(map[string]struct{}),
		sessions:    make(map[string]LoginSession),
	}
}

// Begin starts one pending authorization transaction.
func (b *LoginTransactionBinder) Begin(state, clientID, issuer, redirectURI, nonce string, scopes []string, now int64) (LoginBinding, error) {
	if state == "" || clientID == "" || issuer == "" || redirectURI == "" || nonce == "" {
		return LoginBinding{}, ErrInvalidBinding
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.validPolicyLocked() {
		return LoginBinding{}, ErrInvalidBinding
	}
	b.ensureMapsLocked()
	if b.stateExistsLocked(state) {
		return LoginBinding{}, ErrStateExists
	}
	if len(b.pending) >= b.maxPending {
		b.purgeExpiredLocked(now)
		if len(b.pending) >= b.maxPending {
			return LoginBinding{}, ErrPendingLimit
		}
	}

	binding := LoginBinding{
		State:       state,
		ClientID:    clientID,
		Issuer:      issuer,
		RedirectURI: redirectURI,
		Nonce:       nonce,
		Scopes:      normalizeScopes(scopes),
		ExpiresAt:   expiresAt(now, b.lifetime),
	}
	b.pending[state] = binding
	return cloneBinding(binding), nil
}

// Inspect returns one pending binding without consuming it.
func (b *LoginTransactionBinder) Inspect(state string, now int64) (LoginBinding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.validPolicyLocked() {
		return LoginBinding{}, ErrInvalidBinding
	}
	if binding, ok := b.pending[state]; ok {
		if now >= binding.ExpiresAt {
			return LoginBinding{}, ErrExpired
		}
		return cloneBinding(binding), nil
	}
	if _, ok := b.consumed[state]; ok {
		return LoginBinding{}, ErrConsumed
	}
	if _, ok := b.burned[state]; ok {
		return LoginBinding{}, ErrBurned
	}
	if _, ok := b.expired[state]; ok {
		return LoginBinding{}, ErrExpired
	}
	return LoginBinding{}, ErrUnknownState
}

// VerifyResponse validates one identity provider response and issues a session.
func (b *LoginTransactionBinder) VerifyResponse(state, issuer, clientID, redirectURI string, claims LoginClaims, now int64) (LoginSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.validPolicyLocked() {
		return LoginSession{}, ErrInvalidBinding
	}

	binding, pending := b.pending[state]
	if !pending {
		b.stats.Rejected++
		if _, ok := b.consumed[state]; ok {
			return LoginSession{}, ErrConsumed
		}
		if _, ok := b.burned[state]; ok {
			return LoginSession{}, ErrBurned
		}
		if _, ok := b.expired[state]; ok {
			return LoginSession{}, ErrExpired
		}
		return LoginSession{}, ErrUnknownState
	}
	if now >= binding.ExpiresAt {
		b.expirePendingLocked(state)
		b.stats.Rejected++
		if !validAuthTime(claims.AuthTime, now, b.maxAuthAge) {
			return LoginSession{}, ErrStaleAuth
		}
		return LoginSession{}, ErrExpired
	}

	if issuer != binding.Issuer {
		b.burnPendingLocked(state)
		b.stats.Rejected++
		return LoginSession{}, ErrIssuerMismatch
	}
	if clientID != binding.ClientID || redirectURI != binding.RedirectURI {
		b.burnPendingLocked(state)
		b.stats.Rejected++
		return LoginSession{}, ErrBindingMismatch
	}
	if claims.Issuer != binding.Issuer {
		b.burnPendingLocked(state)
		b.stats.Rejected++
		return LoginSession{}, ErrIssuerMismatch
	}
	if claims.Audience != binding.ClientID {
		b.burnPendingLocked(state)
		b.stats.Rejected++
		return LoginSession{}, ErrAudienceMismatch
	}
	if claims.Nonce != binding.Nonce {
		b.burnPendingLocked(state)
		b.stats.Rejected++
		return LoginSession{}, ErrNonceMismatch
	}
	if !validAuthTime(claims.AuthTime, now, b.maxAuthAge) {
		b.stats.Rejected++
		return LoginSession{}, ErrStaleAuth
	}

	session := LoginSession{
		SessionID: strconv.Itoa(b.nextSession),
		Subject:   claims.Subject,
		ClientID:  binding.ClientID,
		Issuer:    binding.Issuer,
		Scopes:    cloneScopes(binding.Scopes),
		IssuedAt:  now,
	}
	delete(b.pending, state)
	b.consumed[state] = struct{}{}
	b.sessions[session.SessionID] = session
	b.nextSession++
	b.stats.Verified++
	return cloneSession(session), nil
}

// Cancel terminates one pending transaction.
func (b *LoginTransactionBinder) Cancel(state string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.pending[state]; ok {
		b.burnPendingLocked(state)
		return nil
	}
	if _, ok := b.consumed[state]; ok {
		return ErrConsumed
	}
	if _, ok := b.burned[state]; ok {
		return ErrBurned
	}
	if _, ok := b.expired[state]; ok {
		return ErrExpired
	}
	return ErrUnknownState
}

// PurgeExpired moves every expired pending transaction to the tombstone set.
func (b *LoginTransactionBinder) PurgeExpired(now int64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.validPolicyLocked() {
		return 0, ErrInvalidBinding
	}
	return b.purgeExpiredLocked(now), nil
}

// ResolveSession returns one active session.
func (b *LoginTransactionBinder) ResolveSession(sessionID string) (LoginSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	session, ok := b.sessions[sessionID]
	if !ok {
		return LoginSession{}, ErrUnknownSession
	}
	return cloneSession(session), nil
}

// RevokeSession removes one active session.
func (b *LoginTransactionBinder) RevokeSession(sessionID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.sessions[sessionID]; !ok {
		return ErrUnknownSession
	}
	delete(b.sessions, sessionID)
	return nil
}

// SetMaxPending changes the pending transaction ceiling.
func (b *LoginTransactionBinder) SetMaxPending(n int) error {
	if n <= 0 {
		return ErrInvalidBinding
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.lifetime <= 0 || b.maxAuthAge <= 0 {
		return ErrInvalidBinding
	}
	b.maxPending = n
	return nil
}

// Snapshot exports the complete binder state.
func (b *LoginTransactionBinder) Snapshot() (BinderSnapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.validPolicyLocked() || b.nextSession <= 0 {
		return BinderSnapshot{}, ErrBadSnapshot
	}

	pending := make([]LoginBinding, 0, len(b.pending))
	for _, binding := range b.pending {
		pending = append(pending, cloneBinding(binding))
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].State < pending[j].State
	})

	consumed := sortedKeys(b.consumed)
	burned := sortedKeys(b.burned)
	expired := sortedKeys(b.expired)

	sessions := make([]LoginSession, 0, len(b.sessions))
	for _, session := range b.sessions {
		sessions = append(sessions, cloneSession(session))
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessionIDLess(sessions[i].SessionID, sessions[j].SessionID)
	})

	return BinderSnapshot{
		MaxPending:  b.maxPending,
		Lifetime:    b.lifetime,
		MaxAuthAge:  b.maxAuthAge,
		NextSession: b.nextSession,
		Pending:     pending,
		Consumed:    consumed,
		Burned:      burned,
		Expired:     expired,
		Sessions:    sessions,
		Stats:       b.currentStatsLocked(),
	}, nil
}

// Restore replaces the complete binder state with a snapshot.
func (b *LoginTransactionBinder) Restore(s BinderSnapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	pending, consumed, burned, expired, sessions, stats, err := validateSnapshot(s)
	if err != nil {
		return ErrBadSnapshot
	}

	b.maxPending = s.MaxPending
	b.lifetime = s.Lifetime
	b.maxAuthAge = s.MaxAuthAge
	b.nextSession = s.NextSession
	b.pending = pending
	b.consumed = consumed
	b.burned = burned
	b.expired = expired
	b.sessions = sessions
	b.stats = stats
	return nil
}

// Stats returns aggregate counts.
func (b *LoginTransactionBinder) Stats() (BinderStats, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.validPolicyLocked() {
		return BinderStats{}, ErrInvalidBinding
	}
	return b.currentStatsLocked(), nil
}

func (b *LoginTransactionBinder) validPolicyLocked() bool {
	return b.maxPending > 0 && b.lifetime > 0 && b.maxAuthAge > 0
}

func (b *LoginTransactionBinder) ensureMapsLocked() {
	if b.pending == nil {
		b.pending = make(map[string]LoginBinding)
	}
	if b.consumed == nil {
		b.consumed = make(map[string]struct{})
	}
	if b.burned == nil {
		b.burned = make(map[string]struct{})
	}
	if b.expired == nil {
		b.expired = make(map[string]struct{})
	}
	if b.sessions == nil {
		b.sessions = make(map[string]LoginSession)
	}
	if b.nextSession <= 0 {
		b.nextSession = 1
	}
}

func (b *LoginTransactionBinder) stateExistsLocked(state string) bool {
	if _, ok := b.pending[state]; ok {
		return true
	}
	if _, ok := b.consumed[state]; ok {
		return true
	}
	if _, ok := b.burned[state]; ok {
		return true
	}
	_, ok := b.expired[state]
	return ok
}

func (b *LoginTransactionBinder) burnPendingLocked(state string) {
	if _, ok := b.pending[state]; !ok {
		return
	}
	delete(b.pending, state)
	b.burned[state] = struct{}{}
	b.stats.Burned++
}

func (b *LoginTransactionBinder) expirePendingLocked(state string) {
	if _, ok := b.pending[state]; !ok {
		return
	}
	delete(b.pending, state)
	b.expired[state] = struct{}{}
	b.stats.Expired++
}

func (b *LoginTransactionBinder) purgeExpiredLocked(now int64) int {
	count := 0
	for state, binding := range b.pending {
		if now >= binding.ExpiresAt {
			delete(b.pending, state)
			b.expired[state] = struct{}{}
			count++
		}
	}
	b.stats.Expired += count
	return count
}

func (b *LoginTransactionBinder) currentStatsLocked() BinderStats {
	stats := b.stats
	stats.Consumed = len(b.consumed)
	stats.Burned = len(b.burned)
	stats.Expired = len(b.expired)
	stats.Begun = len(b.pending) + stats.Consumed + stats.Burned + stats.Expired
	stats.Verified = stats.Consumed
	stats.Sessions = len(b.sessions)
	if stats.Rejected < 0 {
		stats.Rejected = 0
	}
	return stats
}

func expiresAt(now, lifetime int64) int64 {
	if now > math.MaxInt64-lifetime {
		return math.MaxInt64
	}
	return now + lifetime
}

func validAuthTime(authTime, now, maxAuthAge int64) bool {
	if authTime > now {
		return false
	}
	age := now - authTime
	return age >= 0 && age <= maxAuthAge
}

func normalizeScopes(scopes []string) []string {
	if len(scopes) == 0 {
		return nil
	}
	unique := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		if scope != "" {
			unique[scope] = struct{}{}
		}
	}
	if len(unique) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(unique))
	for scope := range unique {
		normalized = append(normalized, scope)
	}
	sort.Strings(normalized)
	return normalized
}

func cloneScopes(scopes []string) []string {
	if scopes == nil {
		return nil
	}
	cloned := make([]string, len(scopes))
	copy(cloned, scopes)
	return cloned
}

func cloneBinding(binding LoginBinding) LoginBinding {
	binding.Scopes = cloneScopes(binding.Scopes)
	return binding
}

func cloneSession(session LoginSession) LoginSession {
	session.Scopes = cloneScopes(session.Scopes)
	return session
}

func sortedKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sessionIDLess(left, right string) bool {
	leftNumber, leftErr := strconv.Atoi(left)
	rightNumber, rightErr := strconv.Atoi(right)
	if leftErr == nil && rightErr == nil && leftNumber != rightNumber {
		return leftNumber < rightNumber
	}
	return left < right
}

func canonicalScopes(scopes []string) bool {
	for i, scope := range scopes {
		if scope == "" {
			return false
		}
		if i > 0 && scope <= scopes[i-1] {
			return false
		}
	}
	return true
}

func validateSnapshot(s BinderSnapshot) (
	map[string]LoginBinding,
	map[string]struct{},
	map[string]struct{},
	map[string]struct{},
	map[string]LoginSession,
	BinderStats,
	error,
) {
	if s.MaxPending <= 0 || s.Lifetime <= 0 || s.MaxAuthAge <= 0 || s.NextSession <= 0 {
		return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
	}
	if s.Stats.Begun < 0 || s.Stats.Verified < 0 || s.Stats.Consumed < 0 ||
		s.Stats.Burned < 0 || s.Stats.Expired < 0 || s.Stats.Rejected < 0 ||
		s.Stats.Sessions < 0 {
		return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
	}

	pending := make(map[string]LoginBinding, len(s.Pending))
	seen := make(map[string]struct{}, len(s.Pending)+len(s.Consumed)+len(s.Burned)+len(s.Expired))
	for _, binding := range s.Pending {
		if binding.State == "" || binding.ClientID == "" || binding.Issuer == "" ||
			binding.RedirectURI == "" || binding.Nonce == "" || !canonicalScopes(binding.Scopes) {
			return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
		}
		if _, ok := seen[binding.State]; ok {
			return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
		}
		seen[binding.State] = struct{}{}
		pending[binding.State] = cloneBinding(binding)
	}

	consumed, err := validateTombstones(seen, s.Consumed)
	if err != nil {
		return nil, nil, nil, nil, nil, BinderStats{}, err
	}
	burned, err := validateTombstones(seen, s.Burned)
	if err != nil {
		return nil, nil, nil, nil, nil, BinderStats{}, err
	}
	expired, err := validateTombstones(seen, s.Expired)
	if err != nil {
		return nil, nil, nil, nil, nil, BinderStats{}, err
	}

	sessions := make(map[string]LoginSession, len(s.Sessions))
	issuedNumbers := make(map[int]struct{}, len(s.Sessions))
	for _, session := range s.Sessions {
		if session.SessionID == "" || session.ClientID == "" || session.Issuer == "" ||
			!canonicalScopes(session.Scopes) {
			return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
		}
		if _, ok := sessions[session.SessionID]; ok {
			return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
		}
		if number, parseErr := strconv.Atoi(session.SessionID); parseErr == nil {
			if number <= 0 || number >= s.NextSession {
				return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
			}
			if _, ok := issuedNumbers[number]; ok {
				return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
			}
			issuedNumbers[number] = struct{}{}
		} else if session.SessionID == strconv.Itoa(s.NextSession) {
			return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
		}
		sessions[session.SessionID] = cloneSession(session)
	}

	stats := s.Stats
	if stats.Consumed != len(consumed) ||
		stats.Burned != len(burned) ||
		stats.Expired != len(expired) ||
		stats.Begun != len(pending)+len(consumed)+len(burned)+len(expired) ||
		stats.Verified != stats.Consumed ||
		stats.Sessions != len(sessions) {
		return nil, nil, nil, nil, nil, BinderStats{}, ErrBadSnapshot
	}

	return pending, consumed, burned, expired, sessions, stats, nil
}

func validateTombstones(
	seen map[string]struct{},
	states []string,
) (map[string]struct{}, error) {
	tombstones := make(map[string]struct{}, len(states))
	for _, state := range states {
		if state == "" {
			return nil, ErrBadSnapshot
		}
		if _, ok := seen[state]; ok {
			return nil, ErrBadSnapshot
		}
		seen[state] = struct{}{}
		tombstones[state] = struct{}{}
	}
	return tombstones, nil
}
