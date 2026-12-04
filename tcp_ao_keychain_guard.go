package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the keychain guard.
var (
	ErrInvalidPeer       = errors.New("invalid peer")
	ErrPeerExists        = errors.New("peer already registered")
	ErrPeerLimit         = errors.New("peer limit reached")
	ErrPeerNotFound      = errors.New("peer not found")
	ErrInvalidKey        = errors.New("invalid key specification")
	ErrInvalidKeyID      = errors.New("invalid key id")
	ErrWeakKey           = errors.New("key material too short")
	ErrKeyExists         = errors.New("key id already used")
	ErrKeyLimit          = errors.New("active key limit reached")
	ErrKeyNotFound       = errors.New("key not found")
	ErrKeyRetired        = errors.New("key is retired or expired")
	ErrKeySecondary      = errors.New("secondary key cannot become primary")
	ErrKeyNotReady       = errors.New("key is not ready to receive")
	ErrDuplicateMaterial = errors.New("key material already registered")
	ErrNoSendKey         = errors.New("no primary key")
	ErrInvalidSequence   = errors.New("invalid segment sequence")
	ErrInvalidPayload    = errors.New("empty segment payload")
	ErrMACMismatch       = errors.New("segment mac mismatch")
	ErrReplay            = errors.New("segment replay rejected")
	ErrPrimaryKey        = errors.New("primary key cannot be removed")
	ErrBadSnapshot       = errors.New("malformed keychain snapshot")
)

// Key status values.
const (
	KeyPending   = "pending"
	KeyPrimary   = "primary"
	KeySecondary = "secondary"
	KeyRetired   = "retired"
	KeyExpired   = "expired"
)

// KeychainConfig carries the hard limits of one keychain guard.
type KeychainConfig struct {
	MaxPeers        int
	MaxKeysPerPeer  int
	RotationOverlap time.Duration
	ReplayWindow    int
	MinKeyMaterial  int
}

// KeySpec is the registration input for one authentication key.
type KeySpec struct {
	KeyID     uint32
	Material  string
	Algorithm string
}

// KeyState is the observable state of one key.
type KeyState struct {
	KeyID          uint32
	Fingerprint    string
	Algorithm      string
	Status         string
	SendAllowed    bool
	ReceiveAllowed bool
	ActivatedAt    time.Time
	ExpiresAt      time.Time
	HighestSeq     uint64
	WindowSize     int
}

// PeerState is the observable state of one peer keychain.
type PeerState struct {
	PeerID       string
	PrimaryKeyID uint32
	Keys         []KeyState
	RetiredIDs   []uint32
}

// SegmentAuth is the authentication tag attached to one segment.
type SegmentAuth struct {
	PeerID string
	KeyID  uint32
	Seq    uint64
	MAC    string
}

// VerifyResult reports an accepted segment.
type VerifyResult struct {
	PeerID      string
	KeyID       uint32
	Seq         uint64
	Status      string
	WindowHigh  uint64
	WindowWidth int
}

type keyRecord struct {
	keyID       uint32
	material    string
	fingerprint string
	algorithm   string
	status      string
	activatedAt time.Time
	expiresAt   time.Time
	highestSent uint64
	recvHigh    uint64
	recvBitmap  uint64
	hasRecv     bool
}

type peerRecord struct {
	peerID     string
	keys       map[uint32]*keyRecord
	tombstones map[uint32]bool
}

// TcpAoKeychainGuard owns per-peer authentication keychains.
type TcpAoKeychainGuard struct {
	cfg KeychainConfig

	mu    sync.Mutex
	now   time.Time
	peers map[string]*peerRecord
}

// NewTcpAoKeychainGuard builds an empty guard with the given limits.
func NewTcpAoKeychainGuard(cfg KeychainConfig) *TcpAoKeychainGuard {
	if cfg.ReplayWindow < 1 {
		cfg.ReplayWindow = 1
	}
	if cfg.ReplayWindow > 64 {
		cfg.ReplayWindow = 64
	}
	return &TcpAoKeychainGuard{cfg: cfg, peers: make(map[string]*peerRecord)}
}

// Config returns the limits the guard was built with.
func (g *TcpAoKeychainGuard) Config() KeychainConfig {
	return g.cfg
}

// SetNow moves the module clock used for overlap expiry decisions.
func (g *TcpAoKeychainGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// AddPeer registers one authenticated peer.
func (g *TcpAoKeychainGuard) AddPeer(peerID string) error {
	return errNotImplemented
}

// AddKey registers a pending key for one peer.
func (g *TcpAoKeychainGuard) AddKey(peerID string, spec KeySpec) (KeyState, error) {
	return KeyState{}, errNotImplemented
}

// ActivateSendKey promotes a pending key to primary and demotes the old primary.
func (g *TcpAoKeychainGuard) ActivateSendKey(peerID string, keyID uint32) (KeyState, error) {
	return KeyState{}, errNotImplemented
}

// RetireKey disables a pending or secondary key immediately.
func (g *TcpAoKeychainGuard) RetireKey(peerID string, keyID uint32) (KeyState, error) {
	return KeyState{}, errNotImplemented
}

// RemoveKey removes a non-primary key and leaves a permanent key id tombstone.
func (g *TcpAoKeychainGuard) RemoveKey(peerID string, keyID uint32) (bool, error) {
	return false, errNotImplemented
}

// SignSegment authenticates one outgoing segment with the primary key.
func (g *TcpAoKeychainGuard) SignSegment(peerID string, keyID uint32, seq uint64, payload []byte) (SegmentAuth, error) {
	return SegmentAuth{}, errNotImplemented
}

// VerifySegment authenticates one incoming segment and advances its window.
func (g *TcpAoKeychainGuard) VerifySegment(peerID string, auth SegmentAuth, payload []byte) (VerifyResult, error) {
	return VerifyResult{}, errNotImplemented
}

// SendKey returns the current primary key state of a peer.
func (g *TcpAoKeychainGuard) SendKey(peerID string) (KeyState, error) {
	return KeyState{}, errNotImplemented
}

// KeyCount returns the number of active keys for one peer.
func (g *TcpAoKeychainGuard) KeyCount(peerID string) int {
	return 0
}

// Peer returns one peer state with keys ordered by key id.
func (g *TcpAoKeychainGuard) Peer(peerID string) (PeerState, bool) {
	return PeerState{}, false
}

// PeerCount returns the number of registered peers.
func (g *TcpAoKeychainGuard) PeerCount() int {
	return 0
}

// SweepExpired moves secondary keys past their overlap expiry to expired.
func (g *TcpAoKeychainGuard) SweepExpired() int {
	return 0
}

// Snapshot exports peers, keys, tombstones and receive windows.
func (g *TcpAoKeychainGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *TcpAoKeychainGuard) Restore(data []byte) error {
	return errNotImplemented
}

func fingerprintOf(material string) string {
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:])
}

func segmentMAC(material, peerID string, keyID uint32, seq uint64, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(material))
	var header [12]byte
	for i := 0; i < 4; i++ {
		header[3-i] = byte(keyID >> (8 * uint(i)))
	}
	for i := 0; i < 8; i++ {
		header[11-i] = byte(seq >> (8 * uint(i)))
	}
	mac.Write(header[:])
	mac.Write([]byte(peerID))
	mac.Write([]byte{0})
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func (g *TcpAoKeychainGuard) peerLocked(peerID string) (*peerRecord, error) {
	if strings.TrimSpace(peerID) == "" {
		return nil, ErrInvalidPeer
	}
	p, ok := g.peers[peerID]
	if !ok {
		return nil, ErrPeerNotFound
	}
	return p, nil
}

func (p *peerRecord) liveKeys() int {
	n := 0
	for _, k := range p.keys {
		switch k.status {
		case KeyPending, KeyPrimary, KeySecondary:
			n++
		}
	}
	return n
}

func (p *peerRecord) primary() *keyRecord {
	for _, k := range p.keys {
		if k.status == KeyPrimary {
			return k
		}
	}
	return nil
}

func (g *TcpAoKeychainGuard) keyState(k *keyRecord) KeyState {
	s := KeyState{
		KeyID:       k.keyID,
		Fingerprint: k.fingerprint,
		Algorithm:   k.algorithm,
		Status:      k.status,
		ActivatedAt: k.activatedAt,
		ExpiresAt:   k.expiresAt,
		HighestSeq:  k.highestSent,
		WindowSize:  g.cfg.ReplayWindow,
	}
	s.SendAllowed = k.status == KeyPrimary
	s.ReceiveAllowed = k.status == KeyPrimary || k.status == KeySecondary
	return s
}

func sortedKeyIDs(p *peerRecord) []uint32 {
	ids := make([]uint32, 0, len(p.keys))
	for id := range p.keys {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedTombstones(p *peerRecord) []uint32 {
	ids := make([]uint32, 0, len(p.tombstones))
	for id := range p.tombstones {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

type snapshotKey struct {
	KeyID       uint32    `json:"key_id"`
	Material    string    `json:"material"`
	Fingerprint string    `json:"fingerprint"`
	Algorithm   string    `json:"algorithm"`
	Status      string    `json:"status"`
	ActivatedAt time.Time `json:"activated_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	HighestSent uint64    `json:"highest_sent"`
	RecvHigh    uint64    `json:"recv_high"`
	RecvBitmap  uint64    `json:"recv_bitmap"`
	HasRecv     bool      `json:"has_recv"`
}

type snapshotPeer struct {
	PeerID     string        `json:"peer_id"`
	Keys       []snapshotKey `json:"keys"`
	Tombstones []uint32      `json:"tombstones"`
}

type keychainSnapshot struct {
	Version int            `json:"version"`
	Peers   []snapshotPeer `json:"peers"`
}

func marshalSnapshot(g *TcpAoKeychainGuard) ([]byte, error) {
	snap := keychainSnapshot{Version: 1}
	peerIDs := make([]string, 0, len(g.peers))
	for id := range g.peers {
		peerIDs = append(peerIDs, id)
	}
	sort.Strings(peerIDs)
	for _, id := range peerIDs {
		p := g.peers[id]
		sp := snapshotPeer{PeerID: p.peerID, Tombstones: sortedTombstones(p)}
		for _, kid := range sortedKeyIDs(p) {
			k := p.keys[kid]
			sp.Keys = append(sp.Keys, snapshotKey{
				KeyID:       k.keyID,
				Material:    k.material,
				Fingerprint: k.fingerprint,
				Algorithm:   k.algorithm,
				Status:      k.status,
				ActivatedAt: k.activatedAt,
				ExpiresAt:   k.expiresAt,
				HighestSent: k.highestSent,
				RecvHigh:    k.recvHigh,
				RecvBitmap:  k.recvBitmap,
				HasRecv:     k.hasRecv,
			})
		}
		snap.Peers = append(snap.Peers, sp)
	}
	return json.Marshal(snap)
}
