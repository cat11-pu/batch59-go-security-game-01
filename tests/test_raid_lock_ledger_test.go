package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-09"
)

func newLedger() *impl.RaidLockLedger {
	return impl.NewRaidLockLedger(impl.Config{
		MaxMembers:    4,
		MaxExtensions: 2,
		MaxBosses:     5,
	})
}

func mustLock(t *testing.T, l *impl.RaidLockLedger, lockID, instanceID string, bosses ...string) impl.LockView {
	t.Helper()
	v, err := l.CreateLock(lockID, instanceID, bosses)
	if err != nil {
		t.Fatalf("create lock %s: %v", lockID, err)
	}
	return v
}

func TestCreateLockReturnsOrderedPlan(t *testing.T) {
	l := newLedger()
	if l.CurrentWeek() != 1 {
		t.Fatalf("current week = %d, want 1", l.CurrentWeek())
	}
	v := mustLock(t, l, "L1", "I1", "b1", "b2", "b3")
	if v.ID != "L1" || v.InstanceID != "I1" || v.Week != 1 {
		t.Fatalf("unexpected lock view: %+v", v)
	}
	if len(v.Bosses) != 3 || v.Bosses[0].ID != "b1" || v.Bosses[2].ID != "b3" {
		t.Fatalf("boss plan not preserved: %+v", v.Bosses)
	}
	if len(v.Members) != 0 || v.Sealed || v.Extensions != 0 {
		t.Fatalf("new lock has unexpected state: %+v", v)
	}
}

func TestCreateLockValidatesInputs(t *testing.T) {
	l := newLedger()
	if _, err := l.CreateLock("", "I1", []string{"b1"}); !errors.Is(err, impl.ErrInvalidLock) {
		t.Fatalf("empty lock err = %v, want ErrInvalidLock", err)
	}
	if _, err := l.CreateLock("L1", "", []string{"b1"}); !errors.Is(err, impl.ErrInvalidInstance) {
		t.Fatalf("empty instance err = %v, want ErrInvalidInstance", err)
	}
	if _, err := l.CreateLock("L1", "I1", nil); !errors.Is(err, impl.ErrInvalidBoss) {
		t.Fatalf("empty plan err = %v, want ErrInvalidBoss", err)
	}
	if _, err := l.CreateLock("L1", "I1", []string{"b1", "b1"}); !errors.Is(err, impl.ErrInvalidBoss) {
		t.Fatalf("duplicate boss err = %v, want ErrInvalidBoss", err)
	}
	mustLock(t, l, "L1", "I1", "b1")
	if _, err := l.CreateLock("L1", "I2", []string{"b1"}); !errors.Is(err, impl.ErrLockExists) {
		t.Fatalf("duplicate lock err = %v, want ErrLockExists", err)
	}
}

func TestInvalidConfigRejected(t *testing.T) {
	l := impl.NewRaidLockLedger(impl.Config{MaxMembers: 0, MaxExtensions: 1, MaxBosses: 2})
	if _, err := l.CreateLock("L1", "I1", []string{"b1"}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config err = %v, want ErrInvalidConfig", err)
	}
	if err := l.BindPlayer("L1", "p1"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("bind with invalid config err = %v, want ErrInvalidConfig", err)
	}
}

func TestBindPlayerEnforcesMembership(t *testing.T) {
	l := impl.NewRaidLockLedger(impl.Config{MaxMembers: 2, MaxExtensions: 1, MaxBosses: 3})
	mustLock(t, l, "L1", "I1", "b1", "b2")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind p1: %v", err)
	}
	if err := l.BindPlayer("L1", "p2"); err != nil {
		t.Fatalf("bind p2: %v", err)
	}
	if err := l.BindPlayer("L1", "p1"); !errors.Is(err, impl.ErrAlreadyBound) {
		t.Fatalf("duplicate bind err = %v, want ErrAlreadyBound", err)
	}
	if err := l.BindPlayer("L1", "p3"); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("member limit err = %v, want ErrMemberLimit", err)
	}
	v, ok := l.LockView("L1")
	if !ok {
		t.Fatal("lock missing after bind")
	}
	if len(v.Members) != 2 || v.Members[0] != "p1" || v.Members[1] != "p2" {
		t.Fatalf("members = %+v, want [p1 p2]", v.Members)
	}
}

func TestPlayerCannotBindTwoLocksInSameWeek(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1")
	mustLock(t, l, "L2", "I1", "b1")
	mustLock(t, l, "L3", "I2", "b1")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind first lock: %v", err)
	}
	if err := l.BindPlayer("L2", "p1"); !errors.Is(err, impl.ErrInstanceConflict) {
		t.Fatalf("second lock err = %v, want ErrInstanceConflict", err)
	}
	if err := l.BindPlayer("L3", "p1"); err != nil {
		t.Fatalf("other instance bind: %v", err)
	}
	if id, ok := l.PlayerLock("I1", "p1"); !ok || id != "L1" {
		t.Fatalf("player lock = %q,%v, want L1,true", id, ok)
	}
}

func TestKillMustFollowBossOrder(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1", "b2", "b3")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if _, err := l.RecordKill("L1", "b2", "r0"); !errors.Is(err, impl.ErrBossOrder) {
		t.Fatalf("out of order err = %v, want ErrBossOrder", err)
	}
	if _, err := l.RecordKill("L1", "ghost", "r0"); !errors.Is(err, impl.ErrBossUnknown) {
		t.Fatalf("unknown boss err = %v, want ErrBossUnknown", err)
	}
	if res, err := l.RecordKill("L1", "b1", "r1"); err != nil || !res.Accepted || res.Killed != 1 {
		t.Fatalf("first kill = %+v, %v", res, err)
	}
	if _, err := l.RecordKill("L1", "b1", "r2"); !errors.Is(err, impl.ErrBossAlreadyKilled) {
		t.Fatalf("repeat kill err = %v, want ErrBossAlreadyKilled", err)
	}
	if res, err := l.RecordKill("L1", "b2", "r3"); err != nil || res.Killed != 2 {
		t.Fatalf("second kill = %+v, %v", res, err)
	}
}

func TestKillRequestIsIdempotent(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1", "b2")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	first, err := l.RecordKill("L1", "b1", "same")
	if err != nil || first.Duplicate || first.Killed != 1 {
		t.Fatalf("first kill = %+v, %v", first, err)
	}
	again, err := l.RecordKill("L1", "b1", "same")
	if err != nil || !again.Duplicate || again.Killed != 1 {
		t.Fatalf("repeat kill = %+v, %v", again, err)
	}
	if _, err := l.RecordKill("L1", "b2", "same"); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("request conflict err = %v, want ErrRequestConflict", err)
	}
	if _, err := l.RecordKill("L1", "b2", "other"); err != nil {
		t.Fatalf("second boss: %v", err)
	}
}

func TestKillCreditsBoundMembersOnly(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1", "b2")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind p1: %v", err)
	}
	if _, err := l.RecordKill("L1", "b1", "r1"); err != nil {
		t.Fatalf("kill b1: %v", err)
	}
	if err := l.BindPlayer("L1", "p2"); err != nil {
		t.Fatalf("bind p2: %v", err)
	}
	c1, ok := l.MemberCredits("L1", "p1")
	if !ok || c1 != 1 {
		t.Fatalf("p1 credits = %d,%v, want 1,true", c1, ok)
	}
	c2, ok := l.MemberCredits("L1", "p2")
	if !ok || c2 != 0 {
		t.Fatalf("late member credits = %d,%v, want 0,true", c2, ok)
	}
	if _, err := l.RecordKill("L1", "b2", "r2"); err != nil {
		t.Fatalf("kill b2: %v", err)
	}
	if c2, _ := l.MemberCredits("L1", "p2"); c2 != 1 {
		t.Fatalf("late member credits after next kill = %d, want 1", c2)
	}
}

func TestLeaveLockRules(t *testing.T) {
	l := impl.NewRaidLockLedger(impl.Config{MaxMembers: 1, MaxExtensions: 1, MaxBosses: 3})
	mustLock(t, l, "L1", "I1", "b1", "b2")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind p1: %v", err)
	}
	if err := l.LeaveLock("L1", "p1"); err != nil {
		t.Fatalf("leave before kills: %v", err)
	}
	if err := l.BindPlayer("L1", "p2"); err != nil {
		t.Fatalf("bind p2 after leave: %v", err)
	}
	if err := l.LeaveLock("L1", "p1"); !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("leave non-member err = %v, want ErrNotMember", err)
	}
	if _, err := l.RecordKill("L1", "b1", "r1"); err != nil {
		t.Fatalf("kill b1: %v", err)
	}
	if err := l.LeaveLock("L1", "p2"); !errors.Is(err, impl.ErrLockStarted) {
		t.Fatalf("leave after kill err = %v, want ErrLockStarted", err)
	}
}

func TestExtendLockKeepsProgress(t *testing.T) {
	l := impl.NewRaidLockLedger(impl.Config{MaxMembers: 3, MaxExtensions: 2, MaxBosses: 3})
	mustLock(t, l, "L1", "I1", "b1", "b2")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if _, err := l.RecordKill("L1", "b1", "r1"); err != nil {
		t.Fatalf("kill b1: %v", err)
	}
	v, err := l.ExtendLock("L1")
	if err != nil {
		t.Fatalf("extend: %v", err)
	}
	if v.Week != 2 || v.Extensions != 1 || len(v.Members) != 1 {
		t.Fatalf("extended view = %+v", v)
	}
	if !v.Bosses[0].Killed || v.Bosses[1].Killed {
		t.Fatalf("progress not preserved: %+v", v.Bosses)
	}
	if _, err := l.AdvanceWeek(2); err != nil {
		t.Fatalf("advance to week 2: %v", err)
	}
	if _, err := l.RecordKill("L1", "b2", "r2"); err != nil {
		t.Fatalf("kill b2 after extend: %v", err)
	}
	if v, err := l.ExtendLock("L1"); err != nil || v.Week != 3 || v.Extensions != 2 {
		t.Fatalf("second extend = %+v, %v", v, err)
	}
	if _, err := l.AdvanceWeek(3); err != nil {
		t.Fatalf("advance to week 3: %v", err)
	}
	if _, err := l.ExtendLock("L1"); !errors.Is(err, impl.ErrExtensionLimit) {
		t.Fatalf("extension limit err = %v, want ErrExtensionLimit", err)
	}
}

func TestAdvanceWeekSealsOldLocks(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	sealed, err := l.AdvanceWeek(2)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(sealed) != 1 || sealed[0].ID != "L1" || !sealed[0].Sealed {
		t.Fatalf("sealed = %+v", sealed)
	}
	if err := l.BindPlayer("L1", "p2"); !errors.Is(err, impl.ErrLockSealed) {
		t.Fatalf("bind sealed err = %v, want ErrLockSealed", err)
	}
	mustLock(t, l, "L2", "I1", "b1")
	if err := l.BindPlayer("L2", "p1"); err != nil {
		t.Fatalf("bind new week lock: %v", err)
	}
}

func TestConcurrentKillHasSingleCount(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1", "b2")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	var wg sync.WaitGroup
	results := make([]impl.KillResult, 16)
	errs := make([]error, 16)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = l.RecordKill("L1", "b1", "same-request")
		}(i)
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("concurrent kill %d err = %v", i, errs[i])
		}
	}
	if st := l.Stats(); st.Kills != 1 {
		t.Fatalf("kill count = %d, want 1", st.Kills)
	}
	credits, _ := l.MemberCredits("L1", "p1")
	if credits != 1 {
		t.Fatalf("credits = %d, want 1", credits)
	}
}

func TestLocksAndStatsAreDeterministic(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L2", "I1", "b1")
	mustLock(t, l, "L1", "I2", "b1")
	mustLock(t, l, "L0", "I1", "b1")
	for _, id := range []string{"L0", "L1", "L2"} {
		if err := l.BindPlayer(id, "p-"+id); err != nil {
			t.Fatalf("bind %s: %v", id, err)
		}
	}
	if _, err := l.AdvanceWeek(2); err != nil {
		t.Fatalf("advance: %v", err)
	}
	mustLock(t, l, "L3", "I3", "b1", "b2")
	if err := l.BindPlayer("L3", "p-L3"); err != nil {
		t.Fatalf("bind L3: %v", err)
	}
	locks := l.Locks()
	if len(locks) != 4 {
		t.Fatalf("locks = %d, want 4", len(locks))
	}
	if locks[0].ID != "L0" || locks[1].ID != "L2" || locks[2].ID != "L1" || locks[3].ID != "L3" {
		t.Fatalf("lock order = %s,%s,%s,%s", locks[0].ID, locks[1].ID, locks[2].ID, locks[3].ID)
	}
	st := l.Stats()
	if st.Locks != 4 || st.Active != 1 || st.Sealed != 3 || st.Members != 4 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestSnapshotRestorePreservesProgress(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1", "b2")
	if err := l.BindPlayer("L1", "p1"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if _, err := l.RecordKill("L1", "b1", "r1"); err != nil {
		t.Fatalf("kill: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if _, err := l.RecordKill("L1", "b2", "r2"); err != nil {
		t.Fatalf("kill b2: %v", err)
	}
	if err := l.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	v, ok := l.LockView("L1")
	if !ok || v.Bosses[1].Killed {
		t.Fatalf("restored view = %+v,%v", v, ok)
	}
	if credits, _ := l.MemberCredits("L1", "p1"); credits != 1 {
		t.Fatalf("restored credits = %d, want 1", credits)
	}
	if _, err := l.RecordKill("L1", "b2", "r2"); err != nil {
		t.Fatalf("kill after restore: %v", err)
	}
}

func TestBadSnapshotKeepsState(t *testing.T) {
	l := newLedger()
	mustLock(t, l, "L1", "I1", "b1")
	if err := l.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	if _, ok := l.LockView("L1"); !ok {
		t.Fatal("existing lock lost after bad restore")
	}
}
