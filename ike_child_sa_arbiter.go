package task

import (
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering peers and admitting child security
// associations.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrPeerExists      = errors.New("peer already registered")
	ErrUnknownPeer     = errors.New("unknown peer")
	ErrSpiInUse        = errors.New("security parameter index already in use")
	ErrSPIOutOfRange   = errors.New("security parameter index outside the configured range")
	ErrSPIExhausted    = errors.New("security parameter index range exhausted")
	ErrChildExists     = errors.New("child association already exists")
	ErrChildNotFound   = errors.New("child association not found")
	ErrChildBudget     = errors.New("child association budget exhausted")
	ErrProposalBudget  = errors.New("proposal budget exhausted")
	ErrNoProposal      = errors.New("no mutually supported proposal")
	ErrSelectorInvalid = errors.New("invalid traffic selector")
	ErrSelectorWiden   = errors.New("traffic selector widens the replaced child association")
	ErrMessageStale    = errors.New("message identifier is below the peer watermark")
	ErrMessageConflict = errors.New("message identifier was used with a different payload")
	ErrRekeyInFlight   = errors.New("child association is already draining after a rekey")
	ErrBadSnapshot     = errors.New("malformed child association snapshot")
)

// IkeConfig carries algorithm sets, the SPI range and child association bounds.
type IkeConfig struct {
	MaxChildrenPerSA  int
	MaxProposals      int
	SPIRangeMin       uint64
	SPIRangeMax       uint64
	ChildLifetime     time.Duration
	DrainWindow       time.Duration
	AllowedEncryption []string
	AllowedIntegrity  []string
}

// Proposal is one encryption and integrity proposal with a requested lifetime.
type Proposal struct {
	Encryption string
	Integrity  string
	Lifetime   time.Duration
}

// ChildRequest asks to create or rekey one child association.
type ChildRequest struct {
	ChildID    string
	PeerID     string
	MessageID  uint64
	Proposals  []Proposal
	LocalTS    []string
	RemoteTS   []string
	InboundSPI uint64
}

// ChildRecord is the observable state of one child association.
type ChildRecord struct {
	ChildID     string
	PeerID      string
	InboundSPI  uint64
	OutboundSPI uint64
	Proposal    Proposal
	LocalTS     []string
	RemoteTS    []string
	State       string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	DrainUntil  time.Time
}

// ChildResult reports the child association and whether a message replay
// returned the earlier outcome.
type ChildResult struct {
	Child    ChildRecord
	Replayed bool
}

// IkeStats reports peer, child and message counters.
type IkeStats struct {
	Peers         int
	Children      int
	Created       int
	Rekeys        int
	Expired       int
	StaleMessages int
}

const (
	stateActive   = "active"
	stateDraining = "draining"

	opCreate = "create"
	opRekey  = "rekey"
	opDelete = "delete"

	snapshotMagic   = "gsb/batch59-go-safety-net-04/ike-child-sa-arbiter"
	snapshotVersion = 1
)

// peerState holds one registered IKE SA peer and its monotonic message
// watermark together with the outcome of the message that set it.
type peerState struct {
	id          string
	outboundSPI uint64
	watermark   uint64
	last        *messageOutcome
}

// messageOutcome is the idempotency record for the operation that advanced
// the peer watermark to its current value.
type messageOutcome struct {
	messageID   uint64
	operation   string
	fingerprint string
	result      ChildResult
	hasResult   bool
}

// childState is the internal record of one live child association.
type childState struct {
	record ChildRecord
}

// IkeChildSaArbiter owns peers, message watermarks and child associations.
type IkeChildSaArbiter struct {
	cfg      IkeConfig
	now      time.Time
	mu       sync.Mutex
	peers    map[string]*peerState
	children map[string]*childState
	spiUsed  map[uint64]string
	created  int
	rekeys   int
	expired  int
	stale    int
}

// NewIkeChildSaArbiter builds an empty arbiter with the given bounds.
func NewIkeChildSaArbiter(cfg IkeConfig) *IkeChildSaArbiter {
	return &IkeChildSaArbiter{
		cfg:      cfg,
		peers:    make(map[string]*peerState),
		children: make(map[string]*childState),
		spiUsed:  make(map[uint64]string),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *IkeChildSaArbiter) Config() IkeConfig {
	return a.cfg
}

// SetNow moves the module clock used for lifetimes and drain windows.
func (a *IkeChildSaArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

func (a *IkeChildSaArbiter) clockLocked() time.Time {
	if !a.now.IsZero() {
		return a.now
	}
	return time.Now()
}

func cloneStrings(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneRecord(rec ChildRecord) ChildRecord {
	rec.LocalTS = cloneStrings(rec.LocalTS)
	rec.RemoteTS = cloneStrings(rec.RemoteTS)
	return rec
}

// parseSelectors validates the prefix list, canonicalises each CIDR and drops
// duplicates while preserving request order.
func parseSelectors(raw []string) ([]string, []*net.IPNet, error) {
	if len(raw) == 0 {
		return nil, nil, ErrSelectorInvalid
	}
	normalized := make([]string, 0, len(raw))
	nets := make([]*net.IPNet, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		if strings.TrimSpace(item) == "" {
			return nil, nil, ErrSelectorInvalid
		}
		_, ipnet, err := net.ParseCIDR(item)
		if err != nil || ipnet == nil {
			return nil, nil, ErrSelectorInvalid
		}
		canonical := ipnet.String()
		if _, duplicate := seen[canonical]; duplicate {
			continue
		}
		seen[canonical] = struct{}{}
		normalized = append(normalized, canonical)
		nets = append(nets, ipnet)
	}
	if len(normalized) == 0 {
		return nil, nil, ErrSelectorInvalid
	}
	return normalized, nets, nil
}

// prefixContained reports whether newNet is a strict-or-equal subset of
// oldNet. The prefix-length check prevents a shorter prefix whose network
// address happens to fall inside the longer prefix from being accepted.
func prefixContained(oldNet, newNet *net.IPNet) bool {
	oldOnes, oldBits := oldNet.Mask.Size()
	newOnes, newBits := newNet.Mask.Size()
	if oldBits != newBits || newOnes < oldOnes {
		return false
	}
	return oldNet.Contains(newNet.IP)
}

// selectorsContained requires every new selector to be fully covered by at
// least one selector of the replaced association.
func selectorsContained(oldTS []string, newNets []*net.IPNet) bool {
	oldNets := make([]*net.IPNet, 0, len(oldTS))
	for _, ts := range oldTS {
		_, ipnet, err := net.ParseCIDR(ts)
		if err != nil || ipnet == nil {
			return false
		}
		oldNets = append(oldNets, ipnet)
	}
	for _, wanted := range newNets {
		covered := false
		for _, old := range oldNets {
			if prefixContained(old, wanted) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

func containsString(list []string, wanted string) bool {
	for _, item := range list {
		if item == wanted {
			return true
		}
	}
	return false
}

// selectProposal walks proposals in request order and picks the first one the
// arbiter supports on both algorithms. A non-positive requested lifetime is
// unusable; the effective lifetime is the request value clamped to the cap.
func selectProposal(req ChildRequest, cfg IkeConfig) (Proposal, error) {
	for _, candidate := range req.Proposals {
		if candidate.Lifetime <= 0 {
			continue
		}
		if !containsString(cfg.AllowedEncryption, candidate.Encryption) {
			continue
		}
		if !containsString(cfg.AllowedIntegrity, candidate.Integrity) {
			continue
		}
		effective := candidate.Lifetime
		if cfg.ChildLifetime > 0 && effective > cfg.ChildLifetime {
			effective = cfg.ChildLifetime
		}
		if effective <= 0 {
			continue
		}
		selected := candidate
		selected.Lifetime = effective
		return selected, nil
	}
	return Proposal{}, ErrNoProposal
}

type validatedRequest struct {
	childID    string
	peerID     string
	proposal   Proposal
	localTS    []string
	remoteTS   []string
	localNets  []*net.IPNet
	remoteNets []*net.IPNet
}

func validateChildRequest(req ChildRequest, cfg IkeConfig) (*validatedRequest, error) {
	if req.ChildID == "" || req.PeerID == "" {
		return nil, ErrInvalidRequest
	}
	if len(req.Proposals) > cfg.MaxProposals {
		return nil, ErrProposalBudget
	}
	localTS, localNets, err := parseSelectors(req.LocalTS)
	if err != nil {
		return nil, err
	}
	remoteTS, remoteNets, err := parseSelectors(req.RemoteTS)
	if err != nil {
		return nil, err
	}
	proposal, err := selectProposal(req, cfg)
	if err != nil {
		return nil, err
	}
	return &validatedRequest{
		childID:    req.ChildID,
		peerID:     req.PeerID,
		proposal:   proposal,
		localTS:    localTS,
		remoteTS:   remoteTS,
		localNets:  localNets,
		remoteNets: remoteNets,
	}, nil
}

// requestFingerprint canonically identifies the exact payload of an
// operation so that equal message numbers with identical content replay the
// original outcome while different content conflicts.
func requestFingerprint(operation, target string, req ChildRequest) string {
	payload, _ := json.Marshal(req)
	return operation + "|" + target + "|" + string(payload)
}

func deleteFingerprint(childID string) string {
	return opDelete + "|" + childID
}

type gateDecision int

const (
	gateProceed gateDecision = iota
	gateReplay
	gateConflict
	gateStale
)

// gateLocked applies the per-peer monotonic message watermark. The caller
// holds a.mu.
func (a *IkeChildSaArbiter) gateLocked(peer *peerState, messageID uint64, fingerprint string) (gateDecision, *messageOutcome) {
	if peer.last != nil && messageID == peer.watermark {
		if peer.last.fingerprint == fingerprint {
			return gateReplay, peer.last
		}
		return gateConflict, nil
	}
	if messageID < peer.watermark {
		return gateStale, nil
	}
	return gateProceed, nil
}

func replayOutcome(outcome *messageOutcome) ChildResult {
	result := outcome.result
	result.Replayed = true
	result.Child = cloneRecord(outcome.result.Child)
	return result
}

func (a *IkeChildSaArbiter) peerChildCountLocked(peerID string) int {
	count := 0
	for _, child := range a.children {
		if child.record.PeerID == peerID {
			count++
		}
	}
	return count
}

// allocateInboundLocked resolves the inbound SPI: an explicit request must
// lie inside the configured range and be free; otherwise the smallest free
// value in the range is handed out. The caller holds a.mu.
func (a *IkeChildSaArbiter) allocateInboundLocked(explicit uint64) (uint64, error) {
	lo, hi := a.cfg.SPIRangeMin, a.cfg.SPIRangeMax
	if lo > hi {
		return 0, ErrSPIExhausted
	}
	if explicit != 0 {
		if explicit < lo || explicit > hi {
			return 0, ErrSPIOutOfRange
		}
		if _, used := a.spiUsed[explicit]; used {
			return 0, ErrSpiInUse
		}
		return explicit, nil
	}
	for spi := lo; ; spi++ {
		if _, used := a.spiUsed[spi]; !used {
			return spi, nil
		}
		if spi == hi {
			return 0, ErrSPIExhausted
		}
	}
}

// allocateOutboundLocked picks the smallest free range value other than the
// just-resolved inbound SPI. The caller holds a.mu.
func (a *IkeChildSaArbiter) allocateOutboundLocked(skip uint64) (uint64, error) {
	lo, hi := a.cfg.SPIRangeMin, a.cfg.SPIRangeMax
	if lo > hi {
		return 0, ErrSPIExhausted
	}
	for spi := lo; ; spi++ {
		if spi != skip {
			if _, used := a.spiUsed[spi]; !used {
				return spi, nil
			}
		}
		if spi == hi {
			return 0, ErrSPIExhausted
		}
	}
}

func (a *IkeChildSaArbiter) allocateSPIsLocked(explicitInbound uint64) (uint64, uint64, error) {
	inbound, err := a.allocateInboundLocked(explicitInbound)
	if err != nil {
		return 0, 0, err
	}
	outbound, err := a.allocateOutboundLocked(inbound)
	if err != nil {
		return 0, 0, err
	}
	return inbound, outbound, nil
}

func (a *IkeChildSaArbiter) removeChildLocked(childID string) {
	child, ok := a.children[childID]
	if !ok {
		return
	}
	record := child.record
	delete(a.children, childID)
	delete(a.spiUsed, record.InboundSPI)
	delete(a.spiUsed, record.OutboundSPI)
}

func sortedChildIDs(children map[string]*childState) []string {
	ids := make([]string, 0, len(children))
	for id := range children {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// RegisterIkeSa records one peer and its outbound SPI.
func (a *IkeChildSaArbiter) RegisterIkeSa(peerID string, outboundSPI uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if peerID == "" || outboundSPI == 0 {
		return ErrInvalidRequest
	}
	if _, exists := a.peers[peerID]; exists {
		return ErrPeerExists
	}
	if _, used := a.spiUsed[outboundSPI]; used {
		return ErrSpiInUse
	}
	a.peers[peerID] = &peerState{id: peerID, outboundSPI: outboundSPI}
	a.spiUsed[outboundSPI] = "peer:" + peerID
	return nil
}

// CreateChild admits one child association under a registered peer.
func (a *IkeChildSaArbiter) CreateChild(req ChildRequest) (ChildResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	valid, err := validateChildRequest(req, a.cfg)
	if err != nil {
		return ChildResult{}, err
	}
	peer := a.peers[valid.peerID]
	if peer == nil {
		return ChildResult{}, ErrUnknownPeer
	}

	fingerprint := requestFingerprint(opCreate, "", req)
	decision, outcome := a.gateLocked(peer, req.MessageID, fingerprint)
	switch decision {
	case gateReplay:
		return replayOutcome(outcome), nil
	case gateConflict:
		return ChildResult{}, ErrMessageConflict
	case gateStale:
		a.stale++
		return ChildResult{}, ErrMessageStale
	}

	if _, exists := a.children[valid.childID]; exists {
		return ChildResult{}, ErrChildExists
	}
	if a.cfg.MaxChildrenPerSA > 0 && a.peerChildCountLocked(peer.id) >= a.cfg.MaxChildrenPerSA {
		return ChildResult{}, ErrChildBudget
	}
	inbound, outbound, err := a.allocateSPIsLocked(req.InboundSPI)
	if err != nil {
		return ChildResult{}, err
	}

	now := a.clockLocked()
	record := ChildRecord{
		ChildID:     valid.childID,
		PeerID:      peer.id,
		InboundSPI:  inbound,
		OutboundSPI: outbound,
		Proposal:    valid.proposal,
		LocalTS:     cloneStrings(valid.localTS),
		RemoteTS:    cloneStrings(valid.remoteTS),
		State:       stateActive,
		CreatedAt:   now,
		ExpiresAt:   now.Add(valid.proposal.Lifetime),
	}

	a.children[record.ChildID] = &childState{record: record}
	a.spiUsed[inbound] = "child:" + record.ChildID + ":in"
	a.spiUsed[outbound] = "child:" + record.ChildID + ":out"
	a.created++

	result := ChildResult{Child: cloneRecord(record), Replayed: false}
	peer.watermark = req.MessageID
	peer.last = &messageOutcome{
		messageID:   req.MessageID,
		operation:   opCreate,
		fingerprint: fingerprint,
		result:      ChildResult{Child: cloneRecord(record)},
		hasResult:   true,
	}
	return result, nil
}

// RekeyChild replaces one active child association with a narrower one.
func (a *IkeChildSaArbiter) RekeyChild(childID string, req ChildRequest) (ChildResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	valid, err := validateChildRequest(req, a.cfg)
	if err != nil {
		return ChildResult{}, err
	}
	old, ok := a.children[childID]
	if !ok {
		return ChildResult{}, ErrChildNotFound
	}
	peer := a.peers[old.record.PeerID]
	if peer == nil {
		return ChildResult{}, ErrUnknownPeer
	}

	fingerprint := requestFingerprint(opRekey, childID, req)
	decision, outcome := a.gateLocked(peer, req.MessageID, fingerprint)
	switch decision {
	case gateReplay:
		return replayOutcome(outcome), nil
	case gateConflict:
		return ChildResult{}, ErrMessageConflict
	case gateStale:
		a.stale++
		return ChildResult{}, ErrMessageStale
	}

	if old.record.State != stateActive {
		return ChildResult{}, ErrRekeyInFlight
	}
	if !selectorsContained(old.record.LocalTS, valid.localNets) ||
		!selectorsContained(old.record.RemoteTS, valid.remoteNets) {
		return ChildResult{}, ErrSelectorWiden
	}
	if _, exists := a.children[valid.childID]; exists {
		return ChildResult{}, ErrChildExists
	}
	if a.cfg.MaxChildrenPerSA > 0 && a.peerChildCountLocked(peer.id) >= a.cfg.MaxChildrenPerSA {
		return ChildResult{}, ErrChildBudget
	}
	inbound, outbound, err := a.allocateSPIsLocked(req.InboundSPI)
	if err != nil {
		return ChildResult{}, err
	}

	now := a.clockLocked()
	newRecord := ChildRecord{
		ChildID:     valid.childID,
		PeerID:      peer.id,
		InboundSPI:  inbound,
		OutboundSPI: outbound,
		Proposal:    valid.proposal,
		LocalTS:     cloneStrings(valid.localTS),
		RemoteTS:    cloneStrings(valid.remoteTS),
		State:       stateActive,
		CreatedAt:   now,
		ExpiresAt:   now.Add(valid.proposal.Lifetime),
	}

	oldRecord := old.record
	oldRecord.State = stateDraining
	oldRecord.DrainUntil = now.Add(a.cfg.DrainWindow)
	old.record = oldRecord

	a.children[newRecord.ChildID] = &childState{record: newRecord}
	a.spiUsed[inbound] = "child:" + newRecord.ChildID + ":in"
	a.spiUsed[outbound] = "child:" + newRecord.ChildID + ":out"
	a.rekeys++

	result := ChildResult{Child: cloneRecord(newRecord), Replayed: false}
	peer.watermark = req.MessageID
	peer.last = &messageOutcome{
		messageID:   req.MessageID,
		operation:   opRekey,
		fingerprint: fingerprint,
		result:      ChildResult{Child: cloneRecord(newRecord)},
		hasResult:   true,
	}
	return result, nil
}

// DeleteChild removes one child association and frees its SPIs.
func (a *IkeChildSaArbiter) DeleteChild(childID string, messageID uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	child, ok := a.children[childID]
	if !ok {
		return ErrChildNotFound
	}
	peer := a.peers[child.record.PeerID]
	if peer == nil {
		return ErrUnknownPeer
	}

	fingerprint := deleteFingerprint(childID)
	decision, _ := a.gateLocked(peer, messageID, fingerprint)
	switch decision {
	case gateReplay:
		return nil
	case gateConflict:
		return ErrMessageConflict
	case gateStale:
		a.stale++
		return ErrMessageStale
	}

	a.removeChildLocked(childID)
	peer.watermark = messageID
	peer.last = &messageOutcome{
		messageID:   messageID,
		operation:   opDelete,
		fingerprint: fingerprint,
		hasResult:   false,
	}
	return nil
}

// Child returns one child association copy.
func (a *IkeChildSaArbiter) Child(childID string) (ChildRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	child, ok := a.children[childID]
	if !ok {
		return ChildRecord{}, false
	}
	return cloneRecord(child.record), true
}

// PeerChildren returns the child associations of one peer ordered by child
// identifier.
func (a *IkeChildSaArbiter) PeerChildren(peerID string) []ChildRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	records := make([]ChildRecord, 0)
	for _, child := range a.children {
		if child.record.PeerID == peerID {
			records = append(records, cloneRecord(child.record))
		}
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].ChildID < records[j].ChildID
	})
	return records
}

// ExpireDue moves expired children to draining and removes drained ones.
func (a *IkeChildSaArbiter) ExpireDue() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.clockLocked()
	affected := 0
	ids := sortedChildIDs(a.children)

	// Phase one: active associations past their lifetime enter the drain
	// window and accumulate one Expired transition each.
	for _, id := range ids {
		child := a.children[id]
		record := child.record
		if record.State == stateActive && !record.ExpiresAt.IsZero() && !now.Before(record.ExpiresAt) {
			record.State = stateDraining
			record.DrainUntil = now.Add(a.cfg.DrainWindow)
			child.record = record
			a.expired++
			affected++
		}
	}

	// Phase two: draining associations whose window elapsed are removed and
	// their SPIs freed; this is the second Expired transition per lifecycle.
	for _, id := range ids {
		child := a.children[id]
		if child == nil {
			continue
		}
		record := child.record
		if record.State == stateDraining && !record.DrainUntil.IsZero() && !now.Before(record.DrainUntil) {
			a.removeChildLocked(id)
			a.expired++
			affected++
		}
	}
	return affected
}

// Stats returns peer, child and message counters.
func (a *IkeChildSaArbiter) Stats() IkeStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return IkeStats{
		Peers:         len(a.peers),
		Children:      len(a.children),
		Created:       a.created,
		Rekeys:        a.rekeys,
		Expired:       a.expired,
		StaleMessages: a.stale,
	}
}

// snapshotDocument is the versioned, deterministic on-disk representation.
type snapshotDocument struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Stats    IkeStats        `json:"stats"`
	Peers    []peerSnapshot  `json:"peers"`
	Children []childSnapshot `json:"children"`
	SPIUsed  []spiSnapshot   `json:"spi_used"`
}

type peerSnapshot struct {
	ID          string           `json:"id"`
	OutboundSPI uint64           `json:"outbound_spi"`
	Watermark   uint64           `json:"watermark"`
	Last        *messageSnapshot `json:"last,omitempty"`
}

type messageSnapshot struct {
	MessageID   uint64      `json:"message_id"`
	Operation   string      `json:"operation"`
	Fingerprint string      `json:"fingerprint"`
	HasResult   bool        `json:"has_result"`
	Result      ChildRecord `json:"result"`
}

type childSnapshot struct {
	Record ChildRecord `json:"record"`
}

type spiSnapshot struct {
	SPI   uint64 `json:"spi"`
	Owner string `json:"owner"`
}

// Snapshot exports peers, watermarks, the last operation, child state and
// SPI occupancy. The scene clock is intentionally not serialised.
func (a *IkeChildSaArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc := snapshotDocument{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Stats: IkeStats{
			Peers:         len(a.peers),
			Children:      len(a.children),
			Created:       a.created,
			Rekeys:        a.rekeys,
			Expired:       a.expired,
			StaleMessages: a.stale,
		},
		Peers:    make([]peerSnapshot, 0, len(a.peers)),
		Children: make([]childSnapshot, 0, len(a.children)),
		SPIUsed:  make([]spiSnapshot, 0, len(a.spiUsed)),
	}

	for _, id := range sortedPeerIDs(a.peers) {
		peer := a.peers[id]
		entry := peerSnapshot{
			ID:          peer.id,
			OutboundSPI: peer.outboundSPI,
			Watermark:   peer.watermark,
		}
		if peer.last != nil {
			entry.Last = &messageSnapshot{
				MessageID:   peer.last.messageID,
				Operation:   peer.last.operation,
				Fingerprint: peer.last.fingerprint,
				HasResult:   peer.last.hasResult,
				Result:      cloneRecord(peer.last.result.Child),
			}
		}
		doc.Peers = append(doc.Peers, entry)
	}

	for _, id := range sortedChildIDs(a.children) {
		doc.Children = append(doc.Children, childSnapshot{Record: cloneRecord(a.children[id].record)})
	}

	for spi, owner := range a.spiUsed {
		doc.SPIUsed = append(doc.SPIUsed, spiSnapshot{SPI: spi, Owner: owner})
	}
	sort.Slice(doc.SPIUsed, func(i, j int) bool {
		return doc.SPIUsed[i].SPI < doc.SPIUsed[j].SPI
	})

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

func sortedPeerIDs(peers map[string]*peerState) []string {
	ids := make([]string, 0, len(peers))
	for id := range peers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Restore replaces the whole arbiter state from a snapshot. Every byte is
// validated before the live state is touched, so a corrupt payload leaves
// the current arbiter unchanged. The configured bounds and the scene clock
// are retained.
func (a *IkeChildSaArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	peers := make(map[string]*peerState, len(doc.Peers))
	for _, entry := range doc.Peers {
		if entry.ID == "" || entry.OutboundSPI == 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := peers[entry.ID]; duplicate {
			return ErrBadSnapshot
		}
		peer := &peerState{
			id:          entry.ID,
			outboundSPI: entry.OutboundSPI,
			watermark:   entry.Watermark,
		}
		if entry.Last != nil {
			last := entry.Last
			if last.Operation == "" || last.Fingerprint == "" {
				return ErrBadSnapshot
			}
			peer.last = &messageOutcome{
				messageID:   last.MessageID,
				operation:   last.Operation,
				fingerprint: last.Fingerprint,
				hasResult:   last.HasResult,
				result:      ChildResult{Child: cloneRecord(last.Result)},
			}
		}
		peers[entry.ID] = peer
	}

	children := make(map[string]*childState, len(doc.Children))
	for _, entry := range doc.Children {
		record := cloneRecord(entry.Record)
		if record.ChildID == "" || record.PeerID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := children[record.ChildID]; duplicate {
			return ErrBadSnapshot
		}
		if record.State != stateActive && record.State != stateDraining {
			return ErrBadSnapshot
		}
		if _, exists := peers[record.PeerID]; !exists {
			return ErrBadSnapshot
		}
		if record.InboundSPI == 0 || record.OutboundSPI == 0 || record.InboundSPI == record.OutboundSPI {
			return ErrBadSnapshot
		}
		children[record.ChildID] = &childState{record: record}
	}

	spiUsed := make(map[uint64]string, len(doc.SPIUsed))
	for _, entry := range doc.SPIUsed {
		if _, duplicate := spiUsed[entry.SPI]; duplicate {
			return ErrBadSnapshot
		}
		spiUsed[entry.SPI] = entry.Owner
	}

	// Rebuild the authoritative occupancy from entities and require the
	// serialised occupancy table to match exactly.
	expected := make(map[uint64]string)
	for _, peer := range peers {
		owner := "peer:" + peer.id
		if _, duplicate := expected[peer.outboundSPI]; duplicate {
			return ErrBadSnapshot
		}
		expected[peer.outboundSPI] = owner
	}
	for _, child := range children {
		record := child.record
		inOwner := "child:" + record.ChildID + ":in"
		outOwner := "child:" + record.ChildID + ":out"
		if _, duplicate := expected[record.InboundSPI]; duplicate {
			return ErrBadSnapshot
		}
		expected[record.InboundSPI] = inOwner
		if _, duplicate := expected[record.OutboundSPI]; duplicate {
			return ErrBadSnapshot
		}
		expected[record.OutboundSPI] = outOwner
	}
	if len(expected) != len(spiUsed) {
		return ErrBadSnapshot
	}
	for spi, owner := range expected {
		if spiUsed[spi] != owner {
			return ErrBadSnapshot
		}
	}

	a.peers = peers
	a.children = children
	a.spiUsed = spiUsed
	a.created = doc.Stats.Created
	a.rekeys = doc.Stats.Rekeys
	a.expired = doc.Stats.Expired
	a.stale = doc.Stats.StaleMessages
	return nil
}
