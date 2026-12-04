package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the raid lockout warden.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidConfig    = errors.New("invalid config")
	ErrUnknownLockout   = errors.New("unknown lockout")
	ErrLockoutFull      = errors.New("lockout full")
	ErrWrongProgress    = errors.New("wrong progress")
	ErrBossOutOfRange   = errors.New("boss out of range")
	ErrBossAlreadySlain = errors.New("boss already slain")
	ErrExtensionUsed    = errors.New("extension already used")
	ErrNoSlain          = errors.New("no boss slain")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// LockoutConfig carries the raid shape and reset cadence.
type LockoutConfig struct {
	BossCount   int
	MaxMembers  int
	ResetPeriod time.Duration
	Anchor      time.Time
}

// LockoutState is one player's view of a shared raid progress.
type LockoutState struct {
	PlayerID   string
	RaidID     string
	ProgressID string
	ResetAt    time.Time
	Members    int
	Slain      []int
	Extended   bool
}

// LockoutSummary is the compact form returned by Summary.
type LockoutSummary struct {
	RaidID     string
	ProgressID string
	BossCount  int
	SlainCount int
	Members    int
	ResetAt    time.Time
	Extended   bool
}

// LockoutStats aggregates the live lockouts.
type LockoutStats struct {
	Lockouts int
	Players  int
	Slain    int
	Extended int
}

// RaidLockoutWarden owns shared raid progress records and member bindings.
type RaidLockoutWarden struct {
	cfg LockoutConfig
	now time.Time
	mu  sync.Mutex
}

// NewRaidLockoutWarden builds an empty warden with the given limits.
func NewRaidLockoutWarden(cfg LockoutConfig) *RaidLockoutWarden {
	return &RaidLockoutWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *RaidLockoutWarden) Config() LockoutConfig {
	return w.cfg
}

// SetNow moves the injected clock used for reset decisions.
func (w *RaidLockoutWarden) SetNow(now time.Time) {
	w.now = now
}

// Bind joins a player to a shared progress identifier.
func (w *RaidLockoutWarden) Bind(playerID, raidID, progressID string) (LockoutState, error) {
	return LockoutState{}, errNotImplemented
}

// RegisterKill records one boss kill on the player's shared progress.
func (w *RaidLockoutWarden) RegisterKill(playerID, raidID string, boss int) (LockoutState, error) {
	return LockoutState{}, errNotImplemented
}

// Extend pushes the shared progress reset one full period later.
func (w *RaidLockoutWarden) Extend(playerID, raidID string) (LockoutState, error) {
	return LockoutState{}, errNotImplemented
}

// State returns a copy of one player's live progress.
func (w *RaidLockoutWarden) State(playerID, raidID string) (LockoutState, bool) {
	return LockoutState{}, false
}

// Summary lists a player's live progresses ordered by raid identifier.
func (w *RaidLockoutWarden) Summary(playerID string) []LockoutSummary {
	return nil
}

// SweepExpired removes every progress whose reset moment has passed.
func (w *RaidLockoutWarden) SweepExpired() int {
	return 0
}

// Stats counts the currently live progresses.
func (w *RaidLockoutWarden) Stats() LockoutStats {
	return LockoutStats{}
}

// Snapshot exports every shared progress and binding.
func (w *RaidLockoutWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *RaidLockoutWarden) Restore(data []byte) error {
	return errNotImplemented
}
