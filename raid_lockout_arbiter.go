package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the lockout arbiter.
var (
	ErrInvalidLockout  = errors.New("invalid lockout")
	ErrLockoutExists   = errors.New("lockout already exists")
	ErrLockoutLimit    = errors.New("lockout limit reached")
	ErrLockoutNotFound = errors.New("lockout not found")
	ErrLockoutExpired  = errors.New("lockout expired")
	ErrInvalidPlayer   = errors.New("invalid player")
	ErrMemberLimit     = errors.New("member limit reached")
	ErrNotMember       = errors.New("player is not a member")
	ErrInvalidBoss     = errors.New("invalid boss")
	ErrBossLimit       = errors.New("boss limit reached")
	ErrDuplicateBoss   = errors.New("duplicate boss")
	ErrBoundElsewhere  = errors.New("player bound to another lockout")
	ErrAlreadyExtended = errors.New("lockout already extended")
	ErrBadSnapshot     = errors.New("malformed lockout snapshot")
)

// Lockout states.
const (
	LockoutOpen    = "open"
	LockoutExpired = "expired"
)

// LockoutConfig carries the hard limits of the arbiter.
type LockoutConfig struct {
	MaxLockouts int
	MaxMembers  int
	MaxBosses   int
}

// LockoutSpec is the creation input for one raid lockout.
type LockoutSpec struct {
	LockoutID string
	OwnerID   string
	BossIDs   []string
}

// LockoutState is the observable state of one raid lockout.
type LockoutState struct {
	LockoutID  string
	OwnerID    string
	Generation uint64
	State      string
	BossIDs    []string
	Members    []string
	Claims     map[string][]string
	Extended   bool
}

// ClaimResult reports one boss claim.
type ClaimResult struct {
	LockoutID    string
	PlayerID     string
	BossID       string
	NewlyClaimed bool
	ClaimCount   int
}

// BindingState reports the lockout a player is bound to.
type BindingState struct {
	PlayerID   string
	LockoutID  string
	Generation uint64
}

// ResetReport reports one weekly reset transition.
type ResetReport struct {
	Generation      uint64
	Expired         []string
	Survived        []string
	ClearedBindings int
}

type lockoutRecord struct {
	id         string
	owner      string
	generation uint64
	bossIDs    []string
	bossSet    map[string]bool
	members    map[string]bool
	claims     map[string]map[string]bool
	extended   bool
	expired    bool
}

// RaidLockoutArbiter owns raid lockouts, boss claims and player bindings.
type RaidLockoutArbiter struct {
	cfg LockoutConfig

	mu                sync.Mutex
	currentGeneration uint64
	lockouts          map[string]*lockoutRecord
	bindings          map[string]string
}

// NewRaidLockoutArbiter builds an empty arbiter with the given limits.
func NewRaidLockoutArbiter(cfg LockoutConfig) *RaidLockoutArbiter {
	return &RaidLockoutArbiter{
		cfg:               cfg,
		currentGeneration: 1,
		lockouts:          make(map[string]*lockoutRecord),
		bindings:          make(map[string]string),
	}
}

// Config returns the limits the arbiter was built with.
func (a *RaidLockoutArbiter) Config() LockoutConfig {
	return a.cfg
}

// CurrentGeneration returns the active reset generation.
func (a *RaidLockoutArbiter) CurrentGeneration() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentGeneration
}

// StartLockout creates one open lockout and enrolls its owner.
func (a *RaidLockoutArbiter) StartLockout(spec LockoutSpec) (LockoutState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(spec.LockoutID) {
		return LockoutState{}, ErrInvalidLockout
	}
	if !hasText(spec.OwnerID) {
		return LockoutState{}, ErrInvalidPlayer
	}
	if len(spec.BossIDs) == 0 {
		return LockoutState{}, ErrInvalidBoss
	}

	bossSet := make(map[string]bool, len(spec.BossIDs))
	for _, bossID := range spec.BossIDs {
		if !hasText(bossID) {
			return LockoutState{}, ErrInvalidBoss
		}
		if bossSet[bossID] {
			return LockoutState{}, ErrDuplicateBoss
		}
		bossSet[bossID] = true
	}
	if len(spec.BossIDs) > a.cfg.MaxBosses {
		return LockoutState{}, ErrBossLimit
	}
	if _, exists := a.lockouts[spec.LockoutID]; exists {
		return LockoutState{}, ErrLockoutExists
	}
	if a.liveLockoutCountLocked() >= a.cfg.MaxLockouts {
		return LockoutState{}, ErrLockoutLimit
	}
	if a.cfg.MaxMembers < 1 {
		return LockoutState{}, ErrMemberLimit
	}

	record := &lockoutRecord{
		id:         spec.LockoutID,
		owner:      spec.OwnerID,
		generation: a.currentGeneration,
		bossIDs:    append([]string(nil), spec.BossIDs...),
		bossSet:    bossSet,
		members:    map[string]bool{spec.OwnerID: true},
		claims:     make(map[string]map[string]bool),
	}
	a.lockouts[record.id] = record
	return record.state(), nil
}

// JoinLockout adds one player to a live lockout.
func (a *RaidLockoutArbiter) JoinLockout(lockoutID, playerID string) (LockoutState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) {
		return LockoutState{}, ErrInvalidLockout
	}
	if !hasText(playerID) {
		return LockoutState{}, ErrInvalidPlayer
	}
	l, err := a.lockoutLocked(lockoutID)
	if err != nil {
		return LockoutState{}, err
	}
	if l.expired {
		return LockoutState{}, ErrLockoutExpired
	}
	if l.members[playerID] {
		return l.state(), nil
	}
	if len(l.members) >= a.cfg.MaxMembers {
		return LockoutState{}, ErrMemberLimit
	}
	l.members[playerID] = true
	return l.state(), nil
}

// LeaveLockout removes one player from a live lockout.
func (a *RaidLockoutArbiter) LeaveLockout(lockoutID, playerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) {
		return ErrInvalidLockout
	}
	if !hasText(playerID) {
		return ErrInvalidPlayer
	}
	l, err := a.lockoutLocked(lockoutID)
	if err != nil {
		return err
	}
	if !l.members[playerID] {
		return ErrNotMember
	}
	delete(l.members, playerID)
	return nil
}

// ClaimBoss records one player's kill of one boss and binds the player.
func (a *RaidLockoutArbiter) ClaimBoss(lockoutID, playerID, bossID string) (ClaimResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) {
		return ClaimResult{}, ErrInvalidLockout
	}
	if !hasText(playerID) {
		return ClaimResult{}, ErrInvalidPlayer
	}
	if !hasText(bossID) {
		return ClaimResult{}, ErrInvalidBoss
	}
	l, err := a.lockoutLocked(lockoutID)
	if err != nil {
		return ClaimResult{}, err
	}
	if l.expired {
		return ClaimResult{}, ErrLockoutExpired
	}
	if !l.members[playerID] {
		return ClaimResult{}, ErrNotMember
	}
	if !l.bossSet[bossID] {
		return ClaimResult{}, ErrInvalidBoss
	}
	if boundLockoutID, bound := a.bindings[playerID]; bound && boundLockoutID != lockoutID {
		return ClaimResult{}, ErrBoundElsewhere
	}

	players := l.claims[bossID]
	if players == nil {
		players = make(map[string]bool)
		l.claims[bossID] = players
	}
	if players[playerID] {
		return ClaimResult{
			LockoutID:    lockoutID,
			PlayerID:     playerID,
			BossID:       bossID,
			NewlyClaimed: false,
			ClaimCount:   len(players),
		}, nil
	}

	if _, bound := a.bindings[playerID]; !bound {
		a.bindings[playerID] = lockoutID
	}
	players[playerID] = true
	return ClaimResult{
		LockoutID:    lockoutID,
		PlayerID:     playerID,
		BossID:       bossID,
		NewlyClaimed: true,
		ClaimCount:   len(players),
	}, nil
}

// ExtendLockout keeps one lockout alive across the next reset.
func (a *RaidLockoutArbiter) ExtendLockout(lockoutID string) (LockoutState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) {
		return LockoutState{}, ErrInvalidLockout
	}
	l, err := a.lockoutLocked(lockoutID)
	if err != nil {
		return LockoutState{}, err
	}
	if l.expired {
		return LockoutState{}, ErrLockoutExpired
	}
	if l.extended {
		return LockoutState{}, ErrAlreadyExtended
	}
	l.extended = true
	return l.state(), nil
}

// AdvanceReset moves the arbiter to the next reset generation.
func (a *RaidLockoutArbiter) AdvanceReset() (ResetReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.currentGeneration++
	report := ResetReport{
		Generation: a.currentGeneration,
		Expired:    make([]string, 0),
		Survived:   make([]string, 0),
	}
	for id, l := range a.lockouts {
		if l.expired {
			continue
		}
		if l.extended {
			report.Survived = append(report.Survived, id)
			continue
		}
		l.expired = true
		report.Expired = append(report.Expired, id)
	}
	sort.Strings(report.Expired)
	sort.Strings(report.Survived)

	for player, lockoutID := range a.bindings {
		l, exists := a.lockouts[lockoutID]
		if exists && l.expired {
			delete(a.bindings, player)
			report.ClearedBindings++
		}
	}
	return report, nil
}

// Admit checks whether a player may enter one live lockout.
func (a *RaidLockoutArbiter) Admit(lockoutID, playerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) {
		return ErrInvalidLockout
	}
	if !hasText(playerID) {
		return ErrInvalidPlayer
	}
	l, err := a.lockoutLocked(lockoutID)
	if err != nil {
		return err
	}
	if l.expired {
		return ErrLockoutExpired
	}
	if boundLockoutID, bound := a.bindings[playerID]; bound && boundLockoutID != lockoutID {
		return ErrBoundElsewhere
	}
	return nil
}

// Lockout returns one lockout state.
func (a *RaidLockoutArbiter) Lockout(lockoutID string) (LockoutState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) {
		return LockoutState{}, false
	}
	l, exists := a.lockouts[lockoutID]
	if !exists {
		return LockoutState{}, false
	}
	return l.state(), true
}

// PlayerBinding returns the lockout a player is bound to.
func (a *RaidLockoutArbiter) PlayerBinding(playerID string) (BindingState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(playerID) {
		return BindingState{}, false
	}
	lockoutID, bound := a.bindings[playerID]
	if !bound {
		return BindingState{}, false
	}
	l, exists := a.lockouts[lockoutID]
	if !exists || l.expired {
		return BindingState{}, false
	}
	return BindingState{
		PlayerID:   playerID,
		LockoutID:  lockoutID,
		Generation: l.generation,
	}, true
}

// Members returns the members of one lockout ordered by player id.
func (a *RaidLockoutArbiter) Members(lockoutID string) ([]string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) {
		return nil, false
	}
	l, exists := a.lockouts[lockoutID]
	if !exists {
		return nil, false
	}
	members := make([]string, 0, len(l.members))
	for playerID := range l.members {
		members = append(members, playerID)
	}
	sort.Strings(members)
	return members, true
}

// BossClaims returns the number of players who claimed one boss.
func (a *RaidLockoutArbiter) BossClaims(lockoutID, bossID string) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !hasText(lockoutID) || !hasText(bossID) {
		return 0, false
	}
	l, exists := a.lockouts[lockoutID]
	if !exists || !l.bossSet[bossID] {
		return 0, false
	}
	return len(l.claims[bossID]), true
}

// LockoutCount returns the number of live lockouts.
func (a *RaidLockoutArbiter) LockoutCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.liveLockoutCountLocked()
}

// Snapshot exports lockouts, claims, extensions and bindings.
func (a *RaidLockoutArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return marshalRaidSnapshot(a)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *RaidLockoutArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap raidSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	lockouts, bindings, err := a.restoreStateLocked(snap)
	if err != nil {
		return ErrBadSnapshot
	}
	a.currentGeneration = snap.CurrentGeneration
	a.lockouts = lockouts
	a.bindings = bindings
	return nil
}

func hasText(value string) bool {
	return strings.TrimSpace(value) != ""
}

func (a *RaidLockoutArbiter) liveLockoutCountLocked() int {
	count := 0
	for _, l := range a.lockouts {
		if !l.expired {
			count++
		}
	}
	return count
}

func (a *RaidLockoutArbiter) lockoutLocked(lockoutID string) (*lockoutRecord, error) {
	if !hasText(lockoutID) {
		return nil, ErrInvalidLockout
	}
	l, ok := a.lockouts[lockoutID]
	if !ok {
		return nil, ErrLockoutNotFound
	}
	return l, nil
}

func (l *lockoutRecord) state() LockoutState {
	st := LockoutState{
		LockoutID:  l.id,
		OwnerID:    l.owner,
		Generation: l.generation,
		State:      LockoutOpen,
		BossIDs:    append([]string(nil), l.bossIDs...),
		Members:    make([]string, 0, len(l.members)),
		Extended:   l.extended,
		Claims:     make(map[string][]string, len(l.claims)),
	}
	if l.expired {
		st.State = LockoutExpired
	}
	for m := range l.members {
		st.Members = append(st.Members, m)
	}
	sort.Strings(st.Members)
	for boss, players := range l.claims {
		list := make([]string, 0, len(players))
		for p := range players {
			list = append(list, p)
		}
		sort.Strings(list)
		st.Claims[boss] = list
	}
	return st
}

func playerHasClaim(l *lockoutRecord, playerID string) bool {
	for _, players := range l.claims {
		if players[playerID] {
			return true
		}
	}
	return false
}

type snapshotLockout struct {
	LockoutID  string              `json:"lockout_id"`
	OwnerID    string              `json:"owner_id"`
	Generation uint64              `json:"generation"`
	BossIDs    []string            `json:"boss_ids"`
	Members    []string            `json:"members"`
	Claims     map[string][]string `json:"claims"`
	Extended   bool                `json:"extended"`
	Expired    bool                `json:"expired"`
}

type raidSnapshot struct {
	Version           int               `json:"version"`
	CurrentGeneration uint64            `json:"current_generation"`
	Lockouts          []snapshotLockout `json:"lockouts"`
	Bindings          map[string]string `json:"bindings"`
}

func marshalRaidSnapshot(a *RaidLockoutArbiter) ([]byte, error) {
	snap := raidSnapshot{
		Version:           1,
		CurrentGeneration: a.currentGeneration,
		Lockouts:          make([]snapshotLockout, 0, len(a.lockouts)),
		Bindings:          make(map[string]string, len(a.bindings)),
	}
	for player, lockoutID := range a.bindings {
		snap.Bindings[player] = lockoutID
	}
	ids := make([]string, 0, len(a.lockouts))
	for id := range a.lockouts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		l := a.lockouts[id]
		sl := snapshotLockout{
			LockoutID:  l.id,
			OwnerID:    l.owner,
			Generation: l.generation,
			BossIDs:    append([]string(nil), l.bossIDs...),
			Members:    make([]string, 0, len(l.members)),
			Extended:   l.extended,
			Expired:    l.expired,
			Claims:     make(map[string][]string, len(l.claims)),
		}
		for m := range l.members {
			sl.Members = append(sl.Members, m)
		}
		sort.Strings(sl.Members)
		for boss, players := range l.claims {
			list := make([]string, 0, len(players))
			for p := range players {
				list = append(list, p)
			}
			sort.Strings(list)
			sl.Claims[boss] = list
		}
		snap.Lockouts = append(snap.Lockouts, sl)
	}
	return json.Marshal(snap)
}

func (a *RaidLockoutArbiter) restoreStateLocked(snap raidSnapshot) (map[string]*lockoutRecord, map[string]string, error) {
	if snap.Version != 1 || snap.CurrentGeneration == 0 {
		return nil, nil, ErrBadSnapshot
	}

	lockouts := make(map[string]*lockoutRecord, len(snap.Lockouts))
	for _, sl := range snap.Lockouts {
		if !hasText(sl.LockoutID) || !hasText(sl.OwnerID) {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := lockouts[sl.LockoutID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if len(sl.BossIDs) == 0 {
			return nil, nil, ErrBadSnapshot
		}
		if sl.Generation == 0 || sl.Generation > snap.CurrentGeneration {
			return nil, nil, ErrBadSnapshot
		}
		if !sl.Expired && !sl.Extended && sl.Generation != snap.CurrentGeneration {
			return nil, nil, ErrBadSnapshot
		}

		bossSet := make(map[string]bool, len(sl.BossIDs))
		for _, bossID := range sl.BossIDs {
			if !hasText(bossID) || bossSet[bossID] {
				return nil, nil, ErrBadSnapshot
			}
			bossSet[bossID] = true
		}

		members := make(map[string]bool, len(sl.Members))
		for _, playerID := range sl.Members {
			if !hasText(playerID) || members[playerID] {
				return nil, nil, ErrBadSnapshot
			}
			members[playerID] = true
		}

		claims := make(map[string]map[string]bool)
		for bossID, players := range sl.Claims {
			if !bossSet[bossID] {
				return nil, nil, ErrBadSnapshot
			}
			claimed := make(map[string]bool, len(players))
			for _, playerID := range players {
				if !hasText(playerID) || claimed[playerID] {
					return nil, nil, ErrBadSnapshot
				}
				claimed[playerID] = true
			}
			if len(claimed) > 0 {
				claims[bossID] = claimed
			}
		}

		lockouts[sl.LockoutID] = &lockoutRecord{
			id:         sl.LockoutID,
			owner:      sl.OwnerID,
			generation: sl.Generation,
			bossIDs:    append([]string(nil), sl.BossIDs...),
			bossSet:    bossSet,
			members:    members,
			claims:     claims,
			extended:   sl.Extended,
			expired:    sl.Expired,
		}
	}

	bindings := make(map[string]string, len(snap.Bindings))
	for playerID, lockoutID := range snap.Bindings {
		if !hasText(playerID) || !hasText(lockoutID) {
			return nil, nil, ErrBadSnapshot
		}
		l, exists := lockouts[lockoutID]
		if !exists || l.expired || !playerHasClaim(l, playerID) {
			return nil, nil, ErrBadSnapshot
		}
		bindings[playerID] = lockoutID
	}

	return lockouts, bindings, nil
}
