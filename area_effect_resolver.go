package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the area effect resolver.
var (
	ErrInvalidEntity  = errors.New("invalid entity")
	ErrEntityExists   = errors.New("entity already registered")
	ErrEntityLimit    = errors.New("entity limit reached")
	ErrEntityNotFound = errors.New("entity not found")
	ErrInvalidCast    = errors.New("invalid cast")
	ErrCastTick       = errors.New("cast tick does not match current tick")
	ErrTickRegression = errors.New("tick regression")
	ErrCastBudget     = errors.New("per-tick cast budget exhausted")
	ErrCastLogBudget  = errors.New("cast record budget exhausted")
	ErrBadSnapshot    = errors.New("malformed area snapshot")
)

// Supported area shapes.
const (
	ShapeCircle = "circle"
	ShapeBox    = "box"
)

// AreaConfig carries the hard limits of the resolver.
type AreaConfig struct {
	MaxEntities      int
	MaxTargets       int
	MaxCastsPerTick  int
	MaxResolvedCasts int
}

// Vec2 is an integer grid position or direction.
type Vec2 struct {
	X int64
	Y int64
}

// AreaEntity is one registered combat entity.
type AreaEntity struct {
	EntityID string
	Pos      Vec2
	Faction  string
	Priority int
	Active   bool
}

// AreaCast is one area cast request.
type AreaCast struct {
	CastID     string
	Tick       uint64
	Origin     Vec2
	Shape      string
	Radius     int64
	Direction  Vec2
	Length     int64
	HalfWidth  int64
	Faction    string
	MaxTargets int
}

// AreaHit is one resolved target.
type AreaHit struct {
	EntityID        string
	DistanceSquared int64
	Multiplier      int
	Rank            int
}

// CastResolution is the stored outcome of one cast identifier.
type CastResolution struct {
	CastID    string
	Tick      uint64
	Hits      []AreaHit
	Eligible  int
	Truncated bool
	Duplicate bool
}

// AreaStats is a read-only summary of the resolver state.
type AreaStats struct {
	Entities      int
	CastsThisTick int
	RecordedCasts int
}

// AreaEffectResolver owns entity positions and cast resolutions.
type AreaEffectResolver struct {
	cfg AreaConfig
	mu  sync.Mutex
}

// NewAreaEffectResolver builds an empty resolver with the given limits.
func NewAreaEffectResolver(cfg AreaConfig) *AreaEffectResolver {
	return &AreaEffectResolver{cfg: cfg}
}

// Config returns the limits the resolver was built with.
func (r *AreaEffectResolver) Config() AreaConfig {
	return r.cfg
}

// AddEntity registers one entity.
func (r *AreaEffectResolver) AddEntity(entity AreaEntity) error {
	return errNotImplemented
}

// RemoveEntity marks one entity inactive while keeping its record.
func (r *AreaEffectResolver) RemoveEntity(entityID string) error {
	return errNotImplemented
}

// MoveEntity changes one entity position.
func (r *AreaEffectResolver) MoveEntity(entityID string, pos Vec2) error {
	return errNotImplemented
}

// Entity returns one entity copy.
func (r *AreaEffectResolver) Entity(entityID string) (AreaEntity, bool) {
	return AreaEntity{}, false
}

// AdvanceTick moves the logical tick forward and resets the cast budget.
func (r *AreaEffectResolver) AdvanceTick(tick uint64) error {
	return errNotImplemented
}

// Tick returns the current logical tick.
func (r *AreaEffectResolver) Tick() uint64 {
	return 0
}

// ResolveCast resolves one area cast against the current entity table.
func (r *AreaEffectResolver) ResolveCast(cast AreaCast) (CastResolution, error) {
	return CastResolution{}, errNotImplemented
}

// Resolution returns one stored cast outcome.
func (r *AreaEffectResolver) Resolution(castID string) (CastResolution, bool) {
	return CastResolution{}, false
}

// Stats returns the current counters of the resolver.
func (r *AreaEffectResolver) Stats() AreaStats {
	return AreaStats{}
}

// Snapshot exports the whole resolver state.
func (r *AreaEffectResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole resolver state from a snapshot.
func (r *AreaEffectResolver) Restore(data []byte) error {
	return errNotImplemented
}
