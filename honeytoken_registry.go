package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Honeytoken kinds.
const (
	TokenCredential = "credential"
	TokenFile       = "file"
	TokenDNS        = "dns"
)

// Honeytoken states.
const (
	TokenArmed   = "armed"
	TokenTripped = "tripped"
	TokenRetired = "retired"
)

// Snapshot envelope markers.
const (
	snapshotFormat  = "gsb/batch59-go-safety-vuln-06/honeytoken-registry"
	snapshotVersion = 1
)

// Sentinel errors reported by the honeytoken registry.
var (
	ErrInvalidConfig   = errors.New("invalid honeytoken configuration")
	ErrInvalidToken    = errors.New("invalid honeytoken placement")
	ErrTokenExists     = errors.New("honeytoken id already used")
	ErrFingerprintUsed = errors.New("honeytoken fingerprint already used")
	ErrTokenLimit      = errors.New("honeytoken budget reached")
	ErrLocationLimit   = errors.New("honeytoken location budget reached")
	ErrUnknownToken    = errors.New("honeytoken not found")
	ErrTokenRetired    = errors.New("honeytoken already retired")
	ErrEventInvalid    = errors.New("invalid trip event")
	ErrEventOrder      = errors.New("trip event order violated")
	ErrBadSnapshot     = errors.New("malformed honeytoken snapshot")
)

// HoneytokenConfig carries the hard limits of one registry.
type HoneytokenConfig struct {
	MaxTokens      int
	MaxPerLocation int
}

// HoneytokenSpec is the placement request of one decoy value.
type HoneytokenSpec struct {
	ID          string
	Kind        string
	Fingerprint string
	Location    string
}

// Honeytoken is one registered decoy value.
type Honeytoken struct {
	ID          string
	Kind        string
	Fingerprint string
	Location    string
	Generation  int
	State       string
}

// TripEvent is one observed use of a decoy value.
type TripEvent struct {
	EventID     string
	Fingerprint string
	Source      string
	Tick        uint64
}

// TripResult is the deterministic verdict of one trip event.
type TripResult struct {
	Matched    bool
	TokenID    string
	State      string
	Alert      bool
	Duplicate  bool
	RetiredHit bool
}

// HoneytokenStats reports registry counters.
type HoneytokenStats struct {
	Armed       int
	Tripped     int
	Retired     int
	Trips       int
	Alerts      int
	Duplicates  int
	RetiredHits int
	Events      int
}

// tokenRecord is the persisted internal shape of one decoy record. Every id
// and fingerprint ever accepted stays in the maps forever, including
// retired tombstones.
type tokenRecord struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Fingerprint string `json:"fingerprint"`
	Location    string `json:"location"`
	Generation  int    `json:"generation"`
	State       string `json:"state"`
}

// registryCounters holds the monotonic operation counters that travel with
// the snapshot.
type registryCounters struct {
	Trips       int `json:"trips"`
	Alerts      int `json:"alerts"`
	Duplicates  int `json:"duplicates"`
	RetiredHits int `json:"retired_hits"`
	Events      int `json:"events"`
}

// snapshotPayload is the complete, self-contained registry state.
type snapshotPayload struct {
	Format       string                  `json:"format"`
	Version      int                     `json:"version"`
	Config       HoneytokenConfig        `json:"config"`
	Tokens       map[string]*tokenRecord `json:"tokens"`
	Fingerprints map[string]string       `json:"fingerprints"`
	Events       map[string]TripResult   `json:"events"`
	MaxTick      uint64                  `json:"max_tick"`
	HasWatermark bool                    `json:"has_watermark"`
	Counters     registryCounters        `json:"counters"`
}

// HoneytokenRegistry owns decoy values, their sticky trip state and the
// event-id idempotency window. All public operations serialize on mu.
type HoneytokenRegistry struct {
	cfg HoneytokenConfig

	mu sync.Mutex

	// tokens is keyed by permanent decoy id (armed, tripped and retired).
	tokens map[string]*tokenRecord
	// fingerprints maps every used fingerprint to its permanent token id.
	fingerprints map[string]string
	// events is the event-id dedupe table: event id -> first verdict.
	events map[string]TripResult

	maxTick      uint64
	hasWatermark bool

	counts registryCounters
}

// NewHoneytokenRegistry validates cfg and returns an empty registry. A bad
// config yields nil together with ErrInvalidConfig so no half-initialized
// registry is ever published.
func NewHoneytokenRegistry(cfg HoneytokenConfig) (*HoneytokenRegistry, error) {
	if cfg.MaxTokens < 1 || cfg.MaxPerLocation < 1 {
		return nil, ErrInvalidConfig
	}
	return &HoneytokenRegistry{
		cfg:          cfg,
		tokens:       make(map[string]*tokenRecord),
		fingerprints: make(map[string]string),
		events:       make(map[string]TripResult),
	}, nil
}

// Config returns the limits the registry was built with.
func (r *HoneytokenRegistry) Config() HoneytokenConfig {
	return r.cfg
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validKind(kind string) bool {
	switch kind {
	case TokenCredential, TokenFile, TokenDNS:
		return true
	default:
		return false
	}
}

func toHoneytoken(record *tokenRecord) Honeytoken {
	return Honeytoken{
		ID:          record.ID,
		Kind:        record.Kind,
		Fingerprint: record.Fingerprint,
		Location:    record.Location,
		Generation:  record.Generation,
		State:       record.State,
	}
}

// activeCountsLocked reports the total number of in-use tokens (armed or
// tripped) and the number in the given location. Retired tombstones do not
// consume any budget.
func (r *HoneytokenRegistry) activeCountsLocked(location string) (total int, inLocation int) {
	for _, record := range r.tokens {
		if record.State != TokenArmed && record.State != TokenTripped {
			continue
		}
		total++
		if record.Location == location {
			inLocation++
		}
	}
	return total, inLocation
}

// placeLocked validates and inserts one decoy. The caller holds r.mu.
func (r *HoneytokenRegistry) placeLocked(spec HoneytokenSpec, generation int) error {
	if isBlank(spec.ID) || isBlank(spec.Fingerprint) || isBlank(spec.Location) || !validKind(spec.Kind) {
		return ErrInvalidToken
	}
	if _, exists := r.tokens[spec.ID]; exists {
		return ErrTokenExists
	}
	if _, exists := r.fingerprints[spec.Fingerprint]; exists {
		return ErrFingerprintUsed
	}

	total, inLocation := r.activeCountsLocked(spec.Location)
	if inLocation >= r.cfg.MaxPerLocation {
		return ErrLocationLimit
	}
	if total >= r.cfg.MaxTokens {
		return ErrTokenLimit
	}

	record := &tokenRecord{
		ID:          spec.ID,
		Kind:        spec.Kind,
		Fingerprint: spec.Fingerprint,
		Location:    spec.Location,
		Generation:  generation,
		State:       TokenArmed,
	}
	r.tokens[record.ID] = record
	r.fingerprints[record.Fingerprint] = record.ID
	return nil
}

// Place registers one armed decoy value (generation 1).
func (r *HoneytokenRegistry) Place(spec HoneytokenSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.placeLocked(spec, 1)
}

// Retire turns one decoy value into a permanent tombstone.
func (r *HoneytokenRegistry) Retire(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.tokens[id]
	if !ok {
		return ErrUnknownToken
	}
	if record.State == TokenRetired {
		return ErrTokenRetired
	}
	record.State = TokenRetired
	return nil
}

// Rotate retires one still-usable decoy and places the next generation in
// the same location with the same kind.
func (r *HoneytokenRegistry) Rotate(id, newID, newFingerprint string) (Honeytoken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	old, ok := r.tokens[id]
	if !ok {
		return Honeytoken{}, ErrUnknownToken
	}
	if old.State == TokenRetired {
		return Honeytoken{}, ErrTokenRetired
	}
	if isBlank(newID) || isBlank(newFingerprint) {
		return Honeytoken{}, ErrInvalidToken
	}
	if _, exists := r.tokens[newID]; exists {
		return Honeytoken{}, ErrTokenExists
	}
	if _, exists := r.fingerprints[newFingerprint]; exists {
		return Honeytoken{}, ErrFingerprintUsed
	}

	// Retire the old record first so its budgets are released, then place
	// the successor. All placement checks are pre-validated above; if the
	// internal placement still refuses, roll the old state back so the
	// rotation stays atomic.
	previousState := old.State
	old.State = TokenRetired

	spec := HoneytokenSpec{
		ID:          newID,
		Kind:        old.Kind,
		Fingerprint: newFingerprint,
		Location:    old.Location,
	}
	if err := r.placeLocked(spec, old.Generation+1); err != nil {
		old.State = previousState
		return Honeytoken{}, err
	}

	return toHoneytoken(r.tokens[newID]), nil
}

// Trip records one observed use of a decoy value.
func (r *HoneytokenRegistry) Trip(event TripEvent) (TripResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Already-processed event ids are replayed verbatim with the duplicate
	// marker; this takes precedence over the tick ordering check.
	if cached, ok := r.events[event.EventID]; ok {
		r.counts.Duplicates++
		cached.Duplicate = true
		return cached, nil
	}

	if isBlank(event.EventID) {
		return TripResult{}, ErrEventInvalid
	}
	if r.hasWatermark && event.Tick < r.maxTick {
		return TripResult{}, ErrEventOrder
	}

	r.hasWatermark = true
	if event.Tick > r.maxTick {
		r.maxTick = event.Tick
	}

	// A new distinct event is counted once whether or not its fingerprint
	// matches a registered decoy.
	r.counts.Events++

	result := TripResult{Matched: false}
	if tokenID, matched := r.fingerprints[event.Fingerprint]; matched {
		record := r.tokens[tokenID]
		r.counts.Trips++
		result.Matched = true
		result.TokenID = record.ID
		result.State = record.State

		switch record.State {
		case TokenArmed:
			// The unique alert for this decoy: armed -> tripped is sticky.
			record.State = TokenTripped
			r.counts.Alerts++
			result.State = TokenTripped
			result.Alert = true
		case TokenRetired:
			// A rotated/retired fingerprint resurfaced: a retired hit, not a
			// fresh armed alert.
			r.counts.RetiredHits++
			result.RetiredHit = true
		case TokenTripped:
			// Repeat hit on an already-tripped decoy: match without alert.
		}
	}

	// Store the first complete conclusion for idempotent replay.
	r.events[event.EventID] = result
	return result, nil
}

// Lookup returns one token by id, including retired tombstones.
func (r *HoneytokenRegistry) Lookup(id string) (Honeytoken, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.tokens[id]
	if !ok {
		return Honeytoken{}, false
	}
	return toHoneytoken(record), true
}

// ListByLocation lists tokens in one location ordered by id. The returned
// values are copies, so callers cannot mutate registry state.
func (r *HoneytokenRegistry) ListByLocation(location string) []Honeytoken {
	r.mu.Lock()
	defer r.mu.Unlock()

	list := make([]Honeytoken, 0)
	for _, record := range r.tokens {
		if record.Location == location {
			list = append(list, toHoneytoken(record))
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].ID < list[j].ID
	})
	return list
}

// Snapshot exports the complete registry state as a self-contained JSON
// payload.
func (r *HoneytokenRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := snapshotPayload{
		Format:       snapshotFormat,
		Version:      snapshotVersion,
		Config:       r.cfg,
		Tokens:       r.tokens,
		Fingerprints: r.fingerprints,
		Events:       r.events,
		MaxTick:      r.maxTick,
		HasWatermark: r.hasWatermark,
		Counters:     r.counts,
	}
	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Validate the decoded snapshot before touching the live registry.
func (p *snapshotPayload) validate() error {
	if p.Format != snapshotFormat || p.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if p.Tokens == nil || p.Fingerprints == nil || p.Events == nil {
		return ErrBadSnapshot
	}

	fingerprintOwners := make(map[string]string, len(p.Tokens))
	for id, record := range p.Tokens {
		if record == nil || record.ID != id {
			return ErrBadSnapshot
		}
		if isBlank(record.ID) || isBlank(record.Kind) || isBlank(record.Fingerprint) || isBlank(record.Location) {
			return ErrBadSnapshot
		}
		if !validKind(record.Kind) {
			return ErrBadSnapshot
		}
		if record.Generation < 1 {
			return ErrBadSnapshot
		}
		if record.State != TokenArmed && record.State != TokenTripped && record.State != TokenRetired {
			return ErrBadSnapshot
		}
		if owner, seen := fingerprintOwners[record.Fingerprint]; seen && owner != id {
			return ErrBadSnapshot
		}
		fingerprintOwners[record.Fingerprint] = id
		if mapped, ok := p.Fingerprints[record.Fingerprint]; !ok || mapped != id {
			return ErrBadSnapshot
		}
	}

	for fingerprint, id := range p.Fingerprints {
		record, ok := p.Tokens[id]
		if !ok || record.Fingerprint != fingerprint {
			return ErrBadSnapshot
		}
	}

	for eventID := range p.Events {
		if isBlank(eventID) {
			return ErrBadSnapshot
		}
	}

	if p.Counters.Trips < 0 || p.Counters.Alerts < 0 || p.Counters.Duplicates < 0 ||
		p.Counters.RetiredHits < 0 || p.Counters.Events < 0 {
		return ErrBadSnapshot
	}
	return nil
}

// Restore replaces the complete registry state from a snapshot. Any
// malformed or inconsistent payload is rejected with ErrBadSnapshot and the
// live state is left untouched.
func (r *HoneytokenRegistry) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := payload.validate(); err != nil {
		return err
	}

	// Atomic whole-state replacement. The decoded maps are fresh values not
	// shared with the live registry.
	r.tokens = payload.Tokens
	r.fingerprints = payload.Fingerprints
	r.events = payload.Events
	r.maxTick = payload.MaxTick
	r.hasWatermark = payload.HasWatermark
	r.counts = payload.Counters
	return nil
}

// Stats reports state counts derived from the records plus the cumulative
// operation counters.
func (r *HoneytokenRegistry) Stats() HoneytokenStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := HoneytokenStats{}
	for _, record := range r.tokens {
		switch record.State {
		case TokenArmed:
			stats.Armed++
		case TokenTripped:
			stats.Tripped++
		case TokenRetired:
			stats.Retired++
		}
	}
	stats.Trips = r.counts.Trips
	stats.Alerts = r.counts.Alerts
	stats.Duplicates = r.counts.Duplicates
	stats.RetiredHits = r.counts.RetiredHits
	stats.Events = r.counts.Events
	return stats
}
