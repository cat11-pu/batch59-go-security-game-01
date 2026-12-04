package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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

// TradeSwapArbiter arbitrates two-sided atomic exchanges.
type TradeSwapArbiter struct {
	cfg Config
}

// NewTradeSwapArbiter creates an empty exchange ledger.
func NewTradeSwapArbiter(cfg Config) *TradeSwapArbiter {
	return &TradeSwapArbiter{cfg: cfg}
}

// RegisterPlayer adds a player load record.
func (a *TradeSwapArbiter) RegisterPlayer(id string, load, limit int64) error {
	return errNotImplemented
}

// Player returns a registered player.
func (a *TradeSwapArbiter) Player(id string) (Player, bool) {
	return Player{}, false
}

// OpenTrade starts one exchange between two players.
func (a *TradeSwapArbiter) OpenTrade(id, sideA, sideB string, expiresAt int64) error {
	return errNotImplemented
}

// Stage places one item into a side's offer.
func (a *TradeSwapArbiter) Stage(tradeID, playerID string, item ItemStack) error {
	return errNotImplemented
}

// Unstage removes one item from a side's offer.
func (a *TradeSwapArbiter) Unstage(tradeID, playerID, itemID string) error {
	return errNotImplemented
}

// SetCurrency sets one side's currency contribution.
func (a *TradeSwapArbiter) SetCurrency(tradeID, playerID string, amount int64) error {
	return errNotImplemented
}

// Confirm records a player's confirmation of the current revision.
func (a *TradeSwapArbiter) Confirm(tradeID, playerID string) (int, error) {
	return 0, errNotImplemented
}

// Commit applies the exchange atomically.
func (a *TradeSwapArbiter) Commit(tradeID string, now int64) (CommitResult, error) {
	return CommitResult{}, errNotImplemented
}

// Cancel closes an uncommitted exchange.
func (a *TradeSwapArbiter) Cancel(tradeID string) error {
	return errNotImplemented
}

// Sweep expires uncommitted exchanges at the supplied logical tick.
func (a *TradeSwapArbiter) Sweep(now int64) int {
	return 0
}

// Trade returns a detached view of one exchange.
func (a *TradeSwapArbiter) Trade(tradeID string) (TradeView, error) {
	return TradeView{}, errNotImplemented
}

// Stats returns the current counters.
func (a *TradeSwapArbiter) Stats() Stats {
	return Stats{}
}

// Snapshot captures the complete state.
func (a *TradeSwapArbiter) Snapshot() (State, error) {
	return State{}, errNotImplemented
}

// Restore replaces the complete state.
func (a *TradeSwapArbiter) Restore(state State) error {
	return errNotImplemented
}
