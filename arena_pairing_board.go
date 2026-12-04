package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the arena pairing board.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidConfig  = errors.New("invalid config")
	ErrAlreadyQueued  = errors.New("party already queued")
	ErrPoolFull       = errors.New("pairing pool full")
	ErrUnknownParty   = errors.New("unknown party")
	ErrReserved       = errors.New("party reserved by a match")
	ErrUnknownMatch   = errors.New("unknown match")
	ErrNotInMatch     = errors.New("party not in match")
	ErrMatchExpired   = errors.New("match expired")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

const (
	offerReserved  = "reserved"
	offerConfirmed = "confirmed"
	offerExpired   = "expired"

	snapshotFormat  = "arena-pairing-board"
	snapshotVersion = 1
)

// PairingConfig carries the roster size and waiting budgets.
type PairingConfig struct {
	RosterSize       int
	InitialWindow    int
	WindowStep       int
	MaxWindow        int
	MaxWaitTicks     int
	ReservationTicks int
	MaxPoolSize      int
}

// PartyTicket is one party waiting in the pool.
type PartyTicket struct {
	PartyID    string
	MMR        int
	Roster     int
	Sequence   uint64
	JoinedTick uint64
	Window     int
	Reserved   bool
}

// MatchOffer is one reserved or settled pairing.
type MatchOffer struct {
	MatchID       string
	PartyA        string
	PartyB        string
	CreatedTick   uint64
	ExpiresAtTick uint64
	State         string
	Confirmed     int
}

// AdvanceResult reports one logical tick of pool processing.
type AdvanceResult struct {
	Offers  []MatchOffer
	Expired []string
}

// PairingStats aggregates the pool contents.
type PairingStats struct {
	Queued       int
	Reserved     int
	ActiveOffers int
	TotalMatches int
	TotalExpired int
	NextSequence uint64
}

type matchRecord struct {
	MatchID       string
	MatchSequence uint64
	PartyA        string
	PartyB        string
	CreatedTick   uint64
	ExpiresAtTick uint64
	State         string
	ConfirmedA    bool
	ConfirmedB    bool
}

func (m *matchRecord) offer() MatchOffer {
	confirmed := 0
	if m.ConfirmedA {
		confirmed++
	}
	if m.ConfirmedB {
		confirmed++
	}
	return MatchOffer{
		MatchID:       m.MatchID,
		PartyA:        m.PartyA,
		PartyB:        m.PartyB,
		CreatedTick:   m.CreatedTick,
		ExpiresAtTick: m.ExpiresAtTick,
		State:         m.State,
		Confirmed:     confirmed,
	}
}

// ArenaPairingBoard owns the waiting pool and reserved matches.
type ArenaPairingBoard struct {
	cfg PairingConfig
	mu  sync.Mutex

	tick         uint64
	nextSequence uint64
	nextMatch    uint64
	parties      map[string]*PartyTicket
	matches      map[string]*matchRecord
	totalMatches int
	totalExpired int
}

// NewArenaPairingBoard builds an empty pairing board.
func NewArenaPairingBoard(cfg PairingConfig) *ArenaPairingBoard {
	return &ArenaPairingBoard{
		cfg:          cfg,
		nextSequence: 1,
		nextMatch:    1,
		parties:      make(map[string]*PartyTicket),
		matches:      make(map[string]*matchRecord),
	}
}

// Config returns the limits the board was built with.
func (b *ArenaPairingBoard) Config() PairingConfig {
	return b.cfg
}

func validPairingConfig(cfg PairingConfig) bool {
	if cfg.RosterSize <= 0 ||
		cfg.InitialWindow <= 0 ||
		cfg.WindowStep < 0 ||
		cfg.MaxWindow <= 0 ||
		cfg.MaxWaitTicks <= 0 ||
		cfg.ReservationTicks <= 0 ||
		cfg.MaxPoolSize <= 0 ||
		cfg.InitialWindow > cfg.MaxWindow {
		return false
	}
	// A zero step is only meaningful when the initial window is already at
	// its hard cap, so no later expansion can occur.
	return cfg.WindowStep > 0 || cfg.InitialWindow == cfg.MaxWindow
}

func (b *ArenaPairingBoard) windowFor(ticket PartyTicket) int {
	if b.tick <= ticket.JoinedTick {
		return b.cfg.InitialWindow
	}

	elapsed := b.tick - ticket.JoinedTick
	span := b.cfg.MaxWindow - b.cfg.InitialWindow
	if span <= 0 || b.cfg.WindowStep <= 0 {
		return b.cfg.MaxWindow
	}

	step := uint64(b.cfg.WindowStep)
	ticksToCap := uint64(span / b.cfg.WindowStep)
	if elapsed > ticksToCap {
		return b.cfg.MaxWindow
	}
	expansion := elapsed * step
	if expansion >= uint64(span) {
		return b.cfg.MaxWindow
	}
	return b.cfg.InitialWindow + int(expansion)
}

func (b *ArenaPairingBoard) ticketCopy(ticket *PartyTicket) PartyTicket {
	copied := *ticket
	copied.Window = b.windowFor(copied)
	return copied
}

func (b *ArenaPairingBoard) sortedParties() []*PartyTicket {
	parties := make([]*PartyTicket, 0, len(b.parties))
	for _, party := range b.parties {
		parties = append(parties, party)
	}
	sort.Slice(parties, func(i, j int) bool {
		return parties[i].Sequence < parties[j].Sequence
	})
	return parties
}

func (b *ArenaPairingBoard) sortedMatches() []*matchRecord {
	matches := make([]*matchRecord, 0, len(b.matches))
	for _, match := range b.matches {
		matches = append(matches, match)
	}
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].MatchSequence < matches[j].MatchSequence
	})
	return matches
}

func addTicks(tick uint64, ticks int) uint64 {
	delta := uint64(ticks)
	if ^uint64(0)-tick < delta {
		return ^uint64(0)
	}
	return tick + delta
}

// SetTick advances the logical tick used for pairing.
func (b *ArenaPairingBoard) SetTick(tick uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if tick > b.tick {
		b.tick = tick
	}
}

// Join adds one complete party to the waiting pool.
func (b *ArenaPairingBoard) Join(partyID string, mmr, roster int) (PartyTicket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validPairingConfig(b.cfg) {
		return PartyTicket{}, ErrInvalidConfig
	}
	if strings.TrimSpace(partyID) == "" {
		return PartyTicket{}, ErrInvalidRequest
	}
	if _, exists := b.parties[partyID]; exists {
		return PartyTicket{}, ErrAlreadyQueued
	}
	if mmr < 0 || roster != b.cfg.RosterSize {
		return PartyTicket{}, ErrInvalidRequest
	}
	if len(b.parties) >= b.cfg.MaxPoolSize {
		return PartyTicket{}, ErrPoolFull
	}

	ticket := &PartyTicket{
		PartyID:    partyID,
		MMR:        mmr,
		Roster:     roster,
		Sequence:   b.nextSequence,
		JoinedTick: b.tick,
		Window:     b.cfg.InitialWindow,
		Reserved:   false,
	}
	b.nextSequence++
	b.parties[partyID] = ticket
	return b.ticketCopy(ticket), nil
}

// Leave removes one waiting party from the pool.
func (b *ArenaPairingBoard) Leave(partyID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	ticket, exists := b.parties[partyID]
	if !exists {
		return ErrUnknownParty
	}
	if ticket.Reserved {
		return ErrReserved
	}
	delete(b.parties, partyID)
	return nil
}

// AdvanceTick processes expiry and pairing for one logical tick.
func (b *ArenaPairingBoard) AdvanceTick() AdvanceResult {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.tick < ^uint64(0) {
		b.tick++
	}

	result := AdvanceResult{}

	for _, match := range b.sortedMatches() {
		if match.State != offerReserved || b.tick < match.ExpiresAtTick {
			continue
		}
		match.State = offerExpired
		result.Expired = append(result.Expired, match.PartyA, match.PartyB)
		for _, partyID := range []string{match.PartyA, match.PartyB} {
			if _, exists := b.parties[partyID]; exists {
				delete(b.parties, partyID)
				b.totalExpired++
			}
		}
	}

	for _, ticket := range b.sortedParties() {
		if ticket.Reserved {
			continue
		}
		if b.tick-ticket.JoinedTick >= uint64(b.cfg.MaxWaitTicks) {
			delete(b.parties, ticket.PartyID)
			b.totalExpired++
			result.Expired = append(result.Expired, ticket.PartyID)
		}
	}

	candidates := b.sortedParties()
	paired := make(map[string]bool, len(candidates))
	for i, older := range candidates {
		if paired[older.PartyID] || older.Reserved {
			continue
		}
		window := b.windowFor(*older)
		for j := i + 1; j < len(candidates); j++ {
			younger := candidates[j]
			if paired[younger.PartyID] || younger.Reserved {
				continue
			}
			if absoluteDifference(older.MMR, younger.MMR) > window {
				continue
			}

			offer := b.createMatch(older, younger)
			paired[older.PartyID] = true
			paired[younger.PartyID] = true
			result.Offers = append(result.Offers, offer)
			break
		}
	}

	return result
}

func absoluteDifference(a, c int) int {
	if a >= c {
		return a - c
	}
	return c - a
}

func (b *ArenaPairingBoard) createMatch(a, c *PartyTicket) MatchOffer {
	sequence := b.nextMatch
	b.nextMatch++
	created := b.tick
	match := &matchRecord{
		MatchID:       fmt.Sprintf("match-%d", sequence),
		MatchSequence: sequence,
		PartyA:        a.PartyID,
		PartyB:        c.PartyID,
		CreatedTick:   created,
		ExpiresAtTick: addTicks(created, b.cfg.ReservationTicks),
		State:         offerReserved,
	}
	a.Reserved = true
	c.Reserved = true
	b.matches[match.MatchID] = match
	b.totalMatches++
	return match.offer()
}

// Confirm records one party's confirmation of a match.
func (b *ArenaPairingBoard) Confirm(matchID, partyID string) (MatchOffer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	match, exists := b.matches[matchID]
	if !exists {
		return MatchOffer{}, ErrUnknownMatch
	}
	if partyID != match.PartyA && partyID != match.PartyB {
		return MatchOffer{}, ErrNotInMatch
	}
	if match.State == offerExpired {
		return MatchOffer{}, ErrMatchExpired
	}
	if match.State == offerConfirmed {
		return match.offer(), nil
	}
	if b.tick >= match.ExpiresAtTick {
		return MatchOffer{}, ErrMatchExpired
	}

	if partyID == match.PartyA {
		if match.ConfirmedA {
			return match.offer(), nil
		}
		match.ConfirmedA = true
	} else {
		if match.ConfirmedB {
			return match.offer(), nil
		}
		match.ConfirmedB = true
	}

	if match.ConfirmedA && match.ConfirmedB {
		match.State = offerConfirmed
		delete(b.parties, match.PartyA)
		delete(b.parties, match.PartyB)
	}
	return match.offer(), nil
}

// Offer returns one match copy.
func (b *ArenaPairingBoard) Offer(matchID string) (MatchOffer, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	match, exists := b.matches[matchID]
	if !exists {
		return MatchOffer{}, false
	}
	return match.offer(), true
}

// Ticket returns one party ticket copy.
func (b *ArenaPairingBoard) Ticket(partyID string) (PartyTicket, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ticket, exists := b.parties[partyID]
	if !exists {
		return PartyTicket{}, false
	}
	return b.ticketCopy(ticket), true
}

// PoolStats counts the pool and match activity.
func (b *ArenaPairingBoard) PoolStats() PairingStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := PairingStats{
		TotalMatches: b.totalMatches,
		TotalExpired: b.totalExpired,
		NextSequence: b.nextSequence,
	}
	for _, ticket := range b.parties {
		if ticket.Reserved {
			stats.Reserved++
		} else {
			stats.Queued++
		}
	}
	for _, match := range b.matches {
		if match.State == offerReserved {
			stats.ActiveOffers++
		}
	}
	return stats
}

type boardSnapshot struct {
	Format       string          `json:"format"`
	Version      int             `json:"version"`
	Tick         uint64          `json:"tick"`
	NextSequence uint64          `json:"next_sequence"`
	NextMatch    uint64          `json:"next_match"`
	Parties      []snapshotParty `json:"parties"`
	Matches      []snapshotMatch `json:"matches"`
	TotalMatches int             `json:"total_matches"`
	TotalExpired int             `json:"total_expired"`
}

type snapshotParty struct {
	PartyID    string `json:"party_id"`
	MMR        int    `json:"mmr"`
	Roster     int    `json:"roster"`
	Sequence   uint64 `json:"sequence"`
	JoinedTick uint64 `json:"joined_tick"`
	Window     int    `json:"window"`
	Reserved   bool   `json:"reserved"`
}

type snapshotMatch struct {
	MatchID       string `json:"match_id"`
	MatchSequence uint64 `json:"match_sequence"`
	PartyA        string `json:"party_a"`
	PartyB        string `json:"party_b"`
	CreatedTick   uint64 `json:"created_tick"`
	ExpiresAtTick uint64 `json:"expires_at_tick"`
	State         string `json:"state"`
	ConfirmedA    bool   `json:"confirmed_a"`
	ConfirmedB    bool   `json:"confirmed_b"`
}

// Snapshot exports the pool, matches and counters.
func (b *ArenaPairingBoard) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := boardSnapshot{
		Format:       snapshotFormat,
		Version:      snapshotVersion,
		Tick:         b.tick,
		NextSequence: b.nextSequence,
		NextMatch:    b.nextMatch,
		TotalMatches: b.totalMatches,
		TotalExpired: b.totalExpired,
	}

	for _, ticket := range b.sortedParties() {
		copied := b.ticketCopy(ticket)
		snapshot.Parties = append(snapshot.Parties, snapshotParty{
			PartyID:    copied.PartyID,
			MMR:        copied.MMR,
			Roster:     copied.Roster,
			Sequence:   copied.Sequence,
			JoinedTick: copied.JoinedTick,
			Window:     copied.Window,
			Reserved:   copied.Reserved,
		})
	}
	for _, match := range b.sortedMatches() {
		if match.State != offerReserved {
			continue
		}
		snapshot.Matches = append(snapshot.Matches, snapshotMatch{
			MatchID:       match.MatchID,
			MatchSequence: match.MatchSequence,
			PartyA:        match.PartyA,
			PartyB:        match.PartyB,
			CreatedTick:   match.CreatedTick,
			ExpiresAtTick: match.ExpiresAtTick,
			State:         match.State,
			ConfirmedA:    match.ConfirmedA,
			ConfirmedB:    match.ConfirmedB,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole board state from a snapshot.
func (b *ArenaPairingBoard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot boardSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	parties, matches, err := validateSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.tick = snapshot.Tick
	b.nextSequence = snapshot.NextSequence
	b.nextMatch = snapshot.NextMatch
	b.parties = parties
	b.matches = matches
	b.totalMatches = snapshot.TotalMatches
	b.totalExpired = snapshot.TotalExpired
	return nil
}

func validateSnapshot(snapshot boardSnapshot) (map[string]*PartyTicket, map[string]*matchRecord, error) {
	if snapshot.NextSequence == 0 || snapshot.NextMatch == 0 ||
		snapshot.TotalMatches < 0 || snapshot.TotalExpired < 0 {
		return nil, nil, ErrBadSnapshot
	}

	parties := make(map[string]*PartyTicket, len(snapshot.Parties))
	sequences := make(map[uint64]bool, len(snapshot.Parties))
	for _, party := range snapshot.Parties {
		if strings.TrimSpace(party.PartyID) == "" || party.MMR < 0 ||
			party.Roster <= 0 || party.Window <= 0 ||
			party.Sequence == 0 || party.Sequence >= snapshot.NextSequence ||
			party.JoinedTick > snapshot.Tick || sequences[party.Sequence] {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := parties[party.PartyID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		sequences[party.Sequence] = true
		parties[party.PartyID] = &PartyTicket{
			PartyID:    party.PartyID,
			MMR:        party.MMR,
			Roster:     party.Roster,
			Sequence:   party.Sequence,
			JoinedTick: party.JoinedTick,
			Window:     party.Window,
			Reserved:   party.Reserved,
		}
	}

	matches := make(map[string]*matchRecord, len(snapshot.Matches))
	matchSequences := make(map[uint64]bool, len(snapshot.Matches))
	reservedParty := make(map[string]bool, len(snapshot.Matches)*2)
	for _, match := range snapshot.Matches {
		if match.MatchID == "" || match.MatchSequence == 0 ||
			match.MatchSequence >= snapshot.NextMatch ||
			match.PartyA == "" || match.PartyB == "" || match.PartyA == match.PartyB ||
			match.CreatedTick > snapshot.Tick ||
			match.ExpiresAtTick <= match.CreatedTick ||
			match.State != offerReserved ||
			matchSequences[match.MatchSequence] {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := matches[match.MatchID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if (match.ConfirmedA && match.ConfirmedB) || reservedParty[match.PartyA] || reservedParty[match.PartyB] {
			return nil, nil, ErrBadSnapshot
		}
		partyA, okA := parties[match.PartyA]
		partyB, okB := parties[match.PartyB]
		if !okA || !okB || !partyA.Reserved || !partyB.Reserved {
			return nil, nil, ErrBadSnapshot
		}

		matchSequences[match.MatchSequence] = true
		reservedParty[match.PartyA] = true
		reservedParty[match.PartyB] = true
		matches[match.MatchID] = &matchRecord{
			MatchID:       match.MatchID,
			MatchSequence: match.MatchSequence,
			PartyA:        match.PartyA,
			PartyB:        match.PartyB,
			CreatedTick:   match.CreatedTick,
			ExpiresAtTick: match.ExpiresAtTick,
			State:         match.State,
			ConfirmedA:    match.ConfirmedA,
			ConfirmedB:    match.ConfirmedB,
		}
	}

	for _, party := range parties {
		if party.Reserved != reservedParty[party.PartyID] {
			return nil, nil, ErrBadSnapshot
		}
	}
	if snapshot.TotalMatches < len(matches) {
		return nil, nil, ErrBadSnapshot
	}
	return parties, matches, nil
}
