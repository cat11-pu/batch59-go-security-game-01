package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

// memberKey is the ownership boundary: one player in one instance in one week.
type memberKey struct {
	instanceID string
	playerID   string
	week       uint64
}

// raidLock is the mutable internal state of one progress lock.
type raidLock struct {
	id           string
	instanceID   string
	week         uint64
	sealed       bool
	extensions   int
	lastKillWeek uint64
	bosses       []BossState
	members      []string
	credits      map[string]int
}

// requestRecord stores the first verdict of an idempotent kill request.
type requestRecord struct {
	lockID string
	bossID string
	result KillResult
}

// RaidLockLedger owns weekly instance progress locks.
type RaidLockLedger struct {
	mu          sync.Mutex
	cfg         Config
	week        uint64
	locks       map[string]*raidLock
	requests    map[string]*requestRecord
	memberIndex map[memberKey]string
}

const (
	snapshotMagic   = "gsb/batch59-go-game-dev-09/raid-lock-ledger"
	snapshotVersion = 1
)

// NewRaidLockLedger creates an empty ledger. The current logical week starts at 1.
func NewRaidLockLedger(cfg Config) *RaidLockLedger {
	return &RaidLockLedger{
		cfg:         cfg,
		week:        1,
		locks:       make(map[string]*raidLock),
		requests:    make(map[string]*requestRecord),
		memberIndex: make(map[memberKey]string),
	}
}

// Config returns the configured limits.
func (l *RaidLockLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// CurrentWeek returns the current logical week.
func (l *RaidLockLedger) CurrentWeek() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.week
}

func configValid(cfg Config) bool {
	return cfg.MaxMembers > 0 && cfg.MaxExtensions > 0 && cfg.MaxBosses > 0
}

// lockBefore defines the deterministic list order: week, instance id, lock id.
func lockBefore(a, b *raidLock) bool {
	if a.week != b.week {
		return a.week < b.week
	}
	if a.instanceID != b.instanceID {
		return a.instanceID < b.instanceID
	}
	return a.id < b.id
}

func sortedLockIDs(locks map[string]*raidLock) []string {
	ids := make([]string, 0, len(locks))
	for id := range locks {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return lockBefore(locks[ids[i]], locks[ids[j]])
	})
	return ids
}

// viewLocked returns a defensive copy of a lock view. The caller must hold l.mu.
func (l *RaidLockLedger) viewLocked(lock *raidLock) LockView {
	bosses := make([]BossState, len(lock.bosses))
	copy(bosses, lock.bosses)
	members := make([]string, len(lock.members))
	copy(members, lock.members)
	return LockView{
		ID:         lock.id,
		InstanceID: lock.instanceID,
		Week:       lock.week,
		Sealed:     lock.sealed,
		Extensions: lock.extensions,
		Bosses:     bosses,
		Members:    members,
	}
}

func containsPlayer(members []string, playerID string) bool {
	for _, member := range members {
		if member == playerID {
			return true
		}
	}
	return false
}

// AdvanceWeek moves the ledger to a strictly later week and atomically seals
// every active lock whose week is earlier than the new current week.
func (l *RaidLockLedger) AdvanceWeek(week uint64) ([]LockView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if week == l.week {
		return []LockView{}, nil
	}
	if week < l.week {
		return nil, ErrInvalidWeek
	}

	sealed := make([]*raidLock, 0)
	for _, lock := range l.locks {
		if lock.sealed || lock.week >= week {
			continue
		}
		lock.sealed = true
		sealed = append(sealed, lock)
		for _, playerID := range lock.members {
			delete(l.memberIndex, memberKey{
				instanceID: lock.instanceID,
				playerID:   playerID,
				week:       lock.week,
			})
		}
	}
	l.week = week

	sort.Slice(sealed, func(i, j int) bool { return lockBefore(sealed[i], sealed[j]) })
	views := make([]LockView, 0, len(sealed))
	for _, lock := range sealed {
		views = append(views, l.viewLocked(lock))
	}
	return views, nil
}

// CreateLock creates a progress lock bound to the current week.
func (l *RaidLockLedger) CreateLock(lockID, instanceID string, bosses []string) (LockView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !configValid(l.cfg) {
		return LockView{}, ErrInvalidConfig
	}
	if lockID == "" {
		return LockView{}, ErrInvalidLock
	}
	if instanceID == "" {
		return LockView{}, ErrInvalidInstance
	}
	if len(bosses) == 0 {
		return LockView{}, ErrInvalidBoss
	}
	seenBosses := make(map[string]struct{}, len(bosses))
	for _, bossID := range bosses {
		if bossID == "" {
			return LockView{}, ErrInvalidBoss
		}
		if _, duplicate := seenBosses[bossID]; duplicate {
			return LockView{}, ErrInvalidBoss
		}
		seenBosses[bossID] = struct{}{}
	}
	if _, exists := l.locks[lockID]; exists {
		return LockView{}, ErrLockExists
	}
	if len(bosses) > l.cfg.MaxBosses {
		return LockView{}, ErrBossLimit
	}

	plan := make([]BossState, len(bosses))
	for i, bossID := range bosses {
		plan[i] = BossState{ID: bossID}
	}
	lock := &raidLock{
		id:         lockID,
		instanceID: instanceID,
		week:       l.week,
		bosses:     plan,
		members:    make([]string, 0),
		credits:    make(map[string]int),
	}
	l.locks[lockID] = lock
	return l.viewLocked(lock), nil
}

// BindPlayer adds a player to a lock when the membership boundary allows it.
func (l *RaidLockLedger) BindPlayer(lockID, playerID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !configValid(l.cfg) {
		return ErrInvalidConfig
	}
	if playerID == "" {
		return ErrInvalidPlayer
	}
	lock := l.locks[lockID]
	if lock == nil {
		return ErrLockNotFound
	}
	if lock.sealed {
		return ErrLockSealed
	}
	if containsPlayer(lock.members, playerID) {
		return ErrAlreadyBound
	}
	if len(lock.members) >= l.cfg.MaxMembers {
		return ErrMemberLimit
	}

	key := memberKey{instanceID: lock.instanceID, playerID: playerID, week: lock.week}
	if otherID, occupied := l.memberIndex[key]; occupied && otherID != lock.id {
		if other := l.locks[otherID]; other != nil && !other.sealed {
			return ErrInstanceConflict
		}
	}

	lock.members = append(lock.members, playerID)
	if _, ok := lock.credits[playerID]; !ok {
		lock.credits[playerID] = 0
	}
	l.memberIndex[key] = lock.id
	return nil
}

// LeaveLock removes a member while the lock's current week era has no kills.
func (l *RaidLockLedger) LeaveLock(lockID, playerID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if playerID == "" {
		return ErrInvalidPlayer
	}
	lock := l.locks[lockID]
	if lock == nil {
		return ErrLockNotFound
	}
	if lock.sealed {
		return ErrLockSealed
	}
	memberIndexPos := -1
	for i, member := range lock.members {
		if member == playerID {
			memberIndexPos = i
			break
		}
	}
	if memberIndexPos < 0 {
		return ErrNotMember
	}
	if lock.lastKillWeek == lock.week {
		return ErrLockStarted
	}

	lock.members = append(lock.members[:memberIndexPos], lock.members[memberIndexPos+1:]...)
	delete(l.memberIndex, memberKey{
		instanceID: lock.instanceID,
		playerID:   playerID,
		week:       lock.week,
	})
	return nil
}

// RecordKill records the next planned boss kill with request idempotency.
func (l *RaidLockLedger) RecordKill(lockID, bossID, requestID string) (KillResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !configValid(l.cfg) {
		return KillResult{}, ErrInvalidConfig
	}
	lock := l.locks[lockID]
	if lock == nil {
		return KillResult{}, ErrLockNotFound
	}
	if lock.sealed {
		return KillResult{}, ErrLockSealed
	}
	if lock.week != l.week {
		return KillResult{}, ErrInvalidWeek
	}

	if recorded, ok := l.requests[requestID]; ok {
		if recorded.lockID == lockID && recorded.bossID == bossID {
			duplicate := recorded.result
			duplicate.Duplicate = true
			return duplicate, nil
		}
		return KillResult{}, ErrRequestConflict
	}

	bossPos := -1
	for i, boss := range lock.bosses {
		if boss.ID == bossID {
			bossPos = i
			break
		}
	}
	if bossPos < 0 {
		return KillResult{}, ErrBossUnknown
	}
	if lock.bosses[bossPos].Killed {
		return KillResult{}, ErrBossAlreadyKilled
	}
	nextPos := 0
	for nextPos < len(lock.bosses) && lock.bosses[nextPos].Killed {
		nextPos++
	}
	if bossPos != nextPos {
		return KillResult{}, ErrBossOrder
	}

	lock.bosses[bossPos].Killed = true
	lock.lastKillWeek = lock.week
	for _, playerID := range lock.members {
		lock.credits[playerID]++
	}

	killedCount := 0
	for _, boss := range lock.bosses {
		if boss.Killed {
			killedCount++
		}
	}
	result := KillResult{
		LockID:    lockID,
		BossID:    bossID,
		Accepted:  true,
		Duplicate: false,
		Killed:    killedCount,
		Total:     len(lock.bosses),
	}
	l.requests[requestID] = &requestRecord{
		lockID: lockID,
		bossID: bossID,
		result: result,
	}
	return result, nil
}

// ExtendLock carries a lock into its next week, preserving progress and members.
func (l *RaidLockLedger) ExtendLock(lockID string) (LockView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !configValid(l.cfg) {
		return LockView{}, ErrInvalidConfig
	}
	lock := l.locks[lockID]
	if lock == nil {
		return LockView{}, ErrLockNotFound
	}
	if lock.sealed {
		return LockView{}, ErrLockSealed
	}
	if lock.extensions >= l.cfg.MaxExtensions {
		return LockView{}, ErrExtensionLimit
	}

	targetWeek := lock.week + 1
	for _, playerID := range lock.members {
		key := memberKey{instanceID: lock.instanceID, playerID: playerID, week: targetWeek}
		otherID, occupied := l.memberIndex[key]
		if !occupied || otherID == lock.id {
			continue
		}
		if other := l.locks[otherID]; other != nil && !other.sealed {
			return LockView{}, ErrWeekConflict
		}
	}

	oldWeek := lock.week
	for _, playerID := range lock.members {
		delete(l.memberIndex, memberKey{instanceID: lock.instanceID, playerID: playerID, week: oldWeek})
		l.memberIndex[memberKey{instanceID: lock.instanceID, playerID: playerID, week: targetWeek}] = lock.id
	}
	lock.week = targetWeek
	lock.extensions++
	return l.viewLocked(lock), nil
}

// LockView returns one lock by id.
func (l *RaidLockLedger) LockView(lockID string) (LockView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lock, ok := l.locks[lockID]
	if !ok {
		return LockView{}, false
	}
	return l.viewLocked(lock), true
}

// MemberCredits returns the accumulated kill credits of one player on a lock.
func (l *RaidLockLedger) MemberCredits(lockID, playerID string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lock, ok := l.locks[lockID]
	if !ok {
		return 0, false
	}
	credits, ok := lock.credits[playerID]
	return credits, ok
}

// PlayerLock returns the active lock of a player for one instance. The current
// week membership wins; a pending extended lock (week ahead of the ledger) is
// returned otherwise.
func (l *RaidLockLedger) PlayerLock(instanceID, playerID string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	var current *raidLock
	var pending *raidLock
	for _, lock := range l.locks {
		if lock.sealed || lock.instanceID != instanceID {
			continue
		}
		if !containsPlayer(lock.members, playerID) {
			continue
		}
		switch {
		case lock.week == l.week:
			if current == nil || lock.id < current.id {
				current = lock
			}
		case lock.week > l.week:
			if pending == nil || lockBefore(lock, pending) {
				pending = lock
			}
		}
	}
	if current != nil {
		return current.id, true
	}
	if pending != nil {
		return pending.id, true
	}
	return "", false
}

// Locks returns every lock in deterministic order: week, instance id, lock id.
func (l *RaidLockLedger) Locks() []LockView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := sortedLockIDs(l.locks)
	views := make([]LockView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.viewLocked(l.locks[id]))
	}
	return views
}

// Stats returns ledger counters derived from the current lock state.
func (l *RaidLockLedger) Stats() LockStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := LockStats{Locks: len(l.locks)}
	for _, lock := range l.locks {
		if lock.sealed {
			stats.Sealed++
		} else {
			stats.Active++
		}
		stats.Members += len(lock.members)
		stats.Extensions += lock.extensions
		for _, boss := range lock.bosses {
			if boss.Killed {
				stats.Kills++
			}
		}
	}
	return stats
}

type snapshotEnvelope struct {
	Magic    string            `json:"magic"`
	Version  int               `json:"version"`
	Week     uint64            `json:"week"`
	Config   Config            `json:"config"`
	Locks    []lockSnapshot    `json:"locks"`
	Requests []requestSnapshot `json:"requests"`
}

type lockSnapshot struct {
	ID           string         `json:"id"`
	InstanceID   string         `json:"instance_id"`
	Week         uint64         `json:"week"`
	Sealed       bool           `json:"sealed"`
	Extensions   int            `json:"extensions"`
	LastKillWeek uint64         `json:"last_kill_week"`
	Bosses       []BossState    `json:"bosses"`
	Members      []string       `json:"members"`
	Credits      map[string]int `json:"credits"`
}

type requestSnapshot struct {
	RequestID string     `json:"request_id"`
	LockID    string     `json:"lock_id"`
	BossID    string     `json:"boss_id"`
	Result    KillResult `json:"result"`
}

// Snapshot serializes the whole ledger: week, config, locks, memberships,
// boss states, credit counters, request verdicts and derivable statistics.
func (l *RaidLockLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Week:    l.week,
		Config:  l.cfg,
		Locks:   make([]lockSnapshot, 0, len(l.locks)),
	}
	for _, id := range sortedLockIDs(l.locks) {
		lock := l.locks[id]
		snapshot := lockSnapshot{
			ID:           lock.id,
			InstanceID:   lock.instanceID,
			Week:         lock.week,
			Sealed:       lock.sealed,
			Extensions:   lock.extensions,
			LastKillWeek: lock.lastKillWeek,
			Bosses:       append([]BossState(nil), lock.bosses...),
			Members:      append([]string(nil), lock.members...),
			Credits:      make(map[string]int, len(lock.credits)),
		}
		for playerID, credits := range lock.credits {
			snapshot.Credits[playerID] = credits
		}
		envelope.Locks = append(envelope.Locks, snapshot)
	}

	requestIDs := make([]string, 0, len(l.requests))
	for requestID := range l.requests {
		requestIDs = append(requestIDs, requestID)
	}
	sort.Strings(requestIDs)
	envelope.Requests = make([]requestSnapshot, 0, len(requestIDs))
	for _, requestID := range requestIDs {
		record := l.requests[requestID]
		envelope.Requests = append(envelope.Requests, requestSnapshot{
			RequestID: requestID,
			LockID:    record.lockID,
			BossID:    record.bossID,
			Result:    record.result,
		})
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole ledger from a snapshot. Any malformed payload is
// rejected with ErrBadSnapshot before the live state is touched.
func (l *RaidLockLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || envelope.Week == 0 {
		return ErrBadSnapshot
	}

	newLocks := make(map[string]*raidLock, len(envelope.Locks))
	for _, snapshot := range envelope.Locks {
		if snapshot.ID == "" || snapshot.InstanceID == "" || snapshot.Week == 0 ||
			snapshot.Extensions < 0 || len(snapshot.Bosses) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := newLocks[snapshot.ID]; exists {
			return ErrBadSnapshot
		}
		bossSeen := make(map[string]struct{}, len(snapshot.Bosses))
		for _, boss := range snapshot.Bosses {
			if boss.ID == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := bossSeen[boss.ID]; duplicate {
				return ErrBadSnapshot
			}
			bossSeen[boss.ID] = struct{}{}
		}
		memberSeen := make(map[string]struct{}, len(snapshot.Members))
		for _, playerID := range snapshot.Members {
			if playerID == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := memberSeen[playerID]; duplicate {
				return ErrBadSnapshot
			}
			memberSeen[playerID] = struct{}{}
		}
		credits := make(map[string]int, len(snapshot.Credits)+len(snapshot.Members))
		for playerID, value := range snapshot.Credits {
			if playerID == "" {
				return ErrBadSnapshot
			}
			credits[playerID] = value
		}
		for _, playerID := range snapshot.Members {
			if _, ok := credits[playerID]; !ok {
				credits[playerID] = 0
			}
		}
		newLocks[snapshot.ID] = &raidLock{
			id:           snapshot.ID,
			instanceID:   snapshot.InstanceID,
			week:         snapshot.Week,
			sealed:       snapshot.Sealed,
			extensions:   snapshot.Extensions,
			lastKillWeek: snapshot.LastKillWeek,
			bosses:       append([]BossState(nil), snapshot.Bosses...),
			members:      append([]string(nil), snapshot.Members...),
			credits:      credits,
		}
	}

	newRequests := make(map[string]*requestRecord, len(envelope.Requests))
	for _, snapshotRequest := range envelope.Requests {
		if snapshotRequest.RequestID == "" || snapshotRequest.LockID == "" || snapshotRequest.BossID == "" {
			return ErrBadSnapshot
		}
		if _, exists := newRequests[snapshotRequest.RequestID]; exists {
			return ErrBadSnapshot
		}
		lock, ok := newLocks[snapshotRequest.LockID]
		if !ok {
			return ErrBadSnapshot
		}
		bossKnown := false
		for _, boss := range lock.bosses {
			if boss.ID == snapshotRequest.BossID {
				bossKnown = true
				break
			}
		}
		if !bossKnown ||
			snapshotRequest.Result.LockID != snapshotRequest.LockID ||
			snapshotRequest.Result.BossID != snapshotRequest.BossID {
			return ErrBadSnapshot
		}
		newRequests[snapshotRequest.RequestID] = &requestRecord{
			lockID: snapshotRequest.LockID,
			bossID: snapshotRequest.BossID,
			result: snapshotRequest.Result,
		}
	}

	newIndex := make(map[memberKey]string)
	for _, lock := range newLocks {
		if lock.sealed {
			continue
		}
		for _, playerID := range lock.members {
			key := memberKey{instanceID: lock.instanceID, playerID: playerID, week: lock.week}
			if owner, occupied := newIndex[key]; occupied && owner != lock.id {
				return ErrBadSnapshot
			}
			newIndex[key] = lock.id
		}
	}

	l.cfg = envelope.Config
	l.week = envelope.Week
	l.locks = newLocks
	l.requests = newRequests
	l.memberIndex = newIndex
	return nil
}
