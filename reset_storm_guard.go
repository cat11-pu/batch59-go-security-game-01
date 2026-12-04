package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrInvalidRequest  = errors.New("invalid request")
	ErrBadConfig       = errors.New("bad config")
	ErrStreamExists    = errors.New("stream exists")
	ErrUnknownStream   = errors.New("unknown stream")
	ErrStreamBudget    = errors.New("stream budget exceeded")
	ErrConnBudget      = errors.New("connection reset budget exceeded")
	ErrPeerBudget      = errors.New("peer reset budget exceeded")
	ErrConnQuarantined = errors.New("connection quarantined")
	ErrPeerBlocked     = errors.New("peer blocked")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

type ResetStormConfig struct {
	WindowTicks          int
	MaxResetsPerConn     int
	MaxResetsPerPeer     int
	MaxConcurrentStreams int
	QuarantineTicks      int
}

type ConnState struct {
	ConnID           string
	PeerID           string
	ActiveStreams    int
	WindowResets     int
	TotalResets      int
	QuarantinedUntil uint64
	Closed           bool
}

type PeerState struct {
	PeerID       string
	Connections  int
	WindowResets int
	TotalResets  int
	BlockedUntil uint64
}

type ResetStormStats struct {
	Connections    int
	Peers          int
	ActiveStreams  int
	TotalResets    int
	RejectedResets int
	Quarantined    int
}

const resetStormSnapshotVersion = 1

type streamRecord struct {
	id uint32
}

type connRecord struct {
	id               string
	peerID           string
	streams          map[uint32]*streamRecord
	windowResets     int
	totalResets      int
	quarantinedUntil uint64
	closed           bool
}

type peerRecord struct {
	id           string
	connIDs      map[string]struct{}
	windowResets int
	totalResets  int
	blockedUntil uint64
}

// ResetStormGuard counts stream resets per connection and per peer inside
// deterministic logical-frame windows and enforces hard budgets by
// quarantining a connection or blocking every connection of a peer.
type ResetStormGuard struct {
	mu             sync.Mutex
	cfg            ResetStormConfig
	tick           uint64
	windowStart    uint64
	conns          map[string]*connRecord
	peers          map[string]*peerRecord
	totalResets    int
	rejectedResets int
}

// NewResetStormGuard validates the configuration and constructs an empty
// guard anchored at logical frame zero.
func NewResetStormGuard(cfg ResetStormConfig) (*ResetStormGuard, error) {
	if cfg.WindowTicks <= 0 ||
		cfg.MaxResetsPerConn <= 0 ||
		cfg.MaxResetsPerPeer <= 0 ||
		cfg.MaxConcurrentStreams <= 0 ||
		cfg.QuarantineTicks <= 0 {
		return nil, ErrBadConfig
	}
	return &ResetStormGuard{
		cfg:   cfg,
		conns: make(map[string]*connRecord),
		peers: make(map[string]*peerRecord),
	}, nil
}

// Config returns the guard configuration by value.
func (g *ResetStormGuard) Config() ResetStormConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// CurrentTick returns the current logical frame number.
func (g *ResetStormGuard) CurrentTick() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tick
}

// AdvanceTick advances the deterministic frame clock. Negative increments are
// treated as zero. At every crossed window boundary the per-connection and
// per-peer window reset counters are cleared while unexpired quarantine and
// block deadlines are preserved. It returns the number of connection
// quarantines that reached their deadline during this advance.
func (g *ResetStormGuard) AdvanceTick(n int) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	delta := uint64(0)
	if n > 0 {
		delta = uint64(n)
	}
	g.tick += delta

	windowLength := uint64(g.cfg.WindowTicks)
	for g.tick-g.windowStart >= windowLength {
		g.windowStart += windowLength
		for _, conn := range g.conns {
			conn.windowResets = 0
		}
		for _, peer := range g.peers {
			peer.windowResets = 0
		}
	}

	expiredQuarantines := 0
	for _, conn := range g.conns {
		if conn.quarantinedUntil != 0 && conn.quarantinedUntil <= g.tick {
			conn.quarantinedUntil = 0
			expiredQuarantines++
		}
	}
	for _, peer := range g.peers {
		if peer.blockedUntil != 0 && peer.blockedUntil <= g.tick {
			peer.blockedUntil = 0
		}
	}
	return expiredQuarantines
}

// OpenStream opens one active stream on a connection. The first successful
// open for a connection establishes its connection and peer records.
func (g *ResetStormGuard) OpenStream(connID, peerID string, streamID uint32) error {
	if connID == "" || peerID == "" || streamID == 0 {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn != nil && conn.quarantinedUntil > g.tick {
		return ErrConnQuarantined
	}

	establishedPeerID := peerID
	if conn != nil {
		establishedPeerID = conn.peerID
	}
	peer := g.peers[establishedPeerID]
	if peer != nil && peer.blockedUntil > g.tick {
		return ErrPeerBlocked
	}

	if conn != nil {
		if _, active := conn.streams[streamID]; active {
			return ErrStreamExists
		}
		if len(conn.streams) >= g.cfg.MaxConcurrentStreams {
			return ErrStreamBudget
		}
		conn.streams[streamID] = &streamRecord{id: streamID}
		return nil
	}

	if peer == nil {
		peer = &peerRecord{id: peerID, connIDs: make(map[string]struct{})}
		g.peers[peerID] = peer
	}
	conn = &connRecord{
		id:      connID,
		peerID:  peer.id,
		streams: make(map[uint32]*streamRecord),
	}
	conn.streams[streamID] = &streamRecord{id: streamID}
	g.conns[connID] = conn
	peer.connIDs[connID] = struct{}{}
	return nil
}

// CloseStream normally closes an active stream without touching reset
// counters. Unknown or already closed streams return ErrUnknownStream.
func (g *ResetStormGuard) CloseStream(connID string, streamID uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return ErrUnknownStream
	}
	if _, active := conn.streams[streamID]; !active {
		return ErrUnknownStream
	}
	delete(conn.streams, streamID)
	return nil
}

// RecordReset atomically closes the named active stream, increments the
// connection and peer window/total reset counters and evaluates the budget
// verdicts in one critical section. A missing or already closed stream is a
// rejected reset request. The reset that crosses a budget is still counted
// and closed, and the corresponding quarantine/block is applied.
func (g *ResetStormGuard) RecordReset(connID string, streamID uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		g.rejectedResets++
		return ErrUnknownStream
	}
	if _, active := conn.streams[streamID]; !active {
		g.rejectedResets++
		return ErrUnknownStream
	}

	delete(conn.streams, streamID)

	conn.windowResets++
	conn.totalResets++
	g.totalResets++

	peer := g.peers[conn.peerID]
	peer.windowResets++
	peer.totalResets++

	connOverBudget := conn.windowResets > g.cfg.MaxResetsPerConn
	peerOverBudget := peer.windowResets > g.cfg.MaxResetsPerPeer
	deadline := g.tick + uint64(g.cfg.QuarantineTicks)

	if connOverBudget {
		conn.quarantinedUntil = deadline
	}
	if peerOverBudget {
		peer.blockedUntil = deadline
		for _, candidate := range g.conns {
			if candidate.peerID == peer.id && deadline > candidate.quarantinedUntil {
				candidate.quarantinedUntil = deadline
			}
		}
	}

	switch {
	case connOverBudget:
		return ErrConnBudget
	case peerOverBudget:
		return ErrPeerBudget
	default:
		return nil
	}
}

// ConnectionState returns a value copy of one connection's view.
func (g *ResetStormGuard) ConnectionState(connID string) (ConnState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, ok := g.conns[connID]
	if !ok {
		return ConnState{}, false
	}
	return ConnState{
		ConnID:           conn.id,
		PeerID:           conn.peerID,
		ActiveStreams:    len(conn.streams),
		WindowResets:     conn.windowResets,
		TotalResets:      conn.totalResets,
		QuarantinedUntil: conn.quarantinedUntil,
		Closed:           conn.closed,
	}, true
}

// PeerState returns a value copy of one peer's view.
func (g *ResetStormGuard) PeerState(peerID string) (PeerState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	peer, ok := g.peers[peerID]
	if !ok {
		return PeerState{}, false
	}
	return PeerState{
		PeerID:       peer.id,
		Connections:  len(peer.connIDs),
		WindowResets: peer.windowResets,
		TotalResets:  peer.totalResets,
		BlockedUntil: peer.blockedUntil,
	}, true
}

// Stats returns a point-in-time summary of the guard.
func (g *ResetStormGuard) Stats() ResetStormStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := ResetStormStats{
		Connections:    len(g.conns),
		Peers:          len(g.peers),
		TotalResets:    g.totalResets,
		RejectedResets: g.rejectedResets,
	}
	for _, conn := range g.conns {
		stats.ActiveStreams += len(conn.streams)
		if conn.quarantinedUntil > g.tick {
			stats.Quarantined++
		}
	}
	return stats
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type snapshotData struct {
	Version        int                     `json:"version"`
	Tick           uint64                  `json:"tick"`
	WindowStart    uint64                  `json:"window_start"`
	TotalResets    int                     `json:"total_resets"`
	RejectedResets int                     `json:"rejected_resets"`
	Conns          map[string]snapshotConn `json:"conns"`
	Peers          map[string]snapshotPeer `json:"peers"`
}

type snapshotConn struct {
	PeerID           string   `json:"peer_id"`
	Streams          []uint32 `json:"streams"`
	WindowResets     int      `json:"window_resets"`
	TotalResets      int      `json:"total_resets"`
	QuarantinedUntil uint64   `json:"quarantined_until"`
}

type snapshotPeer struct {
	WindowResets int    `json:"window_resets"`
	TotalResets  int    `json:"total_resets"`
	BlockedUntil uint64 `json:"blocked_until"`
}

// Snapshot serializes the complete guard state: current frame, window start,
// every connection's active stream set and counters, peer counters and all
// quarantine/block deadlines.
func (g *ResetStormGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotData{
		Version:        resetStormSnapshotVersion,
		Tick:           g.tick,
		WindowStart:    g.windowStart,
		TotalResets:    g.totalResets,
		RejectedResets: g.rejectedResets,
		Conns:          make(map[string]snapshotConn, len(g.conns)),
		Peers:          make(map[string]snapshotPeer, len(g.peers)),
	}

	for connID, conn := range g.conns {
		streams := make([]uint32, 0, len(conn.streams))
		for streamID := range conn.streams {
			streams = append(streams, streamID)
		}
		sort.Slice(streams, func(i, j int) bool { return streams[i] < streams[j] })
		snap.Conns[connID] = snapshotConn{
			PeerID:           conn.peerID,
			Streams:          streams,
			WindowResets:     conn.windowResets,
			TotalResets:      conn.totalResets,
			QuarantinedUntil: conn.quarantinedUntil,
		}
	}
	for peerID, peer := range g.peers {
		snap.Peers[peerID] = snapshotPeer{
			WindowResets: peer.windowResets,
			TotalResets:  peer.totalResets,
			BlockedUntil: peer.blockedUntil,
		}
	}

	stateBytes, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(stateBytes)
	envelope := snapshotEnvelope{
		Version:  resetStormSnapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    stateBytes,
	}
	return json.Marshal(envelope)
}

// Restore replaces the runtime state with a validated snapshot. A corrupt or
// tampered payload returns ErrBadSnapshot without touching the current state.
// The receiver keeps its own configuration; the restored frame and deadlines
// are preserved verbatim.
func (g *ResetStormGuard) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != resetStormSnapshotVersion || len(envelope.State) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.State)
	if hex.EncodeToString(sum[:]) != envelope.Checksum {
		return ErrBadSnapshot
	}

	var snap snapshotData
	if err := json.Unmarshal(envelope.State, &snap); err != nil {
		return ErrBadSnapshot
	}
	conns, peers, err := buildSnapshotState(&snap)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.tick = snap.Tick
	g.windowStart = snap.WindowStart
	g.totalResets = snap.TotalResets
	g.rejectedResets = snap.RejectedResets
	g.conns = conns
	g.peers = peers
	return nil
}

func buildSnapshotState(snap *snapshotData) (map[string]*connRecord, map[string]*peerRecord, error) {
	if snap.Version != resetStormSnapshotVersion {
		return nil, nil, ErrBadSnapshot
	}
	if snap.WindowStart > snap.Tick || snap.TotalResets < 0 || snap.RejectedResets < 0 {
		return nil, nil, ErrBadSnapshot
	}

	peers := make(map[string]*peerRecord, len(snap.Peers))
	for peerID, saved := range snap.Peers {
		if peerID == "" || saved.WindowResets < 0 || saved.TotalResets < 0 {
			return nil, nil, ErrBadSnapshot
		}
		peers[peerID] = &peerRecord{
			id:           peerID,
			connIDs:      make(map[string]struct{}),
			windowResets: saved.WindowResets,
			totalResets:  saved.TotalResets,
			blockedUntil: saved.BlockedUntil,
		}
	}

	conns := make(map[string]*connRecord, len(snap.Conns))
	for connID, saved := range snap.Conns {
		if connID == "" || saved.PeerID == "" || saved.WindowResets < 0 || saved.TotalResets < 0 {
			return nil, nil, ErrBadSnapshot
		}
		peer, ok := peers[saved.PeerID]
		if !ok {
			return nil, nil, ErrBadSnapshot
		}
		streams := make(map[uint32]*streamRecord, len(saved.Streams))
		for _, streamID := range saved.Streams {
			if streamID == 0 {
				return nil, nil, ErrBadSnapshot
			}
			if _, exists := streams[streamID]; exists {
				return nil, nil, ErrBadSnapshot
			}
			streams[streamID] = &streamRecord{id: streamID}
		}
		conns[connID] = &connRecord{
			id:               connID,
			peerID:           saved.PeerID,
			streams:          streams,
			windowResets:     saved.WindowResets,
			totalResets:      saved.TotalResets,
			quarantinedUntil: saved.QuarantinedUntil,
		}
		peer.connIDs[connID] = struct{}{}
	}

	return conns, peers, nil
}
