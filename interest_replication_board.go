package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg InterestConfig
	mu  sync.Mutex
}

// NewInterestReplicationBoard builds an empty board with the given limits.
func NewInterestReplicationBoard(cfg InterestConfig) *InterestReplicationBoard {
	return &InterestReplicationBoard{cfg: cfg}
}

// Config returns the limits the board was built with.
func (b *InterestReplicationBoard) Config() InterestConfig {
	return b.cfg
}

// AddObserver registers one observer.
func (b *InterestReplicationBoard) AddObserver(observer InterestObserver) error {
	return errNotImplemented
}

// RemoveObserver removes one observer and its committed visibility.
func (b *InterestReplicationBoard) RemoveObserver(observerID string) error {
	return errNotImplemented
}

// MoveObserver changes one observer position.
func (b *InterestReplicationBoard) MoveObserver(observerID string, pos Vec2) error {
	return errNotImplemented
}

// Observer returns one observer copy.
func (b *InterestReplicationBoard) Observer(observerID string) (InterestObserver, bool) {
	return InterestObserver{}, false
}

// AddEntity registers one interest entity.
func (b *InterestReplicationBoard) AddEntity(entity InterestEntity) error {
	return errNotImplemented
}

// RemoveEntity marks one entity inactive while keeping its record.
func (b *InterestReplicationBoard) RemoveEntity(entityID string) error {
	return errNotImplemented
}

// MoveEntity changes one entity position.
func (b *InterestReplicationBoard) MoveEntity(entityID string, pos Vec2) error {
	return errNotImplemented
}

// Entity returns one interest entity copy.
func (b *InterestReplicationBoard) Entity(entityID string) (InterestEntity, bool) {
	return InterestEntity{}, false
}

// CommitFrame commits the bounded transitions of one logical frame.
func (b *InterestReplicationBoard) CommitFrame(frame uint64) ([]InterestEvent, error) {
	return nil, errNotImplemented
}

// Visible returns the committed visible entity identifiers of one observer.
func (b *InterestReplicationBoard) Visible(observerID string) []string {
	return nil
}

// Stats returns the current counters of the board.
func (b *InterestReplicationBoard) Stats() InterestStats {
	return InterestStats{}
}

// Snapshot exports the whole board state.
func (b *InterestReplicationBoard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole board state from a snapshot.
func (b *InterestReplicationBoard) Restore(data []byte) error {
	return errNotImplemented
}
