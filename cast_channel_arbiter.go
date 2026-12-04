package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the cast and channel arbiter.
var (
	ErrInvalidAbility    = errors.New("invalid ability name")
	ErrAbilityExists     = errors.New("ability already registered")
	ErrInvalidSpec       = errors.New("invalid ability specification")
	ErrUnknownAbility    = errors.New("unknown ability")
	ErrCastActive        = errors.New("caster already has an active cast")
	ErrNoCast            = errors.New("caster has no active cast")
	ErrNotEnoughResource = errors.New("not enough resource")
	ErrCooldown          = errors.New("ability is on cooldown")
	ErrInvalidTick       = errors.New("tick must not move backwards")
	ErrTargetDead        = errors.New("target is dead")
	ErrInvalidStrength   = errors.New("interrupt strength must be positive")
	ErrInvalidAmount     = errors.New("amount must not be negative")
	ErrBadSnapshot       = errors.New("malformed cast snapshot")
)

// CastSpec is the static definition of one ability.
type CastSpec struct {
	Ability         string
	WindupTicks     int64
	ChannelTicks    int64
	ChannelInterval int64
	Cost            int64
	CooldownTicks   int64
	Interruptible   bool
}

// CastState is the live view of one caster's current cast.
type CastState struct {
	CastID        string
	Caster        int
	Target        int
	Ability       string
	Phase         string
	StartTick     int64
	WindupDone    int64
	ChannelDone   int64
	SnapshotPower int64
}

// CastEvent is one deterministic event produced by tick advancement or interruption.
type CastEvent struct {
	Tick   int64
	CastID string
	Caster int
	Target int
	Kind   string
	Amount int64
}

// CastStats is the aggregate view of the arbiter.
type CastStats struct {
	Started      int
	Completed    int
	Interrupted  int
	Cancelled    int
	ChannelTicks int
}

// CastSnapshot is the complete restorable state of the arbiter.
type CastSnapshot struct {
	Now      int64
	NextID   int
	States   []CastState
	ReadyAt  map[int]map[string]int64
	Resource map[int]int64
	Alive    map[int]bool
	Stats    CastStats
}

// CastChannelArbiter owns ability definitions, active casts, channel ticks,
// interruption verdicts, cooldowns and caster resources.
type CastChannelArbiter struct {
	mu sync.Mutex
}

// NewCastChannelArbiter builds an empty arbiter.
func NewCastChannelArbiter() *CastChannelArbiter {
	return &CastChannelArbiter{}
}

// RegisterAbility installs one ability definition.
func (a *CastChannelArbiter) RegisterAbility(spec CastSpec) error {
	return errNotImplemented
}

// SetResource sets the available resource of one caster.
func (a *CastChannelArbiter) SetResource(caster int, amount int64) error {
	return errNotImplemented
}

// ResourceOf returns the available resource of one caster.
func (a *CastChannelArbiter) ResourceOf(caster int) (int64, error) {
	return 0, errNotImplemented
}

// SetPower records the current power of one caster.
func (a *CastChannelArbiter) SetPower(caster int, power int64) error {
	return errNotImplemented
}

// SetTargetAlive marks one target as alive or dead.
func (a *CastChannelArbiter) SetTargetAlive(target int, alive bool) error {
	return errNotImplemented
}

// BeginCast starts one cast after checking ability, resource, cooldown and target.
func (a *CastChannelArbiter) BeginCast(caster, target int, ability string, tick int64) (CastState, error) {
	return CastState{}, errNotImplemented
}

// AdvanceTick advances all active casts to the given logical tick.
func (a *CastChannelArbiter) AdvanceTick(tick int64) ([]CastEvent, error) {
	return nil, errNotImplemented
}

// Interrupt applies one interrupt attempt to a caster's active cast.
func (a *CastChannelArbiter) Interrupt(caster int, strength int64, tick int64) (CastEvent, error) {
	return CastEvent{}, errNotImplemented
}

// NotifyMove reports movement of one caster.
func (a *CastChannelArbiter) NotifyMove(caster int, distance int, tick int64) error {
	return errNotImplemented
}

// Cancel stops one active cast and applies the cancel refund rule.
func (a *CastChannelArbiter) Cancel(caster int, tick int64) error {
	return errNotImplemented
}

// StateOf returns the active cast of one caster.
func (a *CastChannelArbiter) StateOf(caster int) (CastState, error) {
	return CastState{}, errNotImplemented
}

// Snapshot exports the complete arbiter state.
func (a *CastChannelArbiter) Snapshot() (CastSnapshot, error) {
	return CastSnapshot{}, errNotImplemented
}

// Restore replaces the complete arbiter state with a snapshot.
func (a *CastChannelArbiter) Restore(s CastSnapshot) error {
	return errNotImplemented
}

// Stats returns aggregate counts.
func (a *CastChannelArbiter) Stats() (CastStats, error) {
	return CastStats{}, errNotImplemented
}
