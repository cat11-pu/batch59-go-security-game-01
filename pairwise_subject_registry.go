package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering sectors and clients and while resolving
// pairwise subject identifiers.
var (
	ErrInvalidRequest        = errors.New("invalid request")
	ErrSectorExists          = errors.New("sector already exists")
	ErrSectorNotFound        = errors.New("sector not found")
	ErrClientNotFound        = errors.New("client not found")
	ErrClientInAnotherSector = errors.New("client belongs to another sector")
	ErrSubjectUnknown        = errors.New("subject unknown")
	ErrSubjectForgotten      = errors.New("subject forgotten")
	ErrPairingBudget         = errors.New("pairing budget exhausted")
	ErrBadSnapshot           = errors.New("malformed pairwise snapshot")
)

// PairwiseConfig carries the bound on concurrent active pairings kept for one
// subject. A non-positive value means no bound.
type PairwiseConfig struct {
	MaxPairingsPerSubject int
}

// SectorInfo describes one audience sector and the clients assigned to it.
type SectorInfo struct {
	SectorID   string
	Generation int
	Clients    int
}

// Pairing is one subject identifier as seen by one sector generation.
type Pairing struct {
	SubjectID  string
	SectorID   string
	Pseudonym  string
	Generation int
	CreatedAt  time.Time
	Active     bool
}

// PairwiseStats reports the current registry occupancy.
type PairwiseStats struct {
	Sectors           int
	Clients           int
	ActivePairings    int
	Tombstones        int
	ForgottenSubjects int
}

// PairwiseSubjectRegistry owns sectors, client assignments and the pairwise
// identifiers handed out per sector generation.
type PairwiseSubjectRegistry struct {
	cfg PairwiseConfig
	now time.Time
	mu  sync.Mutex
}

// NewPairwiseSubjectRegistry builds an empty registry with the given bound.
func NewPairwiseSubjectRegistry(cfg PairwiseConfig) *PairwiseSubjectRegistry {
	return &PairwiseSubjectRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *PairwiseSubjectRegistry) Config() PairwiseConfig {
	return r.cfg
}

// SetNow moves the module clock used for pairing creation records.
func (r *PairwiseSubjectRegistry) SetNow(now time.Time) {
	r.now = now
}

// CreateSector registers one audience sector.
func (r *PairwiseSubjectRegistry) CreateSector(sectorID string) error {
	return errNotImplemented
}

// AssignClient binds one client to one sector. Assigning the same pair again
// is accepted; moving a client to a different sector needs MoveClient.
func (r *PairwiseSubjectRegistry) AssignClient(sectorID, clientID string) error {
	return errNotImplemented
}

// MoveClient moves a client to another sector. Existing pairings are kept.
func (r *PairwiseSubjectRegistry) MoveClient(clientID, targetSectorID string) error {
	return errNotImplemented
}

// RotateSector retires the current sector generation and starts the next one,
// tombstoning every active pairing of the retired generation.
func (r *PairwiseSubjectRegistry) RotateSector(sectorID string) (int, error) {
	return 0, errNotImplemented
}

// Resolve returns the stable pairwise identifier for a subject in the sector
// its client currently belongs to, creating the pairing when needed.
func (r *PairwiseSubjectRegistry) Resolve(subjectID, clientID string) (Pairing, error) {
	return Pairing{}, errNotImplemented
}

// Lookup returns the active pairing of a subject in the current generation of
// one sector.
func (r *PairwiseSubjectRegistry) Lookup(subjectID, sectorID string) (Pairing, bool) {
	return Pairing{}, false
}

// ForgetSubject permanently forgets a subject and tombstones its active
// pairings.
func (r *PairwiseSubjectRegistry) ForgetSubject(subjectID string) error {
	return errNotImplemented
}

// Stats reports sectors, clients, active pairings, tombstones and forgotten
// subjects.
func (r *PairwiseSubjectRegistry) Stats() PairwiseStats {
	return PairwiseStats{}
}

// Snapshot exports sectors, client assignments, pairings and forgotten
// subjects.
func (r *PairwiseSubjectRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *PairwiseSubjectRegistry) Restore(data []byte) error {
	return errNotImplemented
}
