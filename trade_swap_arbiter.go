package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalid   = errors.New("invalid argument")
	ErrNotFound  = errors.New("not found")
	ErrCommitted = errors.New("trade closed")
	ErrNotReady  = errors.New("confirmations missing")
	ErrCapacity  = errors.New("load limit exceeded")
	ErrDuplicate = errors.New("duplicate item")
	ErrConflict  = errors.New("conflict")
	ErrExpired   = errors.New("trade expired")
	ErrLimit     = errors.New("limit exceeded")
)

// Config bounds the exchange ledger.
type Config struct {
	MaxOfferSlots int
	MaxOpenTrades int
	MaxCurrency   int64
}

// ItemStack is one item instance placed into an offer.
type ItemStack struct {
	ItemID   string
	SlotKind string
	Slots    int
	Weight   int64
}

// Player records accumulated load and its limit.
type Player struct {
	ID        string
	Load      int64
	LoadLimit int64
}

// Offer is one side's current contribution.
type Offer struct {
	Items    []ItemStack
	Currency int64
}

// TradeView is a detached view of one exchange.
type TradeView struct {
	ID        string
	SideA     string
	SideB     string
	State     string
	Revision  int
	ExpiresAt int64
	Offers    map[string]Offer
	Confirmed map[string]int
}

// CommitResult is the immutable outcome of a successful exchange.
type CommitResult struct {
	TradeID   string
	Revision  int
	Delivered map[string][]ItemStack
	Currency  map[string]int64
}

// Stats is a snapshot of ledger counters.
type Stats struct {
	Open           int
	Committed      int
	Cancelled      int
	Expired        int
	StagedItems    int
	CurrencyVolume int64
}

// State is the complete restorable state of the arbiter.
type State struct {
	Config  Config
	Players []Player
	Trades  []TradeView
	Results []CommitResult
}

const (
	tradeStateOpen      = "open"
	tradeStateCommitted = "committed"
	tradeStateCancelled = "cancelled"
	tradeStateExpired   = "expired"
)

// offerRecord is the mutable quote contributed by one trade side.
type offerRecord struct {
	items    []ItemStack
	index    map[string]int
	currency int64
}

func newOfferRecord() *offerRecord {
	return &offerRecord{index: make(map[string]int)}
}

func (o *offerRecord) totalWeight() int64 {
	var total int64
	for _, item := range o.items {
		total += item.Weight
	}
	return total
}

func (o *offerRecord) reindex() {
	o.index = make(map[string]int, len(o.items))
	for i, item := range o.items {
		o.index[item.ItemID] = i
	}
}

func cloneItems(items []ItemStack) []ItemStack {
	if len(items) == 0 {
		return []ItemStack{}
	}
	copied := make([]ItemStack, len(items))
	copy(copied, items)
	return copied
}

func cloneOffer(offer *offerRecord) Offer {
	if offer == nil {
		return Offer{Items: []ItemStack{}}
	}
	return Offer{Items: cloneItems(offer.items), Currency: offer.currency}
}

func cloneResult(result *CommitResult) CommitResult {
	if result == nil {
		return CommitResult{}
	}
	copied := CommitResult{
		TradeID:   result.TradeID,
		Revision:  result.Revision,
		Delivered: make(map[string][]ItemStack, len(result.Delivered)),
		Currency:  make(map[string]int64, len(result.Currency)),
	}
	for playerID, items := range result.Delivered {
		copied.Delivered[playerID] = cloneItems(items)
	}
	for playerID, amount := range result.Currency {
		copied.Currency[playerID] = amount
	}
	return copied
}

// tradeRecord is the internal ledger entry for one exchange.
type tradeRecord struct {
	id        string
	sideA     string
	sideB     string
	expiresAt int64
	revision  int
	status    string
	offers    map[string]*offerRecord
	confirmed map[string]int
	result    *CommitResult
}

func (t *tradeRecord) isParty(playerID string) bool {
	return playerID == t.sideA || playerID == t.sideB
}

// bumpRevision advances the quote version and invalidates every stale
// confirmation.
func (t *tradeRecord) bumpRevision() {
	t.revision++
	t.confirmed = make(map[string]int)
}

// view builds a detached, deep-copied TradeView.
func (t *tradeRecord) view() TradeView {
	view := TradeView{
		ID:        t.id,
		SideA:     t.sideA,
		SideB:     t.sideB,
		State:     t.status,
		Revision:  t.revision,
		ExpiresAt: t.expiresAt,
		Offers: map[string]Offer{
			t.sideA: cloneOffer(t.offers[t.sideA]),
			t.sideB: cloneOffer(t.offers[t.sideB]),
		},
		Confirmed: make(map[string]int, len(t.confirmed)),
	}
	for playerID, revision := range t.confirmed {
		view.Confirmed[playerID] = revision
	}
	return view
}

// TradeSwapArbiter arbitrates two-sided atomic exchanges.
type TradeSwapArbiter struct {
	cfg     Config
	mu      sync.Mutex
	players map[string]Player
	trades  map[string]*tradeRecord
	order   []string
}

// NewTradeSwapArbiter creates an empty exchange ledger.
func NewTradeSwapArbiter(cfg Config) *TradeSwapArbiter {
	return &TradeSwapArbiter{
		cfg:     cfg,
		players: make(map[string]Player),
		trades:  make(map[string]*tradeRecord),
	}
}

// RegisterPlayer adds a player load record.
func (a *TradeSwapArbiter) RegisterPlayer(id string, load, limit int64) error {
	if id == "" || load < 0 || limit < 0 {
		return ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.players[id]; exists {
		return ErrConflict
	}
	a.players[id] = Player{ID: id, Load: load, LoadLimit: limit}
	return nil
}

// Player returns a registered player.
func (a *TradeSwapArbiter) Player(id string) (Player, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	player, ok := a.players[id]
	return player, ok
}

// OpenTrade starts one exchange between two players.
func (a *TradeSwapArbiter) OpenTrade(id, sideA, sideB string, expiresAt int64) error {
	if id == "" || sideA == "" || sideB == "" {
		return ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.trades[id]; exists {
		return ErrConflict
	}
	if _, ok := a.players[sideA]; !ok {
		return ErrNotFound
	}
	if _, ok := a.players[sideB]; !ok {
		return ErrNotFound
	}
	if sideA == sideB {
		return ErrInvalid
	}
	for _, tradeID := range a.order {
		trade := a.trades[tradeID]
		if trade.status != tradeStateOpen {
			continue
		}
		if trade.sideA == sideA || trade.sideB == sideA ||
			trade.sideA == sideB || trade.sideB == sideB {
			return ErrConflict
		}
	}
	if a.openTradeCountLocked() >= a.cfg.MaxOpenTrades {
		return ErrLimit
	}

	trade := &tradeRecord{
		id:        id,
		sideA:     sideA,
		sideB:     sideB,
		expiresAt: expiresAt,
		revision:  0,
		status:    tradeStateOpen,
		offers: map[string]*offerRecord{
			sideA: newOfferRecord(),
			sideB: newOfferRecord(),
		},
		confirmed: make(map[string]int),
	}
	a.trades[id] = trade
	a.order = append(a.order, id)
	return nil
}

func (a *TradeSwapArbiter) openTradeCountLocked() int {
	count := 0
	for _, tradeID := range a.order {
		if a.trades[tradeID].status == tradeStateOpen {
			count++
		}
	}
	return count
}

// Stage places one item into a side's offer.
func (a *TradeSwapArbiter) Stage(tradeID, playerID string, item ItemStack) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	trade, ok := a.trades[tradeID]
	if !ok {
		return ErrNotFound
	}
	if trade.status != tradeStateOpen {
		return ErrCommitted
	}
	if _, registered := a.players[playerID]; !registered || !trade.isParty(playerID) {
		return ErrNotFound
	}
	// An item identity is unique across the whole trade, so the same item
	// can never be quoted by both sides as two copies.
	for _, side := range []string{trade.sideA, trade.sideB} {
		if _, exists := trade.offers[side].index[item.ItemID]; exists {
			return ErrDuplicate
		}
	}
	offer := trade.offers[playerID]
	if len(offer.items) >= a.cfg.MaxOfferSlots {
		return ErrLimit
	}

	offer.items = append(offer.items, item)
	offer.index[item.ItemID] = len(offer.items) - 1
	trade.bumpRevision()
	return nil
}

// Unstage removes one item from a side's own offer.
func (a *TradeSwapArbiter) Unstage(tradeID, playerID, itemID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	trade, ok := a.trades[tradeID]
	if !ok {
		return ErrNotFound
	}
	if trade.status != tradeStateOpen {
		return ErrCommitted
	}
	if !trade.isParty(playerID) {
		return ErrNotFound
	}
	offer := trade.offers[playerID]
	index, exists := offer.index[itemID]
	if !exists {
		return ErrNotFound
	}

	offer.items = append(offer.items[:index], offer.items[index+1:]...)
	offer.reindex()
	trade.bumpRevision()
	return nil
}

// SetCurrency sets one side's currency contribution.
func (a *TradeSwapArbiter) SetCurrency(tradeID, playerID string, amount int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if amount < 0 {
		return ErrInvalid
	}
	if amount > a.cfg.MaxCurrency {
		return ErrLimit
	}
	trade, ok := a.trades[tradeID]
	if !ok {
		return ErrNotFound
	}
	if trade.status != tradeStateOpen {
		return ErrCommitted
	}
	if !trade.isParty(playerID) {
		return ErrNotFound
	}

	trade.offers[playerID].currency = amount
	trade.bumpRevision()
	return nil
}

// Confirm records a player's confirmation of the current revision.
func (a *TradeSwapArbiter) Confirm(tradeID, playerID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	trade, ok := a.trades[tradeID]
	if !ok {
		return 0, ErrNotFound
	}
	if trade.status != tradeStateOpen {
		return 0, ErrCommitted
	}
	if !trade.isParty(playerID) {
		return 0, ErrNotFound
	}

	revision := trade.revision
	if confirmedRevision, recorded := trade.confirmed[playerID]; recorded && confirmedRevision == revision {
		return revision, nil
	}
	trade.confirmed[playerID] = revision
	return revision, nil
}

// Commit validates the whole exchange and applies both players' loads in one
// atomic critical section. A repeated commit returns the first result.
func (a *TradeSwapArbiter) Commit(tradeID string, now int64) (CommitResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	trade, ok := a.trades[tradeID]
	if !ok {
		return CommitResult{}, ErrNotFound
	}
	if trade.status == tradeStateCommitted {
		if trade.result != nil {
			return cloneResult(trade.result), nil
		}
		return CommitResult{}, ErrCommitted
	}
	if trade.status != tradeStateOpen {
		return CommitResult{}, ErrCommitted
	}
	if now >= trade.expiresAt {
		trade.status = tradeStateExpired
		return CommitResult{}, ErrExpired
	}

	revision := trade.revision
	revA, confirmedA := trade.confirmed[trade.sideA]
	revB, confirmedB := trade.confirmed[trade.sideB]
	if !confirmedA || !confirmedB || revA != revision || revB != revision {
		return CommitResult{}, ErrNotReady
	}

	playerA := a.players[trade.sideA]
	playerB := a.players[trade.sideB]
	offerA := trade.offers[trade.sideA]
	offerB := trade.offers[trade.sideB]

	// Whole-trade capacity check before any ledger mutation.
	newLoadA := playerA.Load - offerA.totalWeight() + offerB.totalWeight()
	newLoadB := playerB.Load - offerB.totalWeight() + offerA.totalWeight()
	if newLoadA > playerA.LoadLimit || newLoadB > playerB.LoadLimit {
		return CommitResult{}, ErrCapacity
	}

	// Atomic settlement: both loads, quote clearance and the delivery record
	// are committed together under the same lock.
	playerA.Load = newLoadA
	playerB.Load = newLoadB
	a.players[trade.sideA] = playerA
	a.players[trade.sideB] = playerB

	result := &CommitResult{
		TradeID:  trade.id,
		Revision: revision,
		Delivered: map[string][]ItemStack{
			trade.sideA: cloneItems(offerB.items),
			trade.sideB: cloneItems(offerA.items),
		},
		Currency: map[string]int64{
			trade.sideA: offerB.currency,
			trade.sideB: offerA.currency,
		},
	}
	trade.result = result
	trade.status = tradeStateCommitted
	trade.offers[trade.sideA] = newOfferRecord()
	trade.offers[trade.sideB] = newOfferRecord()

	return cloneResult(result), nil
}

// Cancel closes an uncommitted exchange. Repeated cancellation is a no-op.
func (a *TradeSwapArbiter) Cancel(tradeID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	trade, ok := a.trades[tradeID]
	if !ok {
		return ErrNotFound
	}
	switch trade.status {
	case tradeStateCommitted:
		return ErrCommitted
	case tradeStateCancelled, tradeStateExpired:
		return nil
	default:
		trade.status = tradeStateCancelled
		return nil
	}
}

// Sweep expires due uncommitted exchanges at the supplied logical tick and
// returns the number swept. Occupancy is derived from open trades, so swept
// trades release both players' open-trade slots immediately.
func (a *TradeSwapArbiter) Sweep(now int64) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	swept := 0
	for _, tradeID := range a.order {
		trade := a.trades[tradeID]
		if trade.status == tradeStateOpen && now >= trade.expiresAt {
			trade.status = tradeStateExpired
			swept++
		}
	}
	return swept
}

// Trade returns a detached view of one exchange.
func (a *TradeSwapArbiter) Trade(tradeID string) (TradeView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	trade, ok := a.trades[tradeID]
	if !ok {
		return TradeView{}, ErrNotFound
	}
	return trade.view(), nil
}

// Stats returns the current ledger counters.
func (a *TradeSwapArbiter) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := Stats{}
	for _, tradeID := range a.order {
		trade := a.trades[tradeID]
		switch trade.status {
		case tradeStateOpen:
			stats.Open++
			for _, offer := range trade.offers {
				stats.StagedItems += len(offer.items)
				stats.CurrencyVolume += offer.currency
			}
		case tradeStateCommitted:
			stats.Committed++
		case tradeStateCancelled:
			stats.Cancelled++
		case tradeStateExpired:
			stats.Expired++
		}
	}
	return stats
}

// Snapshot captures players, trades, revisions, confirmations, results and
// absolute expiry moments as detached values.
func (a *TradeSwapArbiter) Snapshot() (State, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := State{
		Config:  a.cfg,
		Players: make([]Player, 0, len(a.players)),
		Trades:  make([]TradeView, 0, len(a.order)),
		Results: make([]CommitResult, 0),
	}

	playerIDs := make([]string, 0, len(a.players))
	for playerID := range a.players {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)
	for _, playerID := range playerIDs {
		state.Players = append(state.Players, a.players[playerID])
	}

	for _, tradeID := range a.order {
		trade := a.trades[tradeID]
		state.Trades = append(state.Trades, trade.view())
		if trade.result != nil {
			state.Results = append(state.Results, cloneResult(trade.result))
		}
	}
	return state, nil
}

// Restore replaces the complete ledger state with a deep copy of the snapshot.
// Committed results, revisions, confirmations and absolute expiry moments
// are restored exactly.
func (a *TradeSwapArbiter) Restore(state State) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	players := make(map[string]Player, len(state.Players))
	for _, player := range state.Players {
		players[player.ID] = player
	}

	results := make(map[string]*CommitResult, len(state.Results))
	for i := range state.Results {
		result := cloneResult(&state.Results[i])
		results[result.TradeID] = &result
	}

	trades := make(map[string]*tradeRecord, len(state.Trades))
	order := make([]string, 0, len(state.Trades))
	for _, view := range state.Trades {
		trade := &tradeRecord{
			id:        view.ID,
			sideA:     view.SideA,
			sideB:     view.SideB,
			expiresAt: view.ExpiresAt,
			revision:  view.Revision,
			status:    view.State,
			offers:    make(map[string]*offerRecord),
			confirmed: make(map[string]int, len(view.Confirmed)),
		}
		for playerID, offer := range view.Offers {
			record := newOfferRecord()
			record.items = cloneItems(offer.Items)
			record.currency = offer.Currency
			record.reindex()
			trade.offers[playerID] = record
		}
		if _, ok := trade.offers[trade.sideA]; !ok {
			trade.offers[trade.sideA] = newOfferRecord()
		}
		if _, ok := trade.offers[trade.sideB]; !ok {
			trade.offers[trade.sideB] = newOfferRecord()
		}
		for playerID, revision := range view.Confirmed {
			trade.confirmed[playerID] = revision
		}
		if result, ok := results[view.ID]; ok {
			trade.result = result
			if trade.status == "" {
				trade.status = tradeStateCommitted
			}
		}
		if trade.status == "" {
			trade.status = tradeStateOpen
		}
		trades[view.ID] = trade
		order = append(order, view.ID)
	}

	a.cfg = state.Config
	a.players = players
	a.trades = trades
	a.order = order
	return nil
}
