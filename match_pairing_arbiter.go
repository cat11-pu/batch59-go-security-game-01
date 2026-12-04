package task

import "errors"

var (
	ErrNotImplemented  = errors.New("match_pairing_arbiter: not implemented")
	ErrInvalidConfig   = errors.New("match_pairing_arbiter: invalid config")
	ErrInvalidEntry    = errors.New("match_pairing_arbiter: invalid entry")
	ErrAlreadyWaiting  = errors.New("match_pairing_arbiter: player already waiting")
	ErrPoolFull        = errors.New("match_pairing_arbiter: waiting pool full")
	ErrTickOrder       = errors.New("match_pairing_arbiter: tick must increase")
	ErrNotWaiting      = errors.New("match_pairing_arbiter: player not waiting")
	ErrNotFound        = errors.New("match_pairing_arbiter: not found")
	ErrInvalidSnapshot = errors.New("match_pairing_arbiter: invalid snapshot")
)

// RoleMask 表示一个编队覆盖的对局职责。
type RoleMask uint8

const (
	RoleTank RoleMask = 1 << iota
	RoleHealer
	RoleDamage
)

const allRoles = RoleTank | RoleHealer | RoleDamage

// Config 是撮合服务的固定参数。
type Config struct {
	BaseBand      int
	BandStep      int
	BandCap       int
	MaxPool       int
	PerTickBudget int
	MaxWaitTicks  int
}

// Entry 是一个待配编队。
type Entry struct {
	PlayerID    string
	MMR         int
	SquadSize   int
	Roles       RoleMask
	EnqueueTick int64
	Order       int
}

// Match 是一次已经成立的对局。
type Match struct {
	ID         string
	PlayerA    string
	PlayerB    string
	MMRA       int
	MMRB       int
	SquadSize  int
	Roles      RoleMask
	Tick       int64
	MatchIndex int
}

// Stats 汇总撮合过程中的计数。
type Stats struct {
	Entered       int
	Matched       int
	Cancelled     int
	Expired       int
	ActiveMatches int
}

// Snapshot 是撮合服务的完整可恢复状态。
type Snapshot struct {
	Config       Config
	Entries      []Entry
	Matches      []Match
	LastTick     int64
	NextMatchSeq int
	Stats        Stats
}

// MatchPairingArbiter 维护待配编队并在逻辑帧推进时成立对局。
type MatchPairingArbiter struct {
	cfg Config
}

// NewMatchPairingArbiter 创建一个撮合服务。
func NewMatchPairingArbiter(cfg Config) *MatchPairingArbiter {
	return &MatchPairingArbiter{cfg: cfg}
}

// Enter 把一个编队放入待配集。
func (a *MatchPairingArbiter) Enter(playerID string, mmr, squadSize int, roles RoleMask, tick int64) error {
	return ErrNotImplemented
}

// Cancel 取消一个仍在待配的编队。
func (a *MatchPairingArbiter) Cancel(playerID string) error {
	return ErrNotImplemented
}

// Advance 推进到给定逻辑帧并返回本轮成立的对局。
func (a *MatchPairingArbiter) Advance(tick int64) ([]Match, error) {
	return nil, ErrNotImplemented
}

// Waiting 查询一个玩家是否仍在待配集。
func (a *MatchPairingArbiter) Waiting(playerID string) (Entry, bool) {
	return Entry{}, false
}

// WaitingCount 返回当前待配编队数。
func (a *MatchPairingArbiter) WaitingCount() int {
	return 0
}

// MatchByID 按标识查询已经成立的对局。
func (a *MatchPairingArbiter) MatchByID(id string) (Match, bool) {
	return Match{}, false
}

// Snapshot 导出当前状态。
func (a *MatchPairingArbiter) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore 从快照恢复状态。
func (a *MatchPairingArbiter) Restore(s Snapshot) error {
	return ErrNotImplemented
}

// Stats 返回累计计数。
func (a *MatchPairingArbiter) Stats() Stats {
	return Stats{}
}

// LastTick 返回最近一次成功推进的逻辑帧。
func (a *MatchPairingArbiter) LastTick() int64 {
	return 0
}

// SetMaxWaitTicks 调整待配过期界限。
func (a *MatchPairingArbiter) SetMaxWaitTicks(n int) error {
	return ErrNotImplemented
}
