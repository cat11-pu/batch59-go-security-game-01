package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"sort"
	"strings"
	"sync"
)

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

const (
	viaSource = "source"
	viaPeer   = "peer"
	viaChild  = "child"

	snapshotMagic = "gsb/batch59-go-safety-sys-03/mount_propagation_warden/v1"
	snapshotVer   = 1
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

	mounts     map[string]MountRecord
	children   map[string]map[string]struct{}
	groups     map[string]map[string]struct{}
	rootID     string
	sequence   uint64
	deliveries uint64
}

type peerGroupSnapshot struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

type snapshotBody struct {
	Version    int                 `json:"version"`
	RootID     string              `json:"root_id"`
	Sequence   uint64              `json:"sequence"`
	Deliveries uint64              `json:"deliveries"`
	Mounts     []MountRecord       `json:"mounts"`
	PeerGroups []peerGroupSnapshot `json:"peer_groups"`
}

type snapshotEnvelope struct {
	Magic string          `json:"magic"`
	CRC   uint32          `json:"crc"`
	Body  json.RawMessage `json:"body"`
}

type restoredState struct {
	mounts     map[string]MountRecord
	children   map[string]map[string]struct{}
	groups     map[string]map[string]struct{}
	rootID     string
	sequence   uint64
	deliveries uint64
}

// NewMountPropagationWarden builds an empty warden with the given limits.
func NewMountPropagationWarden(cfg PropagationConfig) *MountPropagationWarden {
	return &MountPropagationWarden{
		cfg:      cfg,
		mounts:   make(map[string]MountRecord),
		children: make(map[string]map[string]struct{}),
		groups:   make(map[string]map[string]struct{}),
	}
}

// Config returns the limits the warden was built with.
func (w *MountPropagationWarden) Config() PropagationConfig {
	return w.cfg
}

// AddMount registers one mount under an existing parent.
func (w *MountPropagationWarden) AddMount(spec MountSpec) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if strings.TrimSpace(spec.ID) == "" {
		return ErrInvalidMount
	}
	if _, exists := w.mounts[spec.ID]; exists {
		return ErrDuplicateMount
	}
	if !validMode(spec.Mode) {
		return ErrInvalidMode
	}

	peerGroup := normalizedPeerGroup(spec.PeerGroup)
	if spec.Mode == ModeShared && peerGroup == "" {
		return ErrInvalidMount
	}
	if (spec.Mode == ModePrivate || spec.Mode == ModeUnbindable) && peerGroup != "" {
		return ErrInvalidMount
	}

	depth := 0
	if spec.ParentID == "" {
		if w.rootID != "" {
			return ErrInvalidMount
		}
	} else {
		parent, exists := w.mounts[spec.ParentID]
		if !exists {
			return ErrMountNotFound
		}
		depth = parent.Depth + 1
	}
	if depth > w.cfg.MaxDepth {
		return ErrMountDepth
	}
	if len(w.mounts) >= w.cfg.MaxMounts {
		return ErrMountLimit
	}

	record := MountRecord{
		ID:        spec.ID,
		ParentID:  spec.ParentID,
		Mode:      spec.Mode,
		PeerGroup: peerGroup,
		Depth:     depth,
	}
	w.mounts[record.ID] = record
	if record.ParentID == "" {
		w.rootID = record.ID
	} else {
		w.addChild(record.ParentID, record.ID)
	}
	if record.PeerGroup != "" {
		w.addGroupMember(record.PeerGroup, record.ID)
	}
	return nil
}

// SetPropagation changes the mode and peer group of one mount.
func (w *MountPropagationWarden) SetPropagation(id, mode, peerGroup string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, exists := w.mounts[id]
	if !exists {
		return ErrMountNotFound
	}
	if !validMode(mode) {
		return ErrInvalidMode
	}

	peerGroup = normalizedPeerGroup(peerGroup)
	if mode == ModeShared && peerGroup == "" {
		return ErrInvalidMount
	}
	if (mode == ModePrivate || mode == ModeUnbindable) && peerGroup != "" {
		return ErrInvalidMount
	}
	if record.Mode == mode && record.PeerGroup == peerGroup {
		return nil
	}

	if record.PeerGroup != "" {
		w.removeGroupMember(record.PeerGroup, id)
	}
	record.Mode = mode
	record.PeerGroup = peerGroup
	w.mounts[id] = record
	if peerGroup != "" {
		w.addGroupMember(peerGroup, id)
	}
	return nil
}

// JoinPeerGroup merges two shared mounts into one peer group.
func (w *MountPropagationWarden) JoinPeerGroup(id, peerID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	target, targetOK := w.mounts[id]
	peer, peerOK := w.mounts[peerID]
	if !targetOK || !peerOK {
		return ErrMountNotFound
	}
	if target.Mode != ModeShared || peer.Mode != ModeShared {
		return ErrNotShared
	}
	if target.PeerGroup == peer.PeerGroup {
		return nil
	}

	sourceGroup := peer.PeerGroup
	targetGroup := target.PeerGroup
	members := w.groups[sourceGroup]
	for memberID := range members {
		record, exists := w.mounts[memberID]
		if !exists {
			continue
		}
		record.PeerGroup = targetGroup
		w.mounts[memberID] = record
		w.addGroupMember(targetGroup, memberID)
	}
	delete(w.groups, sourceGroup)
	return nil
}

// Trigger computes and records the bounded delivery closure of one event.
func (w *MountPropagationWarden) Trigger(id string) ([]PropagationDelivery, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.mounts[id]; !exists {
		return nil, ErrMountNotFound
	}

	deliveries := w.collectDeliveries(id)
	if len(deliveries) > w.cfg.MaxDeliveries {
		return nil, ErrPropagationBudget
	}

	sort.Slice(deliveries, func(i, j int) bool {
		return deliveries[i].MountID < deliveries[j].MountID
	})
	w.sequence++
	w.deliveries += uint64(len(deliveries))
	return deliveries, nil
}

// RemoveMount removes a leaf mount from the tree.
func (w *MountPropagationWarden) RemoveMount(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, exists := w.mounts[id]
	if !exists {
		return ErrMountNotFound
	}
	if len(w.children[id]) > 0 {
		return ErrHasChildren
	}

	if record.PeerGroup != "" {
		w.removeGroupMember(record.PeerGroup, id)
	}
	if record.ParentID != "" {
		delete(w.children[record.ParentID], id)
		if len(w.children[record.ParentID]) == 0 {
			delete(w.children, record.ParentID)
		}
	} else {
		w.rootID = ""
	}
	delete(w.children, id)
	delete(w.mounts, id)
	return nil
}

// Lookup returns one mount record by identifier.
func (w *MountPropagationWarden) Lookup(id string) (MountRecord, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	record, exists := w.mounts[id]
	return record, exists
}

// Mounts returns every mount ordered by identifier.
func (w *MountPropagationWarden) Mounts() []MountRecord {
	w.mu.Lock()
	defer w.mu.Unlock()

	result := make([]MountRecord, 0, len(w.mounts))
	for _, record := range w.mounts {
		result = append(result, record)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].ID < result[j].ID
	})
	return result
}

// Snapshot exports the mount tree, peer groups, sequence and counters.
func (w *MountPropagationWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	body := snapshotBody{
		Version:    snapshotVer,
		RootID:     w.rootID,
		Sequence:   w.sequence,
		Deliveries: w.deliveries,
		Mounts:     make([]MountRecord, 0, len(w.mounts)),
		PeerGroups: make([]peerGroupSnapshot, 0, len(w.groups)),
	}
	for _, record := range w.mounts {
		body.Mounts = append(body.Mounts, record)
	}
	sort.Slice(body.Mounts, func(i, j int) bool {
		return body.Mounts[i].ID < body.Mounts[j].ID
	})
	for name, members := range w.groups {
		group := peerGroupSnapshot{Name: name, Members: make([]string, 0, len(members))}
		for memberID := range members {
			group.Members = append(group.Members, memberID)
		}
		sort.Strings(group.Members)
		body.PeerGroups = append(body.PeerGroups, group)
	}
	sort.Slice(body.PeerGroups, func(i, j int) bool {
		return body.PeerGroups[i].Name < body.PeerGroups[j].Name
	})

	rawBody, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	envelope := snapshotEnvelope{
		Magic: snapshotMagic,
		CRC:   crc32.ChecksumIEEE(rawBody),
		Body:  rawBody,
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole warden state from a snapshot.
func (w *MountPropagationWarden) Restore(data []byte) error {
	candidate, err := w.decodeSnapshot(data)
	if err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.mounts = candidate.mounts
	w.children = candidate.children
	w.groups = candidate.groups
	w.rootID = candidate.rootID
	w.sequence = candidate.sequence
	w.deliveries = candidate.deliveries
	return nil
}

// Stats returns the current warden counters.
func (w *MountPropagationWarden) Stats() PropagationStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := PropagationStats{
		Mounts:     len(w.mounts),
		Events:     w.sequence,
		Deliveries: w.deliveries,
	}
	for _, record := range w.mounts {
		switch record.Mode {
		case ModeShared:
			stats.Shared++
		case ModeSlave:
			stats.Slaves++
		case ModePrivate:
			stats.Private++
		case ModeUnbindable:
			stats.Unbindable++
		}
	}
	return stats
}

func validMode(mode string) bool {
	switch mode {
	case ModePrivate, ModeShared, ModeSlave, ModeUnbindable:
		return true
	default:
		return false
	}
}

func normalizedPeerGroup(peerGroup string) string {
	if strings.TrimSpace(peerGroup) == "" {
		return ""
	}
	return peerGroup
}

func (w *MountPropagationWarden) addChild(parentID, childID string) {
	children := w.children[parentID]
	if children == nil {
		children = make(map[string]struct{})
		w.children[parentID] = children
	}
	children[childID] = struct{}{}
}

func (w *MountPropagationWarden) addGroupMember(group, mountID string) {
	members := w.groups[group]
	if members == nil {
		members = make(map[string]struct{})
		w.groups[group] = members
	}
	members[mountID] = struct{}{}
}

func (w *MountPropagationWarden) removeGroupMember(group, mountID string) {
	members := w.groups[group]
	delete(members, mountID)
	if len(members) == 0 {
		delete(w.groups, group)
	}
}

type pendingDelivery struct {
	id  string
	via string
}

func (w *MountPropagationWarden) collectDeliveries(sourceID string) []PropagationDelivery {
	deliveries := make(map[string]PropagationDelivery)
	queue := []pendingDelivery{{id: sourceID, via: viaSource}}
	queued := map[string]struct{}{sourceID: {}}
	processed := make(map[string]struct{})

	for head := 0; head < len(queue); head++ {
		pending := queue[head]
		if _, seen := processed[pending.id]; seen {
			continue
		}
		record, exists := w.mounts[pending.id]
		if !exists {
			continue
		}
		processed[pending.id] = struct{}{}

		if record.Mode == ModeUnbindable {
			if pending.via == viaSource {
				deliveries[record.ID] = PropagationDelivery{
					MountID: record.ID,
					Depth:   record.Depth,
					Via:     pending.via,
				}
			}
			continue
		}

		deliveries[record.ID] = PropagationDelivery{
			MountID: record.ID,
			Depth:   record.Depth,
			Via:     pending.via,
		}

		switch record.Mode {
		case ModePrivate:
			continue
		case ModeShared:
			for _, memberID := range sortedSet(w.groups[record.PeerGroup]) {
				if _, exists := queued[memberID]; exists {
					continue
				}
				queued[memberID] = struct{}{}
				queue = append(queue, pendingDelivery{id: memberID, via: viaPeer})
			}
		case ModeSlave:
			// A slave follows its peer group when reached by an event, but a
			// trigger on the slave never flows back into the group.
		}

		for _, childID := range sortedSet(w.children[record.ID]) {
			if _, exists := queued[childID]; exists {
				continue
			}
			queued[childID] = struct{}{}
			queue = append(queue, pendingDelivery{id: childID, via: viaChild})
		}
	}

	result := make([]PropagationDelivery, 0, len(deliveries))
	for _, delivery := range deliveries {
		result = append(result, delivery)
	}
	return result
}

func sortedSet(set map[string]struct{}) []string {
	result := make([]string, 0, len(set))
	for item := range set {
		result = append(result, item)
	}
	sort.Strings(result)
	return result
}

func (w *MountPropagationWarden) decodeSnapshot(data []byte) (*restoredState, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || len(envelope.Body) == 0 {
		return nil, ErrBadSnapshot
	}
	if crc32.ChecksumIEEE(envelope.Body) != envelope.CRC {
		return nil, ErrBadSnapshot
	}

	var body snapshotBody
	if err := decodeStrict(envelope.Body, &body); err != nil {
		return nil, ErrBadSnapshot
	}
	if body.Version != snapshotVer {
		return nil, ErrBadSnapshot
	}
	return w.restoredStateFromBody(body)
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("trailing snapshot data")
		}
		return err
	}
	return nil
}

func (w *MountPropagationWarden) restoredStateFromBody(body snapshotBody) (*restoredState, error) {
	mounts := make(map[string]MountRecord, len(body.Mounts))
	roots := make([]string, 0, 1)
	for _, record := range body.Mounts {
		if strings.TrimSpace(record.ID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := mounts[record.ID]; exists {
			return nil, ErrBadSnapshot
		}
		if !validMode(record.Mode) {
			return nil, ErrBadSnapshot
		}
		record.PeerGroup = normalizedPeerGroup(record.PeerGroup)
		if record.Mode == ModeShared && record.PeerGroup == "" {
			return nil, ErrBadSnapshot
		}
		if (record.Mode == ModePrivate || record.Mode == ModeUnbindable) && record.PeerGroup != "" {
			return nil, ErrBadSnapshot
		}
		if record.ParentID == "" {
			roots = append(roots, record.ID)
			if record.Depth != 0 {
				return nil, ErrBadSnapshot
			}
		}
		mounts[record.ID] = record
	}

	if len(roots) > 1 {
		return nil, ErrBadSnapshot
	}
	if len(roots) == 0 {
		if len(mounts) != 0 || body.RootID != "" {
			return nil, ErrBadSnapshot
		}
	} else {
		if body.RootID != roots[0] {
			return nil, ErrBadSnapshot
		}
	}

	if len(mounts) > w.cfg.MaxMounts {
		return nil, ErrBadSnapshot
	}
	for _, record := range mounts {
		if record.Depth > w.cfg.MaxDepth {
			return nil, ErrBadSnapshot
		}
	}

	children := make(map[string]map[string]struct{})
	for _, record := range mounts {
		if record.ParentID != "" {
			if _, exists := mounts[record.ParentID]; !exists {
				return nil, ErrBadSnapshot
			}
			parent := mounts[record.ParentID]
			if record.Depth != parent.Depth+1 {
				return nil, ErrBadSnapshot
			}
			childSet := children[record.ParentID]
			if childSet == nil {
				childSet = make(map[string]struct{})
				children[record.ParentID] = childSet
			}
			childSet[record.ID] = struct{}{}
		}
	}
	for id := range mounts {
		if err := validateParentChain(id, mounts, body.RootID); err != nil {
			return nil, ErrBadSnapshot
		}
	}

	groups := make(map[string]map[string]struct{}, len(body.PeerGroups))
	for _, group := range body.PeerGroups {
		if strings.TrimSpace(group.Name) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := groups[group.Name]; exists {
			return nil, ErrBadSnapshot
		}
		members := make(map[string]struct{}, len(group.Members))
		for _, memberID := range group.Members {
			if _, exists := members[memberID]; exists {
				return nil, ErrBadSnapshot
			}
			record, exists := mounts[memberID]
			if !exists || record.PeerGroup != group.Name {
				return nil, ErrBadSnapshot
			}
			members[memberID] = struct{}{}
		}
		if len(members) == 0 {
			return nil, ErrBadSnapshot
		}
		groups[group.Name] = members
	}
	for _, record := range mounts {
		if record.PeerGroup == "" {
			continue
		}
		members, exists := groups[record.PeerGroup]
		if !exists {
			return nil, ErrBadSnapshot
		}
		if _, exists := members[record.ID]; !exists {
			return nil, ErrBadSnapshot
		}
	}

	return &restoredState{
		mounts:     mounts,
		children:   children,
		groups:     groups,
		rootID:     body.RootID,
		sequence:   body.Sequence,
		deliveries: body.Deliveries,
	}, nil
}

func validateParentChain(id string, mounts map[string]MountRecord, rootID string) error {
	record := mounts[id]
	visited := make(map[string]struct{})
	for record.ParentID != "" {
		if _, exists := visited[record.ID]; exists {
			return ErrBadSnapshot
		}
		visited[record.ID] = struct{}{}
		parent, exists := mounts[record.ParentID]
		if !exists {
			return ErrBadSnapshot
		}
		record = parent
		if len(visited) > len(mounts) {
			return ErrBadSnapshot
		}
	}
	if record.ID != rootID {
		return ErrBadSnapshot
	}
	return nil
}
