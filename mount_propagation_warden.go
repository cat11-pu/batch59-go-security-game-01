package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the mount propagation warden.
var (
	ErrInvalidMount      = errors.New("invalid mount")
	ErrMountNotFound     = errors.New("mount not found")
	ErrDuplicateMount    = errors.New("duplicate mount")
	ErrMountLimit        = errors.New("mount limit reached")
	ErrMountDepth        = errors.New("mount depth exceeded")
	ErrInvalidMode       = errors.New("invalid propagation mode")
	ErrNotShared         = errors.New("mount is not shared")
	ErrHasChildren       = errors.New("mount has children")
	ErrPropagationBudget = errors.New("propagation budget exceeded")
	ErrBadSnapshot       = errors.New("malformed propagation snapshot")
)

// Propagation modes understood by the warden.
const (
	ModePrivate    = "private"
	ModeShared     = "shared"
	ModeSlave      = "slave"
	ModeUnbindable = "unbindable"
)

// PropagationConfig carries the hard limits for one warden.
type PropagationConfig struct {
	MaxMounts     int
	MaxDepth      int
	MaxDeliveries int
}

// MountSpec is one mount to register in the mount tree.
type MountSpec struct {
	ID        string
	ParentID  string
	Mode      string
	PeerGroup string
}

// MountRecord is the stored view of one mount.
type MountRecord struct {
	ID        string
	ParentID  string
	Mode      string
	PeerGroup string
	Depth     int
}

// PropagationDelivery is one mount reached by a trigger event.
type PropagationDelivery struct {
	MountID string
	Depth   int
	Via     string
}

// PropagationStats summarises the warden counters.
type PropagationStats struct {
	Mounts     int
	Shared     int
	Slaves     int
	Private    int
	Unbindable int
	Events     uint64
	Deliveries uint64
}

// MountPropagationWarden owns a mount tree, peer groups and the bounded event
// delivery closure for one node.
type MountPropagationWarden struct {
	cfg PropagationConfig
	mu  sync.Mutex
}

// NewMountPropagationWarden builds an empty warden with the given limits.
func NewMountPropagationWarden(cfg PropagationConfig) *MountPropagationWarden {
	return &MountPropagationWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *MountPropagationWarden) Config() PropagationConfig {
	return w.cfg
}

// AddMount registers one mount under an existing parent.
func (w *MountPropagationWarden) AddMount(spec MountSpec) error {
	return errNotImplemented
}

// SetPropagation changes the mode and peer group of one mount.
func (w *MountPropagationWarden) SetPropagation(id, mode, peerGroup string) error {
	return errNotImplemented
}

// JoinPeerGroup merges two shared mounts into one peer group.
func (w *MountPropagationWarden) JoinPeerGroup(id, peerID string) error {
	return errNotImplemented
}

// Trigger computes and records the bounded delivery closure of one event.
func (w *MountPropagationWarden) Trigger(id string) ([]PropagationDelivery, error) {
	return nil, errNotImplemented
}

// RemoveMount removes a leaf mount from the tree.
func (w *MountPropagationWarden) RemoveMount(id string) error {
	return errNotImplemented
}

// Lookup returns one mount record by identifier.
func (w *MountPropagationWarden) Lookup(id string) (MountRecord, bool) {
	return MountRecord{}, false
}

// Mounts returns every mount ordered by identifier.
func (w *MountPropagationWarden) Mounts() []MountRecord {
	return nil
}

// Snapshot exports the mount tree, peer groups, sequence and counters.
func (w *MountPropagationWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *MountPropagationWarden) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current warden counters.
func (w *MountPropagationWarden) Stats() PropagationStats {
	return PropagationStats{}
}
