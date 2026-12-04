package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"sync"
)

// Errors reported by the interest grid arbiter.
var (
	ErrInvalidObserver  = errors.New("invalid observer")
	ErrInvalidEntity    = errors.New("invalid entity")
	ErrObserverExists   = errors.New("observer already exists")
	ErrEntityExists     = errors.New("entity already exists")
	ErrObserverNotFound = errors.New("observer not found")
	ErrEntityNotFound   = errors.New("entity not found")
	ErrPendingRemoval   = errors.New("identifier still has pending removal events")
	ErrFrameOrder       = errors.New("frame number is not increasing")
	ErrInvalidConfig    = errors.New("invalid grid configuration")
	ErrBadSnapshot      = errors.New("malformed interest snapshot")
)

// Interest event kinds.
const (
	EventEnter = "enter"
	EventLeave = "leave"
)

// GridConfig carries the view range, hysteresis and per-frame event budget.
type GridConfig struct {
	ViewRadius        float64
	Hysteresis        float64
	MaxEventsPerFrame int
}

// ObserverRecord is one observer position.
type ObserverRecord struct {
	ID string
	X  float64
	Y  float64
}

// EntityRecord is one entity position.
type EntityRecord struct {
	ID string
	X  float64
	Y  float64
}

// InterestEvent is one enter or leave transition for one observer and entity.
type InterestEvent struct {
	Frame      uint64
	ObserverID string
	EntityID   string
	Kind       string
}

// GridStats summarises the arbiter counters.
type GridStats struct {
	Observers     int
	Entities      int
	VisiblePairs  int
	PendingEvents int
	Frames        uint64
	Events        uint64
}

// InterestGridArbiter owns observer and entity positions, visible sets and the
// pending event buffer of one game world.
type InterestGridArbiter struct {
	cfg GridConfig
	mu  sync.Mutex

	observers map[string]ObserverRecord
	entities  map[string]EntityRecord
	visible   map[string]map[string]struct{}
	pending   []InterestEvent

	movedObservers map[string]struct{}

	lastFrame uint64
	hasFrame  bool
	frames    uint64
	events    uint64
}

// NewInterestGridArbiter builds an empty arbiter with the given ranges.
func NewInterestGridArbiter(cfg GridConfig) *InterestGridArbiter {
	return &InterestGridArbiter{
		cfg:            cfg,
		observers:      make(map[string]ObserverRecord),
		entities:       make(map[string]EntityRecord),
		visible:        make(map[string]map[string]struct{}),
		movedObservers: make(map[string]struct{}),
	}
}

// Config returns the ranges and budget the arbiter was built with.
func (a *InterestGridArbiter) Config() GridConfig {
	return a.cfg
}

// AddObserver registers one observer at a position.
func (a *InterestGridArbiter) AddObserver(id string, x, y float64) error {
	if id == "" || !finitePoint(x, y) {
		return ErrInvalidObserver
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.observers[id]; ok {
		return ErrObserverExists
	}
	if a.hasPendingLeaveForObserver(id) {
		return ErrPendingRemoval
	}
	a.observers[id] = ObserverRecord{ID: id, X: x, Y: y}
	return nil
}

// MoveObserver updates one observer position.
func (a *InterestGridArbiter) MoveObserver(id string, x, y float64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.observers[id]
	if !ok {
		return ErrObserverNotFound
	}
	if !finitePoint(x, y) {
		return ErrInvalidObserver
	}
	if rec.X != x || rec.Y != y {
		a.movedObservers[id] = struct{}{}
	}
	rec.X, rec.Y = x, y
	a.observers[id] = rec
	return nil
}

// RemoveObserver removes one observer and records its leave events.
func (a *InterestGridArbiter) RemoveObserver(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.observers[id]; !ok {
		return ErrObserverNotFound
	}

	a.pending = cancelPendingEnters(a.pending, func(event InterestEvent) bool {
		return event.ObserverID == id
	})
	visible := a.sortedVisibleEntities(id)
	for _, entityID := range visible {
		a.appendPendingLeave(InterestEvent{
			Frame:      a.lastFrame,
			ObserverID: id,
			EntityID:   entityID,
			Kind:       EventLeave,
		})
	}

	delete(a.visible, id)
	delete(a.observers, id)
	delete(a.movedObservers, id)
	return nil
}

// AddEntity registers one entity at a position.
func (a *InterestGridArbiter) AddEntity(id string, x, y float64) error {
	if id == "" || !finitePoint(x, y) {
		return ErrInvalidEntity
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.entities[id]; ok {
		return ErrEntityExists
	}
	if a.hasPendingLeaveForEntity(id) {
		return ErrPendingRemoval
	}
	a.entities[id] = EntityRecord{ID: id, X: x, Y: y}
	return nil
}

// MoveEntity updates one entity position.
func (a *InterestGridArbiter) MoveEntity(id string, x, y float64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.entities[id]
	if !ok {
		return ErrEntityNotFound
	}
	if !finitePoint(x, y) {
		return ErrInvalidEntity
	}
	rec.X, rec.Y = x, y
	a.entities[id] = rec
	return nil
}

// RemoveEntity removes one entity and queues its leave events.
func (a *InterestGridArbiter) RemoveEntity(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.entities[id]; !ok {
		return ErrEntityNotFound
	}

	a.pending = cancelPendingEnters(a.pending, func(event InterestEvent) bool {
		return event.EntityID == id
	})
	observers := a.sortedVisibleObservers(id)
	for _, observerID := range observers {
		a.appendPendingLeave(InterestEvent{
			Frame:      a.lastFrame,
			ObserverID: observerID,
			EntityID:   id,
			Kind:       EventLeave,
		})
	}

	for observerID, entities := range a.visible {
		delete(entities, id)
		if len(entities) == 0 {
			delete(a.visible, observerID)
		}
	}
	delete(a.entities, id)
	return nil
}

// AdvanceFrame applies at most one frame budget of pending and new events.
func (a *InterestGridArbiter) AdvanceFrame(frame uint64) ([]InterestEvent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.hasFrame && frame <= a.lastFrame {
		return nil, ErrFrameOrder
	}
	if a.cfg.MaxEventsPerFrame <= 0 {
		return nil, ErrInvalidConfig
	}

	a.lastFrame = frame
	a.hasFrame = true
	a.frames++

	budget := a.cfg.MaxEventsPerFrame
	events := make([]InterestEvent, 0)
	delivered := make(map[interestPair]struct{})

	for budget > 0 && len(a.pending) > 0 {
		event := a.pending[0]
		a.pending = a.pending[1:]
		a.applyDeliveredEvent(event)
		events = append(events, event)
		delivered[interestPair{observerID: event.ObserverID, entityID: event.EntityID}] = struct{}{}
		budget--
	}

	if len(a.pending) == 0 && budget > 0 {
		newEvents := a.computeEvents(frame, delivered)
		a.pending = append(a.pending, newEvents...)

		for budget > 0 && len(a.pending) > 0 {
			event := a.pending[0]
			a.pending = a.pending[1:]
			a.applyDeliveredEvent(event)
			events = append(events, event)
			delivered[interestPair{observerID: event.ObserverID, entityID: event.EntityID}] = struct{}{}
			budget--
		}
	}

	a.events += uint64(len(events))
	return events, nil
}

// Visible returns the current visible entity identifiers of one observer.
func (a *InterestGridArbiter) Visible(observerID string) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.observers[observerID]; !ok {
		return nil, ErrObserverNotFound
	}
	return a.sortedVisibleEntities(observerID), nil
}

// Snapshot exports positions, visible sets, pending events, frame and counters.
func (a *InterestGridArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := arbiterSnapshot{
		Version:   snapshotVersion,
		Observers: make([]snapshotPoint, 0, len(a.observers)),
		Entities:  make([]snapshotPoint, 0, len(a.entities)),
		Visible:   make(map[string][]string),
		Pending:   append([]InterestEvent(nil), a.pending...),
		LastFrame: a.lastFrame,
		HasFrame:  a.hasFrame,
		Frames:    a.frames,
		Events:    a.events,
	}
	for id := range a.movedObservers {
		snapshot.MovedObservers = append(snapshot.MovedObservers, id)
	}
	sort.Strings(snapshot.MovedObservers)

	for _, id := range sortedObserverIDs(a.observers) {
		rec := a.observers[id]
		snapshot.Observers = append(snapshot.Observers, snapshotPoint{ID: rec.ID, X: rec.X, Y: rec.Y})
	}
	for _, id := range sortedEntityIDs(a.entities) {
		rec := a.entities[id]
		snapshot.Entities = append(snapshot.Entities, snapshotPoint{ID: rec.ID, X: rec.X, Y: rec.Y})
	}
	for observerID, entities := range a.visible {
		if len(entities) == 0 {
			continue
		}
		snapshot.Visible[observerID] = setIDs(entities)
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *InterestGridArbiter) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.observers = restored.observers
	a.entities = restored.entities
	a.visible = restored.visible
	a.pending = restored.pending
	a.movedObservers = restored.movedObservers
	a.lastFrame = restored.lastFrame
	a.hasFrame = restored.hasFrame
	a.frames = restored.frames
	a.events = restored.events
	return nil
}

// Stats returns the current arbiter counters.
func (a *InterestGridArbiter) Stats() GridStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	visiblePairs := 0
	for _, entities := range a.visible {
		visiblePairs += len(entities)
	}
	return GridStats{
		Observers:     len(a.observers),
		Entities:      len(a.entities),
		VisiblePairs:  visiblePairs,
		PendingEvents: len(a.pending),
		Frames:        a.frames,
		Events:        a.events,
	}
}

type interestPair struct {
	observerID string
	entityID   string
}

type restoredArbiter struct {
	observers      map[string]ObserverRecord
	entities       map[string]EntityRecord
	visible        map[string]map[string]struct{}
	pending        []InterestEvent
	movedObservers map[string]struct{}
	lastFrame      uint64
	hasFrame       bool
	frames         uint64
	events         uint64
}

const snapshotVersion = 1

type snapshotPoint struct {
	ID string  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
}

type arbiterSnapshot struct {
	Version        int                 `json:"version"`
	Observers      []snapshotPoint     `json:"observers"`
	Entities       []snapshotPoint     `json:"entities"`
	Visible        map[string][]string `json:"visible"`
	Pending        []InterestEvent     `json:"pending"`
	MovedObservers []string            `json:"moved_observers,omitempty"`
	LastFrame      uint64              `json:"last_frame"`
	HasFrame       bool                `json:"has_frame"`
	Frames         uint64              `json:"frames"`
	Events         uint64              `json:"events"`
}

func finitePoint(x, y float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && !math.IsNaN(y) && !math.IsInf(y, 0)
}

func sortedObserverIDs(observers map[string]ObserverRecord) []string {
	ids := make([]string, 0, len(observers))
	for id := range observers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedEntityIDs(entities map[string]EntityRecord) []string {
	ids := make([]string, 0, len(entities))
	for id := range entities {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func setIDs(set map[string]struct{}) []string {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (a *InterestGridArbiter) sortedVisibleEntities(observerID string) []string {
	return setIDs(a.visible[observerID])
}

func (a *InterestGridArbiter) sortedVisibleObservers(entityID string) []string {
	ids := make([]string, 0)
	for observerID, entities := range a.visible {
		if _, ok := entities[entityID]; ok {
			ids = append(ids, observerID)
		}
	}
	sort.Strings(ids)
	return ids
}

func (a *InterestGridArbiter) hasPendingLeaveForObserver(observerID string) bool {
	for _, event := range a.pending {
		if event.Kind == EventLeave && event.ObserverID == observerID {
			return true
		}
	}
	return false
}

func (a *InterestGridArbiter) hasPendingLeaveForEntity(entityID string) bool {
	for _, event := range a.pending {
		if event.Kind == EventLeave && event.EntityID == entityID {
			return true
		}
	}
	return false
}

func (a *InterestGridArbiter) hasPendingLeave(observerID, entityID string) bool {
	for _, event := range a.pending {
		if event.Kind == EventLeave && event.ObserverID == observerID && event.EntityID == entityID {
			return true
		}
	}
	return false
}

func (a *InterestGridArbiter) appendPendingLeave(event InterestEvent) {
	if !a.hasPendingLeave(event.ObserverID, event.EntityID) {
		a.pending = append(a.pending, event)
	}
}

func cancelPendingEnters(events []InterestEvent, match func(InterestEvent) bool) []InterestEvent {
	kept := events[:0]
	for _, event := range events {
		if event.Kind != EventEnter || !match(event) {
			kept = append(kept, event)
		}
	}
	return kept
}

func (a *InterestGridArbiter) computeEvents(frame uint64, delivered map[interestPair]struct{}) []InterestEvent {
	events := make([]InterestEvent, 0)
	observerIDs := sortedObserverIDs(a.observers)
	entityIDs := sortedEntityIDs(a.entities)
	leaveRadius := a.cfg.ViewRadius + a.cfg.Hysteresis

	for _, observerID := range observerIDs {
		observer := a.observers[observerID]
		entities := a.visible[observerID]
		leaveThreshold := leaveRadius
		if _, moved := a.movedObservers[observerID]; moved {
			leaveThreshold = a.cfg.ViewRadius
		}
		for _, entityID := range entityIDs {
			if _, ok := delivered[interestPair{observerID: observerID, entityID: entityID}]; ok {
				continue
			}
			entity := a.entities[entityID]
			distance := math.Hypot(entity.X-observer.X, entity.Y-observer.Y)
			_, isVisible := entities[entityID]
			if isVisible {
				if distance > leaveThreshold {
					events = append(events, InterestEvent{
						Frame:      frame,
						ObserverID: observerID,
						EntityID:   entityID,
						Kind:       EventLeave,
					})
				}
				continue
			}
			if distance <= a.cfg.ViewRadius {
				events = append(events, InterestEvent{
					Frame:      frame,
					ObserverID: observerID,
					EntityID:   entityID,
					Kind:       EventEnter,
				})
			}
		}
	}
	a.movedObservers = make(map[string]struct{})
	return events
}

func (a *InterestGridArbiter) applyDeliveredEvent(event InterestEvent) {
	switch event.Kind {
	case EventEnter:
		if _, ok := a.observers[event.ObserverID]; !ok {
			return
		}
		if _, ok := a.entities[event.EntityID]; !ok {
			return
		}
		if a.visible[event.ObserverID] == nil {
			a.visible[event.ObserverID] = make(map[string]struct{})
		}
		a.visible[event.ObserverID][event.EntityID] = struct{}{}
	case EventLeave:
		entities := a.visible[event.ObserverID]
		delete(entities, event.EntityID)
		if len(entities) == 0 {
			delete(a.visible, event.ObserverID)
		}
	}
}

func decodeSnapshot(data []byte) (*restoredArbiter, error) {
	var snapshot arbiterSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, ErrBadSnapshot
	}
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if !snapshot.HasFrame && (snapshot.LastFrame != 0 || snapshot.Frames != 0) {
		return nil, ErrBadSnapshot
	}
	if snapshot.HasFrame && snapshot.Frames == 0 {
		return nil, ErrBadSnapshot
	}

	observers := make(map[string]ObserverRecord, len(snapshot.Observers))
	for _, point := range snapshot.Observers {
		if point.ID == "" || !finitePoint(point.X, point.Y) {
			return nil, ErrBadSnapshot
		}
		if _, ok := observers[point.ID]; ok {
			return nil, ErrBadSnapshot
		}
		observers[point.ID] = ObserverRecord{ID: point.ID, X: point.X, Y: point.Y}
	}

	entities := make(map[string]EntityRecord, len(snapshot.Entities))
	for _, point := range snapshot.Entities {
		if point.ID == "" || !finitePoint(point.X, point.Y) {
			return nil, ErrBadSnapshot
		}
		if _, ok := entities[point.ID]; ok {
			return nil, ErrBadSnapshot
		}
		entities[point.ID] = EntityRecord{ID: point.ID, X: point.X, Y: point.Y}
	}

	movedObservers := make(map[string]struct{}, len(snapshot.MovedObservers))
	for _, observerID := range snapshot.MovedObservers {
		if _, ok := observers[observerID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, ok := movedObservers[observerID]; ok {
			return nil, ErrBadSnapshot
		}
		movedObservers[observerID] = struct{}{}
	}

	visible := make(map[string]map[string]struct{}, len(snapshot.Visible))
	for observerID, entityIDs := range snapshot.Visible {
		if _, ok := observers[observerID]; !ok {
			return nil, ErrBadSnapshot
		}
		set := make(map[string]struct{}, len(entityIDs))
		for _, entityID := range entityIDs {
			if _, ok := entities[entityID]; !ok {
				return nil, ErrBadSnapshot
			}
			if _, ok := set[entityID]; ok {
				return nil, ErrBadSnapshot
			}
			set[entityID] = struct{}{}
		}
		if len(set) > 0 {
			visible[observerID] = set
		}
	}

	pairs := make(map[interestPair]struct{}, len(snapshot.Pending))
	for _, event := range snapshot.Pending {
		if event.ObserverID == "" || event.EntityID == "" {
			return nil, ErrBadSnapshot
		}
		if event.Kind != EventEnter && event.Kind != EventLeave {
			return nil, ErrBadSnapshot
		}
		if (snapshot.HasFrame && event.Frame > snapshot.LastFrame) ||
			(!snapshot.HasFrame && event.Frame != 0) {
			return nil, ErrBadSnapshot
		}
		if event.Kind == EventEnter {
			if _, ok := observers[event.ObserverID]; !ok {
				return nil, ErrBadSnapshot
			}
			if _, ok := entities[event.EntityID]; !ok {
				return nil, ErrBadSnapshot
			}
		}
		pair := interestPair{observerID: event.ObserverID, entityID: event.EntityID}
		if _, ok := pairs[pair]; ok {
			return nil, ErrBadSnapshot
		}
		pairs[pair] = struct{}{}
	}

	return &restoredArbiter{
		observers:      observers,
		entities:       entities,
		visible:        visible,
		pending:        append([]InterestEvent(nil), snapshot.Pending...),
		movedObservers: movedObservers,
		lastFrame:      snapshot.LastFrame,
		hasFrame:       snapshot.HasFrame,
		frames:         snapshot.Frames,
		events:         snapshot.Events,
	}, nil
}
