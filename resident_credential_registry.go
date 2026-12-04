package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

	credentials map[string]Credential
	slots       map[string]int
	generations map[slotKey]uint64
	exclusions  map[string]struct{}
	registerLog map[string]registerRecord
	assertLog   map[string]assertRecord

	registrations int
	replacements  int
	assertions    int
	denials       int
}

type slotKey struct {
	authenticatorID string
	rpID            string
	userHandle      string
}

type registerRecord struct {
	Request RegisterRequest
	Result  RegisterResult
}

type assertRecord struct {
	Request AssertionRequest
	Result  AssertionResult
}

// NewResidentCredentialRegistry creates an empty registry.
func NewResidentCredentialRegistry(cfg Config) *ResidentCredentialRegistry {
	return &ResidentCredentialRegistry{
		cfg:         cfg,
		credentials: make(map[string]Credential),
		slots:       make(map[string]int),
		generations: make(map[slotKey]uint64),
		exclusions:  make(map[string]struct{}),
		registerLog: make(map[string]registerRecord),
		assertLog:   make(map[string]assertRecord),
	}
}

// Config returns the configured limits.
func (r *ResidentCredentialRegistry) Config() Config {
	return r.cfg
}

// Register stores or replaces one resident credential.
func (r *ResidentCredentialRegistry) Register(req RegisterRequest) (RegisterResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg.MaxResidentSlots <= 0 {
		return RegisterResult{}, ErrInvalidConfig
	}
	if req.RequestID == "" || req.AuthenticatorID == "" || req.RPID == "" ||
		req.UserHandle == "" || req.CredentialID == "" {
		return RegisterResult{}, ErrInvalidRequest
	}
	if rec, ok := r.registerLog[req.RequestID]; ok {
		if rec.Request != req {
			r.denials++
			return RegisterResult{}, ErrRequestConflict
		}
		dup := rec.Result
		dup.Duplicate = true
		return dup, nil
	}
	if r.cfg.RequireUV && !req.UserVerified {
		r.denials++
		return RegisterResult{}, ErrUVRequired
	}
	if _, blocked := r.exclusions[req.CredentialID]; blocked {
		r.denials++
		return RegisterResult{}, ErrExcluded
	}

	key := slotKey{req.AuthenticatorID, req.RPID, req.UserHandle}
	if existing, ok := r.credentials[req.CredentialID]; ok {
		if existing.AuthenticatorID != req.AuthenticatorID ||
			existing.RPID != req.RPID || existing.UserHandle != req.UserHandle {
			r.denials++
			return RegisterResult{}, ErrCredentialExists
		}
	}

	replaced := false
	if old, ok := r.findBySlot(key); ok {
		delete(r.credentials, old.ID)
		replaced = true
	} else if r.slots[req.AuthenticatorID] >= r.cfg.MaxResidentSlots {
		r.denials++
		return RegisterResult{}, ErrSlotBudget
	} else {
		r.slots[req.AuthenticatorID]++
	}

	r.generations[key]++
	cred := Credential{
		ID:              req.CredentialID,
		AuthenticatorID: req.AuthenticatorID,
		RPID:            req.RPID,
		UserHandle:      req.UserHandle,
		UserVerified:    req.UserVerified,
		Generation:      r.generations[key],
	}
	r.credentials[cred.ID] = cred

	if replaced {
		r.replacements++
	} else {
		r.registrations++
	}
	res := RegisterResult{
		Credential: cred,
		Replaced:   replaced,
		SlotsUsed:  r.slots[req.AuthenticatorID],
	}
	r.registerLog[req.RequestID] = registerRecord{Request: req, Result: res}
	return res, nil
}

func (r *ResidentCredentialRegistry) findBySlot(key slotKey) (Credential, bool) {
	for _, cred := range r.credentials {
		if cred.AuthenticatorID == key.authenticatorID &&
			cred.RPID == key.rpID && cred.UserHandle == key.userHandle {
			return cred, true
		}
	}
	return Credential{}, false
}

// Authenticate checks one assertion against a resident credential.
func (r *ResidentCredentialRegistry) Authenticate(req AssertionRequest) (AssertionResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg.MaxResidentSlots <= 0 {
		return AssertionResult{}, ErrInvalidConfig
	}
	if req.RequestID == "" {
		return AssertionResult{}, ErrInvalidRequest
	}
	if rec, ok := r.assertLog[req.RequestID]; ok {
		if rec.Request != req {
			r.denials++
			return AssertionResult{}, ErrRequestConflict
		}
		dup := rec.Result
		dup.Duplicate = true
		return dup, nil
	}
	if r.cfg.RequireUV && !req.UserVerified {
		r.denials++
		return AssertionResult{}, ErrUVRequired
	}
	cred, ok := r.credentials[req.CredentialID]
	if !ok {
		r.denials++
		return AssertionResult{}, ErrCredentialNotFound
	}
	if cred.RPID != req.RPID || cred.UserHandle != req.UserHandle {
		r.denials++
		return AssertionResult{}, ErrCredentialMismatch
	}

	cred.UseCount++
	r.credentials[cred.ID] = cred
	r.assertions++
	res := AssertionResult{Credential: cred, UseCount: cred.UseCount}
	r.assertLog[req.RequestID] = assertRecord{Request: req, Result: res}
	return res, nil
}

// Remove deletes every credential of one user handle for one relying party.
func (r *ResidentCredentialRegistry) Remove(rpID, userHandle string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var doomed []string
	for id, cred := range r.credentials {
		if cred.RPID == rpID && cred.UserHandle == userHandle {
			doomed = append(doomed, id)
		}
	}
	if len(doomed) == 0 {
		return ErrCredentialNotFound
	}
	for _, id := range doomed {
		r.releaseSlot(r.credentials[id].AuthenticatorID)
		delete(r.credentials, id)
	}
	return nil
}

// Revoke deletes one credential by id.
func (r *ResidentCredentialRegistry) Revoke(credentialID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	cred, ok := r.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	r.releaseSlot(cred.AuthenticatorID)
	delete(r.credentials, credentialID)
	return nil
}

func (r *ResidentCredentialRegistry) releaseSlot(authenticatorID string) {
	r.slots[authenticatorID]--
	if r.slots[authenticatorID] <= 0 {
		delete(r.slots, authenticatorID)
	}
}

// AddExclusion blocks one credential id from future registration.
func (r *ResidentCredentialRegistry) AddExclusion(credentialID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exclusions[credentialID] = struct{}{}
	return nil
}

// RemoveExclusion lifts one credential id exclusion.
func (r *ResidentCredentialRegistry) RemoveExclusion(credentialID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.exclusions, credentialID)
	return nil
}

// Excluded reports whether a credential id is excluded.
func (r *ResidentCredentialRegistry) Excluded(credentialID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.exclusions[credentialID]
	return ok
}

// Discoverable returns the active credentials of one relying party.
func (r *ResidentCredentialRegistry) Discoverable(rpID string) []Credential {
	r.mu.Lock()
	defer r.mu.Unlock()

	var list []Credential
	for _, cred := range r.credentials {
		if cred.RPID == rpID {
			list = append(list, cred)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.AuthenticatorID != b.AuthenticatorID {
			return a.AuthenticatorID < b.AuthenticatorID
		}
		if a.UserHandle != b.UserHandle {
			return a.UserHandle < b.UserHandle
		}
		return a.ID < b.ID
	})
	return list
}

// SlotsUsed returns the resident slots used by one authenticator.
func (r *ResidentCredentialRegistry) SlotsUsed(authenticatorID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.slots[authenticatorID]
}

// Lookup returns one credential by id.
func (r *ResidentCredentialRegistry) Lookup(credentialID string) (Credential, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cred, ok := r.credentials[credentialID]
	return cred, ok
}

// Stats returns registry counters.
func (r *ResidentCredentialRegistry) Stats() RegistryStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RegistryStats{
		Authenticators: len(r.slots),
		Credentials:    len(r.credentials),
		Registrations:  r.registrations,
		Replacements:   r.replacements,
		Assertions:     r.assertions,
		Denials:        r.denials,
		Exclusions:     len(r.exclusions),
	}
}

type generationEntry struct {
	AuthenticatorID string
	RPID            string
	UserHandle      string
	Generation      uint64
}

type registrySnapshot struct {
	Credentials   []Credential
	Slots         map[string]int
	Generations   []generationEntry
	Exclusions    []string
	RegisterLog   []registerRecord
	AssertLog     []assertRecord
	Registrations int
	Replacements  int
	Assertions    int
	Denials       int
}

// Snapshot serializes the whole registry.
func (r *ResidentCredentialRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snap := registrySnapshot{
		Slots:         make(map[string]int, len(r.slots)),
		Registrations: r.registrations,
		Replacements:  r.replacements,
		Assertions:    r.assertions,
		Denials:       r.denials,
	}
	for _, cred := range r.credentials {
		snap.Credentials = append(snap.Credentials, cred)
	}
	for id, used := range r.slots {
		snap.Slots[id] = used
	}
	for key, gen := range r.generations {
		snap.Generations = append(snap.Generations, generationEntry{
			AuthenticatorID: key.authenticatorID,
			RPID:            key.rpID,
			UserHandle:      key.userHandle,
			Generation:      gen,
		})
	}
	for id := range r.exclusions {
		snap.Exclusions = append(snap.Exclusions, id)
	}
	for _, rec := range r.registerLog {
		snap.RegisterLog = append(snap.RegisterLog, rec)
	}
	for _, rec := range r.assertLog {
		snap.AssertLog = append(snap.AssertLog, rec)
	}
	return json.Marshal(snap)
}

// Restore replaces the whole registry from a snapshot.
func (r *ResidentCredentialRegistry) Restore(data []byte) error {
	var snap registrySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	credentials := make(map[string]Credential, len(snap.Credentials))
	slots := make(map[string]int)
	for _, cred := range snap.Credentials {
		if cred.ID == "" || cred.AuthenticatorID == "" || cred.RPID == "" ||
			cred.UserHandle == "" || cred.Generation == 0 || cred.UseCount < 0 {
			return ErrBadSnapshot
		}
		if _, dup := credentials[cred.ID]; dup {
			return ErrBadSnapshot
		}
		credentials[cred.ID] = cred
		slots[cred.AuthenticatorID]++
	}
	if len(snap.Slots) != len(slots) {
		return ErrBadSnapshot
	}
	for id, used := range snap.Slots {
		if used <= 0 || slots[id] != used {
			return ErrBadSnapshot
		}
	}
	generations := make(map[slotKey]uint64, len(snap.Generations))
	for _, entry := range snap.Generations {
		if entry.AuthenticatorID == "" || entry.RPID == "" ||
			entry.UserHandle == "" || entry.Generation == 0 {
			return ErrBadSnapshot
		}
		key := slotKey{entry.AuthenticatorID, entry.RPID, entry.UserHandle}
		if _, dup := generations[key]; dup {
			return ErrBadSnapshot
		}
		generations[key] = entry.Generation
	}
	exclusions := make(map[string]struct{}, len(snap.Exclusions))
	for _, id := range snap.Exclusions {
		exclusions[id] = struct{}{}
	}
	registerLog := make(map[string]registerRecord, len(snap.RegisterLog))
	for _, rec := range snap.RegisterLog {
		if rec.Request.RequestID == "" {
			return ErrBadSnapshot
		}
		if _, dup := registerLog[rec.Request.RequestID]; dup {
			return ErrBadSnapshot
		}
		registerLog[rec.Request.RequestID] = rec
	}
	assertLog := make(map[string]assertRecord, len(snap.AssertLog))
	for _, rec := range snap.AssertLog {
		if rec.Request.RequestID == "" {
			return ErrBadSnapshot
		}
		if _, dup := assertLog[rec.Request.RequestID]; dup {
			return ErrBadSnapshot
		}
		assertLog[rec.Request.RequestID] = rec
	}
	if snap.Registrations < 0 || snap.Replacements < 0 || snap.Assertions < 0 || snap.Denials < 0 {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.credentials = credentials
	r.slots = slots
	r.generations = generations
	r.exclusions = exclusions
	r.registerLog = registerLog
	r.assertLog = assertLog
	r.registrations = snap.Registrations
	r.replacements = snap.Replacements
	r.assertions = snap.Assertions
	r.denials = snap.Denials
	return nil
}
