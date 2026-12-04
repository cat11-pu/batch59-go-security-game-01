package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the interest replication board.
var (
	ErrInvalidObserver  = errors.New("invalid observer")
	ErrObserverExists   = errors.New("observer already registered")
	ErrObserverLimit    = errors.New("observer limit reached")
	ErrObserverNotFound = errors.New("observer not found")
	ErrInvalidEntity    = errors.New("invalid interest entity")
	ErrEntityExists     = errors.New("interest entity already registered")
	ErrEntityLimit      = errors.New("interest entity limit reached")
	ErrEntityNotFound   = errors.New("interest entity not found")
	ErrFrameRegression  = errors.New("frame regression")
	ErrBadSnapshot      = errors.New("malformed interest snapshot")
)

// Interest event kinds.
const (
	EventEnter = "enter"
	EventLeave = "leave"
)

// InterestConfig carries the hysteresis radii and hard limits.
type InterestConfig struct {
	MaxObservers      int
	MaxEntities       int
	EnterRadius       int64
	KeepRadius        int64
	MaxEventsPerFrame int
}

// Vec2 is an integer grid position.
type Vec2 struct {
	X int64
	Y int64
}

// InterestObserver is one replication observer.
type InterestObserver struct {
	ObserverID string
	Pos        Vec2
}

// InterestEntity is one replicated entity.
type InterestEntity struct {
	EntityID string
	Pos      Vec2
	Priority int
	Active   bool
}

// InterestEvent is one committed enter or leave transition.
type InterestEvent struct {
	Frame           uint64
	ObserverID      string
	EntityID        string
	Kind            string
	Priority        int
	DistanceSquared int64
}

// InterestStats is a read-only summary of the board state.
type InterestStats struct {
	Observers        int
	Entities         int
	VisibleRelations int
	LastFrame        uint64
	EmittedEvents    int
}

// InterestReplicationBoard owns observers, entities and committed visibility.
type InterestReplicationBoard struct {
	cfg       InterestConfig
	mu        sync.Mutex
	observers map[string]InterestObserver
	entities  map[string]InterestEntity
	visible   map[string]map[string]struct{}
	lastFrame uint64
	emitted   int
}

// NewInterestReplicationBoard builds an empty board with the given limits.
func NewInterestReplicationBoard(cfg InterestConfig) *InterestReplicationBoard {
	if cfg.KeepRadius < cfg.EnterRadius {
		cfg.KeepRadius = cfg.EnterRadius
	}
	return &InterestReplicationBoard{
		cfg:       cfg,
		observers: make(map[string]InterestObserver),
		entities:  make(map[string]InterestEntity),
		visible:   make(map[string]map[string]struct{}),
	}
}

// Config returns the limits the board was built with.
func (b *InterestReplicationBoard) Config() InterestConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// AddObserver registers one observer.
func (b *InterestReplicationBoard) AddObserver(observer InterestObserver) error {
	if observer.ObserverID == "" {
		return ErrInvalidObserver
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.observers[observer.ObserverID]; ok {
		return ErrObserverExists
	}
	if len(b.observers) >= b.cfg.MaxObservers {
		return ErrObserverLimit
	}
	b.observers[observer.ObserverID] = observer
	b.visible[observer.ObserverID] = make(map[string]struct{})
	return nil
}

// RemoveObserver removes one observer and its committed visibility.
func (b *InterestReplicationBoard) RemoveObserver(observerID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.observers[observerID]; !ok {
		return ErrObserverNotFound
	}
	delete(b.observers, observerID)
	delete(b.visible, observerID)
	return nil
}

// MoveObserver changes one observer position.
func (b *InterestReplicationBoard) MoveObserver(observerID string, pos Vec2) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	observer, ok := b.observers[observerID]
	if !ok {
		return ErrObserverNotFound
	}
	observer.Pos = pos
	b.observers[observerID] = observer
	return nil
}

// Observer returns one observer copy.
func (b *InterestReplicationBoard) Observer(observerID string) (InterestObserver, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	observer, ok := b.observers[observerID]
	return observer, ok
}

// AddEntity registers one interest entity.
func (b *InterestReplicationBoard) AddEntity(entity InterestEntity) error {
	if entity.EntityID == "" {
		return ErrInvalidEntity
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.entities[entity.EntityID]; ok {
		return ErrEntityExists
	}
	if len(b.entities) >= b.cfg.MaxEntities {
		return ErrEntityLimit
	}
	b.entities[entity.EntityID] = entity
	return nil
}

// RemoveEntity marks one entity inactive while keeping its record.
func (b *InterestReplicationBoard) RemoveEntity(entityID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	entity, ok := b.entities[entityID]
	if !ok {
		return ErrEntityNotFound
	}
	entity.Active = false
	b.entities[entityID] = entity
	return nil
}

// MoveEntity changes one entity position.
func (b *InterestReplicationBoard) MoveEntity(entityID string, pos Vec2) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	entity, ok := b.entities[entityID]
	if !ok {
		return ErrEntityNotFound
	}
	entity.Pos = pos
	b.entities[entityID] = entity
	return nil
}

// Entity returns one interest entity copy.
func (b *InterestReplicationBoard) Entity(entityID string) (InterestEntity, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entity, ok := b.entities[entityID]
	return entity, ok
}

// CommitFrame commits the bounded transitions of one logical frame.
func (b *InterestReplicationBoard) CommitFrame(frame uint64) ([]InterestEvent, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if frame < b.lastFrame {
		return nil, ErrFrameRegression
	}
	if frame == b.lastFrame {
		return []InterestEvent{}, nil
	}

	enterLimit := b.cfg.EnterRadius * b.cfg.EnterRadius
	keepLimit := b.cfg.KeepRadius * b.cfg.KeepRadius

	observerIDs := make([]string, 0, len(b.observers))
	for observerID := range b.observers {
		observerIDs = append(observerIDs, observerID)
	}
	sort.Strings(observerIDs)
	entityIDs := make([]string, 0, len(b.entities))
	for entityID := range b.entities {
		entityIDs = append(entityIDs, entityID)
	}
	sort.Strings(entityIDs)

	transitions := make([]InterestEvent, 0)
	for _, observerID := range observerIDs {
		observer := b.observers[observerID]
		seen := b.visible[observerID]
		for _, entityID := range entityIDs {
			entity := b.entities[entityID]
			distSq := distanceSquared(observer.Pos, entity.Pos)
			_, isVisible := seen[entityID]
			switch {
			case !isVisible && entity.Active && distSq <= enterLimit:
				transitions = append(transitions, InterestEvent{
					Frame:           frame,
					ObserverID:      observerID,
					EntityID:        entityID,
					Kind:            EventEnter,
					Priority:        entity.Priority,
					DistanceSquared: distSq,
				})
			case isVisible && (!entity.Active || distSq > keepLimit):
				transitions = append(transitions, InterestEvent{
					Frame:           frame,
					ObserverID:      observerID,
					EntityID:        entityID,
					Kind:            EventLeave,
					Priority:        entity.Priority,
					DistanceSquared: distSq,
				})
			}
		}
	}

	sort.SliceStable(transitions, func(i, j int) bool {
		return eventLess(transitions[i], transitions[j])
	})

	if b.cfg.MaxEventsPerFrame >= 0 && len(transitions) > b.cfg.MaxEventsPerFrame {
		transitions = transitions[:b.cfg.MaxEventsPerFrame]
	}

	for _, event := range transitions {
		seen := b.visible[event.ObserverID]
		if seen == nil {
			continue
		}
		switch event.Kind {
		case EventEnter:
			seen[event.EntityID] = struct{}{}
		case EventLeave:
			delete(seen, event.EntityID)
		}
	}
	b.lastFrame = frame
	b.emitted += len(transitions)
	return transitions, nil
}

// Visible returns the committed visible entity identifiers of one observer.
func (b *InterestReplicationBoard) Visible(observerID string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	seen := b.visible[observerID]
	ids := make([]string, 0, len(seen))
	for entityID := range seen {
		ids = append(ids, entityID)
	}
	sort.Strings(ids)
	return ids
}

// Stats returns the current counters of the board.
func (b *InterestReplicationBoard) Stats() InterestStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	relations := 0
	for _, seen := range b.visible {
		relations += len(seen)
	}
	return InterestStats{
		Observers:        len(b.observers),
		Entities:         len(b.entities),
		VisibleRelations: relations,
		LastFrame:        b.lastFrame,
		EmittedEvents:    b.emitted,
	}
}

// interestSnapshot is the serialized representation of one board.
type interestSnapshot struct {
	Version   int                 `json:"version"`
	Config    InterestConfig      `json:"config"`
	Observers []InterestObserver  `json:"observers"`
	Entities  []InterestEntity    `json:"entities"`
	Visible   map[string][]string `json:"visible"`
	LastFrame uint64              `json:"last_frame"`
	Emitted   int                 `json:"emitted_events"`
}

// Snapshot exports the whole board state.
func (b *InterestReplicationBoard) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snap := interestSnapshot{
		Version:   1,
		Config:    b.cfg,
		Observers: make([]InterestObserver, 0, len(b.observers)),
		Entities:  make([]InterestEntity, 0, len(b.entities)),
		Visible:   make(map[string][]string, len(b.visible)),
		LastFrame: b.lastFrame,
		Emitted:   b.emitted,
	}
	for _, observer := range b.observers {
		snap.Observers = append(snap.Observers, observer)
	}
	sort.Slice(snap.Observers, func(i, j int) bool {
		return snap.Observers[i].ObserverID < snap.Observers[j].ObserverID
	})
	for _, entity := range b.entities {
		snap.Entities = append(snap.Entities, entity)
	}
	sort.Slice(snap.Entities, func(i, j int) bool {
		return snap.Entities[i].EntityID < snap.Entities[j].EntityID
	})
	for observerID, seen := range b.visible {
		ids := make([]string, 0, len(seen))
		for entityID := range seen {
			ids = append(ids, entityID)
		}
		sort.Strings(ids)
		snap.Visible[observerID] = ids
	}
	return json.Marshal(snap)
}

// Restore replaces the whole board state from a snapshot.
func (b *InterestReplicationBoard) Restore(data []byte) error {
	var snap interestSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != 1 {
		return ErrBadSnapshot
	}

	observers := make(map[string]InterestObserver, len(snap.Observers))
	for _, observer := range snap.Observers {
		if observer.ObserverID == "" {
			return ErrBadSnapshot
		}
		if _, ok := observers[observer.ObserverID]; ok {
			return ErrBadSnapshot
		}
		observers[observer.ObserverID] = observer
	}
	entities := make(map[string]InterestEntity, len(snap.Entities))
	for _, entity := range snap.Entities {
		if entity.EntityID == "" {
			return ErrBadSnapshot
		}
		if _, ok := entities[entity.EntityID]; ok {
			return ErrBadSnapshot
		}
		entities[entity.EntityID] = entity
	}
	visible := make(map[string]map[string]struct{}, len(observers))
	for observerID, ids := range snap.Visible {
		if _, ok := observers[observerID]; !ok {
			return ErrBadSnapshot
		}
		seen := make(map[string]struct{}, len(ids))
		for _, entityID := range ids {
			if _, ok := entities[entityID]; !ok {
				return ErrBadSnapshot
			}
			if _, duplicate := seen[entityID]; duplicate {
				return ErrBadSnapshot
			}
			seen[entityID] = struct{}{}
		}
		visible[observerID] = seen
	}
	for observerID := range observers {
		if _, ok := visible[observerID]; !ok {
			visible[observerID] = make(map[string]struct{})
		}
	}

	cfg := snap.Config
	if cfg.KeepRadius < cfg.EnterRadius {
		cfg.KeepRadius = cfg.EnterRadius
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = cfg
	b.observers = observers
	b.entities = entities
	b.visible = visible
	b.lastFrame = snap.LastFrame
	b.emitted = snap.Emitted
	return nil
}

func distanceSquared(a, c Vec2) int64 {
	dx := a.X - c.X
	dy := a.Y - c.Y
	return dx*dx + dy*dy
}

func eventLess(a, c InterestEvent) bool {
	if a.ObserverID != c.ObserverID {
		return a.ObserverID < c.ObserverID
	}
	if a.Kind != c.Kind {
		return kindRank(a.Kind) < kindRank(c.Kind)
	}
	if a.Priority != c.Priority {
		return a.Priority > c.Priority
	}
	if a.DistanceSquared != c.DistanceSquared {
		return a.DistanceSquared < c.DistanceSquared
	}
	return a.EntityID < c.EntityID
}

func kindRank(kind string) int {
	if kind == EventEnter {
		return 0
	}
	return 1
}
