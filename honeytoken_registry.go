package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// HoneytokenRegistry owns decoy values, their sticky trip state and the
// event-id idempotency window.
type HoneytokenRegistry struct {
	cfg HoneytokenConfig
	mu  sync.Mutex
}

// NewHoneytokenRegistry validates cfg and returns an empty registry.
func NewHoneytokenRegistry(cfg HoneytokenConfig) (*HoneytokenRegistry, error) {
	return nil, errNotImplemented
}

// Config returns the limits the registry was built with.
func (r *HoneytokenRegistry) Config() HoneytokenConfig {
	return HoneytokenConfig{}
}

// Place registers one armed decoy value.
func (r *HoneytokenRegistry) Place(spec HoneytokenSpec) error {
	return errNotImplemented
}

// Retire turns one decoy value into a permanent tombstone.
func (r *HoneytokenRegistry) Retire(id string) error {
	return errNotImplemented
}

// Rotate retires one decoy value and places a replacement in the same
// location with the next generation.
func (r *HoneytokenRegistry) Rotate(id, newID, newFingerprint string) (Honeytoken, error) {
	return Honeytoken{}, errNotImplemented
}

// Trip records one observed use of a decoy value.
func (r *HoneytokenRegistry) Trip(event TripEvent) (TripResult, error) {
	return TripResult{}, errNotImplemented
}

// Lookup returns one token by id.
func (r *HoneytokenRegistry) Lookup(id string) (Honeytoken, bool) {
	return Honeytoken{}, false
}

// ListByLocation lists tokens in one location ordered by id.
func (r *HoneytokenRegistry) ListByLocation(location string) []Honeytoken {
	return nil
}

// Snapshot exports the complete registry state.
func (r *HoneytokenRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the complete registry state from a snapshot.
func (r *HoneytokenRegistry) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports registry counters.
func (r *HoneytokenRegistry) Stats() HoneytokenStats {
	return HoneytokenStats{}
}
