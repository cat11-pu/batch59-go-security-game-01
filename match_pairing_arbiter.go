package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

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
	mu sync.RWMutex

	cfg Config

	// entries 是当前仍在待配的编队，按玩家标识索引。
	entries map[string]Entry
	// known 记录所有进入过待配集的玩家，用于区分“未待配”和“不存在”。
	known map[string]struct{}

	// matches 按成立顺序保存对局，matchByID 提供标识查询。
	matches   []Match
	matchByID map[string]Match

	stats        Stats
	lastTick     int64
	hasAdvanced  bool
	nextMatchSeq int
	nextOrder    int
}

// NewMatchPairingArbiter 创建一个撮合服务。
func NewMatchPairingArbiter(cfg Config) *MatchPairingArbiter {
	return &MatchPairingArbiter{
		cfg:          cfg,
		entries:      make(map[string]Entry),
		known:        make(map[string]struct{}),
		matchByID:    make(map[string]Match),
		nextMatchSeq: 1,
	}
}

func validConfig(cfg Config) bool {
	return cfg.BaseBand > 0 &&
		cfg.BandStep >= 0 &&
		cfg.BandCap >= cfg.BaseBand &&
		cfg.MaxPool > 0 &&
		cfg.PerTickBudget > 0 &&
		cfg.MaxWaitTicks > 0
}

func validRoles(roles RoleMask) bool {
	return roles != 0 && roles&^allRoles == 0
}

func validEntryFields(squadSize int, roles RoleMask) bool {
	return squadSize >= 1 && squadSize <= 4 && validRoles(roles)
}

// bandAt 返回编队在指定逻辑帧上的评分带宽：入列时等于基础带宽，
// 之后每经过一个逻辑帧增加一个步长，达到封顶后不再增加。
func bandAt(cfg Config, e Entry, tick int64) int {
	elapsed := tick - e.EnqueueTick
	if elapsed < 0 {
		elapsed = 0
	}
	band := cfg.BaseBand + cfg.BandStep*int(elapsed)
	if band > cfg.BandCap {
		return cfg.BandCap
	}
	return band
}

// eligible 判断两个编队在指定逻辑帧上是否允许成立对局：
// 人数之和不超过 6、职责合并覆盖全部位置、评分差同时落在双方带宽内。
func eligible(cfg Config, a, b Entry, tick int64) bool {
	if a.SquadSize+b.SquadSize > 6 {
		return false
	}
	if a.Roles|b.Roles != allRoles {
		return false
	}
	diff := a.MMR - b.MMR
	if diff < 0 {
		diff = -diff
	}
	return diff <= bandAt(cfg, a, tick) && diff <= bandAt(cfg, b, tick)
}

func lessEntry(a, b Entry) bool {
	if a.EnqueueTick != b.EnqueueTick {
		return a.EnqueueTick < b.EnqueueTick
	}
	return a.PlayerID < b.PlayerID
}

// Enter 把一个编队放入待配集。
func (a *MatchPairingArbiter) Enter(playerID string, mmr, squadSize int, roles RoleMask, tick int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return ErrInvalidConfig
	}
	if playerID == "" || !validEntryFields(squadSize, roles) {
		return ErrInvalidEntry
	}
	if _, ok := a.entries[playerID]; ok {
		return ErrAlreadyWaiting
	}
	if len(a.entries) >= a.cfg.MaxPool {
		return ErrPoolFull
	}

	a.entries[playerID] = Entry{
		PlayerID:    playerID,
		MMR:         mmr,
		SquadSize:   squadSize,
		Roles:       roles,
		EnqueueTick: tick,
		Order:       a.nextOrder,
	}
	a.nextOrder++
	a.known[playerID] = struct{}{}
	a.stats.Entered++
	return nil
}

// Cancel 取消一个仍在待配的编队。
func (a *MatchPairingArbiter) Cancel(playerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.entries[playerID]; ok {
		delete(a.entries, playerID)
		a.stats.Cancelled++
		return nil
	}
	// 已取消或已成立对局的玩家都不再待配；从未出现过的玩家才算不存在。
	if _, ok := a.known[playerID]; ok {
		return ErrNotWaiting
	}
	return ErrNotFound
}

// Advance 推进到给定逻辑帧并返回本轮成立的对局。
func (a *MatchPairingArbiter) Advance(tick int64) ([]Match, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return nil, ErrInvalidConfig
	}
	// 帧号必须严格大于上一轮；拒绝时不改动任何状态。
	if a.hasAdvanced && tick <= a.lastTick {
		return nil, ErrTickOrder
	}

	// 第一步：撮合前清退超过过期界限的编队，清退数量计入统计。
	survivors := make([]Entry, 0, len(a.entries))
	for id, e := range a.entries {
		if tick-e.EnqueueTick > int64(a.cfg.MaxWaitTicks) {
			delete(a.entries, id)
			a.stats.Expired++
			continue
		}
		survivors = append(survivors, e)
	}

	// 第二步：按入列帧升序、再按玩家标识升序确定扫描顺序。
	sort.SliceStable(survivors, func(i, j int) bool {
		return lessEntry(survivors[i], survivors[j])
	})

	// 第三步：只规划、不落库，标记本轮被选中的编队，
	// 保证同一个编队不可能在同一轮里被写进两场对局。
	n := len(survivors)
	used := make([]bool, n)
	type pair struct{ i, j int }
	plans := make([]pair, 0, a.cfg.PerTickBudget)
	for i := 0; i < n && len(plans) < a.cfg.PerTickBudget; i++ {
		if used[i] {
			continue
		}
		for j := i + 1; j < n; j++ {
			if used[j] {
				continue
			}
			if eligible(a.cfg, survivors[i], survivors[j], tick) {
				used[i] = true
				used[j] = true
				plans = append(plans, pair{i: i, j: j})
				break
			}
		}
	}

	// 第四步：原子提交。规划阶段不修改待配集，提交阶段成对移除、
	// 成对写入对局，任一步都不会只移走一个编队。
	created := make([]Match, 0, len(plans))
	for _, p := range plans {
		first := survivors[p.i]
		second := survivors[p.j]
		seq := a.nextMatchSeq
		a.nextMatchSeq++
		match := Match{
			ID:         fmt.Sprintf("match-%d", seq),
			PlayerA:    first.PlayerID,
			PlayerB:    second.PlayerID,
			MMRA:       first.MMR,
			MMRB:       second.MMR,
			SquadSize:  first.SquadSize + second.SquadSize,
			Roles:      first.Roles | second.Roles,
			Tick:       tick,
			MatchIndex: seq,
		}
		a.matches = append(a.matches, match)
		a.matchByID[match.ID] = match
		delete(a.entries, first.PlayerID)
		delete(a.entries, second.PlayerID)
		a.stats.Matched += 2
		a.stats.ActiveMatches++
		created = append(created, match)
	}

	a.lastTick = tick
	a.hasAdvanced = true
	return created, nil
}

// Waiting 查询一个玩家是否仍在待配集。
func (a *MatchPairingArbiter) Waiting(playerID string) (Entry, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	e, ok := a.entries[playerID]
	return e, ok
}

// WaitingCount 返回当前待配编队数。
func (a *MatchPairingArbiter) WaitingCount() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.entries)
}

// MatchByID 按标识查询已经成立的对局。
func (a *MatchPairingArbiter) MatchByID(id string) (Match, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	m, ok := a.matchByID[id]
	return m, ok
}

// Snapshot 导出当前状态。
func (a *MatchPairingArbiter) Snapshot() Snapshot {
	a.mu.RLock()
	defer a.mu.RUnlock()

	entries := make([]Entry, 0, len(a.entries))
	for _, e := range a.entries {
		entries = append(entries, e)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return lessEntry(entries[i], entries[j])
	})

	matches := make([]Match, len(a.matches))
	copy(matches, a.matches)

	return Snapshot{
		Config:       a.cfg,
		Entries:      entries,
		Matches:      matches,
		LastTick:     a.lastTick,
		NextMatchSeq: a.nextMatchSeq,
		Stats:        a.stats,
	}
}

// Restore 从快照恢复状态。
func (a *MatchPairingArbiter) Restore(s Snapshot) error {
	if err := validateSnapshot(s); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	entries := make(map[string]Entry, len(s.Entries))
	known := make(map[string]struct{})
	maxOrder := 0
	for _, e := range s.Entries {
		entries[e.PlayerID] = e
		known[e.PlayerID] = struct{}{}
		if e.Order > maxOrder {
			maxOrder = e.Order
		}
	}

	matchByID := make(map[string]Match, len(s.Matches))
	for _, m := range s.Matches {
		matchByID[m.ID] = m
		known[m.PlayerA] = struct{}{}
		known[m.PlayerB] = struct{}{}
	}

	a.cfg = s.Config
	a.entries = entries
	a.known = known
	a.matches = append([]Match(nil), s.Matches...)
	a.matchByID = matchByID
	a.stats = s.Stats
	a.lastTick = s.LastTick
	a.hasAdvanced = s.LastTick > 0
	a.nextMatchSeq = s.NextMatchSeq
	a.nextOrder = maxOrder + 1
	return nil
}

func validateSnapshot(s Snapshot) error {
	if !validConfig(s.Config) {
		return ErrInvalidSnapshot
	}
	// 空对局列表与倒退的对局序号都拒绝恢复。
	if len(s.Matches) == 0 || s.NextMatchSeq < 1 {
		return ErrInvalidSnapshot
	}

	matchIDs := make(map[string]struct{}, len(s.Matches))
	busy := make(map[string]struct{})
	for _, m := range s.Matches {
		if m.ID == "" || m.MatchIndex < 1 || m.MatchIndex >= s.NextMatchSeq {
			return ErrInvalidSnapshot
		}
		if _, dup := matchIDs[m.ID]; dup {
			return ErrInvalidSnapshot
		}
		matchIDs[m.ID] = struct{}{}
		if m.PlayerA == "" || m.PlayerB == "" || m.PlayerA == m.PlayerB {
			return ErrInvalidSnapshot
		}
		busy[m.PlayerA] = struct{}{}
		busy[m.PlayerB] = struct{}{}
	}

	entryIDs := make(map[string]struct{}, len(s.Entries))
	for _, e := range s.Entries {
		if e.PlayerID == "" || !validEntryFields(e.SquadSize, e.Roles) {
			return ErrInvalidSnapshot
		}
		if _, dup := entryIDs[e.PlayerID]; dup {
			return ErrInvalidSnapshot
		}
		if _, inMatch := busy[e.PlayerID]; inMatch {
			return ErrInvalidSnapshot
		}
		entryIDs[e.PlayerID] = struct{}{}
	}
	if len(s.Entries) > s.Config.MaxPool {
		return ErrInvalidSnapshot
	}
	return nil
}

// Stats 返回累计计数。
func (a *MatchPairingArbiter) Stats() Stats {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.stats
}

// LastTick 返回最近一次成功推进的逻辑帧。
func (a *MatchPairingArbiter) LastTick() int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.lastTick
}

// SetMaxWaitTicks 调整待配过期界限。
func (a *MatchPairingArbiter) SetMaxWaitTicks(n int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if n <= 0 {
		return ErrInvalidConfig
	}
	a.cfg.MaxWaitTicks = n
	return nil
}
