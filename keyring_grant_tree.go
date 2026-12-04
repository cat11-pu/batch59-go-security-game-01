package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Permission is one bit of the keyring permission mask.
type Permission uint8

// Permission bits understood by the grant tree.
const (
	PermView Permission = 1 << iota
	PermRead
	PermWrite
	PermSearch
	PermLink
	PermSetAttr
)

// PermAll is the mask granted to every newly created key.
const PermAll = PermView | PermRead | PermWrite | PermSearch | PermLink | PermSetAttr

// Errors reported while building and using the keyring grant tree.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrKeyNotFound      = errors.New("key not found")
	ErrPermissionDenied = errors.New("permission denied")
	ErrKeyBudget        = errors.New("key budget exhausted")
	ErrLinkBudget       = errors.New("keyring link budget exhausted")
	ErrDepthBudget      = errors.New("keyring depth budget exceeded")
	ErrCycle            = errors.New("keyring link would create a cycle")
	ErrLinkNotFound     = errors.New("link not found")
	ErrKeyRevoked       = errors.New("key revoked")
	ErrKeyInvalidated   = errors.New("key invalidated")
	ErrKeyExpired       = errors.New("key expired")
	ErrNotPlainKey      = errors.New("key is not a plain key")
	ErrBadSnapshot      = errors.New("malformed keyring snapshot")
)

// KeyringConfig carries the key count, per-keyring link count and longest
// allowed link path. Non-positive values mean no bound.
type KeyringConfig struct {
	MaxKeys            int
	MaxLinksPerKeyring int
	MaxDepth           int
}

// KeyInfo is the public view of one key or keyring.
type KeyInfo struct {
	KeyID       string
	Kind        string
	Description string
	Permissions Permission
	Keyring     bool
	Revoked     bool
	Invalidated bool
	Expired     bool
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// KeyringStats reports the current graph occupancy and key states.
type KeyringStats struct {
	Keys        int
	Keyrings    int
	Links       int
	Revoked     int
	Invalidated int
	Expired     int
}

type keyNode struct {
	ID          string
	Kind        string
	Description string
	Payload     string
	Permissions Permission
	Keyring     bool
	CreatedAt   time.Time
	ExpiresAt   time.Time
	Revoked     bool
	Invalidated bool
	Expired     bool
}

func (n *keyNode) isExpired(now time.Time) bool {
	if n.Expired {
		return true
	}
	return !n.ExpiresAt.IsZero() && !now.Before(n.ExpiresAt)
}

func (n *keyNode) info(now time.Time) KeyInfo {
	return KeyInfo{
		KeyID:       n.ID,
		Kind:        n.Kind,
		Description: n.Description,
		Permissions: n.Permissions,
		Keyring:     n.Keyring,
		Revoked:     n.Revoked,
		Invalidated: n.Invalidated,
		Expired:     n.isExpired(now),
		CreatedAt:   n.CreatedAt,
		ExpiresAt:   n.ExpiresAt,
	}
}

type snapshotFile struct {
	Format   string         `json:"format"`
	Version  int            `json:"version"`
	Sequence int64          `json:"sequence"`
	Nodes    []snapshotNode `json:"nodes"`
	Links    []snapshotLink `json:"links"`
}

type snapshotNode struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Description string     `json:"description"`
	Payload     string     `json:"payload"`
	Permissions Permission `json:"permissions"`
	Keyring     bool       `json:"keyring"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	Revoked     bool       `json:"revoked"`
	Invalidated bool       `json:"invalidated"`
	Expired     bool       `json:"expired"`
}

type snapshotLink struct {
	Parent string `json:"parent"`
	Child  string `json:"child"`
}

const snapshotFormat = "gsb/batch59-go-safety-sys-01/keyring-grant-tree"
const snapshotVersion = 1

// KeyringGrantTree owns keys, keyrings, permission masks and the link graph.
type KeyringGrantTree struct {
	cfg KeyringConfig
	now time.Time
	mu  sync.Mutex

	sequence int64
	nodes    map[string]*keyNode
	order    []string
	children map[string]map[string]struct{}
	parents  map[string]map[string]struct{}
}

// NewKeyringGrantTree builds an empty grant tree with the given bounds.
func NewKeyringGrantTree(cfg KeyringConfig) *KeyringGrantTree {
	return &KeyringGrantTree{
		cfg:      cfg,
		now:      time.Now(),
		nodes:    make(map[string]*keyNode),
		order:    make([]string, 0),
		children: make(map[string]map[string]struct{}),
		parents:  make(map[string]map[string]struct{}),
	}
}

// Config returns the limits the tree was built with.
func (t *KeyringGrantTree) Config() KeyringConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (t *KeyringGrantTree) SetNow(now time.Time) {
	t.mu.Lock()
	t.now = now
	t.mu.Unlock()
}

func (t *KeyringGrantTree) nowLocked() time.Time {
	if t.now.IsZero() {
		return time.Now()
	}
	return t.now
}

func (t *KeyringGrantTree) allocateID(keyring bool) string {
	t.sequence++
	if keyring {
		return fmt.Sprintf("keyring-%d", t.sequence)
	}
	return fmt.Sprintf("key-%d", t.sequence)
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func nodeStateError(node *keyNode, now time.Time) error {
	switch {
	case node.Revoked:
		return ErrKeyRevoked
	case node.Invalidated:
		return ErrKeyInvalidated
	case node.isExpired(now):
		return ErrKeyExpired
	default:
		return nil
	}
}

func (t *KeyringGrantTree) addEdgeLocked(parentID, childID string) {
	if t.children[parentID] == nil {
		t.children[parentID] = make(map[string]struct{})
	}
	if t.parents[childID] == nil {
		t.parents[childID] = make(map[string]struct{})
	}
	t.children[parentID][childID] = struct{}{}
	t.parents[childID][parentID] = struct{}{}
}

func (t *KeyringGrantTree) removeEdgeLocked(parentID, childID string) {
	delete(t.children[parentID], childID)
	delete(t.parents[childID], parentID)
}

func (t *KeyringGrantTree) createsCycleLocked(parentID, childID string) bool {
	if parentID == childID {
		return true
	}
	visited := make(map[string]struct{})
	stack := []string{childID}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == parentID {
			return true
		}
		if _, seen := visited[current]; seen {
			continue
		}
		visited[current] = struct{}{}
		for next := range t.children[current] {
			if _, seen := visited[next]; !seen {
				stack = append(stack, next)
			}
		}
	}
	return false
}

func (t *KeyringGrantTree) longestPathLocked() int {
	memo := make(map[string]int)
	var visit func(string) int
	visit = func(id string) int {
		if length, ok := memo[id]; ok {
			return length
		}
		longest := 0
		for child := range t.children[id] {
			if candidate := 1 + visit(child); candidate > longest {
				longest = candidate
			}
		}
		memo[id] = longest
		return longest
	}
	longest := 0
	for id := range t.nodes {
		if length := visit(id); length > longest {
			longest = length
		}
	}
	return longest
}

func graphIsAcyclic(nodes map[string]*keyNode, children map[string]map[string]struct{}) bool {
	const (
		unvisited = iota
		visiting
		visited
	)
	state := make(map[string]int, len(nodes))
	var visit func(string) bool
	visit = func(id string) bool {
		switch state[id] {
		case visiting:
			return false
		case visited:
			return true
		}
		state[id] = visiting
		for child := range children[id] {
			if !visit(child) {
				return false
			}
		}
		state[id] = visited
		return true
	}
	for id := range nodes {
		if !visit(id) {
			return false
		}
	}
	return true
}

// CreateKeyring adds one empty keyring.
func (t *KeyringGrantTree) CreateKeyring(description string) (KeyInfo, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !nonBlank(description) {
		return KeyInfo{}, ErrInvalidRequest
	}
	if t.cfg.MaxKeys > 0 && len(t.nodes) >= t.cfg.MaxKeys {
		return KeyInfo{}, ErrKeyBudget
	}

	now := t.nowLocked()
	node := &keyNode{
		ID:          t.allocateID(true),
		Kind:        "keyring",
		Description: description,
		Permissions: PermAll,
		Keyring:     true,
		CreatedAt:   now,
	}
	t.nodes[node.ID] = node
	t.order = append(t.order, node.ID)
	t.children[node.ID] = make(map[string]struct{})
	t.parents[node.ID] = make(map[string]struct{})
	return node.info(now), nil
}

// AddKey adds one plain key with a payload.
func (t *KeyringGrantTree) AddKey(kind, description, payload string) (KeyInfo, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !nonBlank(kind) || !nonBlank(description) {
		return KeyInfo{}, ErrInvalidRequest
	}
	if t.cfg.MaxKeys > 0 && len(t.nodes) >= t.cfg.MaxKeys {
		return KeyInfo{}, ErrKeyBudget
	}

	now := t.nowLocked()
	node := &keyNode{
		ID:          t.allocateID(false),
		Kind:        kind,
		Description: description,
		Payload:     payload,
		Permissions: PermAll,
		Keyring:     false,
		CreatedAt:   now,
	}
	t.nodes[node.ID] = node
	t.order = append(t.order, node.ID)
	t.children[node.ID] = make(map[string]struct{})
	t.parents[node.ID] = make(map[string]struct{})
	return node.info(now), nil
}

// SetPermissions replaces the permission mask of one key.
func (t *KeyringGrantTree) SetPermissions(keyID string, permissions Permission) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	if node.Revoked {
		return ErrKeyRevoked
	}
	if node.Invalidated {
		return ErrKeyInvalidated
	}
	node.Permissions = permissions
	return nil
}

// SetExpiry sets the absolute expiry of one plain key.
func (t *KeyringGrantTree) SetExpiry(keyID string, expiresAt time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	if node.Keyring {
		return ErrNotPlainKey
	}
	node.ExpiresAt = expiresAt
	node.Expired = false
	return nil
}

// Link adds one child key or keyring under a keyring.
func (t *KeyringGrantTree) Link(keyringID, keyID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	parent, ok := t.nodes[keyringID]
	if !ok {
		return ErrKeyNotFound
	}
	child, ok := t.nodes[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	if !parent.Keyring {
		return ErrInvalidRequest
	}
	if parent.Permissions&(PermWrite|PermLink) != (PermWrite | PermLink) {
		return ErrPermissionDenied
	}
	now := t.nowLocked()
	if err := nodeStateError(parent, now); err != nil {
		return err
	}
	if err := nodeStateError(child, now); err != nil {
		return err
	}

	if _, exists := t.children[parent.ID][child.ID]; exists {
		return nil
	}
	if t.cfg.MaxLinksPerKeyring > 0 && len(t.children[parent.ID]) >= t.cfg.MaxLinksPerKeyring {
		return ErrLinkBudget
	}
	if t.createsCycleLocked(parent.ID, child.ID) {
		return ErrCycle
	}

	t.addEdgeLocked(parent.ID, child.ID)
	if t.cfg.MaxDepth > 0 && t.longestPathLocked() > t.cfg.MaxDepth {
		t.removeEdgeLocked(parent.ID, child.ID)
		return ErrDepthBudget
	}
	return nil
}

// Unlink removes one child from a keyring.
func (t *KeyringGrantTree) Unlink(keyringID, keyID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	parent, ok := t.nodes[keyringID]
	if !ok {
		return ErrKeyNotFound
	}
	child, ok := t.nodes[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	now := t.nowLocked()
	if err := nodeStateError(parent, now); err != nil {
		return err
	}
	if err := nodeStateError(child, now); err != nil {
		return err
	}
	if _, exists := t.children[parent.ID][child.ID]; !exists {
		return ErrLinkNotFound
	}
	t.removeEdgeLocked(parent.ID, child.ID)
	return nil
}

// Describe returns a copy of one key view.
func (t *KeyringGrantTree) Describe(keyID string) (KeyInfo, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[keyID]
	if !ok {
		return KeyInfo{}, false
	}
	return node.info(t.nowLocked()), true
}

// Read returns the payload of one plain key when its state and permissions
// allow reading.
func (t *KeyringGrantTree) Read(keyID string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[keyID]
	if !ok {
		return "", ErrKeyNotFound
	}
	if node.Keyring {
		return "", ErrNotPlainKey
	}
	if err := nodeStateError(node, t.nowLocked()); err != nil {
		return "", err
	}
	if node.Permissions&PermRead == 0 {
		return "", ErrPermissionDenied
	}
	return node.Payload, nil
}

// Resolve searches the direct children of a keyring by description.
func (t *KeyringGrantTree) Resolve(keyringID, description string) (KeyInfo, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !nonBlank(description) {
		return KeyInfo{}, ErrInvalidRequest
	}
	parent, ok := t.nodes[keyringID]
	if !ok {
		return KeyInfo{}, ErrKeyNotFound
	}
	if !parent.Keyring {
		return KeyInfo{}, ErrInvalidRequest
	}
	now := t.nowLocked()
	if err := nodeStateError(parent, now); err != nil {
		return KeyInfo{}, err
	}
	if parent.Permissions&PermSearch == 0 {
		return KeyInfo{}, ErrPermissionDenied
	}

	for _, childID := range t.order {
		child := t.nodes[childID]
		if _, linked := t.children[parent.ID][childID]; !linked {
			continue
		}
		if child.Description != description {
			continue
		}
		if err := nodeStateError(child, now); err != nil {
			continue
		}
		return child.info(now), nil
	}
	return KeyInfo{}, ErrKeyNotFound
}

// Revoke marks one key and every key linked beneath it as revoked.
func (t *KeyringGrantTree) Revoke(keyID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	target, ok := t.nodes[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	if target.Invalidated {
		return ErrKeyInvalidated
	}
	if target.Revoked {
		return ErrKeyRevoked
	}

	visited := make(map[string]struct{})
	stack := []string{keyID}
	for len(stack) > 0 {
		currentID := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, seen := visited[currentID]; seen {
			continue
		}
		visited[currentID] = struct{}{}
		current := t.nodes[currentID]
		current.Revoked = true
		for childID := range t.children[currentID] {
			if _, seen := visited[childID]; !seen {
				stack = append(stack, childID)
			}
		}
	}
	return nil
}

// Invalidate marks one key as invalidated and removes it from the link graph.
func (t *KeyringGrantTree) Invalidate(keyID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	if node.Invalidated {
		return ErrKeyInvalidated
	}
	node.Invalidated = true

	for parentID := range t.parents[keyID] {
		t.removeEdgeLocked(parentID, keyID)
	}
	if node.Keyring {
		for childID := range t.children[keyID] {
			t.removeEdgeLocked(keyID, childID)
		}
	}
	return nil
}

// SweepExpired marks plain keys whose absolute expiry has passed.
func (t *KeyringGrantTree) SweepExpired() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.nowLocked()
	expiredCount := 0
	for _, id := range t.order {
		node := t.nodes[id]
		if node.Keyring || node.Expired || node.ExpiresAt.IsZero() {
			continue
		}
		if !now.Before(node.ExpiresAt) {
			node.Expired = true
			expiredCount++
		}
	}
	return expiredCount
}

// Stats reports keys, keyrings, links and key states.
func (t *KeyringGrantTree) Stats() KeyringStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.nowLocked()
	stats := KeyringStats{Keys: len(t.nodes)}
	for _, node := range t.nodes {
		if node.Keyring {
			stats.Keyrings++
		}
		if node.Revoked {
			stats.Revoked++
		}
		if node.Invalidated {
			stats.Invalidated++
		}
		if node.isExpired(now) {
			stats.Expired++
		}
	}
	for _, children := range t.children {
		stats.Links += len(children)
	}
	return stats
}

// Snapshot exports keys, payloads, masks, states and links.
func (t *KeyringGrantTree) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	file := snapshotFile{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Sequence: t.sequence,
		Nodes:    make([]snapshotNode, 0, len(t.order)),
		Links:    make([]snapshotLink, 0),
	}
	for _, id := range t.order {
		node := t.nodes[id]
		file.Nodes = append(file.Nodes, snapshotNode{
			ID:          node.ID,
			Kind:        node.Kind,
			Description: node.Description,
			Payload:     node.Payload,
			Permissions: node.Permissions,
			Keyring:     node.Keyring,
			CreatedAt:   node.CreatedAt,
			ExpiresAt:   node.ExpiresAt,
			Revoked:     node.Revoked,
			Invalidated: node.Invalidated,
			Expired:     node.Expired,
		})
	}
	parentIDs := make([]string, 0, len(t.children))
	for parentID := range t.children {
		parentIDs = append(parentIDs, parentID)
	}
	sort.Strings(parentIDs)
	for _, parentID := range parentIDs {
		childIDs := make([]string, 0, len(t.children[parentID]))
		for childID := range t.children[parentID] {
			childIDs = append(childIDs, childID)
		}
		sort.Strings(childIDs)
		for _, childID := range childIDs {
			file.Links = append(file.Links, snapshotLink{Parent: parentID, Child: childID})
		}
	}
	return json.Marshal(file)
}

// Restore replaces the whole grant tree state from a snapshot.
func (t *KeyringGrantTree) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(data) == 0 || len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Format != snapshotFormat || file.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	nodes := make(map[string]*keyNode, len(file.Nodes))
	order := make([]string, 0, len(file.Nodes))
	for _, record := range file.Nodes {
		if !nonBlank(record.ID) || !nonBlank(record.Description) {
			return ErrBadSnapshot
		}
		if _, exists := nodes[record.ID]; exists {
			return ErrBadSnapshot
		}
		if record.Keyring {
			if record.Kind != "keyring" {
				return ErrBadSnapshot
			}
		} else if !nonBlank(record.Kind) {
			return ErrBadSnapshot
		}
		if record.CreatedAt.IsZero() {
			return ErrBadSnapshot
		}
		node := &keyNode{
			ID:          record.ID,
			Kind:        record.Kind,
			Description: record.Description,
			Payload:     record.Payload,
			Permissions: record.Permissions,
			Keyring:     record.Keyring,
			CreatedAt:   record.CreatedAt,
			ExpiresAt:   record.ExpiresAt,
			Revoked:     record.Revoked,
			Invalidated: record.Invalidated,
			Expired:     record.Expired,
		}
		nodes[node.ID] = node
		order = append(order, node.ID)
	}

	children := make(map[string]map[string]struct{}, len(nodes))
	parents := make(map[string]map[string]struct{}, len(nodes))
	for id := range nodes {
		children[id] = make(map[string]struct{})
		parents[id] = make(map[string]struct{})
	}
	for _, link := range file.Links {
		if !nonBlank(link.Parent) || !nonBlank(link.Child) {
			return ErrBadSnapshot
		}
		parent, ok := nodes[link.Parent]
		if !ok || !parent.Keyring {
			return ErrBadSnapshot
		}
		if _, ok := nodes[link.Child]; !ok || link.Parent == link.Child {
			return ErrBadSnapshot
		}
		children[link.Parent][link.Child] = struct{}{}
		parents[link.Child][link.Parent] = struct{}{}
	}
	if !graphIsAcyclic(nodes, children) {
		return ErrBadSnapshot
	}

	t.nodes = nodes
	t.order = order
	t.children = children
	t.parents = parents
	t.sequence = file.Sequence
	if t.sequence < int64(len(order)) {
		t.sequence = int64(len(order))
	}
	return nil
}
