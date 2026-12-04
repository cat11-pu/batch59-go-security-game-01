package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-02"
)

func newRaid() *impl.RaidLockoutArbiter {
	return impl.NewRaidLockoutArbiter(impl.LockoutConfig{
		MaxLockouts: 4,
		MaxMembers:  4,
		MaxBosses:   4,
	})
}

func startRaid(t *testing.T, a *impl.RaidLockoutArbiter, id, owner string, bosses ...string) impl.LockoutState {
	t.Helper()
	st, err := a.StartLockout(impl.LockoutSpec{LockoutID: id, OwnerID: owner, BossIDs: bosses})
	if err != nil {
		t.Fatalf("StartLockout(%q) failed: %v", id, err)
	}
	return st
}

func claimRaid(t *testing.T, a *impl.RaidLockoutArbiter, lockoutID, playerID, bossID string) impl.ClaimResult {
	t.Helper()
	res, err := a.ClaimBoss(lockoutID, playerID, bossID)
	if err != nil {
		t.Fatalf("ClaimBoss(%q,%q,%q) failed: %v", lockoutID, playerID, bossID, err)
	}
	return res
}

func TestStartLockoutEnrollsOwner(t *testing.T) {
	a := newRaid()
	st := startRaid(t, a, "lock-1", "owner", "boss-1", "boss-2")
	if st.LockoutID != "lock-1" || st.OwnerID != "owner" {
		t.Fatalf("lockout = %+v, want lock-1 by owner", st)
	}
	if st.State != impl.LockoutOpen || st.Generation != 1 || st.Extended {
		t.Fatalf("state = %+v, want open generation 1 not extended", st)
	}
	if len(st.BossIDs) != 2 || st.BossIDs[0] != "boss-1" || st.BossIDs[1] != "boss-2" {
		t.Fatalf("boss ids = %v, want boss-1 boss-2", st.BossIDs)
	}
	if len(st.Members) != 1 || st.Members[0] != "owner" {
		t.Fatalf("members = %v, want [owner]", st.Members)
	}
	if len(st.Claims) != 0 {
		t.Fatalf("claims = %v, want empty", st.Claims)
	}
	if got := a.LockoutCount(); got != 1 {
		t.Fatalf("lockout count = %d, want 1", got)
	}
	if got := a.CurrentGeneration(); got != 1 {
		t.Fatalf("generation = %d, want 1", got)
	}
}

func TestStartLockoutValidationAndLimits(t *testing.T) {
	a := impl.NewRaidLockoutArbiter(impl.LockoutConfig{MaxLockouts: 2, MaxMembers: 2, MaxBosses: 2})
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: " ", OwnerID: "p", BossIDs: []string{"b"}}); !errors.Is(err, impl.ErrInvalidLockout) {
		t.Fatalf("blank lockout error = %v, want ErrInvalidLockout", err)
	}
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: "l", OwnerID: " ", BossIDs: []string{"b"}}); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank owner error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: "l", OwnerID: "p"}); !errors.Is(err, impl.ErrInvalidBoss) {
		t.Fatalf("empty bosses error = %v, want ErrInvalidBoss", err)
	}
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: "l", OwnerID: "p", BossIDs: []string{"b1", "b1"}}); !errors.Is(err, impl.ErrDuplicateBoss) {
		t.Fatalf("duplicate boss error = %v, want ErrDuplicateBoss", err)
	}
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: "l", OwnerID: "p", BossIDs: []string{"b1", "b2", "b3"}}); !errors.Is(err, impl.ErrBossLimit) {
		t.Fatalf("boss limit error = %v, want ErrBossLimit", err)
	}
	startRaid(t, a, "l1", "p1", "b1")
	startRaid(t, a, "l2", "p2", "b1")
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: "l3", OwnerID: "p3", BossIDs: []string{"b1"}}); !errors.Is(err, impl.ErrLockoutLimit) {
		t.Fatalf("lockout limit error = %v, want ErrLockoutLimit", err)
	}
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: "l1", OwnerID: "p4", BossIDs: []string{"b1"}}); !errors.Is(err, impl.ErrLockoutExists) {
		t.Fatalf("duplicate lockout error = %v, want ErrLockoutExists", err)
	}
}

func TestJoinLockoutRules(t *testing.T) {
	a := impl.NewRaidLockoutArbiter(impl.LockoutConfig{MaxLockouts: 2, MaxMembers: 2, MaxBosses: 2})
	startRaid(t, a, "l1", "owner", "b1")
	st, err := a.JoinLockout("l1", "p1")
	if err != nil {
		t.Fatalf("JoinLockout failed: %v", err)
	}
	if len(st.Members) != 2 || st.Members[0] != "owner" || st.Members[1] != "p1" {
		t.Fatalf("members = %v, want owner/p1 sorted", st.Members)
	}
	again, err := a.JoinLockout("l1", "p1")
	if err != nil || len(again.Members) != 2 {
		t.Fatalf("idempotent join = %v, %v; want same members", again.Members, err)
	}
	if _, err := a.JoinLockout("l1", " "); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := a.JoinLockout("l1", "p2"); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("member limit error = %v, want ErrMemberLimit", err)
	}
	if _, err := a.JoinLockout("missing", "p1"); !errors.Is(err, impl.ErrLockoutNotFound) {
		t.Fatalf("missing lockout error = %v, want ErrLockoutNotFound", err)
	}
}

func TestLeaveLockoutKeepsClaimBinding(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "b1")
	if _, err := a.JoinLockout("l1", "p1"); err != nil {
		t.Fatalf("join failed: %v", err)
	}
	claimRaid(t, a, "l1", "p1", "b1")
	if err := a.LeaveLockout("l1", "p1"); err != nil {
		t.Fatalf("LeaveLockout failed: %v", err)
	}
	members, ok := a.Members("l1")
	if !ok || len(members) != 1 || members[0] != "owner" {
		t.Fatalf("members after leave = %v ok=%v, want [owner]", members, ok)
	}
	if binding, ok := a.PlayerBinding("p1"); !ok || binding.LockoutID != "l1" {
		t.Fatalf("binding after leave = %+v ok=%v, want l1", binding, ok)
	}
	if err := a.LeaveLockout("l1", "p1"); !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("repeat leave error = %v, want ErrNotMember", err)
	}
	if err := a.LeaveLockout("missing", "p1"); !errors.Is(err, impl.ErrLockoutNotFound) {
		t.Fatalf("missing leave error = %v, want ErrLockoutNotFound", err)
	}
}

func TestClaimBossBindsPlayer(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1", "boss-2")
	res := claimRaid(t, a, "l1", "owner", "boss-1")
	if !res.NewlyClaimed || res.ClaimCount != 1 {
		t.Fatalf("claim result = %+v, want newly claimed count 1", res)
	}
	if binding, ok := a.PlayerBinding("owner"); !ok || binding.LockoutID != "l1" || binding.Generation != 1 {
		t.Fatalf("binding = %+v ok=%v, want l1 generation 1", binding, ok)
	}
	if got, ok := a.BossClaims("l1", "boss-1"); !ok || got != 1 {
		t.Fatalf("boss claims = %d ok=%v, want 1", got, ok)
	}
	st, ok := a.Lockout("l1")
	if !ok || len(st.Claims["boss-1"]) != 1 || st.Claims["boss-1"][0] != "owner" {
		t.Fatalf("lockout claims = %+v ok=%v, want owner on boss-1", st.Claims, ok)
	}
}

func TestClaimBossIdempotent(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	first := claimRaid(t, a, "l1", "owner", "boss-1")
	second := claimRaid(t, a, "l1", "owner", "boss-1")
	if !first.NewlyClaimed || second.NewlyClaimed {
		t.Fatalf("claims = %+v then %+v, want first new second replay", first, second)
	}
	if second.ClaimCount != 1 {
		t.Fatalf("replay claim count = %d, want 1", second.ClaimCount)
	}
	if got, _ := a.BossClaims("l1", "boss-1"); got != 1 {
		t.Fatalf("boss claim count = %d, want 1", got)
	}
}

func TestCrossLockoutClaimAndAdmit(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	startRaid(t, a, "l2", "other", "boss-1")
	if _, err := a.JoinLockout("l1", "p1"); err != nil {
		t.Fatalf("join l1 failed: %v", err)
	}
	if _, err := a.JoinLockout("l2", "p1"); err != nil {
		t.Fatalf("join l2 failed: %v", err)
	}
	claimRaid(t, a, "l1", "p1", "boss-1")
	if _, err := a.ClaimBoss("l2", "p1", "boss-1"); !errors.Is(err, impl.ErrBoundElsewhere) {
		t.Fatalf("cross lockout claim error = %v, want ErrBoundElsewhere", err)
	}
	if err := a.Admit("l2", "p1"); !errors.Is(err, impl.ErrBoundElsewhere) {
		t.Fatalf("cross lockout admit error = %v, want ErrBoundElsewhere", err)
	}
	if err := a.Admit("l1", "p1"); err != nil {
		t.Fatalf("same lockout admit failed: %v", err)
	}
}

func TestAdmitRules(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	if err := a.Admit("l1", "free"); err != nil {
		t.Fatalf("unbound admit failed: %v", err)
	}
	if err := a.Admit("l1", " "); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if err := a.Admit("missing", "free"); !errors.Is(err, impl.ErrLockoutNotFound) {
		t.Fatalf("missing admit error = %v, want ErrLockoutNotFound", err)
	}
	startRaid(t, a, "l2", "owner2", "boss-1")
	if _, err := a.ExtendLockout("l2"); err != nil {
		t.Fatalf("extend failed: %v", err)
	}
	if _, err := a.AdvanceReset(); err != nil {
		t.Fatalf("AdvanceReset failed: %v", err)
	}
	if err := a.Admit("l1", "free"); !errors.Is(err, impl.ErrLockoutExpired) {
		t.Fatalf("expired admit error = %v, want ErrLockoutExpired", err)
	}
	if err := a.Admit("l2", "free"); err != nil {
		t.Fatalf("surviving admit failed: %v", err)
	}
}

func TestExtendLockoutOnce(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	st, err := a.ExtendLockout("l1")
	if err != nil || !st.Extended {
		t.Fatalf("extend = %+v, %v; want extended", st, err)
	}
	if _, err := a.ExtendLockout("l1"); !errors.Is(err, impl.ErrAlreadyExtended) {
		t.Fatalf("second extend error = %v, want ErrAlreadyExtended", err)
	}
	startRaid(t, a, "l2", "other", "boss-1")
	if _, err := a.AdvanceReset(); err != nil {
		t.Fatalf("AdvanceReset failed: %v", err)
	}
	if _, err := a.ExtendLockout("l2"); !errors.Is(err, impl.ErrLockoutExpired) {
		t.Fatalf("expired extend error = %v, want ErrLockoutExpired", err)
	}
}

func TestAdvanceResetExpiresAndSurvives(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	startRaid(t, a, "l2", "other", "boss-1")
	if _, err := a.JoinLockout("l1", "p1"); err != nil {
		t.Fatalf("join l1 failed: %v", err)
	}
	if _, err := a.JoinLockout("l2", "p2"); err != nil {
		t.Fatalf("join l2 failed: %v", err)
	}
	claimRaid(t, a, "l1", "p1", "boss-1")
	claimRaid(t, a, "l2", "p2", "boss-1")
	if _, err := a.ExtendLockout("l2"); err != nil {
		t.Fatalf("extend failed: %v", err)
	}
	report, err := a.AdvanceReset()
	if err != nil {
		t.Fatalf("AdvanceReset failed: %v", err)
	}
	if report.Generation != 2 || len(report.Expired) != 1 || report.Expired[0] != "l1" {
		t.Fatalf("report = %+v, want generation 2 expired l1", report)
	}
	if len(report.Survived) != 1 || report.Survived[0] != "l2" {
		t.Fatalf("survived = %v, want [l2]", report.Survived)
	}
	if report.ClearedBindings != 1 {
		t.Fatalf("cleared bindings = %d, want 1", report.ClearedBindings)
	}
	if _, ok := a.PlayerBinding("p1"); ok {
		t.Fatal("expired binding was not cleared")
	}
	if binding, ok := a.PlayerBinding("p2"); !ok || binding.LockoutID != "l2" {
		t.Fatalf("surviving binding = %+v ok=%v, want l2", binding, ok)
	}
	if st, _ := a.Lockout("l1"); st.State != impl.LockoutExpired {
		t.Fatalf("l1 state = %q, want expired", st.State)
	}
	if st, _ := a.Lockout("l2"); st.State != impl.LockoutOpen || !st.Extended {
		t.Fatalf("l2 state = %+v, want open extended", st)
	}
	if got := a.LockoutCount(); got != 1 {
		t.Fatalf("live lockout count = %d, want 1", got)
	}
}

func TestStartAfterResetAndExpiredActions(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	if _, err := a.AdvanceReset(); err != nil {
		t.Fatalf("AdvanceReset failed: %v", err)
	}
	st := startRaid(t, a, "l2", "owner2", "boss-1")
	if st.Generation != 2 {
		t.Fatalf("new lockout generation = %d, want 2", st.Generation)
	}
	if _, err := a.StartLockout(impl.LockoutSpec{LockoutID: "l1", OwnerID: "p", BossIDs: []string{"boss-1"}}); !errors.Is(err, impl.ErrLockoutExists) {
		t.Fatalf("reuse expired id error = %v, want ErrLockoutExists", err)
	}
	if _, err := a.ClaimBoss("l1", "owner", "boss-1"); !errors.Is(err, impl.ErrLockoutExpired) {
		t.Fatalf("claim expired error = %v, want ErrLockoutExpired", err)
	}
	if err := a.Admit("l1", "owner"); !errors.Is(err, impl.ErrLockoutExpired) {
		t.Fatalf("admit expired error = %v, want ErrLockoutExpired", err)
	}
}

func TestMembersAndClaimsReturnCopies(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	if _, err := a.JoinLockout("l1", "p1"); err != nil {
		t.Fatalf("join failed: %v", err)
	}
	claimRaid(t, a, "l1", "owner", "boss-1")
	claimRaid(t, a, "l1", "p1", "boss-1")
	members, ok := a.Members("l1")
	if !ok || len(members) != 2 || members[0] != "owner" || members[1] != "p1" {
		t.Fatalf("members = %v ok=%v, want owner/p1", members, ok)
	}
	members[0] = "mutated"
	again, _ := a.Members("l1")
	if again[0] != "owner" {
		t.Fatalf("members copy mutated: %v", again)
	}
	if got, ok := a.BossClaims("l1", "boss-1"); !ok || got != 2 {
		t.Fatalf("boss claims = %d ok=%v, want 2", got, ok)
	}
	if _, ok := a.BossClaims("l1", "boss-missing"); ok {
		t.Fatal("unknown boss reported as present")
	}
	if _, ok := a.Members("missing"); ok {
		t.Fatal("unknown lockout reported members")
	}
}

func TestSnapshotRestorePreservesLockouts(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	if _, err := a.ExtendLockout("l1"); err != nil {
		t.Fatalf("extend failed: %v", err)
	}
	if _, err := a.AdvanceReset(); err != nil {
		t.Fatalf("AdvanceReset failed: %v", err)
	}
	startRaid(t, a, "l2", "other", "boss-1")
	if _, err := a.JoinLockout("l1", "p1"); err != nil {
		t.Fatalf("join p1 failed: %v", err)
	}
	if _, err := a.JoinLockout("l2", "p2"); err != nil {
		t.Fatalf("join p2 failed: %v", err)
	}
	claimRaid(t, a, "l1", "p1", "boss-1")
	claimRaid(t, a, "l2", "p2", "boss-1")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRaid()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CurrentGeneration(); got != 2 {
		t.Fatalf("restored generation = %d, want 2", got)
	}
	if got := restored.LockoutCount(); got != 2 {
		t.Fatalf("restored lockout count = %d, want 2", got)
	}
	st, ok := restored.Lockout("l1")
	if !ok || st.State != impl.LockoutOpen || !st.Extended {
		t.Fatalf("restored l1 = %+v ok=%v, want open extended", st, ok)
	}
	if binding, ok := restored.PlayerBinding("p1"); !ok || binding.LockoutID != "l1" {
		t.Fatalf("restored binding = %+v ok=%v, want l1", binding, ok)
	}
	if got, _ := restored.BossClaims("l1", "boss-1"); got != 1 {
		t.Fatalf("restored claims = %d, want 1", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	claimRaid(t, a, "l1", "owner", "boss-1")
	if err := a.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := a.LockoutCount(); got != 1 {
		t.Fatalf("lockout count after bad restore = %d, want 1", got)
	}
	if binding, ok := a.PlayerBinding("owner"); !ok || binding.LockoutID != "l1" {
		t.Fatalf("binding after bad restore = %+v ok=%v, want l1", binding, ok)
	}
}

func TestConcurrentClaimSingleBinding(t *testing.T) {
	a := newRaid()
	startRaid(t, a, "l1", "owner", "boss-1")
	startRaid(t, a, "l2", "other", "boss-1")
	if _, err := a.JoinLockout("l1", "p1"); err != nil {
		t.Fatalf("join l1 failed: %v", err)
	}
	if _, err := a.JoinLockout("l2", "p1"); err != nil {
		t.Fatalf("join l2 failed: %v", err)
	}
	const workers = 20
	var wg sync.WaitGroup
	results := make(chan impl.ClaimResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			lockoutID := "l1"
			if n%2 == 1 {
				lockoutID = "l2"
			}
			res, err := a.ClaimBoss(lockoutID, "p1", "boss-1")
			results <- res
			errs <- err
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	newClaims := 0
	for err := range errs {
		if err != nil && !errors.Is(err, impl.ErrBoundElsewhere) {
			t.Fatalf("concurrent claim error = %v", err)
		}
	}
	for res := range results {
		if res.NewlyClaimed {
			newClaims++
		}
	}
	if newClaims != 1 {
		t.Fatalf("new claims = %d, want 1", newClaims)
	}
	binding, ok := a.PlayerBinding("p1")
	if !ok {
		t.Fatal("player has no binding after concurrent claim")
	}
	count := 0
	for _, id := range []string{"l1", "l2"} {
		if got, _ := a.BossClaims(id, "boss-1"); got > 0 {
			count += got
		}
	}
	if count != 1 || binding.LockoutID == "" {
		t.Fatalf("claimed lockouts = %d binding = %+v, want exactly one", count, binding)
	}
}
