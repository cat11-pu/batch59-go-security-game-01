package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// IkeChildSaArbiter owns peers, message watermarks and child associations.
type IkeChildSaArbiter struct {
	cfg IkeConfig
	now time.Time
	mu  sync.Mutex
}

// NewIkeChildSaArbiter builds an empty arbiter with the given bounds.
func NewIkeChildSaArbiter(cfg IkeConfig) *IkeChildSaArbiter {
	return &IkeChildSaArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *IkeChildSaArbiter) Config() IkeConfig {
	return a.cfg
}

// SetNow moves the module clock used for lifetimes and drain windows.
func (a *IkeChildSaArbiter) SetNow(now time.Time) {
	a.now = now
}

// RegisterIkeSa records one peer and its outbound SPI.
func (a *IkeChildSaArbiter) RegisterIkeSa(peerID string, outboundSPI uint64) error {
	return errNotImplemented
}

// CreateChild admits one child association under a registered peer.
func (a *IkeChildSaArbiter) CreateChild(req ChildRequest) (ChildResult, error) {
	return ChildResult{}, errNotImplemented
}

// RekeyChild replaces one active child association with a narrower one.
func (a *IkeChildSaArbiter) RekeyChild(childID string, req ChildRequest) (ChildResult, error) {
	return ChildResult{}, errNotImplemented
}

// DeleteChild removes one child association and frees its SPIs.
func (a *IkeChildSaArbiter) DeleteChild(childID string, messageID uint64) error {
	return errNotImplemented
}

// Child returns one child association copy.
func (a *IkeChildSaArbiter) Child(childID string) (ChildRecord, bool) {
	return ChildRecord{}, false
}

// PeerChildren returns the child associations of one peer ordered by child
// identifier.
func (a *IkeChildSaArbiter) PeerChildren(peerID string) []ChildRecord {
	return nil
}

// ExpireDue moves expired children to draining and removes drained ones.
func (a *IkeChildSaArbiter) ExpireDue() int {
	return 0
}

// Stats returns peer, child and message counters.
func (a *IkeChildSaArbiter) Stats() IkeStats {
	return IkeStats{}
}

// Snapshot exports peers, watermarks and child associations.
func (a *IkeChildSaArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *IkeChildSaArbiter) Restore(data []byte) error {
	return errNotImplemented
}
