package task

import (
	"errors"
	"sync"
)

var (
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

const (
	statusPending   = "pending"
	statusCompleted = "completed"
	statusFailed    = "failed"
	statusExpired   = "expired"
	statusCancelled = "cancelled"
)

// Failure reasons name the first binding field that failed the verbatim check.
const (
	reasonClientID    = "client_id mismatch"
	reasonIssuer      = "issuer mismatch"
	reasonRedirectURI = "redirect_uri mismatch"
	reasonNonce       = "nonce mismatch"
)

// Config bounds the login transaction ledger.
type Config struct {
	TTL                 int64
	MaxPending          int
	MaxPendingPerClient int
	MaxRecords          int
}

// Transaction is one browser login transaction. The ID carries the globally
// unique state string that keys the ledger record.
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

// LoginTransactionLedger binds each browser login state to its client,
// issuer, redirect URI and nonce, and seals every transaction at most once.
type LoginTransactionLedger struct {
	mu  sync.Mutex
	cfg Config
	txs map[string]Transaction
}

// NewLoginTransactionLedger creates an empty transaction ledger.
func NewLoginTransactionLedger(cfg Config) *LoginTransactionLedger {
	return &LoginTransactionLedger{
		cfg: cfg,
		txs: make(map[string]Transaction),
	}
}

// validConfig reports whether the budgets are usable: the TTL must be
// positive and every limit must be non-negative.
func validConfig(cfg Config) bool {
	return cfg.TTL > 0 &&
		cfg.MaxPending >= 0 &&
		cfg.MaxPendingPerClient >= 0 &&
		cfg.MaxRecords >= 0
}

// validBindings enforces the non-empty contract for every bound value.
func validBindings(clientID, issuer, redirectURI, nonce, state string) bool {
	return clientID != "" &&
		issuer != "" &&
		redirectURI != "" &&
		nonce != "" &&
		state != ""
}

// pendingCountLocked counts pending transactions. The caller holds mu.
func (l *LoginTransactionLedger) pendingCountLocked() int {
	count := 0
	for _, tx := range l.txs {
		if tx.Status == statusPending {
			count++
		}
	}
	return count
}

// pendingCountForClientLocked counts pending transactions for one client.
// The caller holds mu.
func (l *LoginTransactionLedger) pendingCountForClientLocked(clientID string) int {
	count := 0
	for _, tx := range l.txs {
		if tx.Status == statusPending && tx.ClientID == clientID {
			count++
		}
	}
	return count
}

// Begin opens a pending transaction bound to the supplied client, issuer,
// callback URI, nonce and state. The state string is the global key; its
// record is retained as a tombstone after every terminal transition.
func (l *LoginTransactionLedger) Begin(clientID, issuer, redirectURI, nonce, state string, now int64) (Transaction, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validBindings(clientID, issuer, redirectURI, nonce, state) || !validConfig(l.cfg) {
		return Transaction{}, ErrInvalid
	}
	if _, exists := l.txs[state]; exists {
		return Transaction{}, ErrConflict
	}
	if l.pendingCountLocked() >= l.cfg.MaxPending {
		return Transaction{}, ErrLimit
	}
	if l.pendingCountForClientLocked(clientID) >= l.cfg.MaxPendingPerClient {
		return Transaction{}, ErrLimit
	}
	if len(l.txs) >= l.cfg.MaxRecords {
		return Transaction{}, ErrLimit
	}

	tx := Transaction{
		ID:          state,
		ClientID:    clientID,
		Issuer:      issuer,
		RedirectURI: redirectURI,
		Nonce:       nonce,
		Status:      statusPending,
		CreatedAt:   now,
		ExpiresAt:   now + l.cfg.TTL,
	}
	l.txs[state] = tx
	return tx, nil
}

// Consume checks all bindings verbatim and seals a pending transaction
// exactly once. Binding verification and the terminal state transition run
// inside the same critical section, so concurrent consumers have one winner.
func (l *LoginTransactionLedger) Consume(state, clientID, issuer, redirectURI, nonce string, now int64) (Transaction, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	tx, ok := l.txs[state]
	if !ok {
		return Transaction{}, ErrNotFound
	}

	// Fixed status order: a completed record is a consumed tombstone; every
	// other sealed (non-pending) record is closed.
	switch tx.Status {
	case statusCompleted:
		return Transaction{}, ErrConsumed
	case statusFailed, statusExpired, statusCancelled:
		return Transaction{}, ErrClosed
	}

	// Reaching the absolute expiry seals the record as expired before any
	// binding field is inspected.
	if now >= tx.ExpiresAt {
		tx.Status = statusExpired
		l.txs[state] = tx
		return Transaction{}, ErrExpired
	}

	// Compare bindings in the fixed order, exactly as supplied: no case
	// folding and no whitespace trimming. The first mismatch seals the
	// record as failed and records the offending field as the reason.
	if tx.ClientID != clientID {
		tx.Status = statusFailed
		tx.Failure = reasonClientID
		l.txs[state] = tx
		return Transaction{}, ErrMismatch
	}
	if tx.Issuer != issuer {
		tx.Status = statusFailed
		tx.Failure = reasonIssuer
		l.txs[state] = tx
		return Transaction{}, ErrMismatch
	}
	if tx.RedirectURI != redirectURI {
		tx.Status = statusFailed
		tx.Failure = reasonRedirectURI
		l.txs[state] = tx
		return Transaction{}, ErrMismatch
	}
	if tx.Nonce != nonce {
		tx.Status = statusFailed
		tx.Failure = reasonNonce
		l.txs[state] = tx
		return Transaction{}, ErrMismatch
	}

	tx.Status = statusCompleted
	tx.ConsumedAt = now
	l.txs[state] = tx
	return tx, nil
}

// Cancel acts only on pending transactions. Cancelling an already cancelled
// record is a successful no-op that does not rewrite the tombstone; a
// completed record is consumed and an expired one is reported as expired.
func (l *LoginTransactionLedger) Cancel(state string, now int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	tx, ok := l.txs[state]
	if !ok {
		return ErrNotFound
	}

	switch tx.Status {
	case statusCancelled:
		return nil
	case statusCompleted:
		return ErrConsumed
	case statusExpired:
		return ErrExpired
	case statusFailed:
		return ErrClosed
	}

	if now >= tx.ExpiresAt {
		tx.Status = statusExpired
		l.txs[state] = tx
		return ErrExpired
	}

	tx.Status = statusCancelled
	l.txs[state] = tx
	return nil
}

// Sweep expires pending transactions whose absolute expiry has been reached
// at the supplied logical tick and returns the number expired. Sealed
// (consumed, failed, expired or cancelled) records are untouched.
func (l *LoginTransactionLedger) Sweep(now int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	expired := 0
	for state, tx := range l.txs {
		if tx.Status == statusPending && now >= tx.ExpiresAt {
			tx.Status = statusExpired
			l.txs[state] = tx
			expired++
		}
	}
	return expired
}

// Get returns a stored transaction copy, including every retained tombstone.
func (l *LoginTransactionLedger) Get(state string) (Transaction, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, ok := l.txs[state]
	return tx, ok
}

// PendingCount returns the number of currently pending transactions.
func (l *LoginTransactionLedger) PendingCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pendingCountLocked()
}

// SetLimits validates the whole configuration and replaces the limits
// atomically. Lowering the global pending cap below the current pending
// count is rejected with ErrLimit; existing records are always retained.
func (l *LoginTransactionLedger) SetLimits(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validConfig(cfg) {
		return ErrInvalid
	}
	if l.pendingCountLocked() > cfg.MaxPending {
		return ErrLimit
	}
	l.cfg = cfg
	return nil
}

// Stats derives the counters from every retained record, so tombstones and
// failure reasons stay accounted for after snapshot restore.
func (l *LoginTransactionLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := Stats{Records: len(l.txs)}
	for _, tx := range l.txs {
		switch tx.Status {
		case statusPending:
			stats.Pending++
		case statusCompleted:
			stats.Completed++
		case statusFailed:
			stats.Failed++
		case statusExpired:
			stats.Expired++
		case statusCancelled:
			stats.Cancelled++
		}
	}
	return stats
}

// Snapshot captures the complete state: configuration plus every transaction
// with its tombstone status and failure reason.
func (l *LoginTransactionLedger) Snapshot() (State, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	transactions := make([]Transaction, 0, len(l.txs))
	for _, tx := range l.txs {
		transactions = append(transactions, tx)
	}
	return State{Config: l.cfg, Transactions: transactions}, nil
}

// validateSnapshot checks structural integrity before replacing live state.
// It never mutates the ledger.
func validateSnapshot(snapshot State) error {
	if !validConfig(snapshot.Config) {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(snapshot.Transactions))
	for _, tx := range snapshot.Transactions {
		if tx.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicated := seen[tx.ID]; duplicated {
			return ErrBadSnapshot
		}
		seen[tx.ID] = struct{}{}

		if tx.ClientID == "" || tx.Issuer == "" || tx.RedirectURI == "" || tx.Nonce == "" {
			return ErrBadSnapshot
		}
		switch tx.Status {
		case statusPending, statusCompleted, statusFailed, statusExpired, statusCancelled:
		default:
			return ErrBadSnapshot
		}
		if tx.Status == statusFailed && tx.Failure == "" {
			return ErrBadSnapshot
		}
		if tx.ExpiresAt <= tx.CreatedAt {
			return ErrBadSnapshot
		}
	}
	return nil
}

// Restore replaces the complete ledger state with the snapshot. A damaged
// snapshot yields ErrBadSnapshot and leaves the current state untouched.
func (l *LoginTransactionLedger) Restore(snapshot State) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateSnapshot(snapshot); err != nil {
		return err
	}

	transactions := make(map[string]Transaction, len(snapshot.Transactions))
	for _, tx := range snapshot.Transactions {
		transactions[tx.ID] = tx
	}
	l.txs = transactions
	l.cfg = snapshot.Config
	return nil
}

// Reset drops every transaction while retaining the configuration.
func (l *LoginTransactionLedger) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.txs = make(map[string]Transaction)
}
