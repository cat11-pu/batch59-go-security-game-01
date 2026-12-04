package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return 0
}

// StartLockout creates one open lockout and enrolls its owner.
func (a *RaidLockoutArbiter) StartLockout(spec LockoutSpec) (LockoutState, error) {
	return LockoutState{}, errNotImplemented
}

// JoinLockout adds one player to a live lockout.
func (a *RaidLockoutArbiter) JoinLockout(lockoutID, playerID string) (LockoutState, error) {
	return LockoutState{}, errNotImplemented
}

// LeaveLockout removes one player from a live lockout.
func (a *RaidLockoutArbiter) LeaveLockout(lockoutID, playerID string) error {
	return errNotImplemented
}

// ClaimBoss records one player's kill of one boss and binds the player.
func (a *RaidLockoutArbiter) ClaimBoss(lockoutID, playerID, bossID string) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// ExtendLockout keeps one lockout alive across the next reset.
func (a *RaidLockoutArbiter) ExtendLockout(lockoutID string) (LockoutState, error) {
	return LockoutState{}, errNotImplemented
}

// AdvanceReset moves the arbiter to the next reset generation.
func (a *RaidLockoutArbiter) AdvanceReset() (ResetReport, error) {
	return ResetReport{}, errNotImplemented
}

// Admit checks whether a player may enter one live lockout.
func (a *RaidLockoutArbiter) Admit(lockoutID, playerID string) error {
	return errNotImplemented
}

// Lockout returns one lockout state.
func (a *RaidLockoutArbiter) Lockout(lockoutID string) (LockoutState, bool) {
	return LockoutState{}, false
}

// PlayerBinding returns the lockout a player is bound to.
func (a *RaidLockoutArbiter) PlayerBinding(playerID string) (BindingState, bool) {
	return BindingState{}, false
}

// Members returns the members of one lockout ordered by player id.
func (a *RaidLockoutArbiter) Members(lockoutID string) ([]string, bool) {
	return nil, false
}

// BossClaims returns the number of players who claimed one boss.
func (a *RaidLockoutArbiter) BossClaims(lockoutID, bossID string) (int, bool) {
	return 0, false
}

// LockoutCount returns the number of live lockouts.
func (a *RaidLockoutArbiter) LockoutCount() int {
	return 0
}

// Snapshot exports lockouts, claims, extensions and bindings.
func (a *RaidLockoutArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *RaidLockoutArbiter) Restore(data []byte) error {
	return errNotImplemented
}

func (a *RaidLockoutArbiter) lockoutLocked(lockoutID string) (*lockoutRecord, error) {
	if strings.TrimSpace(lockoutID) == "" {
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

func (a *RaidLockoutArbiter) playerHasClaimLocked(lockoutID, playerID string) bool {
	l, ok := a.lockouts[lockoutID]
	if !ok {
		return false
	}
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
