package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the raid lock ledger.
var (
	ErrInvalidConfig     = errors.New("invalid ledger config")
	ErrInvalidLock       = errors.New("invalid lock id")
	ErrInvalidInstance   = errors.New("invalid instance id")
	ErrInvalidBoss       = errors.New("invalid boss id")
	ErrInvalidPlayer     = errors.New("invalid player id")
	ErrInvalidWeek       = errors.New("invalid week")
	ErrLockExists        = errors.New("lock already exists")
	ErrLockNotFound      = errors.New("lock not found")
	ErrLockSealed        = errors.New("lock sealed")
	ErrMemberLimit       = errors.New("member limit reached")
	ErrBossLimit         = errors.New("boss limit reached")
	ErrAlreadyBound      = errors.New("player already bound to lock")
	ErrInstanceConflict  = errors.New("player bound to another lock for instance")
	ErrNotMember         = errors.New("player not bound to lock")
	ErrBossUnknown       = errors.New("boss not in lock plan")
	ErrBossOrder         = errors.New("boss out of order")
	ErrBossAlreadyKilled = errors.New("boss already killed")
	ErrRequestConflict   = errors.New("request id reused for different payload")
	ErrExtensionLimit    = errors.New("extension limit reached")
	ErrWeekConflict      = errors.New("member already bound in target week")
	ErrLockStarted       = errors.New("lock already has kills")
	ErrBadSnapshot       = errors.New("malformed ledger snapshot")
)

// Config carries the hard limits of one ledger.
type Config struct {
	MaxMembers    int
	MaxExtensions int
	MaxBosses     int
}

// BossState is the progress of one planned boss.
type BossState struct {
	ID     string
	Killed bool
}

// LockView is a stable view of one progress lock.
type LockView struct {
	ID         string
	InstanceID string
	Week       uint64
	Sealed     bool
	Extensions int
	Bosses     []BossState
	Members    []string
}

// KillResult is the verdict of one kill record.
type KillResult struct {
	LockID    string
	BossID    string
	Accepted  bool
	Duplicate bool
	Killed    int
	Total     int
}

// LockStats summarizes the ledger.
type LockStats struct {
	Locks      int
	Active     int
	Sealed     int
	Members    int
	Kills      int
	Extensions int
}

// RaidLockLedger owns weekly instance progress locks.
type RaidLockLedger struct {
	mu  sync.Mutex
	cfg Config
}

// NewRaidLockLedger creates an empty ledger.
func NewRaidLockLedger(cfg Config) *RaidLockLedger {
	return &RaidLockLedger{cfg: cfg}
}

// Config returns the configured limits.
func (l *RaidLockLedger) Config() Config {
	return l.cfg
}

// CurrentWeek returns the current logical week.
func (l *RaidLockLedger) CurrentWeek() uint64 {
	return 0
}

// AdvanceWeek moves the ledger to a later week and seals older locks.
func (l *RaidLockLedger) AdvanceWeek(week uint64) ([]LockView, error) {
	return nil, errNotImplemented
}

// CreateLock creates a progress lock for the current week.
func (l *RaidLockLedger) CreateLock(lockID, instanceID string, bosses []string) (LockView, error) {
	return LockView{}, errNotImplemented
}

// BindPlayer adds a player to a lock.
func (l *RaidLockLedger) BindPlayer(lockID, playerID string) error {
	return errNotImplemented
}

// LeaveLock removes a player from a lock before progress starts.
func (l *RaidLockLedger) LeaveLock(lockID, playerID string) error {
	return errNotImplemented
}

// RecordKill records one boss kill in plan order.
func (l *RaidLockLedger) RecordKill(lockID, bossID, requestID string) (KillResult, error) {
	return KillResult{}, errNotImplemented
}

// ExtendLock carries a lock into the next week.
func (l *RaidLockLedger) ExtendLock(lockID string) (LockView, error) {
	return LockView{}, errNotImplemented
}

// LockView returns one lock by id.
func (l *RaidLockLedger) LockView(lockID string) (LockView, bool) {
	return LockView{}, false
}

// MemberCredits returns the kill credits of one member.
func (l *RaidLockLedger) MemberCredits(lockID, playerID string) (int, bool) {
	return 0, false
}

// PlayerLock returns the active lock of a player for one instance.
func (l *RaidLockLedger) PlayerLock(instanceID, playerID string) (string, bool) {
	return "", false
}

// Locks returns every lock in deterministic order.
func (l *RaidLockLedger) Locks() []LockView {
	return nil
}

// Stats returns ledger counters.
func (l *RaidLockLedger) Stats() LockStats {
	return LockStats{}
}

// Snapshot serializes the whole ledger.
func (l *RaidLockLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger from a snapshot.
func (l *RaidLockLedger) Restore(data []byte) error {
	return errNotImplemented
}
