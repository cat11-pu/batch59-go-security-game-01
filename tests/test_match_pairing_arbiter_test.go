package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-dev-06"
)

func newTestArbiter() *impl.MatchPairingArbiter {
	return impl.NewMatchPairingArbiter(impl.Config{
		BaseBand:      100,
		BandStep:      10,
		BandCap:       200,
		MaxPool:       64,
		PerTickBudget: 8,
		MaxWaitTicks:  50,
	})
}

func mustEnter(t *testing.T, a *impl.MatchPairingArbiter, id string, mmr, squad int, roles impl.RoleMask, tick int64) {
	t.Helper()
	if err := a.Enter(id, mmr, squad, roles, tick); err != nil {
		t.Fatalf("Enter(%s): %v", id, err)
	}
}

func TestEnterAndWaiting(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 2, impl.RoleTank|impl.RoleDamage, 10)

	e, ok := a.Waiting("p1")
	if !ok {
		t.Fatal("p1 should be waiting")
	}
	if e.PlayerID != "p1" || e.MMR != 1000 || e.SquadSize != 2 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	if e.Roles != impl.RoleTank|impl.RoleDamage || e.EnqueueTick != 10 {
		t.Fatalf("unexpected entry details: %+v", e)
	}
	if got := a.WaitingCount(); got != 1 {
		t.Fatalf("WaitingCount = %d, want 1", got)
	}
	if got := a.Stats().Entered; got != 1 {
		t.Fatalf("Entered = %d, want 1", got)
	}
}

func TestDuplicateEnterRejected(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank, 0)

	err := a.Enter("p1", 1000, 1, impl.RoleHealer, 0)
	if !errors.Is(err, impl.ErrAlreadyWaiting) {
		t.Fatalf("duplicate Enter error = %v, want ErrAlreadyWaiting", err)
	}
	if got := a.WaitingCount(); got != 1 {
		t.Fatalf("WaitingCount = %d, want 1", got)
	}
}

func TestInvalidEntryRejected(t *testing.T) {
	a := newTestArbiter()
	cases := []struct {
		name  string
		id    string
		squad int
		roles impl.RoleMask
	}{
		{"empty id", "", 1, impl.RoleTank},
		{"zero squad", "p1", 0, impl.RoleTank},
		{"large squad", "p2", 5, impl.RoleTank},
		{"empty roles", "p3", 1, 0},
		{"unknown role bit", "p4", 1, impl.RoleMask(8)},
	}
	for _, c := range cases {
		if err := a.Enter(c.id, 1000, c.squad, c.roles, 0); !errors.Is(err, impl.ErrInvalidEntry) {
			t.Fatalf("%s: error = %v, want ErrInvalidEntry", c.name, err)
		}
	}
	if got := a.WaitingCount(); got != 0 {
		t.Fatalf("WaitingCount = %d, want 0", got)
	}
}

func TestPoolFullRejected(t *testing.T) {
	a := impl.NewMatchPairingArbiter(impl.Config{
		BaseBand: 100, BandStep: 10, BandCap: 200,
		MaxPool: 2, PerTickBudget: 8, MaxWaitTicks: 50,
	})
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank, 0)
	mustEnter(t, a, "p2", 1000, 1, impl.RoleHealer, 0)

	err := a.Enter("p3", 1000, 1, impl.RoleDamage, 0)
	if !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("third Enter error = %v, want ErrPoolFull", err)
	}
	if got := a.WaitingCount(); got != 2 {
		t.Fatalf("WaitingCount = %d, want 2", got)
	}
	if got := a.Stats().Entered; got != 2 {
		t.Fatalf("Entered = %d, want 2", got)
	}
}

func TestAdvanceRequiresIncreasingTick(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1000, 1, impl.RoleHealer|impl.RoleDamage, 0)

	if _, err := a.Advance(10); err != nil {
		t.Fatalf("first Advance: %v", err)
	}
	if _, err := a.Advance(10); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("repeat tick error = %v, want ErrTickOrder", err)
	}
	if _, err := a.Advance(9); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("backward tick error = %v, want ErrTickOrder", err)
	}
	if got := a.LastTick(); got != 10 {
		t.Fatalf("LastTick = %d, want 10", got)
	}
}

func TestPairingCreatesMatch(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 2, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1050, 2, impl.RoleHealer|impl.RoleDamage, 0)

	matches, err := a.Advance(1)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches = %d, want 1", len(matches))
	}
	m := matches[0]
	if m.ID == "" || m.PlayerA != "p1" || m.PlayerB != "p2" {
		t.Fatalf("unexpected match: %+v", m)
	}
	if m.SquadSize != 4 || m.Roles != impl.RoleTank|impl.RoleHealer|impl.RoleDamage {
		t.Fatalf("unexpected combined match fields: %+v", m)
	}
	if _, ok := a.Waiting("p1"); ok {
		t.Fatal("p1 should be removed from waiting")
	}
	if _, ok := a.Waiting("p2"); ok {
		t.Fatal("p2 should be removed from waiting")
	}
	if got := a.Stats().Matched; got != 2 {
		t.Fatalf("Matched = %d, want 2", got)
	}
	if got := a.Stats().ActiveMatches; got != 1 {
		t.Fatalf("ActiveMatches = %d, want 1", got)
	}
}

func TestRoleCoverageRequired(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 2, impl.RoleTank, 0)
	mustEnter(t, a, "p2", 1000, 2, impl.RoleHealer, 0)

	matches, err := a.Advance(1)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("matches = %d, want 0 without damage coverage", len(matches))
	}
	if got := a.WaitingCount(); got != 2 {
		t.Fatalf("WaitingCount = %d, want 2", got)
	}
}

func TestSquadSizeLimit(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 4, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1000, 3, impl.RoleHealer|impl.RoleDamage, 0)
	mustEnter(t, a, "p3", 1000, 2, impl.RoleTank|impl.RoleHealer, 0)

	matches, err := a.Advance(1)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches = %d, want 1", len(matches))
	}
	if matches[0].PlayerA != "p1" || matches[0].PlayerB != "p3" {
		t.Fatalf("unexpected pair: %+v", matches[0])
	}
	if _, ok := a.Waiting("p2"); !ok {
		t.Fatal("p2 should remain waiting because 4+3 exceeds the match size limit")
	}
}

func TestBandBaseAtEnqueue(t *testing.T) {
	a := impl.NewMatchPairingArbiter(impl.Config{
		BaseBand: 100, BandStep: 0, BandCap: 200,
		MaxPool: 64, PerTickBudget: 8, MaxWaitTicks: 50,
	})
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1101, 1, impl.RoleHealer|impl.RoleDamage, 0)
	mustEnter(t, a, "p3", 1099, 1, impl.RoleHealer|impl.RoleDamage, 0)

	matches, err := a.Advance(1)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(matches) != 1 || matches[0].PlayerB != "p3" {
		t.Fatalf("matches = %+v, want p1 paired with p3 inside the base band", matches)
	}
	if _, ok := a.Waiting("p2"); !ok {
		t.Fatal("p2 should remain waiting outside the base band")
	}
}

func TestBandWidensWithTicks(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1151, 1, impl.RoleHealer|impl.RoleDamage, 0)

	matches, err := a.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5): %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("matches at tick 5 = %d, want 0", len(matches))
	}

	matches, err = a.Advance(6)
	if err != nil {
		t.Fatalf("Advance(6): %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches at tick 6 = %d, want 1", len(matches))
	}
}

func TestBandCap(t *testing.T) {
	a := impl.NewMatchPairingArbiter(impl.Config{
		BaseBand: 100, BandStep: 10, BandCap: 200,
		MaxPool: 64, PerTickBudget: 8, MaxWaitTicks: 1000,
	})
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1250, 1, impl.RoleHealer|impl.RoleDamage, 0)
	mustEnter(t, a, "p3", 1199, 1, impl.RoleHealer|impl.RoleDamage, 0)

	matches, err := a.Advance(100)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(matches) != 1 || matches[0].PlayerB != "p3" {
		t.Fatalf("matches = %+v, want p1 paired with p3 under the capped band", matches)
	}
	if _, ok := a.Waiting("p2"); !ok {
		t.Fatal("p2 should remain waiting beyond the band cap")
	}
}

func TestPerTickBudget(t *testing.T) {
	a := impl.NewMatchPairingArbiter(impl.Config{
		BaseBand: 100, BandStep: 10, BandCap: 200,
		MaxPool: 64, PerTickBudget: 2, MaxWaitTicks: 50,
	})
	for _, id := range []string{"p1", "p2", "p3", "p4", "p5", "p6"} {
		mustEnter(t, a, id, 1000, 1, impl.RoleTank|impl.RoleDamage, 0)
	}
	// 后半段玩家补上治疗职责，保证每个候选对都满足覆盖要求。
	_ = a.Cancel("p2")
	mustEnter(t, a, "p2", 1000, 1, impl.RoleHealer|impl.RoleDamage, 0)
	_ = a.Cancel("p4")
	mustEnter(t, a, "p4", 1000, 1, impl.RoleHealer|impl.RoleDamage, 0)
	_ = a.Cancel("p6")
	mustEnter(t, a, "p6", 1000, 1, impl.RoleHealer|impl.RoleDamage, 0)

	matches, err := a.Advance(1)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("matches = %d, want 2 under per-tick budget", len(matches))
	}
	if got := a.WaitingCount(); got != 2 {
		t.Fatalf("WaitingCount = %d, want 2", got)
	}
}

func TestExpiredEntriesLeaveWaiting(t *testing.T) {
	a := impl.NewMatchPairingArbiter(impl.Config{
		BaseBand: 100, BandStep: 10, BandCap: 200,
		MaxPool: 64, PerTickBudget: 8, MaxWaitTicks: 10,
	})
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1000, 1, impl.RoleHealer|impl.RoleDamage, 0)

	matches, err := a.Advance(11)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("matches = %d, want 0 for expired entries", len(matches))
	}
	if got := a.WaitingCount(); got != 0 {
		t.Fatalf("WaitingCount = %d, want 0", got)
	}
	if got := a.Stats().Expired; got != 2 {
		t.Fatalf("Expired = %d, want 2", got)
	}
}

func TestCancel(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank, 0)

	if err := a.Cancel("p1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, ok := a.Waiting("p1"); ok {
		t.Fatal("p1 should not be waiting after cancel")
	}
	if got := a.Stats().Cancelled; got != 1 {
		t.Fatalf("Cancelled = %d, want 1", got)
	}
	if err := a.Cancel("p1"); !errors.Is(err, impl.ErrNotWaiting) {
		t.Fatalf("second Cancel error = %v, want ErrNotWaiting", err)
	}
	if err := a.Cancel("unknown"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("unknown Cancel error = %v, want ErrNotFound", err)
	}
}

func TestSnapshotRestore(t *testing.T) {
	a := newTestArbiter()
	mustEnter(t, a, "p1", 1000, 1, impl.RoleTank|impl.RoleDamage, 0)
	mustEnter(t, a, "p2", 1000, 1, impl.RoleHealer|impl.RoleDamage, 0)
	matches, err := a.Advance(1)
	if err != nil || len(matches) != 1 {
		t.Fatalf("Advance: matches=%d err=%v", len(matches), err)
	}
	snap := a.Snapshot()
	if snap.LastTick != 1 || len(snap.Matches) != 1 || len(snap.Entries) != 0 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	matchID := matches[0].ID

	mustEnter(t, a, "p3", 1000, 1, impl.RoleTank, 2)
	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, ok := a.Waiting("p3"); ok {
		t.Fatal("p3 should be gone after restore")
	}
	if _, ok := a.MatchByID(matchID); !ok {
		t.Fatal("restored match should still be queryable")
	}
	if got := a.Stats().Matched; got != 2 {
		t.Fatalf("restored Matched = %d, want 2", got)
	}

	bad := snap
	bad.NextMatchSeq = 0
	if err := a.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("invalid Restore error = %v, want ErrInvalidSnapshot", err)
	}
}
