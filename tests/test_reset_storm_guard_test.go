package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-net-08"
)

func newGuard(t *testing.T, cfg impl.ResetStormConfig) *impl.ResetStormGuard {
	t.Helper()
	g, err := impl.NewResetStormGuard(cfg)
	if err != nil {
		t.Fatalf("NewResetStormGuard: %v", err)
	}
	return g
}

func baseConfig() impl.ResetStormConfig {
	return impl.ResetStormConfig{
		WindowTicks:          10,
		MaxResetsPerConn:     2,
		MaxResetsPerPeer:     10,
		MaxConcurrentStreams: 5,
		QuarantineTicks:      5,
	}
}

func TestGuardConfigRejectsZeroWindow(t *testing.T) {
	cfg := baseConfig()
	cfg.WindowTicks = 0
	_, err := impl.NewResetStormGuard(cfg)
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("want ErrBadConfig, got %v", err)
	}
}

func TestGuardOpenRejectsEmptyIDs(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.OpenStream("", "peer", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest, got %v", err)
	}
}

func TestGuardOpenRejectsDuplicateStream(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("first open: %v", err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 1); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("want ErrStreamExists, got %v", err)
	}
}

func TestGuardCloseNormalStream(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := g.CloseStream("conn-1", 1); err != nil {
		t.Fatalf("close: %v", err)
	}
	state, ok := g.ConnectionState("conn-1")
	if !ok || state.ActiveStreams != 0 || state.WindowResets != 0 {
		t.Fatalf("state = %+v, %v", state, ok)
	}
	if err := g.CloseStream("conn-1", 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("second close: want ErrUnknownStream, got %v", err)
	}
}

func TestGuardResetCountsAndCloses(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatalf("reset: %v", err)
	}
	state, ok := g.ConnectionState("conn-1")
	if !ok || state.ActiveStreams != 0 || state.WindowResets != 1 || state.TotalResets != 1 {
		t.Fatalf("state = %+v, %v", state, ok)
	}
	if err := g.CloseStream("conn-1", 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("close after reset: want ErrUnknownStream, got %v", err)
	}
}

func TestGuardResetUnknownStream(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.RecordReset("conn-1", 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("want ErrUnknownStream, got %v", err)
	}
}

func TestGuardConnectionBudgetQuarantines(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxResetsPerConn = 2
	cfg.MaxResetsPerPeer = 10
	cfg.MaxConcurrentStreams = 5
	cfg.QuarantineTicks = 5
	g := newGuard(t, cfg)

	for stream := uint32(1); stream <= 3; stream++ {
		if err := g.OpenStream("conn-1", "peer-1", stream); err != nil {
			t.Fatalf("open stream %d: %v", stream, err)
		}
		if stream < 3 {
			if err := g.RecordReset("conn-1", stream); err != nil {
				t.Fatalf("reset stream %d: %v", stream, err)
			}
		}
	}
	if err := g.RecordReset("conn-1", 3); !errors.Is(err, impl.ErrConnBudget) {
		t.Fatalf("want ErrConnBudget, got %v", err)
	}
	state, ok := g.ConnectionState("conn-1")
	if !ok || state.QuarantinedUntil <= g.CurrentTick() {
		t.Fatalf("state = %+v, %v", state, ok)
	}
	if err := g.OpenStream("conn-1", "peer-1", 4); !errors.Is(err, impl.ErrConnQuarantined) {
		t.Fatalf("want ErrConnQuarantined, got %v", err)
	}
}

func TestGuardPeerBudgetBlocksAllConnections(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxResetsPerConn = 10
	cfg.MaxResetsPerPeer = 3
	cfg.MaxConcurrentStreams = 5
	cfg.QuarantineTicks = 5
	g := newGuard(t, cfg)

	for _, conn := range []string{"conn-1", "conn-2", "conn-3"} {
		if err := g.OpenStream(conn, "peer-1", 1); err != nil {
			t.Fatalf("open %s: %v", conn, err)
		}
		if err := g.RecordReset(conn, 1); err != nil {
			t.Fatalf("reset %s: %v", conn, err)
		}
	}
	if err := g.OpenStream("conn-4", "peer-1", 1); err != nil {
		t.Fatalf("open conn-4: %v", err)
	}
	if err := g.RecordReset("conn-4", 1); !errors.Is(err, impl.ErrPeerBudget) {
		t.Fatalf("want ErrPeerBudget, got %v", err)
	}
	for _, conn := range []string{"conn-1", "conn-2", "conn-3", "conn-4"} {
		state, ok := g.ConnectionState(conn)
		if !ok || state.QuarantinedUntil == 0 {
			t.Fatalf("%s state = %+v, %v", conn, state, ok)
		}
	}
	if err := g.OpenStream("conn-5", "peer-1", 1); !errors.Is(err, impl.ErrPeerBlocked) {
		t.Fatalf("want ErrPeerBlocked, got %v", err)
	}
}

func TestGuardQuarantineExpires(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxResetsPerConn = 1
	g := newGuard(t, cfg)

	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("open 1: %v", err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatalf("reset 1: %v", err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 2); err != nil {
		t.Fatalf("open 2: %v", err)
	}
	if err := g.RecordReset("conn-1", 2); !errors.Is(err, impl.ErrConnBudget) {
		t.Fatalf("want ErrConnBudget, got %v", err)
	}

	if expired := g.AdvanceTick(cfg.QuarantineTicks); expired < 1 {
		t.Fatalf("expired quarantines = %d", expired)
	}
	if err := g.OpenStream("conn-1", "peer-1", 3); err != nil {
		t.Fatalf("open after quarantine: %v", err)
	}
}

func TestGuardWindowRolloverClearsCounts(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxResetsPerConn = 2
	cfg.QuarantineTicks = 100
	g := newGuard(t, cfg)

	for stream := uint32(1); stream <= 2; stream++ {
		if err := g.OpenStream("conn-1", "peer-1", stream); err != nil {
			t.Fatalf("open %d: %v", stream, err)
		}
		if err := g.RecordReset("conn-1", stream); err != nil {
			t.Fatalf("reset %d: %v", stream, err)
		}
	}
	g.AdvanceTick(cfg.WindowTicks)

	if err := g.OpenStream("conn-1", "peer-1", 3); err != nil {
		t.Fatalf("open after rollover: %v", err)
	}
	if err := g.RecordReset("conn-1", 3); err != nil {
		t.Fatalf("reset after rollover: %v", err)
	}
	state, ok := g.ConnectionState("conn-1")
	if !ok || state.WindowResets != 1 || state.TotalResets != 3 {
		t.Fatalf("state = %+v, %v", state, ok)
	}
}

func TestGuardConcurrentStreamBudget(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxConcurrentStreams = 2
	g := newGuard(t, cfg)

	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("open 1: %v", err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 2); err != nil {
		t.Fatalf("open 2: %v", err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 3); !errors.Is(err, impl.ErrStreamBudget) {
		t.Fatalf("want ErrStreamBudget, got %v", err)
	}
	if err := g.CloseStream("conn-1", 1); err != nil {
		t.Fatalf("close 1: %v", err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 3); err != nil {
		t.Fatalf("open 3 after close: %v", err)
	}
}

func TestGuardAdvanceTick(t *testing.T) {
	g := newGuard(t, baseConfig())
	g.AdvanceTick(3)
	if got := g.CurrentTick(); got != 3 {
		t.Fatalf("current tick = %d, want 3", got)
	}
	g.AdvanceTick(2)
	if got := g.CurrentTick(); got != 5 {
		t.Fatalf("current tick = %d, want 5", got)
	}
}

func TestGuardStats(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatalf("reset: %v", err)
	}
	stats := g.Stats()
	if stats.Connections != 1 || stats.Peers != 1 || stats.ActiveStreams != 0 || stats.TotalResets != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestGuardSnapshotRestore(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatalf("reset: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := newGuard(t, baseConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	state, ok := restored.ConnectionState("conn-1")
	if !ok || state.WindowResets != 1 || state.TotalResets != 1 {
		t.Fatalf("restored state = %+v, %v", state, ok)
	}
}

func TestGuardPeerStateAfterOpen(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("open: %v", err)
	}
	peer, ok := g.PeerState("peer-1")
	if !ok || peer.Connections != 1 || peer.WindowResets != 0 {
		t.Fatalf("peer state = %+v, %v", peer, ok)
	}
}
