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

const (
	snapshotMagic   = "gsb/batch59-go-safety-auth-09/account-link-registry"
	snapshotVersion = 1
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

type identityKey struct {
	Provider string
	Subject  string
	TenantID string
}

type bindingRecord struct {
	Identity Identity
	LinkedAt time.Time
}

type accountRecord struct {
	AccountID  string
	TenantID   string
	Bindings   map[identityKey]bindingRecord
	PrimaryKey identityKey
	HasPrimary bool
}

type grantRecord struct {
	Grant LinkGrant
	Proof string
	Key   identityKey
	Seq   uint64
}

type snapshotFile struct {
	Magic        string            `json:"magic"`
	Version      int               `json:"version"`
	Config       AccountLinkConfig `json:"config"`
	Now          time.Time         `json:"now"`
	NextGrantSeq uint64            `json:"next_grant_seq"`
	Stats        LinkStats         `json:"stats"`
	Accounts     []snapshotAccount `json:"accounts"`
	Grants       []snapshotGrant   `json:"grants"`
}

type snapshotAccount struct {
	AccountID  string            `json:"account_id"`
	TenantID   string            `json:"tenant_id"`
	HasPrimary bool              `json:"has_primary"`
	Primary    Identity          `json:"primary"`
	Bindings   []snapshotBinding `json:"bindings"`
}

type snapshotBinding struct {
	Identity Identity  `json:"identity"`
	LinkedAt time.Time `json:"linked_at"`
}

type snapshotGrant struct {
	GrantID   string    `json:"grant_id"`
	AccountID string    `json:"account_id"`
	Identity  Identity  `json:"identity"`
	ExpiresAt time.Time `json:"expires_at"`
	Attempts  int       `json:"attempts"`
	Locked    bool      `json:"locked"`
	Used      bool      `json:"used"`
	Proof     string    `json:"proof"`
	Seq       uint64    `json:"seq"`
}

type restoredState struct {
	cfg            AccountLinkConfig
	now            time.Time
	accounts       map[string]*accountRecord
	identityOwners map[identityKey]string
	grants         map[string]*grantRecord
	nextGrantSeq   uint64
	stats          LinkStats
}

// AccountLinkRegistry owns accounts, identity bindings and pending grants.
type AccountLinkRegistry struct {
	cfg AccountLinkConfig
	mu  sync.Mutex

	now      time.Time
	hasClock bool

	accounts       map[string]*accountRecord
	identityOwners map[identityKey]string
	grants         map[string]*grantRecord
	nextGrantSeq   uint64
	stats          LinkStats
}

// NewAccountLinkRegistry builds an empty registry.
func NewAccountLinkRegistry(cfg AccountLinkConfig) *AccountLinkRegistry {
	return &AccountLinkRegistry{
		cfg:            cfg,
		accounts:       make(map[string]*accountRecord),
		identityOwners: make(map[identityKey]string),
		grants:         make(map[string]*grantRecord),
	}
}

// Config returns the budgets the registry was built with.
func (r *AccountLinkRegistry) Config() AccountLinkConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow sets the logical time used for expiry decisions.
func (r *AccountLinkRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
	r.hasClock = true
}

func configValid(cfg AccountLinkConfig) bool {
	return cfg.MaxIdentitiesPerAccount > 0 &&
		cfg.MaxProofAttempts > 0 &&
		cfg.DefaultGrantTTL > 0
}

func normalizeToken(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", ErrInvalidRequest
	}
	return value, nil
}

func normalizeIdentity(id Identity) (Identity, identityKey, error) {
	normalized := Identity{
		Provider: strings.ToLower(strings.TrimSpace(id.Provider)),
		Subject:  strings.TrimSpace(id.Subject),
		TenantID: strings.TrimSpace(id.TenantID),
	}
	if normalized.Provider == "" || normalized.Subject == "" || normalized.TenantID == "" {
		return Identity{}, identityKey{}, ErrInvalidRequest
	}
	key := identityKey{
		Provider: normalized.Provider,
		Subject:  normalized.Subject,
		TenantID: normalized.TenantID,
	}
	return normalized, key, nil
}

func (r *AccountLinkRegistry) currentNowLocked() time.Time {
	if r.hasClock {
		return r.now
	}
	return time.Now()
}

// CreateAccount registers one local account inside a tenant.
func (r *AccountLinkRegistry) CreateAccount(accountID, tenantID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !configValid(r.cfg) {
		return ErrBadConfig
	}
	accountID, err := normalizeToken(accountID)
	if err != nil {
		return err
	}
	tenantID, err = normalizeToken(tenantID)
	if err != nil {
		return err
	}
	if _, exists := r.accounts[accountID]; exists {
		return ErrAccountExists
	}

	r.accounts[accountID] = &accountRecord{
		AccountID: accountID,
		TenantID:  tenantID,
		Bindings:  make(map[identityKey]bindingRecord),
	}
	r.stats.Accounts++
	return nil
}

// StartLink issues a one-time grant to bind an external identity.
func (r *AccountLinkRegistry) StartLink(accountID string, id Identity, proof string) (LinkGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !configValid(r.cfg) {
		return LinkGrant{}, ErrBadConfig
	}
	accountID, err := normalizeToken(accountID)
	if err != nil {
		return LinkGrant{}, err
	}
	account, exists := r.accounts[accountID]
	if !exists {
		return LinkGrant{}, ErrUnknownAccount
	}
	if proof == "" {
		return LinkGrant{}, ErrInvalidRequest
	}

	identity, key, err := normalizeIdentity(id)
	if err != nil {
		return LinkGrant{}, err
	}
	if identity.TenantID != account.TenantID {
		return LinkGrant{}, ErrTenantMismatch
	}
	if owner, bound := r.identityOwners[key]; bound {
		if owner != account.AccountID {
			return LinkGrant{}, ErrIdentityBound
		}
		return LinkGrant{}, ErrAlreadyLinked
	}
	if len(account.Bindings) >= r.cfg.MaxIdentitiesPerAccount {
		return LinkGrant{}, ErrIdentityBudget
	}

	now := r.currentNowLocked()
	var reusable *grantRecord
	for _, grant := range r.grants {
		if grant.Grant.AccountID != account.AccountID || grant.Key != key || grant.Grant.Used {
			continue
		}
		if !now.Before(grant.Grant.ExpiresAt) {
			continue
		}
		if reusable == nil || grant.Seq > reusable.Seq {
			reusable = grant
		}
	}
	if reusable != nil {
		return reusable.Grant, nil
	}

	r.nextGrantSeq++
	grant := LinkGrant{
		GrantID:   fmt.Sprintf("account-link-grant-%d", r.nextGrantSeq),
		AccountID: account.AccountID,
		Identity:  identity,
		ExpiresAt: now.Add(r.cfg.DefaultGrantTTL),
	}
	record := &grantRecord{
		Grant: grant,
		Proof: proof,
		Key:   key,
		Seq:   r.nextGrantSeq,
	}
	r.grants[grant.GrantID] = record
	r.stats.GrantsIssued++
	return record.Grant, nil
}

// ConfirmLink consumes a grant and creates the identity binding.
func (r *AccountLinkRegistry) ConfirmLink(grantID, proof string) (LinkRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	grant, exists := r.grants[grantID]
	if !exists {
		return LinkRecord{}, ErrGrantNotFound
	}
	if grant.Grant.Used {
		return LinkRecord{}, ErrGrantUsed
	}
	if grant.Grant.Locked {
		return LinkRecord{}, ErrGrantLocked
	}

	now := r.currentNowLocked()
	if !now.Before(grant.Grant.ExpiresAt) {
		return LinkRecord{}, ErrGrantExpired
	}
	if grant.Proof != proof {
		grant.Grant.Attempts++
		if grant.Grant.Attempts >= r.cfg.MaxProofAttempts {
			grant.Grant.Locked = true
		}
		return LinkRecord{}, ErrBadProof
	}

	account := r.accounts[grant.Grant.AccountID]
	if account == nil {
		return LinkRecord{}, ErrUnknownAccount
	}
	key := grant.Key

	if owner, bound := r.identityOwners[key]; bound && owner != account.AccountID {
		return LinkRecord{}, ErrIdentityBound
	}
	if _, linked := account.Bindings[key]; linked {
		return LinkRecord{}, ErrAlreadyLinked
	}
	if len(account.Bindings) >= r.cfg.MaxIdentitiesPerAccount {
		return LinkRecord{}, ErrIdentityBudget
	}

	if !account.HasPrimary || len(account.Bindings) == 0 {
		account.HasPrimary = true
		account.PrimaryKey = key
	}
	account.Bindings[key] = bindingRecord{
		Identity: grant.Grant.Identity,
		LinkedAt: now,
	}
	r.identityOwners[key] = account.AccountID
	grant.Grant.Used = true
	r.stats.Linked++
	r.stats.Confirmations++

	return LinkRecord{
		AccountID: account.AccountID,
		Identity:  grant.Grant.Identity,
		LinkedAt:  now,
	}, nil
}

// LinkGrantInfo returns one grant by id.
func (r *AccountLinkRegistry) LinkGrantInfo(grantID string) (LinkGrant, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	grant, exists := r.grants[grantID]
	if !exists {
		return LinkGrant{}, false
	}
	return grant.Grant, true
}

// Unlink removes one identity binding from an account.
func (r *AccountLinkRegistry) Unlink(accountID string, id Identity) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	accountID, err := normalizeToken(accountID)
	if err != nil {
		return err
	}
	account, exists := r.accounts[accountID]
	if !exists {
		return ErrUnknownAccount
	}
	identity, key, err := normalizeIdentity(id)
	if err != nil {
		return err
	}
	if identity.TenantID != account.TenantID {
		return ErrTenantMismatch
	}
	if _, linked := account.Bindings[key]; !linked {
		return ErrNotLinked
	}
	if len(account.Bindings) == 1 {
		return ErrLastIdentity
	}
	if account.HasPrimary && account.PrimaryKey == key {
		return ErrPrimaryIdentity
	}

	delete(account.Bindings, key)
	delete(r.identityOwners, key)
	r.stats.Unlinks++
	return nil
}

// SetPrimary promotes one linked identity to primary.
func (r *AccountLinkRegistry) SetPrimary(accountID string, id Identity) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	accountID, err := normalizeToken(accountID)
	if err != nil {
		return err
	}
	account, exists := r.accounts[accountID]
	if !exists {
		return ErrUnknownAccount
	}
	identity, key, err := normalizeIdentity(id)
	if err != nil {
		return err
	}
	if identity.TenantID != account.TenantID {
		return ErrTenantMismatch
	}
	if _, linked := account.Bindings[key]; !linked {
		return ErrNotLinked
	}

	account.HasPrimary = true
	account.PrimaryKey = key
	return nil
}

// Primary returns the primary identity of an account.
func (r *AccountLinkRegistry) Primary(accountID string) (Identity, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	accountID = strings.TrimSpace(accountID)
	account, exists := r.accounts[accountID]
	if !exists || !account.HasPrimary {
		return Identity{}, false
	}
	binding, exists := account.Bindings[account.PrimaryKey]
	if !exists {
		return Identity{}, false
	}
	return binding.Identity, true
}

// AccountInfo returns the identities and primary identity of an account.
func (r *AccountLinkRegistry) AccountInfo(accountID string) (AccountInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	accountID = strings.TrimSpace(accountID)
	account, exists := r.accounts[accountID]
	if !exists {
		return AccountInfo{}, false
	}

	identities := make([]Identity, 0, len(account.Bindings))
	for _, binding := range account.Bindings {
		identities = append(identities, binding.Identity)
	}
	sort.Slice(identities, func(i, j int) bool {
		if identities[i].Provider != identities[j].Provider {
			return identities[i].Provider < identities[j].Provider
		}
		if identities[i].Subject != identities[j].Subject {
			return identities[i].Subject < identities[j].Subject
		}
		return identities[i].TenantID < identities[j].TenantID
	})

	info := AccountInfo{
		AccountID:  account.AccountID,
		TenantID:   account.TenantID,
		Identities: identities,
		HasPrimary: account.HasPrimary,
	}
	if account.HasPrimary {
		if primary, exists := account.Bindings[account.PrimaryKey]; exists {
			info.Primary = primary.Identity
		} else {
			info.HasPrimary = false
		}
	}
	return info, true
}

// Stats returns cumulative counters.
func (r *AccountLinkRegistry) Stats() LinkStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// SweepExpired drops expired grants and returns how many were removed.
func (r *AccountLinkRegistry) SweepExpired() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.currentNowLocked()
	removed := 0
	for grantID, grant := range r.grants {
		if !now.Before(grant.Grant.ExpiresAt) {
			delete(r.grants, grantID)
			removed++
		}
	}
	r.stats.Sweeps += removed
	return removed
}

// Snapshot exports accounts, bindings, grants and the logical time.
func (r *AccountLinkRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotFile{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Config:       r.cfg,
		Now:          r.currentNowLocked(),
		NextGrantSeq: r.nextGrantSeq,
		Stats:        r.stats,
		Accounts:     make([]snapshotAccount, 0, len(r.accounts)),
		Grants:       make([]snapshotGrant, 0, len(r.grants)),
	}

	for _, account := range r.accounts {
		accountSnapshot := snapshotAccount{
			AccountID:  account.AccountID,
			TenantID:   account.TenantID,
			HasPrimary: account.HasPrimary,
			Bindings:   make([]snapshotBinding, 0, len(account.Bindings)),
		}
		if account.HasPrimary {
			if primary, exists := account.Bindings[account.PrimaryKey]; exists {
				accountSnapshot.Primary = primary.Identity
			}
		}
		for _, binding := range account.Bindings {
			accountSnapshot.Bindings = append(accountSnapshot.Bindings, snapshotBinding{
				Identity: binding.Identity,
				LinkedAt: binding.LinkedAt,
			})
		}
		sort.Slice(accountSnapshot.Bindings, func(i, j int) bool {
			left := accountSnapshot.Bindings[i].Identity
			right := accountSnapshot.Bindings[j].Identity
			if left.Provider != right.Provider {
				return left.Provider < right.Provider
			}
			return left.Subject < right.Subject
		})
		snapshot.Accounts = append(snapshot.Accounts, accountSnapshot)
	}
	sort.Slice(snapshot.Accounts, func(i, j int) bool {
		return snapshot.Accounts[i].AccountID < snapshot.Accounts[j].AccountID
	})

	for _, grant := range r.grants {
		snapshot.Grants = append(snapshot.Grants, snapshotGrant{
			GrantID:   grant.Grant.GrantID,
			AccountID: grant.Grant.AccountID,
			Identity:  grant.Grant.Identity,
			ExpiresAt: grant.Grant.ExpiresAt,
			Attempts:  grant.Grant.Attempts,
			Locked:    grant.Grant.Locked,
			Used:      grant.Grant.Used,
			Proof:     grant.Proof,
			Seq:       grant.Seq,
		})
	}
	sort.Slice(snapshot.Grants, func(i, j int) bool {
		return snapshot.Grants[i].GrantID < snapshot.Grants[j].GrantID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func buildRestoredState(snapshot *snapshotFile) (*restoredState, error) {
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if !configValid(snapshot.Config) || snapshot.Now.IsZero() {
		return nil, ErrBadSnapshot
	}

	state := &restoredState{
		cfg:            snapshot.Config,
		now:            snapshot.Now,
		accounts:       make(map[string]*accountRecord, len(snapshot.Accounts)),
		identityOwners: make(map[identityKey]string),
		grants:         make(map[string]*grantRecord, len(snapshot.Grants)),
		nextGrantSeq:   snapshot.NextGrantSeq,
		stats:          snapshot.Stats,
	}

	accountIDs := make(map[string]struct{}, len(snapshot.Accounts))
	for _, entry := range snapshot.Accounts {
		accountID, err := normalizeToken(entry.AccountID)
		if err != nil {
			return nil, ErrBadSnapshot
		}
		tenantID, err := normalizeToken(entry.TenantID)
		if err != nil {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := accountIDs[accountID]; duplicate {
			return nil, ErrBadSnapshot
		}
		accountIDs[accountID] = struct{}{}

		account := &accountRecord{
			AccountID:  accountID,
			TenantID:   tenantID,
			Bindings:   make(map[identityKey]bindingRecord, len(entry.Bindings)),
			HasPrimary: entry.HasPrimary,
		}
		bindingKeys := make(map[identityKey]struct{}, len(entry.Bindings))
		for _, binding := range entry.Bindings {
			identity, key, err := normalizeIdentity(binding.Identity)
			if err != nil || identity.TenantID != tenantID {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := bindingKeys[key]; duplicate {
				return nil, ErrBadSnapshot
			}
			bindingKeys[key] = struct{}{}
			if owner, occupied := state.identityOwners[key]; occupied && owner != accountID {
				return nil, ErrBadSnapshot
			}
			state.identityOwners[key] = accountID
			account.Bindings[key] = bindingRecord{Identity: identity, LinkedAt: binding.LinkedAt}
		}

		if entry.HasPrimary {
			_, primaryKey, err := normalizeIdentity(entry.Primary)
			if err != nil || entry.Primary.TenantID != tenantID {
				return nil, ErrBadSnapshot
			}
			if _, exists := account.Bindings[primaryKey]; !exists {
				return nil, ErrBadSnapshot
			}
			account.PrimaryKey = primaryKey
		}
		state.accounts[accountID] = account
	}

	grantIDs := make(map[string]struct{}, len(snapshot.Grants))
	grantSeqs := make(map[uint64]struct{}, len(snapshot.Grants))
	var maxGrantSeq uint64
	for _, entry := range snapshot.Grants {
		if entry.GrantID == "" {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := grantIDs[entry.GrantID]; duplicate {
			return nil, ErrBadSnapshot
		}
		grantIDs[entry.GrantID] = struct{}{}

		accountID, err := normalizeToken(entry.AccountID)
		if err != nil {
			return nil, ErrBadSnapshot
		}
		account, exists := state.accounts[accountID]
		if !exists {
			return nil, ErrBadSnapshot
		}
		identity, key, err := normalizeIdentity(entry.Identity)
		if err != nil || identity.TenantID != account.TenantID {
			return nil, ErrBadSnapshot
		}
		if entry.ExpiresAt.IsZero() || entry.Proof == "" || entry.Attempts < 0 || entry.Seq == 0 {
			return nil, ErrBadSnapshot
		}
		if entry.Locked && entry.Attempts < snapshot.Config.MaxProofAttempts {
			return nil, ErrBadSnapshot
		}
		if !entry.Locked && entry.Attempts >= snapshot.Config.MaxProofAttempts {
			return nil, ErrBadSnapshot
		}
		if entry.Used && entry.Locked {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := grantSeqs[entry.Seq]; duplicate {
			return nil, ErrBadSnapshot
		}
		grantSeqs[entry.Seq] = struct{}{}
		if entry.Seq > maxGrantSeq {
			maxGrantSeq = entry.Seq
		}

		state.grants[entry.GrantID] = &grantRecord{
			Grant: LinkGrant{
				GrantID:   entry.GrantID,
				AccountID: accountID,
				Identity:  identity,
				ExpiresAt: entry.ExpiresAt,
				Attempts:  entry.Attempts,
				Locked:    entry.Locked,
				Used:      entry.Used,
			},
			Proof: entry.Proof,
			Key:   key,
			Seq:   entry.Seq,
		}
	}
	if snapshot.NextGrantSeq < maxGrantSeq {
		return nil, ErrBadSnapshot
	}

	return state, nil
}

// Restore replaces the whole registry from a snapshot.
func (r *AccountLinkRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	state, err := buildRestoredState(&snapshot)
	if err != nil {
		return err
	}

	r.mu.Lock()
	r.cfg = state.cfg
	r.now = state.now
	r.hasClock = true
	r.accounts = state.accounts
	r.identityOwners = state.identityOwners
	r.grants = state.grants
	r.nextGrantSeq = state.nextGrantSeq
	r.stats = state.stats
	r.mu.Unlock()
	return nil
}

// Reset clears every account, binding, grant and counter while keeping the config.
func (r *AccountLinkRegistry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.accounts = make(map[string]*accountRecord)
	r.identityOwners = make(map[identityKey]string)
	r.grants = make(map[string]*grantRecord)
	r.nextGrantSeq = 0
	r.stats = LinkStats{}
}
