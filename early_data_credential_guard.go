package task

import (
	"errors"
	"strings"
	"sync"
)

// Sentinel errors reported by the early data guard.
var (
	ErrInvalidConfig      = errors.New("invalid guard configuration")
	ErrInvalidCredential  = errors.New("invalid credential")
	ErrCredentialExists   = errors.New("credential already registered")
	ErrUnknownCredential  = errors.New("unknown credential")
	ErrClockSkew          = errors.New("logical clock is before issuance")
	ErrCredentialExpired  = errors.New("credential expired")
	ErrBudgetExceeded     = errors.New("early data exceeds remaining budget")
	ErrCredentialReplayed = errors.New("credential early data already accepted")
	ErrCredentialRejected = errors.New("credential rejected")
	ErrCredentialAccepted = errors.New("credential already accepted")
	ErrSnapshotVersion    = errors.New("unsupported guard snapshot version")
)

// Credential status values.
const (
	CredentialIssued   = "issued"
	CredentialAccepted = "accepted"
	CredentialRejected = "rejected"
	CredentialExpired  = "expired"
)

const (
	minAllowedBudget       = 1
	maxAllowedBudget       = 4194304
	minAllowedAge    int64 = 1
	maxAllowedAge    int64 = 600

	minCredentialIDLength = 8
	maxCredentialIDLength = 128

	retentionWindow int64 = 3600
	snapshotVersion       = 1
)

// CredentialInfo describes one registered credential.
type CredentialInfo struct {
	CredentialID string
	IssuedAt     int64
	ExpiresAt    int64
	ByteBudget   int
	Remaining    int
	Status       string
}

// Acceptance is the result of one successful early data acceptance.
type Acceptance struct {
	CredentialID  string
	AcceptedBytes int
	Remaining     int
	AcceptedAt    int64
}

// Status is a read-only view of one credential.
type Status struct {
	CredentialID string
	IssuedAt     int64
	ExpiresAt    int64
	Remaining    int
	State        string
	AcceptedAt   int64
}

// CredentialRecord is the serializable state of one credential.
type CredentialRecord struct {
	CredentialID string
	IssuedAt     int64
	ByteBudget   int
	UsedBytes    int
	State        string
	AcceptedAt   int64
	RejectReason string
}

// GuardSnapshot is the serializable state of the guard.
type GuardSnapshot struct {
	Version       int
	DefaultBudget int
	MaxAge        int64
	Credentials   map[string]CredentialRecord
	Stats         GuardStats
}

// GuardStats is a read-only summary of guard activity.
type GuardStats struct {
	Issued        uint64
	Accepted      uint64
	Replays       uint64
	BudgetRejects uint64
	Expired       uint64
	Rejected      uint64
}

// EarlyDataCredentialGuard owns per-credential early data admission.
type EarlyDataCredentialGuard struct {
	mu            sync.Mutex
	defaultBudget int
	maxAge        int64
	credentials   map[string]*CredentialRecord
	stats         GuardStats
}

func validBudget(budget int) bool {
	return budget >= minAllowedBudget && budget <= maxAllowedBudget
}

func validMaxAge(maxAge int64) bool {
	return maxAge >= minAllowedAge && maxAge <= maxAllowedAge
}

func validCredentialID(credentialID string) bool {
	if len(credentialID) < minCredentialIDLength || len(credentialID) > maxCredentialIDLength {
		return false
	}
	for i := 0; i < len(credentialID); i++ {
		if credentialID[i] < 0x21 || credentialID[i] > 0x7E {
			return false
		}
	}
	return true
}

// NewEarlyDataCredentialGuard builds an empty guard with global limits.
func NewEarlyDataCredentialGuard(defaultBudget int, maxAge int64) (*EarlyDataCredentialGuard, error) {
	if !validBudget(defaultBudget) || !validMaxAge(maxAge) {
		return nil, ErrInvalidConfig
	}
	return &EarlyDataCredentialGuard{
		defaultBudget: defaultBudget,
		maxAge:        maxAge,
		credentials:   make(map[string]*CredentialRecord),
	}, nil
}

// IssueCredential registers one resumption credential and its byte budget.
func (g *EarlyDataCredentialGuard) IssueCredential(credentialID string, issuedAt int64, byteBudget int) (CredentialInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validCredentialID(credentialID) || issuedAt < 0 || !validBudget(byteBudget) || byteBudget > g.defaultBudget {
		return CredentialInfo{}, ErrInvalidCredential
	}
	if _, exists := g.credentials[credentialID]; exists {
		return CredentialInfo{}, ErrCredentialExists
	}

	record := &CredentialRecord{
		CredentialID: credentialID,
		IssuedAt:     issuedAt,
		ByteBudget:   byteBudget,
		State:        CredentialIssued,
	}
	g.credentials[credentialID] = record
	g.stats.Issued++

	return CredentialInfo{
		CredentialID: credentialID,
		IssuedAt:     issuedAt,
		ExpiresAt:    issuedAt + g.maxAge,
		ByteBudget:   byteBudget,
		Remaining:    byteBudget,
		Status:       CredentialIssued,
	}, nil
}

// AcceptEarlyData admits early data once for one credential.
func (g *EarlyDataCredentialGuard) AcceptEarlyData(credentialID string, now int64, bytes int) (Acceptance, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.credentials[credentialID]
	if !ok {
		return Acceptance{}, ErrUnknownCredential
	}

	switch record.State {
	case CredentialAccepted:
		g.stats.Replays++
		return Acceptance{}, ErrCredentialReplayed
	case CredentialRejected:
		return Acceptance{}, ErrCredentialRejected
	case CredentialExpired:
		return Acceptance{}, ErrCredentialExpired
	}

	if now < record.IssuedAt {
		return Acceptance{}, ErrClockSkew
	}

	expiresAt := record.IssuedAt + g.maxAge
	if now >= expiresAt {
		record.State = CredentialExpired
		g.stats.Expired++
		return Acceptance{}, ErrCredentialExpired
	}

	if bytes <= 0 {
		return Acceptance{}, ErrInvalidCredential
	}

	remaining := record.ByteBudget - record.UsedBytes
	if bytes > remaining {
		record.State = CredentialRejected
		record.RejectReason = "early data exceeds remaining byte budget"
		g.stats.BudgetRejects++
		return Acceptance{}, ErrBudgetExceeded
	}

	record.UsedBytes += bytes
	record.State = CredentialAccepted
	record.AcceptedAt = now
	g.stats.Accepted++

	return Acceptance{
		CredentialID:  credentialID,
		AcceptedBytes: bytes,
		Remaining:     record.ByteBudget - record.UsedBytes,
		AcceptedAt:    now,
	}, nil
}

// RejectEarlyData marks one credential as rejected by policy.
func (g *EarlyDataCredentialGuard) RejectEarlyData(credentialID string, now int64, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return ErrInvalidCredential
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.credentials[credentialID]
	if !ok {
		return ErrUnknownCredential
	}

	switch record.State {
	case CredentialAccepted:
		return ErrCredentialAccepted
	case CredentialRejected:
		return ErrCredentialRejected
	}

	record.State = CredentialRejected
	record.RejectReason = reason
	g.stats.Rejected++
	return nil
}

// CredentialStatus returns one credential's state at a logical time.
func (g *EarlyDataCredentialGuard) CredentialStatus(credentialID string, now int64) (Status, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.credentials[credentialID]
	if !ok {
		return Status{}, false
	}

	state := record.State
	if state == CredentialIssued && now >= record.IssuedAt+g.maxAge {
		state = CredentialExpired
	}

	return Status{
		CredentialID: record.CredentialID,
		IssuedAt:     record.IssuedAt,
		ExpiresAt:    record.IssuedAt + g.maxAge,
		Remaining:    record.ByteBudget - record.UsedBytes,
		State:        state,
		AcceptedAt:   record.AcceptedAt,
	}, true
}

// SetMaxAge changes the maximum credential age.
func (g *EarlyDataCredentialGuard) SetMaxAge(maxAge int64) error {
	if !validMaxAge(maxAge) {
		return ErrInvalidConfig
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.maxAge = maxAge
	return nil
}

// SetDefaultBudget changes the budget applied to future credentials.
func (g *EarlyDataCredentialGuard) SetDefaultBudget(n int) error {
	if !validBudget(n) {
		return ErrInvalidConfig
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.defaultBudget = n
	return nil
}

// Prune removes credential records past retention.
func (g *EarlyDataCredentialGuard) Prune(now int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	retentionLimit := g.maxAge + retentionWindow
	removed := 0
	for credentialID, record := range g.credentials {
		if now-record.IssuedAt > retentionLimit {
			delete(g.credentials, credentialID)
			removed++
		}
	}
	return removed
}

// Snapshot captures all credential records and limits.
func (g *EarlyDataCredentialGuard) Snapshot() (GuardSnapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	credentials := make(map[string]CredentialRecord, len(g.credentials))
	for credentialID, record := range g.credentials {
		credentials[credentialID] = *record
	}

	return GuardSnapshot{
		Version:       snapshotVersion,
		DefaultBudget: g.defaultBudget,
		MaxAge:        g.maxAge,
		Credentials:   credentials,
		Stats:         g.stats,
	}, nil
}

// Restore replaces all credential records and limits from a snapshot.
func (g *EarlyDataCredentialGuard) Restore(s GuardSnapshot) error {
	if s.Version != snapshotVersion {
		return ErrSnapshotVersion
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	credentials := make(map[string]*CredentialRecord, len(s.Credentials))
	for credentialID, record := range s.Credentials {
		copied := record
		credentials[credentialID] = &copied
	}

	g.defaultBudget = s.DefaultBudget
	g.maxAge = s.MaxAge
	g.credentials = credentials
	g.stats = s.Stats
	return nil
}

// Stats reports guard counters.
func (g *EarlyDataCredentialGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}
