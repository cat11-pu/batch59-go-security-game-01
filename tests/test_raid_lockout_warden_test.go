package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-game-dev-12"
)

var raidAnchor = time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)

func raidNow() time.Time {
	return time.Date(2026, 1, 7, 9, 0, 0, 0, time.UTC)
}

func newRaidWarden() *impl.RaidLockoutWarden {
	w := impl.NewRaidLockoutWarden(impl.LockoutConfig{
		BossCount:   5,
		MaxMembers:  3,
		ResetPeriod: 7 * 24 * time.Hour,
		Anchor:      raidAnchor,
	})
	w.SetNow(raidNow())
	return w
}

func mustRaidBind(t *testing.T, w *impl.RaidLockoutWarden, player, raid, progress string) impl.LockoutState {
	t.Helper()
	state, err := w.Bind(player, raid, progress)
	if err != nil {
		t.Fatalf("Bind(%q, %q, %q) failed: %v", player, raid, progress, err)
	}
	return state
}

func TestBindCreatesSharedProgress(t *testing.T) {
	w := newRaidWarden()
	if _, ok := w.State("p1", "raidA"); ok {
		t.Fatal("State before Bind = found, want missing")
	}
	state := mustRaidBind(t, w, "p1", "raidA", "progA")
	if state.Members != 1 || len(state.Slain) != 0 || state.Extended {
		t.Fatalf("fresh state = %+v, want one member and empty progress", state)
	}
	wantReset := time.Date(2026, 1, 12, 0, 0, 0, 0, time.UTC)
	if !state.ResetAt.Equal(wantReset) {
		t.Fatalf("reset at = %v, want %v", state.ResetAt, wantReset)
	}
	stats := w.Stats()
	if stats.Lockouts != 1 || stats.Players != 1 || stats.Slain != 0 {
		t.Fatalf("stats = %+v, want one lockout one player no kill", stats)
	}
	if _, err := w.Bind("", "raidA", "progA"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty player error = %v, want ErrInvalidRequest", err)
	}
	broken := impl.NewRaidLockoutWarden(impl.LockoutConfig{})
	if _, err := broken.Bind("p1", "raidA", "progA"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
}

func TestBindSameProgressIdempotentAndWrongProgress(t *testing.T) {
	w := newRaidWarden()
	first := mustRaidBind(t, w, "p1", "raidA", "progA")
	again := mustRaidBind(t, w, "p1", "raidA", "progA")
	if again.Members != 1 || !again.ResetAt.Equal(first.ResetAt) {
		t.Fatalf("repeat bind state = %+v, want unchanged", again)
	}
	if _, err := w.Bind("p1", "raidA", "progB"); !errors.Is(err, impl.ErrWrongProgress) {
		t.Fatalf("bind other progress error = %v, want ErrWrongProgress", err)
	}
	state, ok := w.State("p1", "raidA")
	if !ok || state.ProgressID != "progA" {
		t.Fatalf("state after rejected bind = %+v, %v; want progA", state, ok)
	}
}

func TestSharedProgressSeesTeamKills(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	mustRaidBind(t, w, "p2", "raidA", "progA")
	if _, err := w.RegisterKill("p1", "raidA", 2); err != nil {
		t.Fatalf("p1 kill boss 2 failed: %v", err)
	}
	state, ok := w.State("p2", "raidA")
	if !ok || fmt.Sprint(state.Slain) != "[2]" || state.Members != 2 {
		t.Fatalf("p2 state = %+v, %v; want shared kill [2] and 2 members", state, ok)
	}
	if _, err := w.RegisterKill("p2", "raidA", 4); err != nil {
		t.Fatalf("p2 kill boss 4 failed: %v", err)
	}
	state, _ = w.State("p1", "raidA")
	if fmt.Sprint(state.Slain) != "[2 4]" {
		t.Fatalf("p1 slain = %v, want [2 4]", state.Slain)
	}
}

func TestMemberCapOnSharedProgress(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	mustRaidBind(t, w, "p2", "raidA", "progA")
	mustRaidBind(t, w, "p3", "raidA", "progA")
	if _, err := w.Bind("p4", "raidA", "progA"); !errors.Is(err, impl.ErrLockoutFull) {
		t.Fatalf("fourth member error = %v, want ErrLockoutFull", err)
	}
	state := mustRaidBind(t, w, "p1", "raidA", "progA")
	if state.Members != 3 {
		t.Fatalf("member count after full bind = %d, want 3", state.Members)
	}
	if _, err := w.Bind("p4", "raidA", "progB"); err != nil {
		t.Fatalf("p4 bind to another progress failed: %v", err)
	}
}

func TestRegisterKillValidationAndOrder(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	for _, boss := range []int{0, 6, -1} {
		if _, err := w.RegisterKill("p1", "raidA", boss); !errors.Is(err, impl.ErrBossOutOfRange) {
			t.Fatalf("boss %d error = %v, want ErrBossOutOfRange", boss, err)
		}
	}
	if _, err := w.RegisterKill("p1", "raidA", 4); err != nil {
		t.Fatalf("kill boss 4 failed: %v", err)
	}
	state, err := w.RegisterKill("p1", "raidA", 2)
	if err != nil {
		t.Fatalf("kill boss 2 failed: %v", err)
	}
	if fmt.Sprint(state.Slain) != "[2 4]" {
		t.Fatalf("slain order = %v, want ascending [2 4]", state.Slain)
	}
}

func TestRegisterKillNeedsBindingAndIsUnique(t *testing.T) {
	w := newRaidWarden()
	if _, err := w.RegisterKill("p1", "raidA", 1); !errors.Is(err, impl.ErrUnknownLockout) {
		t.Fatalf("unbound kill error = %v, want ErrUnknownLockout", err)
	}
	mustRaidBind(t, w, "p1", "raidA", "progA")
	if _, err := w.RegisterKill("p1", "raidA", 3); err != nil {
		t.Fatalf("first kill failed: %v", err)
	}
	if _, err := w.RegisterKill("p1", "raidA", 3); !errors.Is(err, impl.ErrBossAlreadySlain) {
		t.Fatalf("duplicate kill error = %v, want ErrBossAlreadySlain", err)
	}
	state, _ := w.State("p1", "raidA")
	if fmt.Sprint(state.Slain) != "[3]" {
		t.Fatalf("slain after duplicate = %v, want [3]", state.Slain)
	}
}

func TestExtendRequiresKillAndSingleUse(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	if _, err := w.Extend("p1", "raidA"); !errors.Is(err, impl.ErrNoSlain) {
		t.Fatalf("extend without kill error = %v, want ErrNoSlain", err)
	}
	if _, err := w.RegisterKill("p1", "raidA", 1); err != nil {
		t.Fatalf("kill failed: %v", err)
	}
	state, err := w.Extend("p1", "raidA")
	if err != nil {
		t.Fatalf("first extend failed: %v", err)
	}
	wantReset := time.Date(2026, 1, 19, 0, 0, 0, 0, time.UTC)
	if !state.Extended || !state.ResetAt.Equal(wantReset) {
		t.Fatalf("extended state = %+v, want reset %v", state, wantReset)
	}
	if _, err := w.Extend("p1", "raidA"); !errors.Is(err, impl.ErrExtensionUsed) {
		t.Fatalf("second extend error = %v, want ErrExtensionUsed", err)
	}
	if fmt.Sprint(state.Slain) != "[1]" {
		t.Fatalf("slain after extend = %v, want [1]", state.Slain)
	}
}

func TestExtensionIsSharedAcrossTeam(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	mustRaidBind(t, w, "p2", "raidA", "progA")
	if _, err := w.RegisterKill("p1", "raidA", 1); err != nil {
		t.Fatalf("kill failed: %v", err)
	}
	if _, err := w.Extend("p1", "raidA"); err != nil {
		t.Fatalf("extend failed: %v", err)
	}
	state, ok := w.State("p2", "raidA")
	if !ok || !state.Extended {
		t.Fatalf("teammate state = %+v, %v; want extended", state, ok)
	}
	if _, err := w.Extend("p2", "raidA"); !errors.Is(err, impl.ErrExtensionUsed) {
		t.Fatalf("teammate extend error = %v, want ErrExtensionUsed", err)
	}
}

func TestResetClearsProgress(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	if _, err := w.RegisterKill("p1", "raidA", 3); err != nil {
		t.Fatalf("kill failed: %v", err)
	}
	w.SetNow(time.Date(2026, 1, 12, 0, 0, 0, 0, time.UTC))
	if _, ok := w.State("p1", "raidA"); ok {
		t.Fatal("State at reset boundary = found, want expired")
	}
	state, err := w.Bind("p1", "raidA", "progA")
	if err != nil {
		t.Fatalf("rebind after reset failed: %v", err)
	}
	if len(state.Slain) != 0 || state.Extended || state.Members != 1 {
		t.Fatalf("rebound state = %+v, want empty fresh progress", state)
	}
	wantReset := time.Date(2026, 1, 19, 0, 0, 0, 0, time.UTC)
	if !state.ResetAt.Equal(wantReset) {
		t.Fatalf("rebound reset = %v, want %v", state.ResetAt, wantReset)
	}
}

func TestSweepExpiredRemovesLockouts(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	mustRaidBind(t, w, "p2", "raidA", "progB")
	w.SetNow(time.Date(2026, 1, 12, 0, 0, 0, 0, time.UTC))
	if got := w.SweepExpired(); got != 2 {
		t.Fatalf("sweep expired = %d, want 2", got)
	}
	if _, ok := w.State("p1", "raidA"); ok {
		t.Fatal("State after sweep = found, want missing")
	}
	if got := w.SweepExpired(); got != 0 {
		t.Fatalf("second sweep = %d, want 0", got)
	}
	mustRaidBind(t, w, "p1", "raidA", "progA")
	if stats := w.Stats(); stats.Lockouts != 1 || stats.Players != 1 {
		t.Fatalf("stats after rebind = %+v, want one live lockout", stats)
	}
}

func TestConcurrentBindLastSlotSingleWinner(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	mustRaidBind(t, w, "p2", "raidA", "progA")
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := w.Bind(fmt.Sprintf("racer-%d", i), "raidA", "progA")
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrLockoutFull):
		default:
			t.Fatalf("concurrent bind error = %v, want nil or ErrLockoutFull", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted binds = %d, want exactly 1", accepted)
	}
	state, _ := w.State("p1", "raidA")
	if state.Members != 3 || len(state.Slain) != 0 {
		t.Fatalf("state after race = %+v, want 3 members", state)
	}
}

func TestConcurrentKillSameBossSingleWinner(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.RegisterKill("p1", "raidA", 2)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrBossAlreadySlain):
		default:
			t.Fatalf("concurrent kill error = %v, want nil or ErrBossAlreadySlain", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted kills = %d, want exactly 1", accepted)
	}
	state, _ := w.State("p1", "raidA")
	if fmt.Sprint(state.Slain) != "[2]" {
		t.Fatalf("slain after race = %v, want [2]", state.Slain)
	}
}

func TestSnapshotRestorePreservesSharedProgress(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	mustRaidBind(t, w, "p2", "raidA", "progA")
	if _, err := w.RegisterKill("p1", "raidA", 1); err != nil {
		t.Fatalf("kill failed: %v", err)
	}
	if _, err := w.Extend("p1", "raidA"); err != nil {
		t.Fatalf("extend failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}
	restored := newRaidWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.State("p2", "raidA")
	if !ok || !state.Extended || fmt.Sprint(state.Slain) != "[1]" || state.Members != 2 {
		t.Fatalf("restored state = %+v, %v; want extended shared progress", state, ok)
	}
	if _, err := restored.RegisterKill("p2", "raidA", 2); err != nil {
		t.Fatalf("kill after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidA", "progA")
	if _, err := w.Snapshot(); err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := w.State("p1", "raidA")
	if !ok || state.ProgressID != "progA" || state.Members != 1 {
		t.Fatalf("state after bad restore = %+v, %v; want unchanged", state, ok)
	}
}

func TestSummaryAndStats(t *testing.T) {
	w := newRaidWarden()
	mustRaidBind(t, w, "p1", "raidB", "progX")
	if _, err := w.RegisterKill("p1", "raidB", 2); err != nil {
		t.Fatalf("raidB kill failed: %v", err)
	}
	mustRaidBind(t, w, "p1", "raidA", "progY")
	if _, err := w.RegisterKill("p1", "raidA", 1); err != nil {
		t.Fatalf("raidA kill 1 failed: %v", err)
	}
	if _, err := w.RegisterKill("p1", "raidA", 2); err != nil {
		t.Fatalf("raidA kill 2 failed: %v", err)
	}
	summary := w.Summary("p1")
	if len(summary) != 2 || summary[0].RaidID != "raidA" || summary[1].RaidID != "raidB" {
		t.Fatalf("summary = %+v, want raidA then raidB", summary)
	}
	if summary[0].SlainCount != 2 || summary[1].SlainCount != 1 || summary[0].BossCount != 5 {
		t.Fatalf("summary counts = %+v, want 2 and 1 kills over 5 bosses", summary)
	}
	if extra := w.Summary("ghost"); len(extra) != 0 {
		t.Fatalf("summary for unknown player = %+v, want empty", extra)
	}
	stats := w.Stats()
	if stats.Lockouts != 2 || stats.Slain != 3 || stats.Extended != 0 {
		t.Fatalf("stats = %+v, want 2 lockouts 3 kills no extension", stats)
	}
}
