package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func extraConfig() ResetStormConfig {
	return ResetStormConfig{
		WindowTicks:          10,
		MaxResetsPerConn:     2,
		MaxResetsPerPeer:     5,
		MaxConcurrentStreams: 4,
		QuarantineTicks:      6,
	}
}

func TestExtraConfigValidation(t *testing.T) {
	cases := map[string]func(*ResetStormConfig){
		"window":        func(c *ResetStormConfig) { c.WindowTicks = 0 },
		"conn budget":   func(c *ResetStormConfig) { c.MaxResetsPerConn = -1 },
		"peer budget":   func(c *ResetStormConfig) { c.MaxResetsPerPeer = 0 },
		"stream budget": func(c *ResetStormConfig) { c.MaxConcurrentStreams = -3 },
		"quarantine":    func(c *ResetStormConfig) { c.QuarantineTicks = 0 },
	}
	for name, mutate := range cases {
		cfg := extraConfig()
		mutate(&cfg)
		if g, err := NewResetStormGuard(cfg); !errors.Is(err, ErrBadConfig) || g != nil {
			t.Fatalf("%s: want nil guard + ErrBadConfig, got g=%v err=%v", name, g, err)
		}
	}
	cfg := ResetStormConfig{1, 1, 1, 1, 1}
	g, err := NewResetStormGuard(cfg)
	if err != nil || g == nil {
		t.Fatalf("all-positive config should construct: g=%v err=%v", g, err)
	}
	if got := g.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
}

func TestExtraAdvanceTickNegativeAndZero(t *testing.T) {
	g := newTestGuard(t, extraConfig())
	if expired := g.AdvanceTick(-9); expired != 0 || g.CurrentTick() != 0 {
		t.Fatalf("negative advance: expired=%d tick=%d", expired, g.CurrentTick())
	}
	if expired := g.AdvanceTick(0); expired != 0 || g.CurrentTick() != 0 {
		t.Fatalf("zero advance: expired=%d tick=%d", expired, g.CurrentTick())
	}
}

func newTestGuard(t *testing.T, cfg ResetStormConfig) *ResetStormGuard {
	t.Helper()
	g, err := NewResetStormGuard(cfg)
	if err != nil {
		t.Fatalf("NewResetStormGuard: %v", err)
	}
	return g
}

func TestExtraRolloverClearsCountsButKeepsDeadlines(t *testing.T) {
	cfg := extraConfig()
	cfg.MaxResetsPerConn = 2
	cfg.MaxResetsPerPeer = 20
	cfg.QuarantineTicks = 30
	g := newTestGuard(t, cfg)

	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 2); err != nil {
		t.Fatal(err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 3); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 2); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 3); !errors.Is(err, ErrConnBudget) {
		t.Fatalf("want ErrConnBudget, got %v", err)
	}

	if expired := g.AdvanceTick(cfg.WindowTicks); expired != 0 {
		t.Fatalf("deadline 30 should not expire at tick 10, got %d", expired)
	}
	conn, ok := g.ConnectionState("conn-1")
	if !ok {
		t.Fatal("conn missing")
	}
	if conn.WindowResets != 0 || conn.TotalResets != 3 || conn.QuarantinedUntil != 30 {
		t.Fatalf("after rollover conn = %+v", conn)
	}
	peer, ok := g.PeerState("peer-1")
	if !ok || peer.WindowResets != 0 || peer.TotalResets != 3 {
		t.Fatalf("after rollover peer = %+v ok=%v", peer, ok)
	}
	if err := g.OpenStream("conn-1", "peer-1", 4); !errors.Is(err, ErrConnQuarantined) {
		t.Fatalf("quarantine must survive rollover, got %v", err)
	}
}

func TestExtraQuarantineExpiryBoundary(t *testing.T) {
	cfg := extraConfig()
	cfg.MaxResetsPerConn = 1
	cfg.QuarantineTicks = 3
	g := newTestGuard(t, cfg)

	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 2); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 2); !errors.Is(err, ErrConnBudget) {
		t.Fatalf("want ErrConnBudget, got %v", err)
	}

	if expired := g.AdvanceTick(2); expired != 0 {
		t.Fatalf("at tick 2 deadline 3 not reached, expired=%d", expired)
	}
	if err := g.OpenStream("conn-1", "peer-1", 3); !errors.Is(err, ErrConnQuarantined) {
		t.Fatalf("at tick 2 still quarantined, got %v", err)
	}
	if expired := g.AdvanceTick(1); expired != 1 {
		t.Fatalf("at tick 3 one quarantine should expire, got %d", expired)
	}
	state, _ := g.ConnectionState("conn-1")
	if state.QuarantinedUntil != 0 {
		t.Fatalf("deadline should be zeroed after expiry, got %d", state.QuarantinedUntil)
	}
	if stats := g.Stats(); stats.Quarantined != 0 {
		t.Fatalf("stats.Quarantined = %d", stats.Quarantined)
	}
	if err := g.OpenStream("conn-1", "peer-1", 3); err != nil {
		t.Fatalf("reopen after expiry: %v", err)
	}
}

func TestExtraPeerBlockExpiryReopensAllConnections(t *testing.T) {
	cfg := extraConfig()
	cfg.MaxResetsPerConn = 10
	cfg.MaxResetsPerPeer = 2
	cfg.QuarantineTicks = 4
	g := newTestGuard(t, cfg)

	for _, sid := range []uint32{1, 2} {
		if err := g.OpenStream("conn-a", "peer-1", sid); err != nil {
			t.Fatal(err)
		}
		if err := g.RecordReset("conn-a", sid); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.OpenStream("conn-b", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-b", 1); !errors.Is(err, ErrPeerBudget) {
		t.Fatalf("want ErrPeerBudget, got %v", err)
	}

	if expired := g.AdvanceTick(4); expired != 2 {
		t.Fatalf("want 2 expired conn quarantines, got %d", expired)
	}
	peer, ok := g.PeerState("peer-1")
	if !ok || peer.BlockedUntil != 0 {
		t.Fatalf("peer block should clear: %+v ok=%v", peer, ok)
	}
	for _, connID := range []string{"conn-a", "conn-b"} {
		state, _ := g.ConnectionState(connID)
		if state.QuarantinedUntil != 0 {
			t.Fatalf("%s deadline still %d", connID, state.QuarantinedUntil)
		}
	}
	if err := g.OpenStream("conn-c", "peer-1", 1); err != nil {
		t.Fatalf("new conn after peer unblock: %v", err)
	}
}

func TestExtraStateViewsAreCopies(t *testing.T) {
	g := newTestGuard(t, extraConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	state, ok := g.ConnectionState("conn-1")
	if !ok {
		t.Fatal("conn missing")
	}
	state.ConnID = "mutated"
	state.ActiveStreams = 999
	state.WindowResets = 999
	again, ok := g.ConnectionState("conn-1")
	if !ok || again.ConnID != "conn-1" || again.ActiveStreams != 1 || again.WindowResets != 0 {
		t.Fatalf("state copy leaked mutation: %+v ok=%v", again, ok)
	}
	if _, ok := g.ConnectionState("missing"); ok {
		t.Fatal("unknown conn should return false")
	}
	if _, ok := g.PeerState("missing"); ok {
		t.Fatal("unknown peer should return false")
	}
}

func TestExtraSnapshotCorruptionLeavesStateUntouched(t *testing.T) {
	cfg := extraConfig()
	cfg.MaxResetsPerConn = 1
	cfg.QuarantineTicks = 12
	g := newTestGuard(t, cfg)
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 2); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 2); !errors.Is(err, ErrConnBudget) {
		t.Fatalf("want ErrConnBudget, got %v", err)
	}
	g.AdvanceTick(4)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	corrupt := [][]byte{
		nil,
		{},
		[]byte("not-a-snapshot"),
		good[:len(good)/2],
	}
	flipped := append([]byte(nil), good...)
	flipped[len(flipped)/2] ^= 0xff
	corrupt = append(corrupt, flipped)

	for i, payload := range corrupt {
		if err := g.Restore(payload); !errors.Is(err, ErrBadSnapshot) {
			t.Fatalf("case %d: want ErrBadSnapshot, got %v", i, err)
		}
		state, ok := g.ConnectionState("conn-1")
		if !ok || g.CurrentTick() != 4 || state.QuarantinedUntil != 12 || state.WindowResets != 2 {
			t.Fatalf("case %d: state changed after bad restore: %+v ok=%v tick=%d",
				i, state, ok, g.CurrentTick())
		}
	}

	if err := g.Restore(good); err != nil {
		t.Fatalf("valid snapshot restore: %v", err)
	}
}

func TestExtraRestorePreservesFrameAndDeadline(t *testing.T) {
	cfg := extraConfig()
	cfg.MaxResetsPerConn = 1
	cfg.QuarantineTicks = 7
	g := newTestGuard(t, cfg)
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 2); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 2); !errors.Is(err, ErrConnBudget) {
		t.Fatalf("want ErrConnBudget, got %v", err)
	}
	g.AdvanceTick(3)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	restored := newTestGuard(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	if restored.CurrentTick() != 3 {
		t.Fatalf("tick after restore = %d, want 3", restored.CurrentTick())
	}
	state, ok := restored.ConnectionState("conn-1")
	if !ok || state.QuarantinedUntil != 7 {
		t.Fatalf("deadline not preserved: %+v ok=%v", state, ok)
	}
	if err := restored.OpenStream("conn-1", "peer-1", 9); !errors.Is(err, ErrConnQuarantined) {
		t.Fatalf("restore must not lift quarantine early, got %v", err)
	}
	if expired := restored.AdvanceTick(4); expired != 1 {
		t.Fatalf("after restore deadline should still expire once: %d", expired)
	}
}

func TestExtraSnapshotPreservesActiveStreamSet(t *testing.T) {
	g := newTestGuard(t, extraConfig())
	for _, sid := range []uint32{1, 2, 3} {
		if err := g.OpenStream("conn-1", "peer-1", sid); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.RecordReset("conn-1", 2); err != nil {
		t.Fatal(err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := newTestGuard(t, extraConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	state, ok := restored.ConnectionState("conn-1")
	if !ok || state.ActiveStreams != 2 {
		t.Fatalf("active streams after restore = %+v ok=%v", state, ok)
	}
	if err := restored.CloseStream("conn-1", 2); !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("reset stream must stay closed after restore, got %v", err)
	}
	if err := restored.CloseStream("conn-1", 1); err != nil {
		t.Fatalf("active stream 1 should close after restore: %v", err)
	}
	if err := restored.CloseStream("conn-1", 3); err != nil {
		t.Fatalf("active stream 3 should close after restore: %v", err)
	}
}

func TestExtraStreamIDReuseAfterClose(t *testing.T) {
	g := newTestGuard(t, extraConfig())
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 1); !errors.Is(err, ErrStreamExists) {
		t.Fatalf("active duplicate: want ErrStreamExists, got %v", err)
	}
	if err := g.CloseStream("conn-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatalf("stream id should be reusable after close: %v", err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 1); !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("double reset: want ErrUnknownStream, got %v", err)
	}
}

func TestExtraRejectedResetStats(t *testing.T) {
	g := newTestGuard(t, extraConfig())
	if err := g.RecordReset("ghost", 1); !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("unknown conn reset: %v", err)
	}
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}
	if err := g.RecordReset("conn-1", 99); !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("unknown stream reset: %v", err)
	}
	if err := g.RecordReset("conn-1", 1); err != nil {
		t.Fatal(err)
	}
	stats := g.Stats()
	if stats.RejectedResets != 2 || stats.TotalResets != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestExtraAdvanceTickCountsMultipleExpirations(t *testing.T) {
	cfg := extraConfig()
	cfg.MaxResetsPerConn = 1
	cfg.MaxResetsPerPeer = 100
	cfg.QuarantineTicks = 5
	g := newTestGuard(t, cfg)

	for _, connID := range []string{"conn-a", "conn-b", "conn-c"} {
		if err := g.OpenStream(connID, "peer-x", 1); err != nil {
			t.Fatal(err)
		}
		if err := g.OpenStream(connID, "peer-x", 2); err != nil {
			t.Fatal(err)
		}
		if err := g.RecordReset(connID, 1); err != nil {
			t.Fatal(err)
		}
		if err := g.RecordReset(connID, 2); !errors.Is(err, ErrConnBudget) {
			t.Fatalf("%s: want ErrConnBudget, got %v", connID, err)
		}
	}
	if expired := g.AdvanceTick(5); expired != 3 {
		t.Fatalf("want 3 expirations, got %d", expired)
	}
	if stats := g.Stats(); stats.Quarantined != 0 || stats.Connections != 3 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestExtraConcurrentResetSingleWinner(t *testing.T) {
	cfg := extraConfig()
	cfg.MaxResetsPerConn = 1000
	cfg.MaxResetsPerPeer = 1000
	cfg.MaxConcurrentStreams = 16
	g := newTestGuard(t, cfg)
	if err := g.OpenStream("conn-1", "peer-1", 1); err != nil {
		t.Fatal(err)
	}

	const goroutines = 64
	var wg sync.WaitGroup
	var successes int64
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.RecordReset("conn-1", 1); err == nil {
				atomic.AddInt64(&successes, 1)
			}
		}()
	}
	wg.Wait()

	if got := atomic.LoadInt64(&successes); got != 1 {
		t.Fatalf("concurrent resets: %d successes, want exactly 1", got)
	}
	stats := g.Stats()
	if stats.ActiveStreams != 0 || stats.TotalResets != 1 || stats.RejectedResets != goroutines-1 {
		t.Fatalf("stats = %+v", stats)
	}
}
