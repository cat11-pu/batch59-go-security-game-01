package task

import "errors"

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

type ResetStormGuard struct {
	cfg ResetStormConfig
}

func NewResetStormGuard(cfg ResetStormConfig) (*ResetStormGuard, error) {
	return &ResetStormGuard{cfg: cfg}, nil
}

func (g *ResetStormGuard) Config() ResetStormConfig {
	return g.cfg
}

func (g *ResetStormGuard) AdvanceTick(n int) int {
	return 0
}

func (g *ResetStormGuard) CurrentTick() uint64 {
	return 0
}

func (g *ResetStormGuard) OpenStream(connID, peerID string, streamID uint32) error {
	return ErrNotImplemented
}

func (g *ResetStormGuard) CloseStream(connID string, streamID uint32) error {
	return ErrNotImplemented
}

func (g *ResetStormGuard) RecordReset(connID string, streamID uint32) error {
	return ErrNotImplemented
}

func (g *ResetStormGuard) ConnectionState(connID string) (ConnState, bool) {
	return ConnState{}, false
}

func (g *ResetStormGuard) PeerState(peerID string) (PeerState, bool) {
	return PeerState{}, false
}

func (g *ResetStormGuard) Stats() ResetStormStats {
	return ResetStormStats{}
}

func (g *ResetStormGuard) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

func (g *ResetStormGuard) Restore(data []byte) error {
	return ErrNotImplemented
}
