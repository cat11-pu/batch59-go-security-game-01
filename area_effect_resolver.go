package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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
	cfg           AreaConfig
	mu            sync.Mutex
	entities      map[string]AreaEntity
	tick          uint64
	castsThisTick int
	resolutions   map[string]CastResolution
}

// NewAreaEffectResolver builds an empty resolver with the given limits.
func NewAreaEffectResolver(cfg AreaConfig) *AreaEffectResolver {
	return &AreaEffectResolver{
		cfg:         cfg,
		entities:    make(map[string]AreaEntity),
		resolutions: make(map[string]CastResolution),
	}
}

// Config returns the limits the resolver was built with.
func (r *AreaEffectResolver) Config() AreaConfig {
	return r.cfg
}

// AddEntity registers one entity.
func (r *AreaEffectResolver) AddEntity(entity AreaEntity) error {
	if entity.EntityID == "" || entity.Faction == "" {
		return ErrInvalidEntity
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entities[entity.EntityID]; ok {
		return ErrEntityExists
	}
	if len(r.entities) >= r.cfg.MaxEntities {
		return ErrEntityLimit
	}
	r.entities[entity.EntityID] = entity
	return nil
}

// RemoveEntity marks one entity inactive while keeping its record.
func (r *AreaEffectResolver) RemoveEntity(entityID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entity, ok := r.entities[entityID]
	if !ok {
		return ErrEntityNotFound
	}
	entity.Active = false
	r.entities[entityID] = entity
	return nil
}

// MoveEntity changes one entity position.
func (r *AreaEffectResolver) MoveEntity(entityID string, pos Vec2) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entity, ok := r.entities[entityID]
	if !ok {
		return ErrEntityNotFound
	}
	entity.Pos = pos
	r.entities[entityID] = entity
	return nil
}

// Entity returns one entity copy.
func (r *AreaEffectResolver) Entity(entityID string) (AreaEntity, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entity, ok := r.entities[entityID]
	return entity, ok
}

// AdvanceTick moves the logical tick forward and resets the cast budget.
func (r *AreaEffectResolver) AdvanceTick(tick uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if tick < r.tick {
		return ErrTickRegression
	}
	if tick > r.tick {
		r.tick = tick
		r.castsThisTick = 0
	}
	return nil
}

// Tick returns the current logical tick.
func (r *AreaEffectResolver) Tick() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tick
}

// ResolveCast resolves one area cast against the current entity table.
func (r *AreaEffectResolver) ResolveCast(cast AreaCast) (CastResolution, error) {
	if err := validateCast(cast); err != nil {
		return CastResolution{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if stored, ok := r.resolutions[cast.CastID]; ok {
		duplicate := cloneResolution(stored)
		duplicate.Duplicate = true
		return duplicate, nil
	}
	if cast.Tick != r.tick {
		return CastResolution{}, ErrCastTick
	}
	if r.castsThisTick >= r.cfg.MaxCastsPerTick {
		return CastResolution{}, ErrCastBudget
	}
	if len(r.resolutions) >= r.cfg.MaxResolvedCasts {
		return CastResolution{}, ErrCastLogBudget
	}
	resolution := r.resolve(cast)
	r.resolutions[cast.CastID] = resolution
	r.castsThisTick++
	return cloneResolution(resolution), nil
}

// Resolution returns one stored cast outcome.
func (r *AreaEffectResolver) Resolution(castID string) (CastResolution, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.resolutions[castID]
	if !ok {
		return CastResolution{}, false
	}
	return cloneResolution(stored), true
}

// Stats returns the current counters of the resolver.
func (r *AreaEffectResolver) Stats() AreaStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return AreaStats{
		Entities:      len(r.entities),
		CastsThisTick: r.castsThisTick,
		RecordedCasts: len(r.resolutions),
	}
}

// areaSnapshot is the serialized form of the whole resolver state.
type areaSnapshot struct {
	Entities      []AreaEntity
	Tick          uint64
	CastsThisTick int
	Resolutions   []CastResolution
}

// Snapshot exports the whole resolver state.
func (r *AreaEffectResolver) Snapshot() ([]byte, error) {
	r.mu.Lock()
	snap := areaSnapshot{
		Entities:      make([]AreaEntity, 0, len(r.entities)),
		Tick:          r.tick,
		CastsThisTick: r.castsThisTick,
		Resolutions:   make([]CastResolution, 0, len(r.resolutions)),
	}
	for _, entity := range r.entities {
		snap.Entities = append(snap.Entities, entity)
	}
	sort.Slice(snap.Entities, func(i, j int) bool {
		return snap.Entities[i].EntityID < snap.Entities[j].EntityID
	})
	for _, resolution := range r.resolutions {
		snap.Resolutions = append(snap.Resolutions, cloneResolution(resolution))
	}
	sort.Slice(snap.Resolutions, func(i, j int) bool {
		return snap.Resolutions[i].CastID < snap.Resolutions[j].CastID
	})
	r.mu.Unlock()
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole resolver state from a snapshot.
func (r *AreaEffectResolver) Restore(data []byte) error {
	var snap areaSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	entities := make(map[string]AreaEntity, len(snap.Entities))
	for _, entity := range snap.Entities {
		if entity.EntityID == "" || entity.Faction == "" {
			return ErrBadSnapshot
		}
		if _, ok := entities[entity.EntityID]; ok {
			return ErrBadSnapshot
		}
		entities[entity.EntityID] = entity
	}
	resolutions := make(map[string]CastResolution, len(snap.Resolutions))
	for _, resolution := range snap.Resolutions {
		if resolution.CastID == "" {
			return ErrBadSnapshot
		}
		if _, ok := resolutions[resolution.CastID]; ok {
			return ErrBadSnapshot
		}
		resolutions[resolution.CastID] = cloneResolution(resolution)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entities = entities
	r.tick = snap.Tick
	r.castsThisTick = snap.CastsThisTick
	r.resolutions = resolutions
	return nil
}

// validateCast checks the static definition of one cast.
func validateCast(cast AreaCast) error {
	if cast.CastID == "" || cast.Faction == "" || cast.MaxTargets < 0 {
		return ErrInvalidCast
	}
	switch cast.Shape {
	case ShapeCircle:
		if cast.Radius <= 0 {
			return ErrInvalidCast
		}
	case ShapeBox:
		if cast.Length <= 0 || cast.HalfWidth <= 0 {
			return ErrInvalidCast
		}
		if cast.Direction.X == 0 && cast.Direction.Y == 0 {
			return ErrInvalidCast
		}
	default:
		return ErrInvalidCast
	}
	return nil
}

// candidate is one entity that passed shape and faction filtering.
type candidate struct {
	entity AreaEntity
	distSq int64
}

// resolve filters, orders and truncates targets for one fresh cast.
func (r *AreaEffectResolver) resolve(cast AreaCast) CastResolution {
	var reference int64
	candidates := make([]candidate, 0, len(r.entities))
	for _, entity := range r.entities {
		if !entity.Active || entity.Faction != cast.Faction {
			continue
		}
		dx := entity.Pos.X - cast.Origin.X
		dy := entity.Pos.Y - cast.Origin.Y
		distSq := dx*dx + dy*dy
		var inside bool
		if cast.Shape == ShapeCircle {
			reference = cast.Radius
			inside = distSq <= cast.Radius*cast.Radius
		} else {
			reference = cast.Length
			inside = boxContains(cast, dx, dy)
		}
		if inside {
			candidates = append(candidates, candidate{entity: entity, distSq: distSq})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].entity.Priority != candidates[j].entity.Priority {
			return candidates[i].entity.Priority > candidates[j].entity.Priority
		}
		if candidates[i].distSq != candidates[j].distSq {
			return candidates[i].distSq < candidates[j].distSq
		}
		return candidates[i].entity.EntityID < candidates[j].entity.EntityID
	})
	limit := r.cfg.MaxTargets
	if cast.MaxTargets > 0 && cast.MaxTargets < limit {
		limit = cast.MaxTargets
	}
	eligible := len(candidates)
	hitCount := eligible
	if hitCount > limit {
		hitCount = limit
	}
	hits := make([]AreaHit, 0, hitCount)
	referenceSq := reference * reference
	for i := 0; i < hitCount; i++ {
		hits = append(hits, AreaHit{
			EntityID:        candidates[i].entity.EntityID,
			DistanceSquared: candidates[i].distSq,
			Multiplier:      falloffMultiplier(candidates[i].distSq, referenceSq),
			Rank:            i + 1,
		})
	}
	return CastResolution{
		CastID:    cast.CastID,
		Tick:      cast.Tick,
		Hits:      hits,
		Eligible:  eligible,
		Truncated: eligible > hitCount,
	}
}

// boxContains reports whether the offset falls inside the rotated rectangle.
func boxContains(cast AreaCast, dx, dy int64) bool {
	ux := cast.Direction.X
	uy := cast.Direction.Y
	dirLenSq := ux*ux + uy*uy
	forward := dx*ux + dy*uy
	if forward < 0 {
		return false
	}
	if forward*forward > cast.Length*cast.Length*dirLenSq {
		return false
	}
	lateral := dx*uy - dy*ux
	return lateral*lateral <= cast.HalfWidth*cast.HalfWidth*dirLenSq
}

// falloffMultiplier maps a squared distance to an integer percent multiplier.
func falloffMultiplier(distSq, referenceSq int64) int {
	switch {
	case distSq*4 <= referenceSq:
		return 100
	case distSq*2 <= referenceSq:
		return 50
	default:
		return 25
	}
}

// cloneResolution deep-copies one resolution so callers cannot mutate storage.
func cloneResolution(resolution CastResolution) CastResolution {
	clone := resolution
	if resolution.Hits != nil {
		clone.Hits = make([]AreaHit, len(resolution.Hits))
		copy(clone.Hits, resolution.Hits)
	}
	return clone
}
