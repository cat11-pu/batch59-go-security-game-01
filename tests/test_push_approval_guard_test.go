package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-18"
)

const pushNow int64 = 1000

func newPushGuard(t *testing.T, challengeSeconds, grantSeconds int64, attempts, pending int) *impl.PushApprovalGuard {
	t.Helper()
	g, err := impl.NewPushApprovalGuard(impl.PushConfig{
		ChallengeSeconds:     challengeSeconds,
		GrantSeconds:         grantSeconds,
		MaxAttempts:          attempts,
		MaxPendingPerSubject: pending,
	})
	if err != nil {
		t.Fatalf("NewPushApprovalGuard failed: %v", err)
	}
	return g
}

func mustRegisterDevice(t *testing.T, g *impl.PushApprovalGuard, subject, device string) {
	t.Helper()
	if err := g.RegisterDevice(subject, device); err != nil {
		t.Fatalf("RegisterDevice(%q, %q) failed: %v", subject, device, err)
	}
}

func mustStartChallenge(t *testing.T, g *impl.PushApprovalGuard, subject, device, requestID string, now int64) impl.ChallengeView {
	t.Helper()
	view, err := g.Start(subject, device, requestID, now)
	if err != nil {
		t.Fatalf("Start(%q, %q, %q) failed: %v", subject, device, requestID, err)
	}
	return view
}

func challengeNumber(t *testing.T, g *impl.PushApprovalGuard, challengeID string) string {
	t.Helper()
	number, err := g.Number(challengeID)
	if err != nil {
		t.Fatalf("Number(%q) failed: %v", challengeID, err)
	}
	return number
}

func wrongNumber(t *testing.T, g *impl.PushApprovalGuard, challengeID string) string {
	t.Helper()
	number := challengeNumber(t, g, challengeID)
	if number == "00" {
		return "11"
	}
	return "00"
}

func TestNewPushGuardRejectsInvalidConfigAndRegistersDevices(t *testing.T) {
	invalid := []impl.PushConfig{
		{ChallengeSeconds: 0, GrantSeconds: 60, MaxAttempts: 3, MaxPendingPerSubject: 1},
		{ChallengeSeconds: 30, GrantSeconds: 0, MaxAttempts: 3, MaxPendingPerSubject: 1},
		{ChallengeSeconds: 30, GrantSeconds: 60, MaxAttempts: 0, MaxPendingPerSubject: 1},
		{ChallengeSeconds: 30, GrantSeconds: 60, MaxAttempts: 3, MaxPendingPerSubject: 0},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewPushApprovalGuard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	g := newPushGuard(t, 30, 60, 3, 2)
	if err := g.RegisterDevice("", "d1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterDevice("alice", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterDevice(t, g, "alice", "d1")
	if err := g.RegisterDevice("alice", "d1"); !errors.Is(err, impl.ErrDeviceExists) {
		t.Fatalf("duplicate device error = %v, want ErrDeviceExists", err)
	}
	if err := g.RegisterDevice("bob", "d1"); !errors.Is(err, impl.ErrDeviceOwned) {
		t.Fatalf("owned device error = %v, want ErrDeviceOwned", err)
	}
}

func TestRevokeDeviceRequiresOwner(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	if err := g.RevokeDevice("bob", "d1"); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("wrong owner revoke error = %v, want ErrUnknownDevice", err)
	}
	if err := g.RevokeDevice("alice", "d9"); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("unknown device revoke error = %v, want ErrUnknownDevice", err)
	}
	if err := g.RevokeDevice("alice", "d1"); err != nil {
		t.Fatalf("RevokeDevice failed: %v", err)
	}
	if _, err := g.Start("alice", "d1", "req-1", pushNow); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("start after revoke error = %v, want ErrUnknownDevice", err)
	}
}

func TestStartValidationAndRequestIDIdempotency(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	if _, err := g.Start("", "d1", "req", pushNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Start("alice", "", "req", pushNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Start("alice", "d1", "", pushNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Start("bob", "d1", "req", pushNow); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("unregistered device error = %v, want ErrUnknownDevice", err)
	}
	first := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	second := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow+5)
	if second.ChallengeID != first.ChallengeID {
		t.Fatalf("replayed challenge = %q, want %q", second.ChallengeID, first.ChallengeID)
	}
	if first.State != "pending" || first.AttemptsLeft != 3 || first.ExpiresAt != pushNow+30 {
		t.Fatalf("challenge = %+v, want pending with 3 attempts and expiry %d", first, pushNow+30)
	}
}

func TestPendingBudgetPerSubject(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 1)
	mustRegisterDevice(t, g, "alice", "d1")
	mustRegisterDevice(t, g, "alice", "d2")
	mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	if _, err := g.Start("alice", "d2", "req-2", pushNow); !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("pending budget error = %v, want ErrPendingBudget", err)
	}
}

func TestNumberAndInspect(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	number := challengeNumber(t, g, challenge.ChallengeID)
	if len(number) != 2 || number[0] < '0' || number[0] > '9' || number[1] < '0' || number[1] > '9' {
		t.Fatalf("number = %q, want two digits", number)
	}
	if again := challengeNumber(t, g, challenge.ChallengeID); again != number {
		t.Fatalf("second number = %q, want %q", again, number)
	}
	if _, err := g.Number("chal-missing"); !errors.Is(err, impl.ErrUnknownChallenge) {
		t.Fatalf("unknown number error = %v, want ErrUnknownChallenge", err)
	}
	view, err := g.Inspect(challenge.ChallengeID, pushNow+1)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.State != "pending" || view.AttemptsLeft != 3 || view.DeviceID != "d1" {
		t.Fatalf("inspect view = %+v, want pending device d1 with 3 attempts", view)
	}
	if _, err := g.Inspect("chal-missing", pushNow); !errors.Is(err, impl.ErrUnknownChallenge) {
		t.Fatalf("unknown inspect error = %v, want ErrUnknownChallenge", err)
	}
}

func TestStartSupersedesPreviousChallenge(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	first := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	second := mustStartChallenge(t, g, "alice", "d1", "req-2", pushNow+1)
	if first.ChallengeID == second.ChallengeID {
		t.Fatalf("challenge ids = %q and %q, want distinct", first.ChallengeID, second.ChallengeID)
	}
	firstNumber := challengeNumber(t, g, first.ChallengeID)
	if _, err := g.Approve(first.ChallengeID, "d1", firstNumber, pushNow+2); !errors.Is(err, impl.ErrChallengeSuperseded) {
		t.Fatalf("superseded approve error = %v, want ErrChallengeSuperseded", err)
	}
	view, err := g.Inspect(second.ChallengeID, pushNow+2)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.State != "pending" {
		t.Fatalf("state = %q, want pending", view.State)
	}
}

func TestWrongNumberConsumesAttempt(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	if _, err := g.Approve(challenge.ChallengeID, "d1", wrongNumber(t, g, challenge.ChallengeID), pushNow+1); !errors.Is(err, impl.ErrNumberMismatch) {
		t.Fatalf("wrong number error = %v, want ErrNumberMismatch", err)
	}
	view, err := g.Inspect(challenge.ChallengeID, pushNow+1)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.AttemptsLeft != 2 || view.State != "pending" {
		t.Fatalf("view = %+v, want 2 attempts left and pending", view)
	}
}

func TestAttemptsExhaustLocksChallenge(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	bad := wrongNumber(t, g, challenge.ChallengeID)
	for i := 0; i < 3; i++ {
		if _, err := g.Approve(challenge.ChallengeID, "d1", bad, pushNow+1); !errors.Is(err, impl.ErrNumberMismatch) {
			t.Fatalf("wrong number %d error = %v, want ErrNumberMismatch", i, err)
		}
	}
	if _, err := g.Approve(challenge.ChallengeID, "d1", challengeNumber(t, g, challenge.ChallengeID), pushNow+2); !errors.Is(err, impl.ErrChallengeLocked) {
		t.Fatalf("approve after lock error = %v, want ErrChallengeLocked", err)
	}
	view, err := g.Inspect(challenge.ChallengeID, pushNow+2)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.State != "locked" || view.AttemptsLeft != 0 {
		t.Fatalf("view = %+v, want locked with no attempts", view)
	}
}

func TestApproveAfterChallengeExpiry(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	if _, err := g.Approve(challenge.ChallengeID, "d1", challengeNumber(t, g, challenge.ChallengeID), pushNow+31); !errors.Is(err, impl.ErrChallengeExpired) {
		t.Fatalf("expired approve error = %v, want ErrChallengeExpired", err)
	}
	if err := g.Deny(challenge.ChallengeID, "d1", pushNow+31); !errors.Is(err, impl.ErrChallengeExpired) {
		t.Fatalf("expired deny error = %v, want ErrChallengeExpired", err)
	}
}

func TestApproveIssuesSingleUseGrant(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	number := challengeNumber(t, g, challenge.ChallengeID)
	grant, err := g.Approve(challenge.ChallengeID, "d1", number, pushNow+1)
	if err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if grant.Subject != "alice" || grant.DeviceID != "d1" || grant.ChallengeID != challenge.ChallengeID {
		t.Fatalf("grant = %+v, want alice/d1 bound to the challenge", grant)
	}
	if grant.ExpiresAt != pushNow+61 || grant.Used {
		t.Fatalf("grant expiry/used = %d/%v, want %d/false", grant.ExpiresAt, grant.Used, pushNow+61)
	}
	if _, err := g.Approve(challenge.ChallengeID, "d1", number, pushNow+2); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("second approve error = %v, want ErrChallengeUsed", err)
	}
	view, err := g.Inspect(challenge.ChallengeID, pushNow+2)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.State != "approved" {
		t.Fatalf("state = %q, want approved", view.State)
	}
}

func TestDenyAndCancelAreTerminal(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 3)
	mustRegisterDevice(t, g, "alice", "d1")
	denied := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	if err := g.Deny(denied.ChallengeID, "d1", pushNow+1); err != nil {
		t.Fatalf("Deny failed: %v", err)
	}
	if err := g.Deny(denied.ChallengeID, "d1", pushNow+2); !errors.Is(err, impl.ErrChallengeDenied) {
		t.Fatalf("second deny error = %v, want ErrChallengeDenied", err)
	}
	if _, err := g.Approve(denied.ChallengeID, "d1", challengeNumber(t, g, denied.ChallengeID), pushNow+2); !errors.Is(err, impl.ErrChallengeDenied) {
		t.Fatalf("approve denied error = %v, want ErrChallengeDenied", err)
	}
	cancelled := mustStartChallenge(t, g, "alice", "d1", "req-2", pushNow+3)
	if err := g.Cancel(cancelled.ChallengeID, pushNow+4); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if err := g.Cancel(cancelled.ChallengeID, pushNow+5); !errors.Is(err, impl.ErrChallengeNotPending) {
		t.Fatalf("second cancel error = %v, want ErrChallengeNotPending", err)
	}
	if _, err := g.Approve(cancelled.ChallengeID, "d1", challengeNumber(t, g, cancelled.ChallengeID), pushNow+5); !errors.Is(err, impl.ErrChallengeNotPending) {
		t.Fatalf("approve cancelled error = %v, want ErrChallengeNotPending", err)
	}
}

func TestConsumeGrantExactlyOnce(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	grant, err := g.Approve(challenge.ChallengeID, "d1", challengeNumber(t, g, challenge.ChallengeID), pushNow+1)
	if err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	used, err := g.Consume(grant.GrantID, pushNow+2)
	if err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	if !used.Used {
		t.Fatalf("consume view = %+v, want used", used)
	}
	if _, err := g.Consume(grant.GrantID, pushNow+3); !errors.Is(err, impl.ErrGrantUsed) {
		t.Fatalf("second consume error = %v, want ErrGrantUsed", err)
	}
	if _, err := g.Consume("grant-missing", pushNow+3); !errors.Is(err, impl.ErrUnknownGrant) {
		t.Fatalf("unknown grant error = %v, want ErrUnknownGrant", err)
	}
}

func TestGrantExpires(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	grant, err := g.Approve(challenge.ChallengeID, "d1", challengeNumber(t, g, challenge.ChallengeID), pushNow+1)
	if err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if _, err := g.Consume(grant.GrantID, pushNow+62); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("expired grant error = %v, want ErrGrantExpired", err)
	}
}

func TestConcurrentApproveProducesOneGrant(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	number := challengeNumber(t, g, challenge.ChallengeID)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Approve(challenge.ChallengeID, "d1", number, pushNow+1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	used := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrChallengeUsed):
			used++
		default:
			t.Fatalf("unexpected approve error = %v", err)
		}
	}
	if success != 1 || used != workers-1 {
		t.Fatalf("concurrent outcomes = %d success / %d used, want 1 / %d", success, used, workers-1)
	}
	if got := g.Stats().Grants; got != 1 {
		t.Fatalf("grants = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsAttemptsAndGrantState(t *testing.T) {
	g := newPushGuard(t, 30, 60, 3, 2)
	mustRegisterDevice(t, g, "alice", "d1")
	challenge := mustStartChallenge(t, g, "alice", "d1", "req-1", pushNow)
	if _, err := g.Approve(challenge.ChallengeID, "d1", wrongNumber(t, g, challenge.ChallengeID), pushNow+1); !errors.Is(err, impl.ErrNumberMismatch) {
		t.Fatalf("wrong number error = %v, want ErrNumberMismatch", err)
	}
	grant, err := g.Approve(challenge.ChallengeID, "d1", challengeNumber(t, g, challenge.ChallengeID), pushNow+2)
	if err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPushGuard(t, 30, 60, 3, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.Inspect(challenge.ChallengeID, pushNow+3)
	if err != nil {
		t.Fatalf("Inspect after restore failed: %v", err)
	}
	if view.State != "approved" || view.AttemptsLeft != 2 {
		t.Fatalf("restored view = %+v, want approved with 2 attempts left", view)
	}
	if _, err := restored.Consume(grant.GrantID, pushNow+3); err != nil {
		t.Fatalf("Consume after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken-push-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Consume(grant.GrantID, pushNow+4); !errors.Is(err, impl.ErrGrantUsed) {
		t.Fatalf("consume after bad restore error = %v, want ErrGrantUsed preserved", err)
	}
}
