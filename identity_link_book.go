package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// identityKey is the global owner key of an external identity. The issuer is
// normalized to lower case while the subject keeps its original casing.
type identityKey struct {
	Issuer  string
	Subject string
}

type accountRecord struct {
	id                 string
	hasLocalCredential bool
}

type pendingRecord struct {
	id           string
	accountID    string
	issuer       string
	subject      string
	proof        string
	expiresAt    time.Time
	attemptsLeft int
}

type activeRecord struct {
	accountID string
	issuer    string
	subject   string
}

// occupant records which record currently holds a global identity key.
type occupant struct {
	accountID string
	pendingID string // empty when the key is held by an activated link
}

const snapshotMagic = "gsb/batch59-go-safety-auth-13:identity_link_book:v1"

// snapshotFile is the serialized whole-book state. Config and the injected
// clock are intentionally excluded.
type snapshotFile struct {
	Magic          string        `json:"magic"`
	Version        int           `json:"version"`
	NextPendingSeq int64         `json:"next_pending_seq"`
	Completed      int           `json:"completed"`
	Unlinked       int           `json:"unlinked"`
	Accounts       []snapAccount `json:"accounts"`
	Active         []snapActive  `json:"active"`
	Pending        []snapPending `json:"pending"`
}

type snapAccount struct {
	ID                 string `json:"id"`
	HasLocalCredential bool   `json:"has_local_credential"`
}

type snapActive struct {
	AccountID string `json:"account_id"`
	Issuer    string `json:"issuer"`
	Subject   string `json:"subject"`
}

type snapPending struct {
	ID           string    `json:"id"`
	AccountID    string    `json:"account_id"`
	Issuer       string    `json:"issuer"`
	Subject      string    `json:"subject"`
	Proof        string    `json:"proof"`
	ExpiresAt    time.Time `json:"expires_at"`
	AttemptsLeft int       `json:"attempts_left"`
}

// IdentityLinkBook owns account records, activated links and pending links.
type IdentityLinkBook struct {
	cfg LinkConfig
	now time.Time

	mu sync.Mutex

	accounts  map[string]*accountRecord
	pending   map[string]*pendingRecord
	active    map[identityKey]*activeRecord
	occupancy map[identityKey]occupant

	nextSeq   int64
	completed int
	unlinked  int
}

// NewIdentityLinkBook builds an empty book with the given limits.
func NewIdentityLinkBook(cfg LinkConfig) *IdentityLinkBook {
	return &IdentityLinkBook{
		cfg:       cfg,
		accounts:  make(map[string]*accountRecord),
		pending:   make(map[string]*pendingRecord),
		active:    make(map[identityKey]*activeRecord),
		occupancy: make(map[identityKey]occupant),
	}
}

// Config returns the limits the book was built with.
func (b *IdentityLinkBook) Config() LinkConfig {
	return b.cfg
}

// SetNow moves the injected clock used for pending expiry.
func (b *IdentityLinkBook) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// clockNowLocked returns the injected time, falling back to the wall clock
// only when no clock has been injected. Expiry decisions always go through
// this helper.
func (b *IdentityLinkBook) clockNowLocked() time.Time {
	if b.now.IsZero() {
		return time.Now()
	}
	return b.now
}

func normalizeIssuer(issuer string) string {
	return strings.ToLower(issuer)
}

func configValid(cfg LinkConfig) bool {
	return cfg.MaxLinksPerAccount > 0 &&
		cfg.MaxPendingPerAccount > 0 &&
		cfg.PendingTTL > 0 &&
		cfg.MaxVerifyAttempts > 0
}

func (b *IdentityLinkBook) pendingView(pending *pendingRecord) PendingLink {
	return PendingLink{
		PendingID:    pending.id,
		AccountID:    pending.accountID,
		Issuer:       pending.issuer,
		Subject:      pending.subject,
		ExpiresAt:    pending.expiresAt,
		AttemptsLeft: pending.attemptsLeft,
	}
}

// removePendingLocked deletes a pending record and frees its global identity
// occupancy. The caller must hold b.mu.
func (b *IdentityLinkBook) removePendingLocked(pending *pendingRecord) {
	key := identityKey{Issuer: pending.issuer, Subject: pending.subject}
	delete(b.pending, pending.id)
	if owner, ok := b.occupancy[key]; ok && owner.pendingID == pending.id {
		delete(b.occupancy, key)
	}
}

// The caller must hold b.mu.
func (b *IdentityLinkBook) countActiveLocked(accountID string) int {
	count := 0
	for _, link := range b.active {
		if link.accountID == accountID {
			count++
		}
	}
	return count
}

// The caller must hold b.mu.
func (b *IdentityLinkBook) countPendingLocked(accountID string) int {
	count := 0
	for _, pending := range b.pending {
		if pending.accountID == accountID {
			count++
		}
	}
	return count
}

// RegisterAccount creates one local account record.
func (b *IdentityLinkBook) RegisterAccount(accountID string, hasLocalCredential bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if accountID == "" {
		return ErrInvalidRequest
	}
	if _, exists := b.accounts[accountID]; exists {
		return ErrAccountExists
	}
	b.accounts[accountID] = &accountRecord{id: accountID, hasLocalCredential: hasLocalCredential}
	return nil
}

// AccountInfo returns one account view.
func (b *IdentityLinkBook) AccountInfo(accountID string) (AccountInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	account, ok := b.accounts[accountID]
	if !ok {
		return AccountInfo{}, false
	}
	return AccountInfo{
		AccountID:          account.id,
		HasLocalCredential: account.hasLocalCredential,
		ActiveLinks:        b.countActiveLocked(accountID),
		PendingLinks:       b.countPendingLocked(accountID),
	}, true
}

// BeginLink opens a pending link for one external identity.
func (b *IdentityLinkBook) BeginLink(accountID, issuer, subject, proof string) (PendingLink, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !configValid(b.cfg) {
		return PendingLink{}, ErrInvalidConfig
	}
	if _, ok := b.accounts[accountID]; !ok {
		return PendingLink{}, ErrUnknownAccount
	}
	if issuer == "" || subject == "" {
		return PendingLink{}, ErrInvalidRequest
	}

	normalizedIssuer := normalizeIssuer(issuer)
	key := identityKey{Issuer: normalizedIssuer, Subject: subject}
	now := b.clockNowLocked()

	// An occupancy held by a pending that has reached its absolute expiry is
	// dead: reap it so the external identity can be requested again.
	if owner, occupied := b.occupancy[key]; occupied && owner.pendingID != "" {
		if existing, ok := b.pending[owner.pendingID]; ok && !now.Before(existing.expiresAt) {
			b.removePendingLocked(existing)
		}
	}
	if _, occupied := b.occupancy[key]; occupied {
		return PendingLink{}, ErrIdentityTaken
	}

	if b.countPendingLocked(accountID) >= b.cfg.MaxPendingPerAccount {
		return PendingLink{}, ErrPendingLimit
	}

	b.nextSeq++
	pending := &pendingRecord{
		id:           fmt.Sprintf("pending-%d", b.nextSeq),
		accountID:    accountID,
		issuer:       normalizedIssuer,
		subject:      subject,
		proof:        proof,
		expiresAt:    now.Add(b.cfg.PendingTTL),
		attemptsLeft: b.cfg.MaxVerifyAttempts,
	}
	b.pending[pending.id] = pending
	b.occupancy[key] = occupant{accountID: accountID, pendingID: pending.id}
	return b.pendingView(pending), nil
}

// CompleteLink activates a pending link with the confirmation proof.
func (b *IdentityLinkBook) CompleteLink(pendingID, proof string) (LinkedIdentity, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	pending, ok := b.pending[pendingID]
	if !ok {
		return LinkedIdentity{}, ErrUnknownPending
	}

	now := b.clockNowLocked()
	if !now.Before(pending.expiresAt) {
		b.removePendingLocked(pending)
		return LinkedIdentity{}, ErrPendingExpired
	}

	if pending.proof != proof {
		pending.attemptsLeft--
		if pending.attemptsLeft <= 0 {
			b.removePendingLocked(pending)
			return LinkedIdentity{}, ErrAttemptsExhausted
		}
		return LinkedIdentity{}, ErrProofMismatch
	}

	key := identityKey{Issuer: pending.issuer, Subject: pending.subject}

	// Re-validate global exclusivity and the per-account hard link limit in
	// the same critical section that writes the active link and removes the
	// pending record, so concurrent confirmations can never double-activate.
	if owner, occupied := b.occupancy[key]; occupied && owner.pendingID != pending.id {
		return LinkedIdentity{}, ErrIdentityTaken
	}
	if b.countActiveLocked(pending.accountID) >= b.cfg.MaxLinksPerAccount {
		// The pending record, its attempts and its identity occupancy stay.
		return LinkedIdentity{}, ErrLinkLimit
	}

	active := &activeRecord{
		accountID: pending.accountID,
		issuer:    pending.issuer,
		subject:   pending.subject,
	}
	b.active[key] = active
	delete(b.pending, pending.id)
	b.occupancy[key] = occupant{accountID: pending.accountID}
	b.completed++

	return LinkedIdentity{Issuer: active.issuer, Subject: active.subject}, nil
}

// CancelLink cancels one pending link and frees its identity.
func (b *IdentityLinkBook) CancelLink(pendingID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	pending, ok := b.pending[pendingID]
	if !ok {
		return ErrUnknownPending
	}
	now := b.clockNowLocked()
	if !now.Before(pending.expiresAt) {
		b.removePendingLocked(pending)
		return ErrUnknownPending
	}
	b.removePendingLocked(pending)
	return nil
}

// Unlink removes one activated identity from an account.
func (b *IdentityLinkBook) Unlink(accountID, issuer, subject string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	key := identityKey{Issuer: normalizeIssuer(issuer), Subject: subject}
	link, ok := b.active[key]
	if !ok || link.accountID != accountID {
		return ErrLinkNotFound
	}

	account, exists := b.accounts[accountID]
	hasLocalCredential := exists && account.hasLocalCredential
	if !hasLocalCredential && b.countActiveLocked(accountID) <= 1 {
		return ErrLastLink
	}

	delete(b.active, key)
	delete(b.occupancy, key)
	b.unlinked++
	return nil
}

// Resolve maps an activated external identity to its account. Pending
// identities are never resolvable.
func (b *IdentityLinkBook) Resolve(issuer, subject string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	key := identityKey{Issuer: normalizeIssuer(issuer), Subject: subject}
	link, ok := b.active[key]
	if !ok {
		return "", false
	}
	return link.accountID, true
}

// Links returns an independent copy of the account's activated identities,
// sorted by issuer and then subject in ascending order.
func (b *IdentityLinkBook) Links(accountID string) []LinkedIdentity {
	b.mu.Lock()
	defer b.mu.Unlock()

	links := make([]LinkedIdentity, 0)
	for _, link := range b.active {
		if link.accountID == accountID {
			links = append(links, LinkedIdentity{Issuer: link.issuer, Subject: link.subject})
		}
	}
	sort.Slice(links, func(i, j int) bool {
		if links[i].Issuer != links[j].Issuer {
			return links[i].Issuer < links[j].Issuer
		}
		return links[i].Subject < links[j].Subject
	})
	return links
}

// SweepExpired removes every pending link whose absolute expiry has passed
// (the expiry instant itself counts as expired) and returns the removed count.
func (b *IdentityLinkBook) SweepExpired() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.clockNowLocked()
	removed := 0
	for _, pending := range b.pending {
		if !now.Before(pending.expiresAt) {
			b.removePendingLocked(pending)
			removed++
		}
	}
	return removed
}

// Stats counts the current book contents plus cumulative completion/unlink
// counters.
func (b *IdentityLinkBook) Stats() LinkStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	return LinkStats{
		Accounts:     len(b.accounts),
		ActiveLinks:  len(b.active),
		PendingLinks: len(b.pending),
		Completed:    b.completed,
		Unlinked:     b.unlinked,
	}
}

// Snapshot exports accounts, activated links, pending links (including absolute
// expiry and remaining attempts) and cumulative counters. The config and the
// injected clock are not part of the snapshot.
func (b *IdentityLinkBook) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snap := snapshotFile{
		Magic:          snapshotMagic,
		Version:        1,
		NextPendingSeq: b.nextSeq,
		Completed:      b.completed,
		Unlinked:       b.unlinked,
		Accounts:       make([]snapAccount, 0, len(b.accounts)),
		Active:         make([]snapActive, 0, len(b.active)),
		Pending:        make([]snapPending, 0, len(b.pending)),
	}

	for _, account := range b.accounts {
		snap.Accounts = append(snap.Accounts, snapAccount{
			ID:                 account.id,
			HasLocalCredential: account.hasLocalCredential,
		})
	}
	sort.Slice(snap.Accounts, func(i, j int) bool { return snap.Accounts[i].ID < snap.Accounts[j].ID })

	for _, link := range b.active {
		snap.Active = append(snap.Active, snapActive{
			AccountID: link.accountID,
			Issuer:    link.issuer,
			Subject:   link.subject,
		})
	}
	sort.Slice(snap.Active, func(i, j int) bool {
		if snap.Active[i].Issuer != snap.Active[j].Issuer {
			return snap.Active[i].Issuer < snap.Active[j].Issuer
		}
		if snap.Active[i].Subject != snap.Active[j].Subject {
			return snap.Active[i].Subject < snap.Active[j].Subject
		}
		return snap.Active[i].AccountID < snap.Active[j].AccountID
	})

	for _, pending := range b.pending {
		snap.Pending = append(snap.Pending, snapPending{
			ID:           pending.id,
			AccountID:    pending.accountID,
			Issuer:       pending.issuer,
			Subject:      pending.subject,
			Proof:        pending.proof,
			ExpiresAt:    pending.expiresAt,
			AttemptsLeft: pending.attemptsLeft,
		})
	}
	sort.Slice(snap.Pending, func(i, j int) bool { return snap.Pending[i].ID < snap.Pending[j].ID })

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole book state from a snapshot. A malformed or
// unrecognized payload returns ErrBadSnapshot and leaves the current contents
// intact; the receiver's config and injected clock are retained.
func (b *IdentityLinkBook) Restore(data []byte) error {
	var snap snapshotFile
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != 1 {
		return ErrBadSnapshot
	}
	if !snapshotConsistent(&snap) {
		return ErrBadSnapshot
	}

	accounts := make(map[string]*accountRecord, len(snap.Accounts))
	for _, entry := range snap.Accounts {
		accounts[entry.ID] = &accountRecord{id: entry.ID, hasLocalCredential: entry.HasLocalCredential}
	}

	active := make(map[identityKey]*activeRecord, len(snap.Active))
	occupancy := make(map[identityKey]occupant, len(snap.Active)+len(snap.Pending))
	for _, entry := range snap.Active {
		key := identityKey{Issuer: normalizeIssuer(entry.Issuer), Subject: entry.Subject}
		active[key] = &activeRecord{accountID: entry.AccountID, issuer: key.Issuer, subject: entry.Subject}
		occupancy[key] = occupant{accountID: entry.AccountID}
	}

	pending := make(map[string]*pendingRecord, len(snap.Pending))
	for _, entry := range snap.Pending {
		key := identityKey{Issuer: normalizeIssuer(entry.Issuer), Subject: entry.Subject}
		pending[entry.ID] = &pendingRecord{
			id:           entry.ID,
			accountID:    entry.AccountID,
			issuer:       key.Issuer,
			subject:      entry.Subject,
			proof:        entry.Proof,
			expiresAt:    entry.ExpiresAt,
			attemptsLeft: entry.AttemptsLeft,
		}
		occupancy[key] = occupant{accountID: entry.AccountID, pendingID: entry.ID}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.accounts = accounts
	b.active = active
	b.pending = pending
	b.occupancy = occupancy
	b.nextSeq = snap.NextPendingSeq
	b.completed = snap.Completed
	b.unlinked = snap.Unlinked
	return nil
}

// snapshotConsistent validates the structural invariants of a decoded snapshot
// before it is allowed to replace the live state.
func snapshotConsistent(snap *snapshotFile) bool {
	accountIDs := make(map[string]struct{}, len(snap.Accounts))
	for _, account := range snap.Accounts {
		if account.ID == "" {
			return false
		}
		if _, dup := accountIDs[account.ID]; dup {
			return false
		}
		accountIDs[account.ID] = struct{}{}
	}

	seenKeys := make(map[identityKey]struct{}, len(snap.Active)+len(snap.Pending))
	seenPendingIDs := make(map[string]struct{}, len(snap.Pending))

	for _, link := range snap.Active {
		if link.AccountID == "" || link.Issuer == "" || link.Subject == "" {
			return false
		}
		if _, ok := accountIDs[link.AccountID]; !ok {
			return false
		}
		key := identityKey{Issuer: normalizeIssuer(link.Issuer), Subject: link.Subject}
		if _, dup := seenKeys[key]; dup {
			return false
		}
		seenKeys[key] = struct{}{}
	}

	for _, pending := range snap.Pending {
		if pending.ID == "" || pending.AccountID == "" || pending.Issuer == "" || pending.Subject == "" {
			return false
		}
		if pending.AttemptsLeft < 0 || pending.ExpiresAt.IsZero() {
			return false
		}
		if _, dup := seenPendingIDs[pending.ID]; dup {
			return false
		}
		seenPendingIDs[pending.ID] = struct{}{}
		if _, ok := accountIDs[pending.AccountID]; !ok {
			return false
		}
		key := identityKey{Issuer: normalizeIssuer(pending.Issuer), Subject: pending.Subject}
		if _, dup := seenKeys[key]; dup {
			return false
		}
		seenKeys[key] = struct{}{}
	}

	return true
}
