package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const lockoutSnapshotVersion = 1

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

type progressKey struct {
	raidID     string
	progressID string
}

type bindingKey struct {
	playerID string
	raidID   string
}

type lockoutProgress struct {
	raidID     string
	progressID string
	resetAt    time.Time
	extended   bool
	players    map[string]struct{}
	slain      map[int]struct{}
}

// RaidLockoutWarden owns shared raid progress records and member bindings.
type RaidLockoutWarden struct {
	cfg LockoutConfig
	now time.Time

	mu         sync.Mutex
	progresses map[progressKey]*lockoutProgress
	bindings   map[bindingKey]*lockoutProgress
}

// NewRaidLockoutWarden builds an empty warden with the given limits.
func NewRaidLockoutWarden(cfg LockoutConfig) *RaidLockoutWarden {
	return &RaidLockoutWarden{
		cfg:        cfg,
		progresses: make(map[progressKey]*lockoutProgress),
		bindings:   make(map[bindingKey]*lockoutProgress),
	}
}

// Config returns the limits the warden was built with.
func (w *RaidLockoutWarden) Config() LockoutConfig {
	return w.cfg
}

// SetNow moves the injected clock used for reset decisions. A backwards move is
// ignored so that already-observed deadlines cannot be revived.
func (w *RaidLockoutWarden) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.IsZero() {
		return
	}
	if w.now.IsZero() || now.After(w.now) {
		w.now = now
	}
}

// Bind joins a player to a shared progress identifier.
func (w *RaidLockoutWarden) Bind(playerID, raidID, progressID string) (LockoutState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.validConfigLocked() {
		return LockoutState{}, ErrInvalidConfig
	}
	if !hasText(playerID) || !hasText(raidID) || !hasText(progressID) {
		return LockoutState{}, ErrInvalidRequest
	}

	now := w.now
	bk := bindingKey{playerID: playerID, raidID: raidID}
	if current, ok := w.bindings[bk]; ok {
		if current.liveAt(now) {
			if current.progressID == progressID {
				return current.state(playerID), nil
			}
			return LockoutState{}, ErrWrongProgress
		}
		w.detachBindingLocked(bk, current)
	}

	key := progressKey{raidID: raidID, progressID: progressID}
	progress := w.progresses[key]
	if progress != nil && !progress.liveAt(now) {
		w.removeProgressLocked(progress)
		progress = nil
	}
	if progress != nil {
		if _, member := progress.players[playerID]; member {
			w.bindings[bk] = progress
			return progress.state(playerID), nil
		}
		if len(progress.players) >= w.cfg.MaxMembers {
			return LockoutState{}, ErrLockoutFull
		}
		progress.players[playerID] = struct{}{}
		w.bindings[bk] = progress
		return progress.state(playerID), nil
	}

	progress = &lockoutProgress{
		raidID:     raidID,
		progressID: progressID,
		resetAt:    nextReset(now, w.cfg.Anchor, w.cfg.ResetPeriod),
		players:    map[string]struct{}{playerID: {}},
		slain:      make(map[int]struct{}),
	}
	w.progresses[key] = progress
	w.bindings[bk] = progress
	return progress.state(playerID), nil
}

// RegisterKill records one boss kill on the player's shared progress.
func (w *RaidLockoutWarden) RegisterKill(playerID, raidID string, boss int) (LockoutState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.validConfigLocked() {
		return LockoutState{}, ErrInvalidConfig
	}
	if !hasText(playerID) || !hasText(raidID) {
		return LockoutState{}, ErrInvalidRequest
	}
	if boss < 1 || boss > w.cfg.BossCount {
		return LockoutState{}, ErrBossOutOfRange
	}

	progress, ok := w.bindings[bindingKey{playerID: playerID, raidID: raidID}]
	if !ok || !progress.liveAt(w.now) {
		return LockoutState{}, ErrUnknownLockout
	}
	if _, exists := progress.slain[boss]; exists {
		return LockoutState{}, ErrBossAlreadySlain
	}
	progress.slain[boss] = struct{}{}
	return progress.state(playerID), nil
}

// Extend pushes the shared progress reset one full period later.
func (w *RaidLockoutWarden) Extend(playerID, raidID string) (LockoutState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.validConfigLocked() {
		return LockoutState{}, ErrInvalidConfig
	}
	if !hasText(playerID) || !hasText(raidID) {
		return LockoutState{}, ErrInvalidRequest
	}

	progress, ok := w.bindings[bindingKey{playerID: playerID, raidID: raidID}]
	if !ok || !progress.liveAt(w.now) {
		return LockoutState{}, ErrUnknownLockout
	}
	if len(progress.slain) == 0 {
		return LockoutState{}, ErrNoSlain
	}
	if progress.extended {
		return LockoutState{}, ErrExtensionUsed
	}

	progress.extended = true
	progress.resetAt = progress.resetAt.Add(w.cfg.ResetPeriod)
	return progress.state(playerID), nil
}

// State returns a copy of one player's live progress.
func (w *RaidLockoutWarden) State(playerID, raidID string) (LockoutState, bool) {
	if !hasText(playerID) || !hasText(raidID) {
		return LockoutState{}, false
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.bindings[bindingKey{playerID: playerID, raidID: raidID}]
	if !ok || !progress.liveAt(w.now) {
		return LockoutState{}, false
	}
	return progress.state(playerID), true
}

// Summary lists a player's live progresses ordered by raid identifier.
func (w *RaidLockoutWarden) Summary(playerID string) []LockoutSummary {
	if !hasText(playerID) {
		return []LockoutSummary{}
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	summary := make([]LockoutSummary, 0)
	for bk, progress := range w.bindings {
		if bk.playerID != playerID || !progress.liveAt(w.now) {
			continue
		}
		summary = append(summary, LockoutSummary{
			RaidID:     progress.raidID,
			ProgressID: progress.progressID,
			BossCount:  w.cfg.BossCount,
			SlainCount: len(progress.slain),
			Members:    len(progress.players),
			ResetAt:    progress.resetAt,
			Extended:   progress.extended,
		})
	}
	sort.Slice(summary, func(i, j int) bool {
		if summary[i].RaidID != summary[j].RaidID {
			return summary[i].RaidID < summary[j].RaidID
		}
		return summary[i].ProgressID < summary[j].ProgressID
	})
	return summary
}

// SweepExpired removes every progress whose reset moment has passed.
func (w *RaidLockoutWarden) SweepExpired() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	removed := 0
	for _, progress := range w.progresses {
		if !progress.liveAt(w.now) {
			w.removeProgressLocked(progress)
			removed++
		}
	}
	return removed
}

// Stats counts the currently live progresses.
func (w *RaidLockoutWarden) Stats() LockoutStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	var stats LockoutStats
	for _, progress := range w.progresses {
		if !progress.liveAt(w.now) {
			continue
		}
		stats.Lockouts++
		stats.Players += len(progress.players)
		stats.Slain += len(progress.slain)
		if progress.extended {
			stats.Extended++
		}
	}
	return stats
}

type snapshotProgress struct {
	RaidID     string    `json:"raid_id"`
	ProgressID string    `json:"progress_id"`
	ResetAt    time.Time `json:"reset_at"`
	Extended   bool      `json:"extended"`
	Members    []string  `json:"members"`
	Slain      []int     `json:"slain"`
}

type lockoutSnapshot struct {
	Version    int                `json:"version"`
	Progresses []snapshotProgress `json:"progresses"`
}

// Snapshot exports every shared progress and binding.
func (w *RaidLockoutWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	keys := make([]progressKey, 0, len(w.progresses))
	for key := range w.progresses {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].raidID != keys[j].raidID {
			return keys[i].raidID < keys[j].raidID
		}
		return keys[i].progressID < keys[j].progressID
	})

	snapshot := lockoutSnapshot{
		Version:    lockoutSnapshotVersion,
		Progresses: make([]snapshotProgress, 0, len(keys)),
	}
	for _, key := range keys {
		progress := w.progresses[key]
		sp := snapshotProgress{
			RaidID:     progress.raidID,
			ProgressID: progress.progressID,
			ResetAt:    progress.resetAt,
			Extended:   progress.extended,
			Members:    make([]string, 0, len(progress.players)),
			Slain:      make([]int, 0, len(progress.slain)),
		}
		for playerID := range progress.players {
			sp.Members = append(sp.Members, playerID)
		}
		for boss := range progress.slain {
			sp.Slain = append(sp.Slain, boss)
		}
		sort.Strings(sp.Members)
		sort.Ints(sp.Slain)
		snapshot.Progresses = append(snapshot.Progresses, sp)
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole warden state from a snapshot.
func (w *RaidLockoutWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot lockoutSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != lockoutSnapshotVersion || snapshot.Progresses == nil {
		return ErrBadSnapshot
	}

	progresses := make(map[progressKey]*lockoutProgress, len(snapshot.Progresses))
	bindings := make(map[bindingKey]*lockoutProgress)
	for _, sp := range snapshot.Progresses {
		if !hasText(sp.RaidID) || !hasText(sp.ProgressID) || sp.ResetAt.IsZero() {
			return ErrBadSnapshot
		}
		key := progressKey{raidID: sp.RaidID, progressID: sp.ProgressID}
		if _, exists := progresses[key]; exists {
			return ErrBadSnapshot
		}
		if len(sp.Members) == 0 {
			return ErrBadSnapshot
		}

		players := make(map[string]struct{}, len(sp.Members))
		for _, playerID := range sp.Members {
			bk := bindingKey{playerID: playerID, raidID: sp.RaidID}
			if !hasText(playerID) {
				return ErrBadSnapshot
			}
			if _, exists := players[playerID]; exists {
				return ErrBadSnapshot
			}
			if _, exists := bindings[bk]; exists {
				return ErrBadSnapshot
			}
			players[playerID] = struct{}{}
			bindings[bk] = nil
		}

		slain := make(map[int]struct{}, len(sp.Slain))
		for _, boss := range sp.Slain {
			if boss < 1 {
				return ErrBadSnapshot
			}
			if _, exists := slain[boss]; exists {
				return ErrBadSnapshot
			}
			slain[boss] = struct{}{}
		}
		if sp.Extended && len(slain) == 0 {
			return ErrBadSnapshot
		}

		progress := &lockoutProgress{
			raidID:     sp.RaidID,
			progressID: sp.ProgressID,
			resetAt:    sp.ResetAt,
			extended:   sp.Extended,
			players:    players,
			slain:      slain,
		}
		progresses[key] = progress
		for playerID := range players {
			bindings[bindingKey{playerID: playerID, raidID: sp.RaidID}] = progress
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.progresses = progresses
	w.bindings = bindings
	return nil
}

func (w *RaidLockoutWarden) validConfigLocked() bool {
	return w.cfg.BossCount > 0 &&
		w.cfg.MaxMembers > 0 &&
		w.cfg.ResetPeriod > 0 &&
		!w.cfg.Anchor.IsZero()
}

func (w *RaidLockoutWarden) detachBindingLocked(bk bindingKey, progress *lockoutProgress) {
	if current, ok := w.bindings[bk]; ok && current == progress {
		delete(w.bindings, bk)
	}
	delete(progress.players, bk.playerID)
	if len(progress.players) == 0 {
		w.removeProgressLocked(progress)
	}
}

func (w *RaidLockoutWarden) removeProgressLocked(progress *lockoutProgress) {
	key := progressKey{raidID: progress.raidID, progressID: progress.progressID}
	current, ok := w.progresses[key]
	if !ok || current != progress {
		return
	}
	for playerID := range progress.players {
		bk := bindingKey{playerID: playerID, raidID: progress.raidID}
		if bound, ok := w.bindings[bk]; ok && bound == progress {
			delete(w.bindings, bk)
		}
	}
	delete(w.progresses, key)
}

func (p *lockoutProgress) liveAt(now time.Time) bool {
	return now.Before(p.resetAt)
}

func (p *lockoutProgress) state(playerID string) LockoutState {
	slain := make([]int, 0, len(p.slain))
	for boss := range p.slain {
		slain = append(slain, boss)
	}
	sort.Ints(slain)
	return LockoutState{
		PlayerID:   playerID,
		RaidID:     p.raidID,
		ProgressID: p.progressID,
		ResetAt:    p.resetAt,
		Members:    len(p.players),
		Slain:      slain,
		Extended:   p.extended,
	}
}

func nextReset(now, anchor time.Time, period time.Duration) time.Time {
	if now.Before(anchor) {
		return anchor
	}
	delta := now.Sub(anchor)
	periods := delta / period
	return anchor.Add(time.Duration(periods+1) * period)
}

func hasText(value string) bool {
	return strings.TrimSpace(value) != ""
}
