package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-16"
)

const renewalNow int64 = 1000

func newRenewalRegistry(t *testing.T, idle, absolute int64, max int) *impl.SessionRenewalRegistry {
	t.Helper()
	r, err := impl.NewSessionRenewalRegistry(impl.RenewalPolicy{IdleSeconds: idle, AbsoluteSeconds: absolute, MaxRenewals: max})
	if err != nil {
		t.Fatalf("NewSessionRenewalRegistry failed: %v", err)
	}
	return r
}

func mustOpenSession(t *testing.T, r *impl.SessionRenewalRegistry, sessionID, subject string, now int64) impl.SessionView {
	t.Helper()
	view, err := r.Open(sessionID, subject, now)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", sessionID, err)
	}
	return view
}

func TestNewSessionRenewalRegistryRejectsInvalidPolicy(t *testing.T) {
	cases := []impl.RenewalPolicy{
		{IdleSeconds: 0, AbsoluteSeconds: 100, MaxRenewals: 1},
		{IdleSeconds: 30, AbsoluteSeconds: 0, MaxRenewals: 1},
		{IdleSeconds: 30, AbsoluteSeconds: 100, MaxRenewals: -1},
	}
	for i, policy := range cases {
		if _, err := impl.NewSessionRenewalRegistry(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("policy %d error = %v, want ErrInvalidPolicy", i, err)
		}
	}
	r := newRenewalRegistry(t, 30, 100, 2)
	if got := r.Policy(); got.IdleSeconds != 30 || got.AbsoluteSeconds != 100 || got.MaxRenewals != 2 {
		t.Fatalf("Policy() = %+v, want the configured policy", got)
	}
}

func TestOpenValidationAndDuplicate(t *testing.T) {
	r := newRenewalRegistry(t, 30, 100, 2)
	if _, err := r.Open("", "alice", renewalNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.Open("s1", "", renewalNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	if _, err := r.Open("s1", "bob", renewalNow); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
}

func TestOpenComputesDeadlines(t *testing.T) {
	r := newRenewalRegistry(t, 30, 100, 2)
	view := mustOpenSession(t, r, "s1", "alice", renewalNow)
	if view.SessionID != "s1" || view.Subject != "alice" || view.OpenedAt != renewalNow {
		t.Fatalf("open view = %+v, want s1/alice opened at %d", view, renewalNow)
	}
	if view.IdleDeadline != renewalNow+30 || view.AbsoluteDeadline != renewalNow+100 {
		t.Fatalf("deadlines = %d/%d, want %d/%d", view.IdleDeadline, view.AbsoluteDeadline, renewalNow+30, renewalNow+100)
	}
	if view.RenewalsLeft != 2 || view.Closed {
		t.Fatalf("renewals/closed = %d/%v, want 2/false", view.RenewalsLeft, view.Closed)
	}
}

func TestRenewExtendsIdleDeadline(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 3)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	view, err := r.Renew("s1", "req-1", renewalNow+30)
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if view.IdleDeadline != renewalNow+90 {
		t.Fatalf("idle deadline = %d, want %d", view.IdleDeadline, renewalNow+90)
	}
	if view.AbsoluteDeadline != renewalNow+1000 {
		t.Fatalf("absolute deadline = %d, want %d", view.AbsoluteDeadline, renewalNow+1000)
	}
	if view.RenewalsLeft != 2 {
		t.Fatalf("renewals left = %d, want 2", view.RenewalsLeft)
	}
}

func TestRenewNeverPassesAbsoluteDeadline(t *testing.T) {
	r := newRenewalRegistry(t, 100, 120, 3)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	view, err := r.Renew("s1", "req-1", renewalNow+99)
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if view.IdleDeadline != renewalNow+120 || view.AbsoluteDeadline != renewalNow+120 {
		t.Fatalf("deadlines = %d/%d, want both %d", view.IdleDeadline, view.AbsoluteDeadline, renewalNow+120)
	}
}

func TestRenewalBudgetExhausted(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 2)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	if _, err := r.Renew("s1", "req-1", renewalNow+10); err != nil {
		t.Fatalf("first renew failed: %v", err)
	}
	if _, err := r.Renew("s1", "req-2", renewalNow+20); err != nil {
		t.Fatalf("second renew failed: %v", err)
	}
	if _, err := r.Renew("s1", "req-3", renewalNow+30); !errors.Is(err, impl.ErrRenewalBudget) {
		t.Fatalf("third renew error = %v, want ErrRenewalBudget", err)
	}
	view, err := r.Inspect("s1", renewalNow+30)
	if err != nil {
		t.Fatalf("Inspect after budget failed: %v", err)
	}
	if view.IdleDeadline != renewalNow+80 || view.RenewalsLeft != 0 {
		t.Fatalf("view after budget = %+v, want deadline %d and zero renewals", view, renewalNow+80)
	}
}

func TestRenewAfterIdleExpiryRejected(t *testing.T) {
	r := newRenewalRegistry(t, 30, 1000, 2)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	if _, err := r.Renew("s1", "req-1", renewalNow+40); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("idle expired renew error = %v, want ErrSessionExpired", err)
	}
}

func TestRenewAfterCloseRejected(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 2)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	if err := r.Close("s1", "logout", renewalNow+10); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := r.Renew("s1", "req-1", renewalNow+20); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("renew after close error = %v, want ErrSessionClosed", err)
	}
	if _, err := r.Inspect("s1", renewalNow+20); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("inspect after close error = %v, want ErrSessionClosed", err)
	}
}

func TestCloseSameReasonIsIdempotent(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 2)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	if err := r.Close("s1", "logout", renewalNow+10); err != nil {
		t.Fatalf("first close failed: %v", err)
	}
	if err := r.Close("s1", "logout", renewalNow+20); err != nil {
		t.Fatalf("repeat close error = %v, want nil", err)
	}
	if err := r.Close("s1", "revoked", renewalNow+30); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("close with other reason error = %v, want ErrSessionClosed", err)
	}
}

func TestRequestIDIsIdempotent(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 3)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	first, err := r.Renew("s1", "req-1", renewalNow+10)
	if err != nil {
		t.Fatalf("first renew failed: %v", err)
	}
	second, err := r.Renew("s1", "req-1", renewalNow+30)
	if err != nil {
		t.Fatalf("repeat renew failed: %v", err)
	}
	if second.IdleDeadline != first.IdleDeadline || second.RenewalsLeft != first.RenewalsLeft {
		t.Fatalf("repeat view = %+v, want the recorded %+v", second, first)
	}
	view, err := r.Inspect("s1", renewalNow+30)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.IdleDeadline != renewalNow+70 || view.RenewalsLeft != 2 {
		t.Fatalf("view after replay = %+v, want deadline %d and two renewals", view, renewalNow+70)
	}
}

func TestInspectDoesNotConsumeBudget(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 3)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	view, err := r.Inspect("s1", renewalNow+10)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.RenewalsLeft != 3 {
		t.Fatalf("renewals after inspect = %d, want 3", view.RenewalsLeft)
	}
	renewed, err := r.Renew("s1", "req-1", renewalNow+20)
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if renewed.RenewalsLeft != 2 {
		t.Fatalf("renewals after renew = %d, want 2", renewed.RenewalsLeft)
	}
}

func TestConcurrentSameRequestConsumesOnce(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 3)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.SessionView, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, err := r.Renew("s1", "same-request", renewalNow+10)
			results <- view
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent renew error = %v, want nil", err)
		}
	}
	for view := range results {
		if view.IdleDeadline != renewalNow+70 || view.RenewalsLeft != 2 {
			t.Fatalf("concurrent view = %+v, want deadline %d and two renewals", view, renewalNow+70)
		}
	}
}

func TestConcurrentDistinctRequestsHonorBudget(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 5)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := r.Renew("s1", fmt.Sprintf("req-%02d", index), renewalNow+10)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success := 0
	budget := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrRenewalBudget):
			budget++
		default:
			t.Fatalf("unexpected concurrent renew error = %v", err)
		}
	}
	if success != 5 || budget != workers-5 {
		t.Fatalf("concurrent outcomes = %d success / %d budget, want 5 / %d", success, budget, workers-5)
	}
	view, err := r.Inspect("s1", renewalNow+10)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.RenewalsLeft != 0 || view.IdleDeadline != renewalNow+70 {
		t.Fatalf("view after concurrent renewals = %+v, want zero renewals and deadline %d", view, renewalNow+70)
	}
}

func TestSweepAndListBySubject(t *testing.T) {
	r := newRenewalRegistry(t, 30, 1000, 1)
	mustOpenSession(t, r, "s-b", "alice", renewalNow)
	mustOpenSession(t, r, "s-a", "alice", renewalNow)
	mustOpenSession(t, r, "s-c", "alice", renewalNow)
	mustOpenSession(t, r, "s-live", "bob", renewalNow+30)
	list := r.ListBySubject("alice", renewalNow)
	if len(list) != 3 || list[0].SessionID != "s-a" || list[1].SessionID != "s-b" || list[2].SessionID != "s-c" {
		t.Fatalf("list = %+v, want s-a, s-b, s-c", list)
	}
	if got := r.Sweep(renewalNow + 40); got != 3 {
		t.Fatalf("Sweep = %d, want 3", got)
	}
	if got := r.Sweep(renewalNow + 40); got != 0 {
		t.Fatalf("second Sweep = %d, want 0", got)
	}
	if list := r.ListBySubject("alice", renewalNow+40); len(list) != 0 {
		t.Fatalf("alice list after sweep = %+v, want empty", list)
	}
	if list := r.ListBySubject("bob", renewalNow+40); len(list) != 1 {
		t.Fatalf("bob list after sweep = %+v, want one session", list)
	}
	stats := r.Stats()
	if stats.Active != 1 || stats.ExpiredIdle != 3 {
		t.Fatalf("stats = %+v, want 1 active and 3 idle expiries", stats)
	}
}

func TestSnapshotRestorePreservesBudget(t *testing.T) {
	r := newRenewalRegistry(t, 60, 1000, 3)
	mustOpenSession(t, r, "s1", "alice", renewalNow)
	if _, err := r.Renew("s1", "req-1", renewalNow+10); err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRenewalRegistry(t, 60, 1000, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.Inspect("s1", renewalNow+20)
	if err != nil {
		t.Fatalf("Inspect after restore failed: %v", err)
	}
	if view.IdleDeadline != renewalNow+70 || view.RenewalsLeft != 2 {
		t.Fatalf("restored view = %+v, want deadline %d and two renewals", view, renewalNow+70)
	}
	replayed, err := restored.Renew("s1", "req-1", renewalNow+40)
	if err != nil {
		t.Fatalf("replay after restore failed: %v", err)
	}
	if replayed.IdleDeadline != renewalNow+70 || replayed.RenewalsLeft != 2 {
		t.Fatalf("replayed view = %+v, want the recorded renewal", replayed)
	}
	renewed, err := restored.Renew("s1", "req-2", renewalNow+40)
	if err != nil {
		t.Fatalf("renew after restore failed: %v", err)
	}
	if renewed.IdleDeadline != renewalNow+100 || renewed.RenewalsLeft != 1 {
		t.Fatalf("renewed view = %+v, want deadline %d and one renewal", renewed, renewalNow+100)
	}
	if err := restored.Restore([]byte("broken-session-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	after, err := restored.Inspect("s1", renewalNow+40)
	if err != nil {
		t.Fatalf("Inspect after bad restore failed: %v", err)
	}
	if after.RenewalsLeft != 1 || after.IdleDeadline != renewalNow+100 {
		t.Fatalf("view after bad restore = %+v, want state preserved", after)
	}
}
