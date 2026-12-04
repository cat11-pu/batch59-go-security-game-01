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
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(peerID) == "" {
		return ErrInvalidPeer
	}
	if _, exists := g.peers[peerID]; exists {
		return ErrPeerExists
	}
	if len(g.peers) >= g.cfg.MaxPeers {
		return ErrPeerLimit
	}
	g.peers[peerID] = &peerRecord{
		peerID:     peerID,
		keys:       make(map[uint32]*keyRecord),
		tombstones: make(map[uint32]bool),
	}
	return nil
}

// AddKey registers a pending key for one peer.
func (g *TcpAoKeychainGuard) AddKey(peerID string, spec KeySpec) (KeyState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.peerLocked(peerID)
	if err != nil {
		return KeyState{}, err
	}
	if spec.KeyID == 0 {
		return KeyState{}, ErrInvalidKeyID
	}
	if len(spec.Material) < g.cfg.MinKeyMaterial {
		return KeyState{}, ErrWeakKey
	}
	if spec.Algorithm != "" && spec.Algorithm != "hmac-sha256" {
		return KeyState{}, ErrInvalidKey
	}
	if _, used := p.keys[spec.KeyID]; used || p.tombstones[spec.KeyID] {
		return KeyState{}, ErrKeyExists
	}
	fingerprint := fingerprintOf(spec.Material)
	for _, existing := range p.keys {
		if existing.fingerprint == fingerprint {
			return KeyState{}, ErrDuplicateMaterial
		}
	}
	if p.liveKeys() >= g.cfg.MaxKeysPerPeer {
		return KeyState{}, ErrKeyLimit
	}
	record := &keyRecord{
		keyID:       spec.KeyID,
		material:    spec.Material,
		fingerprint: fingerprint,
		algorithm:   spec.Algorithm,
		status:      KeyPending,
	}
	p.keys[spec.KeyID] = record
	return g.keyState(record), nil
}

// ActivateSendKey promotes a pending key to primary and demotes the old primary.
func (g *TcpAoKeychainGuard) ActivateSendKey(peerID string, keyID uint32) (KeyState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.peerLocked(peerID)
	if err != nil {
		return KeyState{}, err
	}
	key, ok := p.keys[keyID]
	if !ok {
		if p.tombstones[keyID] {
			return KeyState{}, ErrKeyRetired
		}
		return KeyState{}, ErrKeyNotFound
	}
	switch key.status {
	case KeyPrimary:
		return g.keyState(key), nil
	case KeySecondary:
		return KeyState{}, ErrKeySecondary
	case KeyRetired, KeyExpired:
		return KeyState{}, ErrKeyRetired
	case KeyPending:
		now := g.now
		for _, other := range p.keys {
			if other.status == KeySecondary {
				other.status = KeyRetired
			}
		}
		if oldPrimary := p.primary(); oldPrimary != nil {
			oldPrimary.status = KeySecondary
			oldPrimary.expiresAt = now.Add(g.cfg.RotationOverlap)
		}
		key.status = KeyPrimary
		key.activatedAt = now
		key.expiresAt = time.Time{}
		return g.keyState(key), nil
	default:
		return KeyState{}, ErrKeyRetired
	}
}

// RetireKey disables a pending or secondary key immediately.
func (g *TcpAoKeychainGuard) RetireKey(peerID string, keyID uint32) (KeyState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.peerLocked(peerID)
	if err != nil {
		return KeyState{}, err
	}
	key, ok := p.keys[keyID]
	if !ok {
		if p.tombstones[keyID] {
			return KeyState{}, ErrKeyRetired
		}
		return KeyState{}, ErrKeyNotFound
	}
	if key.status == KeyPrimary {
		return KeyState{}, ErrPrimaryKey
	}
	if key.status == KeyPending || key.status == KeySecondary {
		key.status = KeyRetired
	}
	return g.keyState(key), nil
}

// RemoveKey removes a non-primary key and leaves a permanent key id tombstone.
func (g *TcpAoKeychainGuard) RemoveKey(peerID string, keyID uint32) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.peerLocked(peerID)
	if err != nil {
		return false, err
	}
	key, ok := p.keys[keyID]
	if !ok {
		return false, nil
	}
	if key.status == KeyPrimary {
		return false, ErrPrimaryKey
	}
	delete(p.keys, keyID)
	p.tombstones[keyID] = true
	return true, nil
}

// SignSegment authenticates one outgoing segment with the primary key.
func (g *TcpAoKeychainGuard) SignSegment(peerID string, keyID uint32, seq uint64, payload []byte) (SegmentAuth, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.peerLocked(peerID)
	if err != nil {
		return SegmentAuth{}, err
	}
	key, ok := p.keys[keyID]
	if !ok {
		if p.tombstones[keyID] {
			return SegmentAuth{}, ErrKeyRetired
		}
		return SegmentAuth{}, ErrKeyNotFound
	}
	if key.status != KeyPrimary {
		return SegmentAuth{}, ErrNoSendKey
	}
	if seq == 0 || seq <= key.highestSent {
		return SegmentAuth{}, ErrInvalidSequence
	}
	if len(payload) == 0 {
		return SegmentAuth{}, ErrInvalidPayload
	}
	key.highestSent = seq
	return SegmentAuth{
		PeerID: peerID,
		KeyID:  keyID,
		Seq:    seq,
		MAC:    segmentMAC(key.material, peerID, keyID, seq, payload),
	}, nil
}

// VerifySegment authenticates one incoming segment and advances its window.
func (g *TcpAoKeychainGuard) VerifySegment(peerID string, auth SegmentAuth, payload []byte) (VerifyResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.peerLocked(peerID)
	if err != nil {
		return VerifyResult{}, err
	}
	key, ok := p.keys[auth.KeyID]
	if !ok {
		if p.tombstones[auth.KeyID] {
			return VerifyResult{}, ErrKeyRetired
		}
		return VerifyResult{}, ErrKeyNotFound
	}
	switch key.status {
	case KeyPending:
		return VerifyResult{}, ErrKeyNotReady
	case KeyRetired, KeyExpired:
		return VerifyResult{}, ErrKeyRetired
	case KeySecondary:
		if !g.now.Before(key.expiresAt) {
			return VerifyResult{}, ErrKeyRetired
		}
	}
	expectedMAC := segmentMAC(key.material, peerID, auth.KeyID, auth.Seq, payload)
	if !hmac.Equal([]byte(expectedMAC), []byte(auth.MAC)) {
		return VerifyResult{}, ErrMACMismatch
	}
	if err := key.acceptReceiveSeq(auth.Seq, g.cfg.ReplayWindow); err != nil {
		return VerifyResult{}, err
	}
	return VerifyResult{
		PeerID:      peerID,
		KeyID:       key.keyID,
		Seq:         auth.Seq,
		Status:      key.status,
		WindowHigh:  key.recvHigh,
		WindowWidth: g.cfg.ReplayWindow,
	}, nil
}

// acceptReceiveSeq applies the fixed-width anti-replay window. Duplicates and
// sequences outside the window are rejected; a successful check advances the
// high-water mark and bitmap.
func (k *keyRecord) acceptReceiveSeq(seq uint64, width int) error {
	if !k.hasRecv {
		k.hasRecv = true
		k.recvHigh = seq
		k.recvBitmap = 1
		return nil
	}
	if seq > k.recvHigh {
		delta := seq - k.recvHigh
		if delta >= uint64(width) {
			k.recvBitmap = 0
		} else {
			k.recvBitmap <<= delta
		}
		k.recvHigh = seq
		k.recvBitmap |= 1
		return nil
	}
	lag := k.recvHigh - seq
	if lag >= uint64(width) {
		return ErrReplay
	}
	bit := uint64(1) << lag
	if k.recvBitmap&bit != 0 {
		return ErrReplay
	}
	k.recvBitmap |= bit
	return nil
}

// SendKey returns the current primary key state of a peer.
func (g *TcpAoKeychainGuard) SendKey(peerID string) (KeyState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.peers[peerID]
	if !ok || strings.TrimSpace(peerID) == "" {
		return KeyState{}, ErrPeerNotFound
	}
	primary := p.primary()
	if primary == nil {
		return KeyState{}, ErrNoSendKey
	}
	return g.keyState(primary), nil
}

// KeyCount returns the number of active keys for one peer.
func (g *TcpAoKeychainGuard) KeyCount(peerID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.peers[peerID]
	if !ok || strings.TrimSpace(peerID) == "" {
		return 0
	}
	return p.liveKeys()
}

// Peer returns one peer state with keys ordered by key id.
func (g *TcpAoKeychainGuard) Peer(peerID string) (PeerState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.peers[peerID]
	if !ok {
		return PeerState{}, false
	}
	state := PeerState{
		PeerID:     p.peerID,
		RetiredIDs: sortedTombstones(p),
	}
	if primary := p.primary(); primary != nil {
		state.PrimaryKeyID = primary.keyID
	}
	for _, id := range sortedKeyIDs(p) {
		state.Keys = append(state.Keys, g.keyState(p.keys[id]))
	}
	return state, true
}

// PeerCount returns the number of registered peers.
func (g *TcpAoKeychainGuard) PeerCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.peers)
}

// SweepExpired moves secondary keys past their overlap expiry to expired.
func (g *TcpAoKeychainGuard) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	expired := 0
	for _, p := range g.peers {
		for _, key := range p.keys {
			if key.status == KeySecondary && !g.now.Before(key.expiresAt) {
				key.status = KeyExpired
				expired++
			}
		}
	}
	return expired
}

// Snapshot exports peers, keys, tombstones and receive windows.
func (g *TcpAoKeychainGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return marshalSnapshot(g)
}

// Restore replaces the whole guard state from a snapshot.
func (g *TcpAoKeychainGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot keychainSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	restored := make(map[string]*peerRecord, len(snapshot.Peers))
	for _, sp := range snapshot.Peers {
		if strings.TrimSpace(sp.PeerID) == "" {
			return ErrBadSnapshot
		}
		p := &peerRecord{
			peerID:     sp.PeerID,
			keys:       make(map[uint32]*keyRecord, len(sp.Keys)),
			tombstones: make(map[uint32]bool, len(sp.Tombstones)),
		}
		for _, tombstoneID := range sp.Tombstones {
			p.tombstones[tombstoneID] = true
		}
		for _, sk := range sp.Keys {
			if sk.KeyID == 0 {
				return ErrBadSnapshot
			}
			if _, exists := p.keys[sk.KeyID]; exists || p.tombstones[sk.KeyID] {
				return ErrBadSnapshot
			}
			switch sk.Status {
			case KeyPending, KeyPrimary, KeySecondary, KeyRetired, KeyExpired:
			default:
				return ErrBadSnapshot
			}
			p.keys[sk.KeyID] = &keyRecord{
				keyID:       sk.KeyID,
				material:    sk.Material,
				fingerprint: sk.Fingerprint,
				algorithm:   sk.Algorithm,
				status:      sk.Status,
				activatedAt: sk.ActivatedAt,
				expiresAt:   sk.ExpiresAt,
				highestSent: sk.HighestSent,
				recvHigh:    sk.RecvHigh,
				recvBitmap:  sk.RecvBitmap,
				hasRecv:     sk.HasRecv,
			}
		}
		restored[sp.PeerID] = p
	}
	g.peers = restored
	return nil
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
