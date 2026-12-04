package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering sessions and propagating a single logout.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrSessionExists   = errors.New("session identifier already registered")
	ErrIndexReused     = errors.New("session index already registered")
	ErrSessionBudget   = errors.New("session budget exhausted")
	ErrNoSessions      = errors.New("principal has no active session")
	ErrLogoutInFlight  = errors.New("principal already has an open logout transaction")
	ErrTargetBudget    = errors.New("logout transaction target budget exhausted")
	ErrUnknownTxn      = errors.New("unknown logout transaction")
	ErrUnknownTarget   = errors.New("service is not a target of this transaction")
	ErrInvalidReceipt  = errors.New("receipt must be success or failure")
	ErrTxnClosed       = errors.New("logout transaction is already sealed")
	ErrReceiptConflict = errors.New("target already recorded a different receipt")
	ErrTxnExpired      = errors.New("logout transaction passed its deadline")
	ErrBadSnapshot     = errors.New("malformed logout snapshot")
)

const (
	sessionActive  = "active"
	sessionRevoked = "revoked"

	txnCollecting = "collecting"
	txnSealed     = "sealed"

	outcomeAllRevoked = "all-revoked"
	outcomePartial    = "partial"
	outcomeExpired    = "expired"

	targetPending = "pending"
	targetRevoked = "revoked"
	targetFailed  = "failed"

	receiptSuccess = "success"
	receiptFailure = "failure"

	snapshotVersion = 1
)

// LogoutConfig carries the logout deadline and the session and target bounds.
type LogoutConfig struct {
	LogoutTTL   time.Duration
	MaxSessions int
	MaxTargets  int
}

// Session is one authenticated session at one service provider.
type Session struct {
	SessionID    string
	Principal    string
	ServiceID    string
	SessionIndex string
	State        string
	CreatedAt    time.Time
	RevokedAt    time.Time
}

// LogoutTarget is one session the transaction must terminate.
type LogoutTarget struct {
	ServiceID string
	SessionID string
	State     string
	Receipt   string
}

// LogoutTxn is one single logout transaction over the sessions of a principal.
type LogoutTxn struct {
	TxnID     string
	Principal string
	State     string
	Outcome   string
	Targets   []LogoutTarget
	StartedAt time.Time
	Deadline  time.Time
}

// ReceiptResult reports the effect of one submitted service receipt.
type ReceiptResult struct {
	TxnID     string
	ServiceID string
	Duplicate bool
	Remaining int
	State     string
	Outcome   string
}

// LogoutStats reports session and transaction counters.
type LogoutStats struct {
	Sessions   int
	Revoked    int
	OpenTxns   int
	SealedTxns int
	Duplicates int
}

// SamlLogoutPropagator owns sessions, session indexes and logout transactions.
type SamlLogoutPropagator struct {
	cfg    LogoutConfig
	now    time.Time
	nowSet bool
	mu     sync.Mutex

	sessions        map[string]Session
	sessionIndexes  map[string]string
	txns            map[string]*LogoutTxn
	openByPrincipal map[string]string
	duplicates      int
	nextTxnID       uint64
}

// NewSamlLogoutPropagator builds an empty propagator with the given bounds.
func NewSamlLogoutPropagator(cfg LogoutConfig) *SamlLogoutPropagator {
	return &SamlLogoutPropagator{
		cfg:             cfg,
		sessions:        make(map[string]Session),
		sessionIndexes:  make(map[string]string),
		txns:            make(map[string]*LogoutTxn),
		openByPrincipal: make(map[string]string),
	}
}

// Config returns the bounds the propagator was built with.
func (p *SamlLogoutPropagator) Config() LogoutConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SetNow moves the module clock used for every deadline decision.
func (p *SamlLogoutPropagator) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
	p.nowSet = true
}

func (p *SamlLogoutPropagator) currentTimeLocked() time.Time {
	if p.nowSet {
		return p.now
	}
	return time.Now()
}

func validIdentityField(value string) bool {
	return strings.TrimSpace(value) != ""
}

func cloneTxn(txn LogoutTxn) LogoutTxn {
	cloned := txn
	cloned.Targets = append(make([]LogoutTarget, 0, len(txn.Targets)), txn.Targets...)
	return cloned
}

func (p *SamlLogoutPropagator) expireLocked(txn *LogoutTxn) {
	txn.State = txnSealed
	txn.Outcome = outcomeExpired
	delete(p.openByPrincipal, txn.Principal)
}

func (p *SamlLogoutPropagator) sealTransactionLocked(txn *LogoutTxn) {
	allRevoked := true
	for _, target := range txn.Targets {
		if target.Receipt != receiptSuccess || target.State != targetRevoked {
			allRevoked = false
			break
		}
	}

	txn.State = txnSealed
	if allRevoked {
		txn.Outcome = outcomeAllRevoked
	} else {
		txn.Outcome = outcomePartial
	}
	delete(p.openByPrincipal, txn.Principal)
}

func (p *SamlLogoutPropagator) receiptResultLocked(txn *LogoutTxn, serviceID string, duplicate bool) ReceiptResult {
	remaining := 0
	for _, target := range txn.Targets {
		if target.State == targetPending {
			remaining++
		}
	}
	return ReceiptResult{
		TxnID:     txn.TxnID,
		ServiceID: serviceID,
		Duplicate: duplicate,
		Remaining: remaining,
		State:     txn.State,
		Outcome:   txn.Outcome,
	}
}

// RegisterSession records one active session and its session index.
func (p *SamlLogoutPropagator) RegisterSession(session Session) error {
	if !validIdentityField(session.SessionID) ||
		!validIdentityField(session.Principal) ||
		!validIdentityField(session.ServiceID) ||
		!validIdentityField(session.SessionIndex) {
		return ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.sessions[session.SessionID]; exists {
		return ErrSessionExists
	}
	if _, exists := p.sessionIndexes[session.SessionIndex]; exists {
		return ErrIndexReused
	}
	if p.cfg.MaxSessions > 0 && len(p.sessions) >= p.cfg.MaxSessions {
		return ErrSessionBudget
	}

	recorded := Session{
		SessionID:    session.SessionID,
		Principal:    session.Principal,
		ServiceID:    session.ServiceID,
		SessionIndex: session.SessionIndex,
		State:        sessionActive,
		CreatedAt:    p.currentTimeLocked(),
	}
	p.sessions[recorded.SessionID] = recorded
	p.sessionIndexes[recorded.SessionIndex] = recorded.SessionID
	return nil
}

// BeginLogout opens one transaction over the active sessions of a principal.
func (p *SamlLogoutPropagator) BeginLogout(principal string) (LogoutTxn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	candidates := make([]Session, 0)
	for _, session := range p.sessions {
		if session.Principal == principal && session.State == sessionActive {
			candidates = append(candidates, session)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].ServiceID != candidates[j].ServiceID {
			return candidates[i].ServiceID < candidates[j].ServiceID
		}
		return candidates[i].SessionID < candidates[j].SessionID
	})

	if len(candidates) == 0 {
		return LogoutTxn{}, ErrNoSessions
	}
	if _, inFlight := p.openByPrincipal[principal]; inFlight {
		return LogoutTxn{}, ErrLogoutInFlight
	}
	if p.cfg.MaxTargets > 0 && len(candidates) > p.cfg.MaxTargets {
		return LogoutTxn{}, ErrTargetBudget
	}

	now := p.currentTimeLocked()
	p.nextTxnID++
	txnID := fmt.Sprintf("logout-txn-%d", p.nextTxnID)
	targets := make([]LogoutTarget, 0, len(candidates))
	for _, session := range candidates {
		targets = append(targets, LogoutTarget{
			ServiceID: session.ServiceID,
			SessionID: session.SessionID,
			State:     targetPending,
		})
	}

	txn := &LogoutTxn{
		TxnID:     txnID,
		Principal: principal,
		State:     txnCollecting,
		Targets:   targets,
		StartedAt: now,
		Deadline:  now.Add(p.cfg.LogoutTTL),
	}
	p.txns[txnID] = txn
	p.openByPrincipal[principal] = txnID
	return cloneTxn(*txn), nil
}

// SubmitReceipt records one service logout receipt against a target.
func (p *SamlLogoutPropagator) SubmitReceipt(txnID, serviceID, receipt string) (ReceiptResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	txn, exists := p.txns[txnID]
	if !exists {
		return ReceiptResult{}, ErrUnknownTxn
	}
	if txn.State == txnSealed {
		return ReceiptResult{}, ErrTxnClosed
	}

	now := p.currentTimeLocked()
	if !now.Before(txn.Deadline) {
		p.expireLocked(txn)
		return ReceiptResult{}, ErrTxnExpired
	}

	targetIndex := -1
	for index := range txn.Targets {
		if txn.Targets[index].ServiceID == serviceID {
			targetIndex = index
			break
		}
	}
	if targetIndex < 0 {
		return ReceiptResult{}, ErrUnknownTarget
	}
	if receipt != receiptSuccess && receipt != receiptFailure {
		return ReceiptResult{}, ErrInvalidReceipt
	}

	target := &txn.Targets[targetIndex]
	if target.Receipt != "" {
		if target.Receipt == receipt {
			p.duplicates++
			return p.receiptResultLocked(txn, serviceID, true), nil
		}
		return ReceiptResult{}, ErrReceiptConflict
	}

	target.Receipt = receipt
	if receipt == receiptSuccess {
		target.State = targetRevoked
		if session, ok := p.sessions[target.SessionID]; ok {
			session.State = sessionRevoked
			session.RevokedAt = now
			p.sessions[target.SessionID] = session
		}
	} else {
		target.State = targetFailed
	}

	pending := 0
	for index := range txn.Targets {
		if txn.Targets[index].State == targetPending {
			pending++
		}
	}
	if pending == 0 {
		p.sealTransactionLocked(txn)
	}
	return p.receiptResultLocked(txn, serviceID, false), nil
}

// Seal closes a transaction even when some targets have no receipt yet.
func (p *SamlLogoutPropagator) Seal(txnID string) (LogoutTxn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	txn, exists := p.txns[txnID]
	if !exists {
		return LogoutTxn{}, ErrUnknownTxn
	}
	if txn.State == txnSealed {
		return LogoutTxn{}, ErrTxnClosed
	}

	p.sealTransactionLocked(txn)
	return cloneTxn(*txn), nil
}

// Txn returns one transaction copy.
func (p *SamlLogoutPropagator) Txn(txnID string) (LogoutTxn, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	txn, exists := p.txns[txnID]
	if !exists {
		return LogoutTxn{}, false
	}
	return cloneTxn(*txn), true
}

// SessionInfo returns one session copy.
func (p *SamlLogoutPropagator) SessionInfo(sessionID string) (Session, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	session, exists := p.sessions[sessionID]
	if !exists {
		return Session{}, false
	}
	return session, true
}

// PrincipalSessions returns the sessions of one principal ordered by service
// and session identifier.
func (p *SamlLogoutPropagator) PrincipalSessions(principal string) []Session {
	p.mu.Lock()
	defer p.mu.Unlock()

	result := make([]Session, 0)
	for _, session := range p.sessions {
		if session.Principal == principal {
			result = append(result, session)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].ServiceID != result[j].ServiceID {
			return result[i].ServiceID < result[j].ServiceID
		}
		return result[i].SessionID < result[j].SessionID
	})
	return result
}

// Stats returns session and transaction counters.
func (p *SamlLogoutPropagator) Stats() LogoutStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := LogoutStats{Sessions: len(p.sessions), Duplicates: p.duplicates}
	for _, session := range p.sessions {
		if session.State == sessionRevoked {
			stats.Revoked++
		}
	}
	for _, txn := range p.txns {
		switch txn.State {
		case txnCollecting:
			stats.OpenTxns++
		case txnSealed:
			stats.SealedTxns++
		}
	}
	return stats
}

// SweepExpired seals transactions whose deadline has passed.
func (p *SamlLogoutPropagator) SweepExpired() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.currentTimeLocked()
	expired := 0
	for _, txn := range p.txns {
		if txn.State == txnCollecting && !now.Before(txn.Deadline) {
			p.expireLocked(txn)
			expired++
		}
	}
	return expired
}

type snapshotPayload struct {
	Version      int          `json:"version"`
	Config       LogoutConfig `json:"config"`
	Duplicates   int          `json:"duplicates"`
	NextTxnID    uint64       `json:"next_txn_id"`
	Sessions     []Session    `json:"sessions"`
	Transactions []LogoutTxn  `json:"transactions"`
}

// Snapshot exports sessions, indexes and transactions.
func (p *SamlLogoutPropagator) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	payload := snapshotPayload{
		Version:      snapshotVersion,
		Config:       p.cfg,
		Duplicates:   p.duplicates,
		NextTxnID:    p.nextTxnID,
		Sessions:     make([]Session, 0, len(p.sessions)),
		Transactions: make([]LogoutTxn, 0, len(p.txns)),
	}

	sessionIDs := make([]string, 0, len(p.sessions))
	for sessionID := range p.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)
	for _, sessionID := range sessionIDs {
		payload.Sessions = append(payload.Sessions, p.sessions[sessionID])
	}

	txnIDs := make([]string, 0, len(p.txns))
	for txnID := range p.txns {
		txnIDs = append(txnIDs, txnID)
	}
	sort.Strings(txnIDs)
	for _, txnID := range txnIDs {
		payload.Transactions = append(payload.Transactions, cloneTxn(*p.txns[txnID]))
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode logout snapshot: %w", err)
	}
	return data, nil
}

func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload.Version != snapshotVersion || payload.Duplicates < 0 {
		return ErrBadSnapshot
	}
	if payload.Config.MaxSessions < 0 || payload.Config.MaxTargets < 0 || payload.Config.LogoutTTL < 0 {
		return ErrBadSnapshot
	}

	sessionByID := make(map[string]Session, len(payload.Sessions))
	indexBySession := make(map[string]string, len(payload.Sessions))
	for _, session := range payload.Sessions {
		if !validIdentityField(session.SessionID) ||
			!validIdentityField(session.Principal) ||
			!validIdentityField(session.ServiceID) ||
			!validIdentityField(session.SessionIndex) {
			return ErrBadSnapshot
		}
		if _, exists := sessionByID[session.SessionID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := indexBySession[session.SessionIndex]; exists {
			return ErrBadSnapshot
		}
		if session.State != sessionActive && session.State != sessionRevoked {
			return ErrBadSnapshot
		}
		sessionByID[session.SessionID] = session
		indexBySession[session.SessionIndex] = session.SessionID
	}
	if payload.Config.MaxSessions > 0 && len(payload.Sessions) > payload.Config.MaxSessions {
		return ErrBadSnapshot
	}

	txnByID := make(map[string]LogoutTxn, len(payload.Transactions))
	openPrincipal := make(map[string]string)
	for _, txn := range payload.Transactions {
		if txn.TxnID == "" || txn.Principal == "" || len(txn.Targets) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := txnByID[txn.TxnID]; exists {
			return ErrBadSnapshot
		}
		if txn.State != txnCollecting && txn.State != txnSealed {
			return ErrBadSnapshot
		}
		if txn.State == txnCollecting {
			if txn.Outcome != "" {
				return ErrBadSnapshot
			}
			if _, exists := openPrincipal[txn.Principal]; exists {
				return ErrBadSnapshot
			}
			openPrincipal[txn.Principal] = txn.TxnID
		} else if txn.Outcome != outcomeAllRevoked &&
			txn.Outcome != outcomePartial &&
			txn.Outcome != outcomeExpired {
			return ErrBadSnapshot
		}
		if payload.Config.MaxTargets > 0 && len(txn.Targets) > payload.Config.MaxTargets {
			return ErrBadSnapshot
		}

		targetKeys := make(map[string]struct{}, len(txn.Targets))
		allRevoked := true
		for _, target := range txn.Targets {
			if target.ServiceID == "" || target.SessionID == "" {
				return ErrBadSnapshot
			}
			targetKey := target.ServiceID + "\x00" + target.SessionID
			if _, exists := targetKeys[targetKey]; exists {
				return ErrBadSnapshot
			}
			targetKeys[targetKey] = struct{}{}

			session, exists := sessionByID[target.SessionID]
			if !exists || session.Principal != txn.Principal || session.ServiceID != target.ServiceID {
				return ErrBadSnapshot
			}

			switch target.State {
			case targetPending:
				if target.Receipt != "" || session.State != sessionActive {
					return ErrBadSnapshot
				}
				allRevoked = false
			case targetRevoked:
				if target.Receipt != receiptSuccess || session.State != sessionRevoked {
					return ErrBadSnapshot
				}
			case targetFailed:
				if target.Receipt != receiptFailure || session.State != sessionActive {
					return ErrBadSnapshot
				}
				allRevoked = false
			default:
				return ErrBadSnapshot
			}
		}

		if txn.State == txnSealed {
			switch txn.Outcome {
			case outcomeAllRevoked:
				if !allRevoked {
					return ErrBadSnapshot
				}
			case outcomePartial:
				if allRevoked {
					return ErrBadSnapshot
				}
			case outcomeExpired:
			}
		}
		txnByID[txn.TxnID] = txn
	}

	return nil
}

// Restore replaces the whole propagator state from a snapshot.
func (p *SamlLogoutPropagator) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return err
	}

	sessions := make(map[string]Session, len(payload.Sessions))
	sessionIndexes := make(map[string]string, len(payload.Sessions))
	for _, session := range payload.Sessions {
		sessions[session.SessionID] = session
		sessionIndexes[session.SessionIndex] = session.SessionID
	}

	txns := make(map[string]*LogoutTxn, len(payload.Transactions))
	openByPrincipal := make(map[string]string)
	for _, txn := range payload.Transactions {
		cloned := cloneTxn(txn)
		sort.Slice(cloned.Targets, func(i, j int) bool {
			if cloned.Targets[i].ServiceID != cloned.Targets[j].ServiceID {
				return cloned.Targets[i].ServiceID < cloned.Targets[j].ServiceID
			}
			return cloned.Targets[i].SessionID < cloned.Targets[j].SessionID
		})
		txns[cloned.TxnID] = &cloned
		if cloned.State == txnCollecting {
			openByPrincipal[cloned.Principal] = cloned.TxnID
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = payload.Config
	p.sessions = sessions
	p.sessionIndexes = sessionIndexes
	p.txns = txns
	p.openByPrincipal = openByPrincipal
	p.duplicates = payload.Duplicates
	p.nextTxnID = payload.NextTxnID
	return nil
}
