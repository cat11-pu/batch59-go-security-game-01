package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalid     = errors.New("invalid argument")
	ErrConflict    = errors.New("state already used")
	ErrLimit       = errors.New("limit exceeded")
	ErrNotFound    = errors.New("transaction not found")
	ErrConsumed    = errors.New("transaction already completed")
	ErrClosed      = errors.New("transaction closed")
	ErrExpired     = errors.New("transaction expired")
	ErrMismatch    = errors.New("binding mismatch")
	ErrBadSnapshot = errors.New("bad snapshot")
)

// Config bounds the login transaction ledger.
type Config struct {
	TTL                 int64
	MaxPending          int
	MaxPendingPerClient int
	MaxRecords          int
}

// Transaction is one browser login transaction.
type Transaction struct {
	ID          string
	ClientID    string
	Issuer      string
	RedirectURI string
	Nonce       string
	Status      string
	Failure     string
	CreatedAt   int64
	ExpiresAt   int64
	ConsumedAt  int64
}

// Stats is a snapshot of ledger counters.
type Stats struct {
	Pending   int
	Completed int
	Failed    int
	Expired   int
	Cancelled int
	Records   int
}

// State is the complete restorable state of the ledger.
type State struct {
	Config       Config
	Transactions []Transaction
}

// LoginTransactionLedger binds and consumes browser login transactions.
type LoginTransactionLedger struct {
	cfg Config
}

// NewLoginTransactionLedger creates an empty transaction ledger.
func NewLoginTransactionLedger(cfg Config) *LoginTransactionLedger {
	return &LoginTransactionLedger{cfg: cfg}
}

// Begin opens a pending transaction.
func (l *LoginTransactionLedger) Begin(clientID, issuer, redirectURI, nonce, state string, now int64) (Transaction, error) {
	return Transaction{}, errNotImplemented
}

// Consume checks all bindings and closes a pending transaction once.
func (l *LoginTransactionLedger) Consume(state, clientID, issuer, redirectURI, nonce string, now int64) (Transaction, error) {
	return Transaction{}, errNotImplemented
}

// Cancel closes a pending transaction.
func (l *LoginTransactionLedger) Cancel(state string, now int64) error {
	return errNotImplemented
}

// Sweep expires pending transactions at the supplied logical tick.
func (l *LoginTransactionLedger) Sweep(now int64) int {
	return 0
}

// Get returns a stored transaction, including tombstones.
func (l *LoginTransactionLedger) Get(state string) (Transaction, bool) {
	return Transaction{}, false
}

// PendingCount returns the number of pending transactions.
func (l *LoginTransactionLedger) PendingCount() int {
	return 0
}

// SetLimits validates and replaces the ledger limits.
func (l *LoginTransactionLedger) SetLimits(cfg Config) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (l *LoginTransactionLedger) Stats() Stats {
	return Stats{}
}

// Snapshot captures the complete state.
func (l *LoginTransactionLedger) Snapshot() (State, error) {
	return State{}, errNotImplemented
}

// Restore replaces the complete state.
func (l *LoginTransactionLedger) Restore(state State) error {
	return errNotImplemented
}

// Reset clears all transactions while keeping the configuration.
func (l *LoginTransactionLedger) Reset() {
}
