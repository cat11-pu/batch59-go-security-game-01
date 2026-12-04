package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Stacking modes supported by an effect definition.
const (
	StackModeStack   = "stack"
	StackModeRefresh = "refresh"
	StackModeReplace = "replace"
	StackModeUnique  = "unique"
)

// Effect categories used by dispel requests.
const (
	CategoryBuff   = "buff"
	CategoryDebuff = "debuff"
)

// Sentinel errors reported by the effect stack arbiter.
var (
	ErrInvalidAura    = errors.New("invalid effect definition")
	ErrAuraExists     = errors.New("effect definition conflict")
	ErrUnknownAura    = errors.New("unknown effect")
	ErrInvalidRequest = errors.New("invalid effect request")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrUnitAuraLimit  = errors.New("unit effect limit reached")
	ErrBadSnapshot    = errors.New("malformed effect snapshot")
)

// AuraConfig carries the hard limits of the arbiter.
type AuraConfig struct {
	MaxAurasPerUnit  int
	MaxStacksPerAura int
}

// AuraSpec is the immutable definition of one effect.
type AuraSpec struct {
	ID             string
	Category       string
	StackMode      string
	MaxStacks      int
	DurationFrames int
	Priority       int
	Dispellable    bool
}

// ApplyRequest applies one effect to one unit.
type ApplyRequest struct {
	UnitID   string
	AuraID   string
	SourceID string
	Frame    uint64
	Stacks   int
}

// AuraInstance is one live effect on one unit.
type AuraInstance struct {
	AuraID       string
	SourceID     string
	Stacks       int
	AppliedFrame uint64
	ExpiresFrame uint64
	Priority     int
}

// ApplyResult reports the outcome of one application.
type ApplyResult struct {
	Applied bool
	Stacks  int
	Reason  string
}

// DispelRequest removes eligible effects from one unit.
type DispelRequest struct {
	UnitID   string
	Category string
	Count    int
	Frame    uint64
}

// DispelResult lists the removed effects in removal order.
type DispelResult struct {
	Removed []AuraInstance
}

// AuraStats counts applications, expiries and dispels.
type AuraStats struct {
	Applied   int
	Refreshed int
	Rejected  int
	Expired   int
	Dispelled int
}

// AuraStackArbiter owns effect definitions and per-unit instances.
type AuraStackArbiter struct {
	cfg       AuraConfig
	specs     map[string]AuraSpec
	instances map[string][]AuraInstance
	lastFrame uint64
	stats     AuraStats
	mu        sync.Mutex
}

// NewAuraStackArbiter builds an empty arbiter with the given limits.
func NewAuraStackArbiter(cfg AuraConfig) *AuraStackArbiter {
	return &AuraStackArbiter{
		cfg:       cfg,
		specs:     make(map[string]AuraSpec),
		instances: make(map[string][]AuraInstance),
	}
}

// Config returns the limits the arbiter was created with.
func (a *AuraStackArbiter) Config() AuraConfig {
	return a.cfg
}

// RegisterAura validates and stores one effect definition.
func (a *AuraStackArbiter) RegisterAura(spec AuraSpec) error {
	return errNotImplemented
}

// LookupAura returns one effect definition.
func (a *AuraStackArbiter) LookupAura(id string) (AuraSpec, bool) {
	return AuraSpec{}, false
}

// Apply applies one effect to one unit at a logical frame.
func (a *AuraStackArbiter) Apply(req ApplyRequest) (ApplyResult, error) {
	return ApplyResult{}, errNotImplemented
}

// Remove deletes one exact effect instance.
func (a *AuraStackArbiter) Remove(unitID, auraID, sourceID string) bool {
	return false
}

// Dispel removes eligible effects in deterministic priority order.
func (a *AuraStackArbiter) Dispel(req DispelRequest) (DispelResult, error) {
	return DispelResult{}, errNotImplemented
}

// Tick expires every effect whose expiry frame has been reached.
func (a *AuraStackArbiter) Tick(frame uint64) int {
	return 0
}

// Auras returns the live effects of one unit in stable order.
func (a *AuraStackArbiter) Auras(unitID string) []AuraInstance {
	return nil
}

// StackCount returns the total stacks of one effect on one unit.
func (a *AuraStackArbiter) StackCount(unitID, auraID string) int {
	return 0
}

// ClearUnit removes every effect from one unit.
func (a *AuraStackArbiter) ClearUnit(unitID string) int {
	return 0
}

// UnitCount returns the number of units that currently have effects.
func (a *AuraStackArbiter) UnitCount() int {
	return 0
}

// Stats returns the counters of the arbiter.
func (a *AuraStackArbiter) Stats() AuraStats {
	return AuraStats{}
}

// Snapshot exports definitions, instances, frame state and counters.
func (a *AuraStackArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *AuraStackArbiter) Restore(data []byte) error {
	return errNotImplemented
}
