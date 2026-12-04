package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

var (
	ErrEmptyParty      = errors.New("empty party")
	ErrDuplicatePlayer = errors.New("duplicate player in party")
	ErrPlayerBusy      = errors.New("player already pending or locked")
	ErrPartyTooLarge   = errors.New("party too large")
	ErrPoolFull        = errors.New("candidate pool full")
	ErrUnknownEntry    = errors.New("entry not found")
	ErrAlreadyMatched  = errors.New("entry already matched")
	ErrFrameOrder      = errors.New("frame order violated")
	ErrRatingRange     = errors.New("rating out of range")
	ErrWindowRange     = errors.New("invalid window bound")
	ErrSnapshot        = errors.New("invalid snapshot")
)

// Party is a group of players that registers as one candidate.
type Party struct {
	ID      string
	Players []string
	Rating  int
}

// PoolConfig bounds the candidate pool and its waiting window.
type PoolConfig struct {
	MaxEntries      int
	MaxPartySize    int
	BaseWindow      int
	WindowStep      int
	MaxWindow       int
	MatchLockFrames int
}

// PendingParty is a read only view of a waiting candidate.
type PendingParty struct {
	Entry       int
	ID          string
	Players     []string
	Rating      int
	JoinedFrame int
	Window      int
}

// Match records one atomic pairing.
type Match struct {
	ID        string
	Frame     int
	Entries   [2]int
	Parties   [2]string
	Players   []string
	RatingGap int
}

// PoolStats is a point in time view of the pool counters.
type PoolStats struct {
	Registered int
	Cancelled  int
	Matched    int
	Locked     int
	Rejected   int
	Advances   int
	Matches    int
}

type poolEntry struct {
	entry  int
	party  Party
	rating int
	joined int
}

// PartyMatchPool holds waiting parties and pairs them deterministically.
type PartyMatchPool struct {
	mu sync.Mutex

	cfg            PoolConfig
	next           int
	entries        map[int]*poolEntry
	lastAdvance    int
	lockUntil      map[string]int
	matches        []Match
	matchedEntries map[int]struct{}
	stats          PoolStats
}

const snapshotVersion = 1

type snapshotLock struct {
	Player    string `json:"player"`
	LockUntil int    `json:"lock_until"`
}

type snapshotEntry struct {
	Entry       int   `json:"entry"`
	Party       Party `json:"party"`
	JoinedFrame int   `json:"joined_frame"`
}

type poolSnapshot struct {
	Version     int             `json:"version"`
	Config      PoolConfig      `json:"config"`
	Next        int             `json:"next"`
	LastAdvance int             `json:"last_advance"`
	Entries     []snapshotEntry `json:"entries"`
	Locks       []snapshotLock  `json:"locks"`
	Matches     []Match         `json:"matches"`
	Matched     []int           `json:"matched_entries"`
	Stats       PoolStats       `json:"stats"`
}

// NewPartyMatchPool returns an empty pool with the supplied bounds.
func NewPartyMatchPool(cfg PoolConfig) *PartyMatchPool {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 32
	}
	if cfg.MaxPartySize <= 0 {
		cfg.MaxPartySize = 4
	}
	if cfg.BaseWindow <= 0 {
		cfg.BaseWindow = 100
	}
	if cfg.WindowStep < 0 {
		cfg.WindowStep = 0
	}
	if cfg.MaxWindow <= 0 {
		cfg.MaxWindow = 400
	}
	if cfg.MatchLockFrames < 0 {
		cfg.MatchLockFrames = 0
	}
	return &PartyMatchPool{
		cfg:            cfg,
		next:           1,
		entries:        make(map[int]*poolEntry),
		lastAdvance:    -1,
		lockUntil:      make(map[string]int),
		matchedEntries: make(map[int]struct{}),
	}
}

// Register adds a party as a waiting candidate.
func (p *PartyMatchPool) Register(party Party, frame int) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	reject := func(err error) (int, error) {
		p.stats.Rejected++
		return 0, err
	}

	if party.ID == "" || len(party.Players) == 0 {
		return reject(ErrEmptyParty)
	}
	if len(party.Players) > p.cfg.MaxPartySize {
		return reject(ErrPartyTooLarge)
	}

	players := make(map[string]struct{}, len(party.Players))
	for _, player := range party.Players {
		if player == "" {
			return reject(ErrEmptyParty)
		}
		if _, ok := players[player]; ok {
			return reject(ErrDuplicatePlayer)
		}
		players[player] = struct{}{}
	}

	if party.Rating < 0 {
		return reject(ErrRatingRange)
	}

	for _, waiting := range p.entries {
		for _, player := range waiting.party.Players {
			if _, ok := players[player]; ok {
				return reject(ErrPlayerBusy)
			}
		}
	}
	for player := range players {
		if until, ok := p.lockUntil[player]; ok && frame < until {
			return reject(ErrPlayerBusy)
		}
	}

	if len(p.entries) >= p.cfg.MaxEntries {
		return reject(ErrPoolFull)
	}

	entry := p.next
	p.next++

	copied := make([]string, len(party.Players))
	copy(copied, party.Players)
	p.entries[entry] = &poolEntry{
		entry:  entry,
		party:  Party{ID: party.ID, Players: copied, Rating: party.Rating},
		rating: party.Rating / len(copied),
		joined: frame,
	}
	p.stats.Registered++
	return entry, nil
}

// Cancel removes a waiting candidate.
func (p *PartyMatchPool) Cancel(entry int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.entries[entry]; ok {
		delete(p.entries, entry)
		p.stats.Cancelled++
		return nil
	}
	if _, ok := p.matchedEntries[entry]; ok {
		return ErrAlreadyMatched
	}
	return ErrUnknownEntry
}

// Advance pairs candidates at the supplied logical frame.
func (p *PartyMatchPool) Advance(frame int) ([]Match, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if frame <= p.lastAdvance {
		return nil, ErrFrameOrder
	}

	ordered := make([]*poolEntry, 0, len(p.entries))
	for _, entry := range p.entries {
		ordered = append(ordered, entry)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].joined != ordered[j].joined {
			return ordered[i].joined < ordered[j].joined
		}
		return ordered[i].entry < ordered[j].entry
	})

	paired := make(map[int]struct{})
	pairedPlayers := make(map[string]struct{})
	fresh := make([]Match, 0)

	for i := 0; i < len(ordered); i++ {
		left := ordered[i]
		if _, ok := paired[left.entry]; ok {
			continue
		}
		for j := i + 1; j < len(ordered); j++ {
			right := ordered[j]
			if _, ok := paired[right.entry]; ok {
				continue
			}
			if len(left.party.Players) != len(right.party.Players) {
				continue
			}

			gap := ratingGap(left.rating, right.rating)
			if p.windowForEntry(left, frame) < gap || p.windowForEntry(right, frame) < gap {
				continue
			}
			if playersOverlap(pairedPlayers, left.party.Players, right.party.Players) {
				continue
			}

			players := make([]string, 0, len(left.party.Players)+len(right.party.Players))
			players = append(players, left.party.Players...)
			players = append(players, right.party.Players...)
			fresh = append(fresh, Match{
				ID:        matchID(frame, left.entry, right.entry),
				Frame:     frame,
				Entries:   [2]int{left.entry, right.entry},
				Parties:   [2]string{left.party.ID, right.party.ID},
				Players:   players,
				RatingGap: gap,
			})
			paired[left.entry] = struct{}{}
			paired[right.entry] = struct{}{}
			for _, player := range players {
				pairedPlayers[player] = struct{}{}
			}
			break
		}
	}

	p.lastAdvance = frame
	p.stats.Advances++
	p.stats.Matches += len(fresh)
	p.stats.Matched += 2 * len(fresh)

	for _, match := range fresh {
		p.matches = append(p.matches, cloneMatch(match))
		p.matchedEntries[match.Entries[0]] = struct{}{}
		p.matchedEntries[match.Entries[1]] = struct{}{}

		until := saturatingAdd(frame, p.cfg.MatchLockFrames)
		for _, player := range match.Players {
			if current, ok := p.lockUntil[player]; !ok || until > current {
				p.lockUntil[player] = until
			}
		}
		p.stats.Locked += len(match.Players)
	}
	for entry := range paired {
		delete(p.entries, entry)
	}

	return fresh, nil
}

// Pending returns the waiting candidates ordered by entry.
func (p *PartyMatchPool) Pending() []PendingParty {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]int, 0, len(p.entries))
	for id := range p.entries {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	pending := make([]PendingParty, 0, len(ids))
	for _, id := range ids {
		entry := p.entries[id]
		players := make([]string, len(entry.party.Players))
		copy(players, entry.party.Players)
		pending = append(pending, PendingParty{
			Entry:       entry.entry,
			ID:          entry.party.ID,
			Players:     players,
			Rating:      entry.rating,
			JoinedFrame: entry.joined,
			Window:      p.windowForEntry(entry, p.lastAdvance),
		})
	}
	return pending
}

// WindowFor returns the current rating window of a waiting candidate.
func (p *PartyMatchPool) WindowFor(entry int, frame int) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	waiting, ok := p.entries[entry]
	if !ok {
		if _, matched := p.matchedEntries[entry]; matched {
			return 0, ErrAlreadyMatched
		}
		return 0, ErrUnknownEntry
	}
	return p.windowForEntry(waiting, frame), nil
}

// MatchHistory returns the pairings produced so far.
func (p *PartyMatchPool) MatchHistory() []Match {
	p.mu.Lock()
	defer p.mu.Unlock()

	history := make([]Match, len(p.matches))
	for i, match := range p.matches {
		history[i] = cloneMatch(match)
	}
	return history
}

// SetMaxWindow replaces the upper bound of the waiting window.
func (p *PartyMatchPool) SetMaxWindow(n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if n <= 0 {
		return ErrWindowRange
	}
	p.cfg.MaxWindow = n
	return nil
}

// Stats returns a point in time view of the pool counters.
func (p *PartyMatchPool) Stats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// Snapshot serializes the pool state.
func (p *PartyMatchPool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]int, 0, len(p.entries))
	for id := range p.entries {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	entries := make([]snapshotEntry, 0, len(ids))
	for _, id := range ids {
		entry := p.entries[id]
		players := make([]string, len(entry.party.Players))
		copy(players, entry.party.Players)
		entries = append(entries, snapshotEntry{
			Entry: id,
			Party: Party{
				ID:      entry.party.ID,
				Players: players,
				Rating:  entry.party.Rating,
			},
			JoinedFrame: entry.joined,
		})
	}

	playerNames := make([]string, 0, len(p.lockUntil))
	for player := range p.lockUntil {
		playerNames = append(playerNames, player)
	}
	sort.Strings(playerNames)
	locks := make([]snapshotLock, 0, len(playerNames))
	for _, player := range playerNames {
		locks = append(locks, snapshotLock{Player: player, LockUntil: p.lockUntil[player]})
	}

	matched := make([]int, 0, len(p.matchedEntries))
	for id := range p.matchedEntries {
		matched = append(matched, id)
	}
	sort.Ints(matched)

	matches := make([]Match, len(p.matches))
	for i, match := range p.matches {
		matches[i] = cloneMatch(match)
	}

	state := poolSnapshot{
		Version:     snapshotVersion,
		Config:      p.cfg,
		Next:        p.next,
		LastAdvance: p.lastAdvance,
		Entries:     entries,
		Locks:       locks,
		Matches:     matches,
		Matched:     matched,
		Stats:       p.stats,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the pool state from a snapshot.
func (p *PartyMatchPool) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(bytes.TrimSpace(data)) == 0 {
		return ErrSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state poolSnapshot
	if err := decoder.Decode(&state); err != nil {
		return ErrSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrSnapshot
	}

	entries, locks, matched, matches, ok := validateSnapshot(&state)
	if !ok {
		return ErrSnapshot
	}

	p.cfg = state.Config
	p.next = state.Next
	p.lastAdvance = state.LastAdvance
	p.entries = entries
	p.lockUntil = locks
	p.matches = matches
	p.matchedEntries = matched
	p.stats = state.Stats
	return nil
}

func (p *PartyMatchPool) windowForEntry(entry *poolEntry, frame int) int {
	window := p.cfg.BaseWindow
	if window > p.cfg.MaxWindow {
		window = p.cfg.MaxWindow
	}
	if entry.joined >= frame || p.cfg.WindowStep <= 0 {
		return window
	}

	waited, ok := elapsedFrames(entry.joined, frame)
	if !ok {
		return window
	}
	remaining := p.cfg.MaxWindow - window
	if remaining <= 0 {
		return p.cfg.MaxWindow
	}
	if waited > remaining/p.cfg.WindowStep {
		return p.cfg.MaxWindow
	}
	window += waited * p.cfg.WindowStep
	if window > p.cfg.MaxWindow {
		return p.cfg.MaxWindow
	}
	return window
}

func ratingGap(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

func saturatingAdd(base, delta int) int {
	if delta <= 0 {
		return base
	}
	maxInt := int(^uint(0) >> 1)
	if base > maxInt-delta {
		return maxInt
	}
	return base + delta
}

func elapsedFrames(joined, frame int) (int, bool) {
	if joined >= frame {
		return 0, false
	}
	maxInt := int(^uint(0) >> 1)
	if joined < 0 && frame > maxInt+joined {
		return maxInt, true
	}
	return frame - joined, true
}

func matchID(frame, left, right int) string {
	return fmt.Sprintf("match-%d-%d-%d", frame, left, right)
}

func cloneMatch(match Match) Match {
	players := make([]string, len(match.Players))
	copy(players, match.Players)
	match.Players = players
	return match
}

func playersOverlap(seen map[string]struct{}, left, right []string) bool {
	for _, player := range left {
		if _, ok := seen[player]; ok {
			return true
		}
	}
	for _, player := range right {
		if _, ok := seen[player]; ok {
			return true
		}
	}
	return false
}

func validateSnapshot(state *poolSnapshot) (map[int]*poolEntry, map[string]int, map[int]struct{}, []Match, bool) {
	cfg := state.Config
	if state.Version != snapshotVersion || state.Next < 1 || state.LastAdvance < -1 {
		return nil, nil, nil, nil, false
	}
	if cfg.MaxEntries <= 0 || cfg.MaxPartySize <= 0 || cfg.BaseWindow <= 0 ||
		cfg.WindowStep < 0 || cfg.MaxWindow <= 0 || cfg.MatchLockFrames < 0 {
		return nil, nil, nil, nil, false
	}
	if len(state.Entries) > cfg.MaxEntries {
		return nil, nil, nil, nil, false
	}

	entries := make(map[int]*poolEntry, len(state.Entries))
	candidatePlayers := make(map[string]struct{})
	for _, entry := range state.Entries {
		if entry.Entry < 1 || entry.Entry >= state.Next || entry.Party.ID == "" ||
			len(entry.Party.Players) == 0 || len(entry.Party.Players) > cfg.MaxPartySize ||
			entry.Party.Rating < 0 {
			return nil, nil, nil, nil, false
		}
		if _, ok := entries[entry.Entry]; ok {
			return nil, nil, nil, nil, false
		}

		partyPlayers := make(map[string]struct{}, len(entry.Party.Players))
		players := make([]string, len(entry.Party.Players))
		copy(players, entry.Party.Players)
		for _, player := range players {
			if player == "" {
				return nil, nil, nil, nil, false
			}
			if _, ok := partyPlayers[player]; ok {
				return nil, nil, nil, nil, false
			}
			if _, ok := candidatePlayers[player]; ok {
				return nil, nil, nil, nil, false
			}
			partyPlayers[player] = struct{}{}
			candidatePlayers[player] = struct{}{}
		}
		entries[entry.Entry] = &poolEntry{
			entry:  entry.Entry,
			party:  Party{ID: entry.Party.ID, Players: players, Rating: entry.Party.Rating},
			rating: entry.Party.Rating / len(players),
			joined: entry.JoinedFrame,
		}
	}

	locks := make(map[string]int, len(state.Locks))
	for _, lock := range state.Locks {
		if lock.Player == "" || lock.LockUntil < 0 {
			return nil, nil, nil, nil, false
		}
		if _, ok := locks[lock.Player]; ok {
			return nil, nil, nil, nil, false
		}
		locks[lock.Player] = lock.LockUntil
	}
	for _, entry := range entries {
		for _, player := range entry.party.Players {
			if until, ok := locks[player]; ok && until > entry.joined {
				return nil, nil, nil, nil, false
			}
		}
	}

	matches := make([]Match, len(state.Matches))
	matchIDs := make(map[string]struct{}, len(state.Matches))
	matchedEntries := make(map[int]struct{}, 2*len(state.Matches))
	expectedLocks := make(map[string]int)
	lockedCount := 0
	lastMatchFrame := -1
	for i, match := range state.Matches {
		if match.ID == "" || match.Frame < 0 || match.Frame > state.LastAdvance ||
			match.Frame < lastMatchFrame || match.RatingGap < 0 ||
			len(match.Players) == 0 || match.Parties[0] == "" || match.Parties[1] == "" ||
			match.Entries[0] == match.Entries[1] {
			return nil, nil, nil, nil, false
		}
		if _, ok := matchIDs[match.ID]; ok {
			return nil, nil, nil, nil, false
		}
		matchIDs[match.ID] = struct{}{}
		lastMatchFrame = match.Frame

		for _, entryID := range match.Entries {
			if entryID < 1 || entryID >= state.Next {
				return nil, nil, nil, nil, false
			}
			if _, ok := matchedEntries[entryID]; ok {
				return nil, nil, nil, nil, false
			}
			matchedEntries[entryID] = struct{}{}
		}

		players := make([]string, len(match.Players))
		copy(players, match.Players)
		seen := make(map[string]struct{}, len(players))
		for _, player := range players {
			if player == "" {
				return nil, nil, nil, nil, false
			}
			if _, ok := seen[player]; ok {
				return nil, nil, nil, nil, false
			}
			seen[player] = struct{}{}

			until := saturatingAdd(match.Frame, cfg.MatchLockFrames)
			if current, ok := expectedLocks[player]; !ok || until > current {
				expectedLocks[player] = until
			}
		}
		lockedCount += len(players)

		matches[i] = cloneMatch(match)
	}

	if len(expectedLocks) != len(locks) {
		return nil, nil, nil, nil, false
	}
	for player, until := range expectedLocks {
		if locks[player] != until {
			return nil, nil, nil, nil, false
		}
	}

	matched := make(map[int]struct{}, len(state.Matched))
	for _, entryID := range state.Matched {
		if _, ok := matchedEntries[entryID]; !ok {
			return nil, nil, nil, nil, false
		}
		if _, ok := matched[entryID]; ok {
			return nil, nil, nil, nil, false
		}
		matched[entryID] = struct{}{}
	}
	if len(matched) != len(matchedEntries) {
		return nil, nil, nil, nil, false
	}

	stats := state.Stats
	if stats.Registered < 0 || stats.Cancelled < 0 || stats.Matched < 0 ||
		stats.Locked < 0 || stats.Rejected < 0 || stats.Advances < 0 || stats.Matches < 0 {
		return nil, nil, nil, nil, false
	}
	if stats.Matches != len(matches) || stats.Matched != 2*len(matches) ||
		stats.Locked != lockedCount || stats.Matched+stats.Cancelled+len(entries) != stats.Registered {
		return nil, nil, nil, nil, false
	}
	if state.LastAdvance == -1 {
		if stats.Advances != 0 {
			return nil, nil, nil, nil, false
		}
	} else if stats.Advances == 0 {
		return nil, nil, nil, nil, false
	}

	return entries, locks, matched, matches, true
}
