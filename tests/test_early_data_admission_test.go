package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-net-07"
)

func newTestAdmission() *impl.EarlyDataAdmission {
	return impl.NewEarlyDataAdmission(impl.Config{
		MaxTicketAge:    50,
		MaxClockSkew:    30,
		MaxEarlyBytes:   1000,
		ReplayRetention: 5,
		MaxGrants:       8,
		AllowedMethods:  map[string]bool{"GET": true, "HEAD": true},
	})
}

func mustIssue(t *testing.T, a *impl.EarlyDataAdmission, id, subject string, issuedAt, maxEarly, epoch int64) {
	t.Helper()
	if err := a.IssueGrant(id, subject, issuedAt, maxEarly, epoch); err != nil {
		t.Fatalf("IssueGrant(%s): %v", id, err)
	}
}

func mustEval(t *testing.T, a *impl.EarlyDataAdmission, req impl.EarlyRequest, now int64) impl.Verdict {
	t.Helper()
	v, err := a.Evaluate(req, now)
	if err != nil {
		t.Fatalf("Evaluate(%s): %v", req.GrantID, err)
	}
	return v
}

func TestIssueAndInspectGrant(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)

	g, ok := a.Grant("g1")
	if !ok {
		t.Fatal("g1 should exist")
	}
	if g.Subject != "alice" || g.IssuedAt != 100 || g.MaxEarlyData != 200 || g.Epoch != 1 {
		t.Fatalf("unexpected grant: %+v", g)
	}
	if g.Used || g.Revoked {
		t.Fatalf("new grant should be unused and unrevoked: %+v", g)
	}
	if got := a.Epoch(); got != 1 {
		t.Fatalf("Epoch = %d, want 1", got)
	}
	if got := a.Stats().Issued; got != 1 {
		t.Fatalf("Issued = %d, want 1", got)
	}
}

func TestDuplicateGrantRejected(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)
	if err := a.IssueGrant("g1", "bob", 100, 200, 1); !errors.Is(err, impl.ErrGrantExists) {
		t.Fatalf("duplicate IssueGrant error = %v, want ErrGrantExists", err)
	}
}

func TestInvalidGrantRejected(t *testing.T) {
	a := newTestAdmission()
	if err := a.IssueGrant("", "alice", 100, 200, 1); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("empty id error = %v, want ErrInvalidGrant", err)
	}
	if err := a.IssueGrant("g1", "", 100, 200, 1); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("empty subject error = %v, want ErrInvalidGrant", err)
	}
	if err := a.IssueGrant("g2", "alice", 100, 0, 1); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("zero budget error = %v, want ErrInvalidGrant", err)
	}
	if err := a.IssueGrant("g3", "alice", 100, 200, 2); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("epoch mismatch error = %v, want ErrInvalidGrant", err)
	}
}

func TestUnknownGrantFallsBack(t *testing.T) {
	a := newTestAdmission()
	v := mustEval(t, a, impl.EarlyRequest{GrantID: "missing", Method: "GET", BodyBytes: 10}, 100)
	if v.Action != impl.ActionFallback || v.Reason != "unknown_grant" {
		t.Fatalf("verdict = %+v, want fallback unknown_grant", v)
	}
	if got := a.Stats().Fallback; got != 1 {
		t.Fatalf("Fallback = %d, want 1", got)
	}
}

func TestAllowedEarlyRequestAccepted(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)

	v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 100}, 120)
	if v.Action != impl.ActionAccept || v.Subject != "alice" || v.AcceptedBytes != 100 {
		t.Fatalf("verdict = %+v, want accept for alice with 100 bytes", v)
	}
	g, ok := a.Grant("g1")
	if !ok || !g.Used || g.UsedAt != 120 {
		t.Fatalf("grant = %+v,%v, want used at 120", g, ok)
	}
	if got := a.Stats().Accepted; got != 1 {
		t.Fatalf("Accepted = %d, want 1", got)
	}
}

func TestConcurrentEvaluationSingleAccept(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)

	results := make(chan impl.Verdict, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := a.Evaluate(impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 10}, 120)
			if err != nil {
				results <- impl.Verdict{Action: impl.ActionFallback, Reason: "error"}
				return
			}
			results <- v
		}()
	}
	wg.Wait()
	close(results)

	accepts := 0
	fallbacks := 0
	for v := range results {
		switch v.Action {
		case impl.ActionAccept:
			accepts++
		case impl.ActionFallback:
			fallbacks++
		}
	}
	if accepts != 1 || fallbacks != 7 {
		t.Fatalf("accepts=%d fallbacks=%d, want 1/7", accepts, fallbacks)
	}
}

func TestDisallowedMethodFallsBack(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)
	v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "POST", BodyBytes: 10}, 120)
	if v.Action != impl.ActionFallback || v.Reason != "method" {
		t.Fatalf("verdict = %+v, want fallback method", v)
	}
}

func TestGrantByteBudget(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 50, 1)
	v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 51}, 120)
	if v.Action != impl.ActionFallback || v.Reason != "grant_budget" {
		t.Fatalf("verdict = %+v, want fallback grant_budget", v)
	}
}

func TestEpochByteBudget(t *testing.T) {
	a := impl.NewEarlyDataAdmission(impl.Config{
		MaxTicketAge: 50, MaxClockSkew: 30, MaxEarlyBytes: 100,
		ReplayRetention: 5, MaxGrants: 8,
		AllowedMethods: map[string]bool{"GET": true},
	})
	mustIssue(t, a, "g1", "alice", 100, 100, 1)
	mustIssue(t, a, "g2", "bob", 100, 100, 1)

	if v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 80}, 120); v.Action != impl.ActionAccept {
		t.Fatalf("first request = %+v, want accept", v)
	}
	v := mustEval(t, a, impl.EarlyRequest{GrantID: "g2", Method: "GET", BodyBytes: 30}, 120)
	if v.Action != impl.ActionFallback || v.Reason != "epoch_budget" {
		t.Fatalf("second request = %+v, want fallback epoch_budget", v)
	}
}

func TestExpiredGrantFallsBack(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)
	v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 10}, 151)
	if v.Action != impl.ActionFallback || v.Reason != "expired" {
		t.Fatalf("verdict = %+v, want fallback expired", v)
	}
}

func TestFutureIssueTimeRejected(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 200, 200, 1)
	if _, err := a.Evaluate(impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 10}, 100); !errors.Is(err, impl.ErrClockSkew) {
		t.Fatalf("future grant error = %v, want ErrClockSkew", err)
	}
}

func TestRevokeGrant(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)
	if err := a.RevokeGrant("g1"); err != nil {
		t.Fatalf("RevokeGrant: %v", err)
	}
	v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 10}, 120)
	if v.Action != impl.ActionFallback || v.Reason != "revoked" {
		t.Fatalf("verdict = %+v, want fallback revoked", v)
	}
	if err := a.RevokeGrant("g1"); err != nil {
		t.Fatalf("idempotent RevokeGrant: %v", err)
	}
	if got := a.Stats().Revoked; got != 1 {
		t.Fatalf("Revoked = %d, want 1", got)
	}
	if err := a.RevokeGrant("missing"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown RevokeGrant error = %v, want ErrGrantNotFound", err)
	}
}

func TestAdvanceEpoch(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 100, 200, 1)
	if err := a.AdvanceEpoch(2); err != nil {
		t.Fatalf("AdvanceEpoch(2): %v", err)
	}
	v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 10}, 120)
	if v.Action != impl.ActionFallback || v.Reason != "epoch" {
		t.Fatalf("old epoch verdict = %+v, want fallback epoch", v)
	}
	mustIssue(t, a, "g2", "bob", 100, 200, 2)
	if v := mustEval(t, a, impl.EarlyRequest{GrantID: "g2", Method: "GET", BodyBytes: 10}, 120); v.Action != impl.ActionAccept {
		t.Fatalf("new epoch verdict = %+v, want accept", v)
	}
	if err := a.AdvanceEpoch(2); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("repeat epoch error = %v, want ErrEpochOrder", err)
	}
	if err := a.AdvanceEpoch(1); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("backward epoch error = %v, want ErrEpochOrder", err)
	}
	if got := a.Epoch(); got != 2 {
		t.Fatalf("Epoch = %d, want 2", got)
	}
}

func TestGrantLimitAndMethodSet(t *testing.T) {
	a := impl.NewEarlyDataAdmission(impl.Config{
		MaxTicketAge: 50, MaxClockSkew: 30, MaxEarlyBytes: 1000,
		ReplayRetention: 5, MaxGrants: 2,
		AllowedMethods: map[string]bool{"GET": true},
	})
	mustIssue(t, a, "g1", "alice", 100, 200, 1)
	mustIssue(t, a, "g2", "bob", 100, 200, 1)
	if err := a.IssueGrant("g3", "carol", 100, 200, 1); !errors.Is(err, impl.ErrGrantLimit) {
		t.Fatalf("third IssueGrant error = %v, want ErrGrantLimit", err)
	}
	if err := a.SetAllowedMethods(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty method set error = %v, want ErrInvalidRequest", err)
	}
	if err := a.SetAllowedMethods([]string{"GET", "POST"}); err != nil {
		t.Fatalf("SetAllowedMethods: %v", err)
	}
	if v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "POST", BodyBytes: 10}, 120); v.Action != impl.ActionAccept {
		t.Fatalf("POST after method update = %+v, want accept", v)
	}
}

func TestSnapshotRestoreAndPrune(t *testing.T) {
	a := newTestAdmission()
	mustIssue(t, a, "g1", "alice", 0, 200, 1)
	mustIssue(t, a, "g2", "bob", 0, 200, 1)
	if v := mustEval(t, a, impl.EarlyRequest{GrantID: "g1", Method: "GET", BodyBytes: 100}, 10); v.Action != impl.ActionAccept {
		t.Fatalf("g1 verdict = %+v, want accept", v)
	}
	snap := a.Snapshot()
	if len(snap.Grants) != 2 || snap.EpochBytes != 100 || snap.Epoch != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if got := a.Prune(16); got != 1 {
		t.Fatalf("Prune = %d, want 1", got)
	}
	if _, ok := a.Grant("g1"); ok {
		t.Fatal("g1 should be pruned after its replay retention")
	}
	if _, ok := a.Grant("g2"); !ok {
		t.Fatal("g2 should remain")
	}
	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if g, ok := a.Grant("g1"); !ok || !g.Used {
		t.Fatalf("restored g1 = %+v,%v, want used grant", g, ok)
	}
	if got := a.Stats().Accepted; got != 1 {
		t.Fatalf("restored Accepted = %d, want 1", got)
	}
	bad := snap
	bad.Epoch = 0
	if err := a.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("invalid Restore error = %v, want ErrInvalidSnapshot", err)
	}
}
