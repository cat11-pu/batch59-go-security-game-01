package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"sort"
	"strings"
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

const (
	snapshotMagic   = "gsb/batch59-go-safety-auth-01/pairwise-subject-registry"
	snapshotVersion = 1
	pseudonymPrefix = "pw_"
)

// pairingKey is the deterministic tuple that decides a pairwise identifier:
// one subject inside one sector at one sector generation.
type pairingKey struct {
	subjectID  string
	sectorID   string
	generation int
}

type sectorRecord struct {
	id         string
	generation int
}

type pairingRecord struct {
	subjectID  string
	sectorID   string
	generation int
	pseudonym  string
	createdAt  time.Time
	active     bool
}

// snapshotEnvelope is the versioned on-disk/bytes representation of the whole
// registry state.
type snapshotEnvelope struct {
	Magic             string            `json:"magic"`
	Version           int               `json:"version"`
	Sectors           []snapshotSector  `json:"sectors"`
	Clients           []snapshotClient  `json:"clients"`
	Pairings          []snapshotPairing `json:"pairings"`
	ForgottenSubjects []string          `json:"forgotten_subjects"`
}

type snapshotSector struct {
	ID         string `json:"id"`
	Generation int    `json:"generation"`
}

type snapshotClient struct {
	ClientID string `json:"client_id"`
	SectorID string `json:"sector_id"`
}

type snapshotPairing struct {
	SubjectID  string    `json:"subject_id"`
	SectorID   string    `json:"sector_id"`
	Generation int       `json:"generation"`
	Pseudonym  string    `json:"pseudonym"`
	CreatedAt  time.Time `json:"created_at"`
	Active     bool      `json:"active"`
}

// restoredState is the validated snapshot content ready to replace the live
// maps.
type restoredState struct {
	sectors   map[string]*sectorRecord
	clients   map[string]string
	pairings  map[pairingKey]*pairingRecord
	forgotten map[string]struct{}
}

// PairwiseSubjectRegistry owns sectors, client assignments and the pairwise
// identifiers handed out per sector generation.
type PairwiseSubjectRegistry struct {
	cfg PairwiseConfig
	now time.Time
	mu  sync.Mutex

	sectors   map[string]*sectorRecord
	clients   map[string]string // clientID -> sectorID
	pairings  map[pairingKey]*pairingRecord
	forgotten map[string]struct{}
}

// NewPairwiseSubjectRegistry builds an empty registry with the given bound.
func NewPairwiseSubjectRegistry(cfg PairwiseConfig) *PairwiseSubjectRegistry {
	return &PairwiseSubjectRegistry{
		cfg:       cfg,
		sectors:   make(map[string]*sectorRecord),
		clients:   make(map[string]string),
		pairings:  make(map[pairingKey]*pairingRecord),
		forgotten: make(map[string]struct{}),
	}
}

// Config returns the limits the registry was built with.
func (r *PairwiseSubjectRegistry) Config() PairwiseConfig {
	return r.cfg
}

// SetNow moves the module clock used for pairing creation records.
func (r *PairwiseSubjectRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

func isBlankID(id string) bool {
	return strings.TrimSpace(id) == ""
}

// writeLengthPrefixed appends a length-prefixed field so the hashed encoding
// of the identifier tuple is injective and cannot be confused by separators
// or embedded whitespace.
func writeLengthPrefixed(h hash.Hash, value string) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	h.Write(length[:])
	h.Write([]byte(value))
}

// derivePseudonym computes the pairwise identifier solely from the subject,
// sector and generation. It is a pure function of that tuple, so the same
// inputs always yield the same identifier regardless of call order or which
// client in the sector performs the resolution.
func derivePseudonym(subjectID, sectorID string, generation int) string {
	h := sha256.New()
	writeLengthPrefixed(h, "pairwise-subject-registry")
	writeLengthPrefixed(h, "v1")
	writeLengthPrefixed(h, subjectID)
	writeLengthPrefixed(h, sectorID)
	var generationBytes [8]byte
	binary.BigEndian.PutUint64(generationBytes[:], uint64(generation))
	h.Write(generationBytes[:])
	return pseudonymPrefix + hex.EncodeToString(h.Sum(nil))
}

func (p *pairingRecord) toPairing() Pairing {
	return Pairing{
		SubjectID:  p.subjectID,
		SectorID:   p.sectorID,
		Pseudonym:  p.pseudonym,
		Generation: p.generation,
		CreatedAt:  p.createdAt,
		Active:     p.active,
	}
}

// CreateSector registers one audience sector.
func (r *PairwiseSubjectRegistry) CreateSector(sectorID string) error {
	if isBlankID(sectorID) {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.sectors[sectorID]; exists {
		return ErrSectorExists
	}
	r.sectors[sectorID] = &sectorRecord{id: sectorID, generation: 1}
	return nil
}

// AssignClient binds one client to one sector. Assigning the same pair again
// is accepted; moving a client to a different sector needs MoveClient.
func (r *PairwiseSubjectRegistry) AssignClient(sectorID, clientID string) error {
	if isBlankID(sectorID) || isBlankID(clientID) {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.sectors[sectorID]; !ok {
		return ErrSectorNotFound
	}
	if currentSector, assigned := r.clients[clientID]; assigned {
		if currentSector == sectorID {
			return nil
		}
		return ErrClientInAnotherSector
	}
	r.clients[clientID] = sectorID
	return nil
}

// MoveClient moves a client to another sector. Existing pairings are kept.
func (r *PairwiseSubjectRegistry) MoveClient(clientID, targetSectorID string) error {
	if isBlankID(clientID) || isBlankID(targetSectorID) {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	currentSector, exists := r.clients[clientID]
	if !exists {
		return ErrClientNotFound
	}
	if _, ok := r.sectors[targetSectorID]; !ok {
		return ErrSectorNotFound
	}
	if currentSector == targetSectorID {
		return nil
	}
	r.clients[clientID] = targetSectorID
	return nil
}

// RotateSector retires the current sector generation and starts the next one,
// tombstoning every active pairing of the retired generation. It returns the
// new current generation.
func (r *PairwiseSubjectRegistry) RotateSector(sectorID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sector, ok := r.sectors[sectorID]
	if !ok {
		return 0, ErrSectorNotFound
	}
	retiredGeneration := sector.generation
	for _, record := range r.pairings {
		if record.sectorID == sectorID && record.generation == retiredGeneration && record.active {
			record.active = false
		}
	}
	sector.generation++
	return sector.generation, nil
}

// Resolve returns the stable pairwise identifier for a subject in the sector
// its client currently belongs to, creating the pairing when needed.
func (r *PairwiseSubjectRegistry) Resolve(subjectID, clientID string) (Pairing, error) {
	if isBlankID(subjectID) || isBlankID(clientID) {
		return Pairing{}, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	sectorID, ok := r.clients[clientID]
	if !ok {
		return Pairing{}, ErrClientNotFound
	}
	if _, forgotten := r.forgotten[subjectID]; forgotten {
		return Pairing{}, ErrSubjectForgotten
	}

	sector := r.sectors[sectorID]
	generation := sector.generation
	key := pairingKey{subjectID: subjectID, sectorID: sectorID, generation: generation}

	// An existing record for the current generation is the single canonical
	// pairing for this tuple; repeats return it without touching the budget.
	if existing, ok := r.pairings[key]; ok {
		return existing.toPairing(), nil
	}

	// Budget counts only active pairings of the subject; tombstones never
	// occupy a slot. Failure is closed: nothing is created on rejection.
	if r.cfg.MaxPairingsPerSubject > 0 && r.countActivePairings(subjectID) >= r.cfg.MaxPairingsPerSubject {
		return Pairing{}, ErrPairingBudget
	}

	record := &pairingRecord{
		subjectID:  subjectID,
		sectorID:   sectorID,
		generation: generation,
		pseudonym:  derivePseudonym(subjectID, sectorID, generation),
		createdAt:  r.now,
		active:     true,
	}
	r.pairings[key] = record
	return record.toPairing(), nil
}

// countActivePairings reports how many live pairings a subject currently
// holds across all sectors and generations. The caller must hold r.mu.
func (r *PairwiseSubjectRegistry) countActivePairings(subjectID string) int {
	count := 0
	for _, record := range r.pairings {
		if record.subjectID == subjectID && record.active {
			count++
		}
	}
	return count
}

// Lookup returns the active pairing of a subject in the current generation of
// one sector. Retired generations, forgotten subjects and unknown sectors
// all report false.
func (r *PairwiseSubjectRegistry) Lookup(subjectID, sectorID string) (Pairing, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sector, ok := r.sectors[sectorID]
	if !ok {
		return Pairing{}, false
	}
	if _, forgotten := r.forgotten[subjectID]; forgotten {
		return Pairing{}, false
	}
	record, ok := r.pairings[pairingKey{
		subjectID:  subjectID,
		sectorID:   sectorID,
		generation: sector.generation,
	}]
	if !ok || !record.active {
		return Pairing{}, false
	}
	return record.toPairing(), true
}

// ForgetSubject permanently forgets a subject and tombstones its active
// pairings. Repeated forgetting and subjects that never appeared are unknown.
func (r *PairwiseSubjectRegistry) ForgetSubject(subjectID string) error {
	if isBlankID(subjectID) {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, alreadyForgotten := r.forgotten[subjectID]; alreadyForgotten {
		return ErrSubjectUnknown
	}
	seen := false
	for _, record := range r.pairings {
		if record.subjectID == subjectID {
			seen = true
			record.active = false
		}
	}
	if !seen {
		return ErrSubjectUnknown
	}
	r.forgotten[subjectID] = struct{}{}
	return nil
}

// Stats reports sectors, clients, active pairings, tombstones and forgotten
// subjects.
func (r *PairwiseSubjectRegistry) Stats() PairwiseStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := PairwiseStats{
		Sectors:           len(r.sectors),
		Clients:           len(r.clients),
		ForgottenSubjects: len(r.forgotten),
	}
	for _, record := range r.pairings {
		if record.active {
			stats.ActivePairings++
		} else {
			stats.Tombstones++
		}
	}
	return stats
}

// Snapshot exports sectors, client assignments, pairings and forgotten
// subjects as a versioned, self-describing byte payload.
func (r *PairwiseSubjectRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	envelope := snapshotEnvelope{Magic: snapshotMagic, Version: snapshotVersion}

	sectorIDs := make([]string, 0, len(r.sectors))
	for sectorID := range r.sectors {
		sectorIDs = append(sectorIDs, sectorID)
	}
	sort.Strings(sectorIDs)
	for _, sectorID := range sectorIDs {
		sector := r.sectors[sectorID]
		envelope.Sectors = append(envelope.Sectors, snapshotSector{
			ID:         sector.id,
			Generation: sector.generation,
		})
	}

	clientIDs := make([]string, 0, len(r.clients))
	for clientID := range r.clients {
		clientIDs = append(clientIDs, clientID)
	}
	sort.Strings(clientIDs)
	for _, clientID := range clientIDs {
		envelope.Clients = append(envelope.Clients, snapshotClient{
			ClientID: clientID,
			SectorID: r.clients[clientID],
		})
	}

	keys := make([]pairingKey, 0, len(r.pairings))
	for key := range r.pairings {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, right := keys[i], keys[j]
		if left.sectorID != right.sectorID {
			return left.sectorID < right.sectorID
		}
		if left.subjectID != right.subjectID {
			return left.subjectID < right.subjectID
		}
		return left.generation < right.generation
	})
	for _, key := range keys {
		record := r.pairings[key]
		envelope.Pairings = append(envelope.Pairings, snapshotPairing{
			SubjectID:  record.subjectID,
			SectorID:   record.sectorID,
			Generation: record.generation,
			Pseudonym:  record.pseudonym,
			CreatedAt:  record.createdAt,
			Active:     record.active,
		})
	}

	forgottenSubjects := make([]string, 0, len(r.forgotten))
	for subjectID := range r.forgotten {
		forgottenSubjects = append(forgottenSubjects, subjectID)
	}
	sort.Strings(forgottenSubjects)
	envelope.ForgottenSubjects = forgottenSubjects

	return json.Marshal(envelope)
}

// Restore replaces the whole registry state from a snapshot. Any empty or
// unrecognized payload is rejected with ErrBadSnapshot before the live state
// is touched, so a failed restore leaves the registry unchanged.
func (r *PairwiseSubjectRegistry) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sectors = state.sectors
	r.clients = state.clients
	r.pairings = state.pairings
	r.forgotten = state.forgotten
	return nil
}

// decodeSnapshot parses and fully validates a snapshot payload into fresh
// maps. It never touches the receiver.
func decodeSnapshot(data []byte) (*restoredState, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}

	state := &restoredState{
		sectors:   make(map[string]*sectorRecord),
		clients:   make(map[string]string),
		pairings:  make(map[pairingKey]*pairingRecord),
		forgotten: make(map[string]struct{}),
	}

	for _, sector := range envelope.Sectors {
		if isBlankID(sector.ID) || sector.Generation < 1 {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := state.sectors[sector.ID]; duplicate {
			return nil, ErrBadSnapshot
		}
		state.sectors[sector.ID] = &sectorRecord{id: sector.ID, generation: sector.Generation}
	}

	for _, client := range envelope.Clients {
		if isBlankID(client.ClientID) || isBlankID(client.SectorID) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := state.clients[client.ClientID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.sectors[client.SectorID]; !ok {
			return nil, ErrBadSnapshot
		}
		state.clients[client.ClientID] = client.SectorID
	}

	for _, item := range envelope.Pairings {
		if isBlankID(item.SubjectID) || isBlankID(item.SectorID) || isBlankID(item.Pseudonym) || item.Generation < 1 {
			return nil, ErrBadSnapshot
		}
		sector, ok := state.sectors[item.SectorID]
		if !ok {
			return nil, ErrBadSnapshot
		}
		// An active record must belong to the sector's current generation;
		// retired generations may only survive as tombstones.
		if item.Active && item.Generation != sector.generation {
			return nil, ErrBadSnapshot
		}
		key := pairingKey{subjectID: item.SubjectID, sectorID: item.SectorID, generation: item.Generation}
		if _, duplicate := state.pairings[key]; duplicate {
			return nil, ErrBadSnapshot
		}
		state.pairings[key] = &pairingRecord{
			subjectID:  item.SubjectID,
			sectorID:   item.SectorID,
			generation: item.Generation,
			pseudonym:  item.Pseudonym,
			createdAt:  item.CreatedAt,
			active:     item.Active,
		}
	}

	for _, subjectID := range envelope.ForgottenSubjects {
		if isBlankID(subjectID) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := state.forgotten[subjectID]; duplicate {
			return nil, ErrBadSnapshot
		}
		state.forgotten[subjectID] = struct{}{}
	}

	return state, nil
}
