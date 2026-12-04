package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrNotImplemented    = errors.New("not implemented")
	ErrInvalidRequest    = errors.New("invalid request")
	ErrBadConfig         = errors.New("bad config")
	ErrCredentialExists  = errors.New("credential exists")
	ErrSlotsFull         = errors.New("slots full")
	ErrUnknownCredential = errors.New("unknown credential")
	ErrBadSnapshot       = errors.New("bad snapshot")
)

type VaultConfig struct {
	PerRPSlots      int
	GlobalSlots     int
	RetentionWindow time.Duration
}

type CredentialRequest struct {
	RPID           string
	UserHandle     string
	UserName       string
	BackupEligible bool
}

type Credential struct {
	ID             string
	RPID           string
	UserHandle     string
	UserName       string
	BackupEligible bool
	CreatedAt      time.Time
	LastUsedAt     time.Time
	UseCount       int
	Sequence       uint64
}

type VaultStats struct {
	Credentials int
	RPs         int
	Evictions   int
	Protected   int
}

type ResidentCredentialVault struct {
	mu        sync.Mutex
	cfg       VaultConfig
	now       time.Time
	seq       uint64
	evictions int
	creds     map[string]*Credential
	byRP      map[string]map[string]*Credential
}

func validateConfig(cfg VaultConfig) bool {
	return cfg.PerRPSlots > 0 && cfg.GlobalSlots > 0 &&
		cfg.RetentionWindow > 0 && cfg.PerRPSlots <= cfg.GlobalSlots
}

func NewResidentCredentialVault(cfg VaultConfig) (*ResidentCredentialVault, error) {
	if !validateConfig(cfg) {
		return nil, ErrBadConfig
	}
	return &ResidentCredentialVault{
		cfg:   cfg,
		creds: make(map[string]*Credential),
		byRP:  make(map[string]map[string]*Credential),
	}, nil
}

func (v *ResidentCredentialVault) Config() VaultConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

func (v *ResidentCredentialVault) SetNow(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.now = now
}

func (v *ResidentCredentialVault) protectedLocked(c *Credential) bool {
	return c.LastUsedAt.Add(v.cfg.RetentionWindow).After(v.now)
}

func oldestEvictable(creds map[string]*Credential, excluded map[string]bool, protected func(*Credential) bool) (string, bool) {
	var best *Credential
	for id, c := range creds {
		if excluded[id] || protected(c) {
			continue
		}
		if best == nil || c.LastUsedAt.Before(best.LastUsedAt) ||
			(c.LastUsedAt.Equal(best.LastUsedAt) && c.Sequence < best.Sequence) {
			best = c
		}
	}
	if best == nil {
		return "", false
	}
	return best.ID, true
}

// planEvictionsLocked computes the victims needed so that, after adding
// `adding` credentials to rpID, both limits hold. It mutates nothing.
func (v *ResidentCredentialVault) planEvictionsLocked(rpID string, adding, perRP, global int) ([]string, error) {
	excluded := make(map[string]bool)
	var order []string
	rpCount := len(v.byRP[rpID]) + adding
	total := len(v.creds) + adding
	for rpCount > perRP {
		id, ok := oldestEvictable(v.byRP[rpID], excluded, v.protectedLocked)
		if !ok {
			return nil, ErrSlotsFull
		}
		excluded[id] = true
		order = append(order, id)
		rpCount--
		total--
	}
	for total > global {
		id, ok := oldestEvictable(v.creds, excluded, v.protectedLocked)
		if !ok {
			return nil, ErrSlotsFull
		}
		excluded[id] = true
		order = append(order, id)
		total--
	}
	return order, nil
}

func (v *ResidentCredentialVault) deleteLocked(id string) {
	c, ok := v.creds[id]
	if !ok {
		return
	}
	delete(v.creds, id)
	rpSet := v.byRP[c.RPID]
	delete(rpSet, id)
	if len(rpSet) == 0 {
		delete(v.byRP, c.RPID)
	}
}

func (v *ResidentCredentialVault) Register(req CredentialRequest) (Credential, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if req.RPID == "" || req.UserHandle == "" || req.UserName == "" {
		return Credential{}, ErrInvalidRequest
	}
	id := req.RPID + req.UserHandle
	if _, ok := v.creds[id]; ok {
		return Credential{}, ErrCredentialExists
	}
	victims, err := v.planEvictionsLocked(req.RPID, 1, v.cfg.PerRPSlots, v.cfg.GlobalSlots)
	if err != nil {
		return Credential{}, err
	}
	for _, vid := range victims {
		v.deleteLocked(vid)
		v.evictions++
	}
	v.seq++
	cred := &Credential{
		ID:             id,
		RPID:           req.RPID,
		UserHandle:     req.UserHandle,
		UserName:       req.UserName,
		BackupEligible: req.BackupEligible,
		CreatedAt:      v.now,
		LastUsedAt:     v.now,
		Sequence:       v.seq,
	}
	v.creds[id] = cred
	rpSet := v.byRP[req.RPID]
	if rpSet == nil {
		rpSet = make(map[string]*Credential)
		v.byRP[req.RPID] = rpSet
	}
	rpSet[id] = cred
	return *cred, nil
}

func (v *ResidentCredentialVault) Lookup(rpID, userHandle string) (Credential, bool) {
	return v.CredentialInfo(rpID + userHandle)
}

func (v *ResidentCredentialVault) CredentialInfo(credentialID string) (Credential, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	c, ok := v.creds[credentialID]
	if !ok {
		return Credential{}, false
	}
	return *c, true
}

func (v *ResidentCredentialVault) List(rpID string) []Credential {
	v.mu.Lock()
	defer v.mu.Unlock()
	rpSet := v.byRP[rpID]
	out := make([]Credential, 0, len(rpSet))
	for _, c := range rpSet {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out
}

func (v *ResidentCredentialVault) Touch(credentialID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	c, ok := v.creds[credentialID]
	if !ok {
		return ErrUnknownCredential
	}
	c.LastUsedAt = v.now
	c.UseCount++
	return nil
}

func (v *ResidentCredentialVault) Remove(credentialID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.creds[credentialID]; !ok {
		return ErrUnknownCredential
	}
	v.deleteLocked(credentialID)
	return nil
}

func (v *ResidentCredentialVault) SetLimits(perRP, global int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if perRP <= 0 || global <= 0 || perRP > global {
		return ErrInvalidRequest
	}
	excluded := make(map[string]bool)
	var order []string
	total := len(v.creds)
	for _, rpSet := range v.byRP {
		rpCount := len(rpSet)
		for rpCount > perRP {
			id, ok := oldestEvictable(rpSet, excluded, v.protectedLocked)
			if !ok {
				return ErrSlotsFull
			}
			excluded[id] = true
			order = append(order, id)
			rpCount--
			total--
		}
	}
	for total > global {
		id, ok := oldestEvictable(v.creds, excluded, v.protectedLocked)
		if !ok {
			return ErrSlotsFull
		}
		excluded[id] = true
		order = append(order, id)
		total--
	}
	for _, id := range order {
		v.deleteLocked(id)
		v.evictions++
	}
	v.cfg.PerRPSlots = perRP
	v.cfg.GlobalSlots = global
	return nil
}

func (v *ResidentCredentialVault) Stats() VaultStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	stats := VaultStats{
		Credentials: len(v.creds),
		RPs:         len(v.byRP),
		Evictions:   v.evictions,
	}
	for _, c := range v.creds {
		if v.protectedLocked(c) {
			stats.Protected++
		}
	}
	return stats
}

func (v *ResidentCredentialVault) SweepUnused(before time.Time) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	removed := 0
	for id, c := range v.creds {
		if c.LastUsedAt.Before(before) && !v.protectedLocked(c) {
			v.deleteLocked(id)
			removed++
		}
	}
	return removed
}

type vaultSnapshot struct {
	Config      VaultConfig  `json:"config"`
	Now         time.Time    `json:"now"`
	Seq         uint64       `json:"seq"`
	Evictions   int          `json:"evictions"`
	Credentials []Credential `json:"credentials"`
}

func (v *ResidentCredentialVault) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	snap := vaultSnapshot{
		Config:      v.cfg,
		Now:         v.now,
		Seq:         v.seq,
		Evictions:   v.evictions,
		Credentials: make([]Credential, 0, len(v.creds)),
	}
	for _, c := range v.creds {
		snap.Credentials = append(snap.Credentials, *c)
	}
	sort.Slice(snap.Credentials, func(i, j int) bool {
		return snap.Credentials[i].Sequence < snap.Credentials[j].Sequence
	})
	return json.Marshal(snap)
}

func (v *ResidentCredentialVault) Restore(data []byte) error {
	var snap vaultSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validateConfig(snap.Config) {
		return ErrBadSnapshot
	}
	creds := make(map[string]*Credential, len(snap.Credentials))
	byRP := make(map[string]map[string]*Credential)
	var maxSeq uint64
	for i := range snap.Credentials {
		c := snap.Credentials[i]
		if c.ID == "" || c.RPID == "" {
			return ErrBadSnapshot
		}
		if _, dup := creds[c.ID]; dup {
			return ErrBadSnapshot
		}
		stored := c
		creds[c.ID] = &stored
		rpSet := byRP[c.RPID]
		if rpSet == nil {
			rpSet = make(map[string]*Credential)
			byRP[c.RPID] = rpSet
		}
		rpSet[c.ID] = &stored
		if c.Sequence > maxSeq {
			maxSeq = c.Sequence
		}
	}
	if snap.Seq < maxSeq {
		return ErrBadSnapshot
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.cfg = snap.Config
	v.now = snap.Now
	v.seq = snap.Seq
	v.evictions = snap.Evictions
	v.creds = creds
	v.byRP = byRP
	return nil
}
