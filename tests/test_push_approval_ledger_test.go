package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-auth-14"
)

var pushNow = time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)

func newPushLedger() *impl.PushApprovalLedger {
	l := impl.NewPushApprovalLedger(impl.ApprovalConfig{
		MaxDevicesPerAccount: 2,
		ChallengeTTL:         5 * time.Minute,
		MaxMatchAttempts:     3,
	})
	l.SetNow(pushNow)
	return l
}

func mustEnrollDevice(t *testing.T, l *impl.PushApprovalLedger, account, device string) impl.DeviceEnrollment {
	t.Helper()
	enrollment, err := l.EnrollDevice(account, device)
	if err != nil {
		t.Fatalf("EnrollDevice(%q, %q) failed: %v", account, device, err)
	}
	return enrollment
}

func mustPushChallenge(t *testing.T, l *impl.PushApprovalLedger, account, device string) impl.PushChallenge {
	t.Helper()
	challenge, err := l.Challenge(account, device)
	if err != nil {
		t.Fatalf("Challenge(%q, %q) failed: %v", account, device, err)
	}
	return challenge
}

func mustChallengeStatus(t *testing.T, l *impl.PushApprovalLedger, id string) impl.ChallengeStatus {
	t.Helper()
	status, ok := l.Status(id)
	if !ok {
		t.Fatalf("Status(%q) not found", id)
	}
	return status
}

func wrongPushCode(actual string) string {
	if actual == "00" {
		return "01"
	}
	return "00"
}

func TestEnrollValidation(t *testing.T) {
	l := newPushLedger()
	if _, err := l.EnrollDevice("", "device-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.EnrollDevice("acct", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	broken := impl.NewPushApprovalLedger(impl.ApprovalConfig{
		MaxDevicesPerAccount: 0,
		ChallengeTTL:         time.Minute,
		MaxMatchAttempts:     1,
	})
	if _, err := broken.EnrollDevice("acct", "device-a"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("broken config error = %v, want ErrInvalidConfig", err)
	}
}

func TestEnrollDuplicateAndQuota(t *testing.T) {
	l := newPushLedger()
	first := mustEnrollDevice(t, l, "acct", "device-a")
	if first.Generation != 1 || first.State != impl.DeviceActive {
		t.Fatalf("first enrollment = %+v, want generation 1 active", first)
	}
	if _, err := l.EnrollDevice("acct", "device-a"); !errors.Is(err, impl.ErrDeviceEnrolled) {
		t.Fatalf("duplicate enrollment error = %v, want ErrDeviceEnrolled", err)
	}
	mustEnrollDevice(t, l, "acct", "device-b")
	if _, err := l.EnrollDevice("acct", "device-c"); !errors.Is(err, impl.ErrDeviceQuota) {
		t.Fatalf("over quota error = %v, want ErrDeviceQuota", err)
	}
	if closed, err := l.RevokeDevice("acct", "device-b"); err != nil || closed != 0 {
		t.Fatalf("RevokeDevice(device-b) = %d, %v; want 0, nil", closed, err)
	}
	second := mustEnrollDevice(t, l, "acct", "device-b")
	if second.Generation != 2 || second.State != impl.DeviceActive {
		t.Fatalf("re-enrollment = %+v, want generation 2 active", second)
	}
}

func TestChallengeRequiresActiveDevice(t *testing.T) {
	l := newPushLedger()
	if _, err := l.Challenge("acct", "ghost"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("unknown device error = %v, want ErrDeviceNotFound", err)
	}
	mustEnrollDevice(t, l, "acct", "device-a")
	if closed, err := l.RevokeDevice("acct", "device-a"); err != nil || closed != 0 {
		t.Fatalf("RevokeDevice = %d, %v; want 0, nil", closed, err)
	}
	if _, err := l.Challenge("acct", "device-a"); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("revoked device challenge error = %v, want ErrDeviceRevoked", err)
	}
}

func TestChallengeSupersedesPending(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	first := mustPushChallenge(t, l, "acct", "device-a")
	second := mustPushChallenge(t, l, "acct", "device-a")
	if first.ChallengeID == second.ChallengeID {
		t.Fatalf("challenge ids both %q, want distinct", first.ChallengeID)
	}
	old := mustChallengeStatus(t, l, first.ChallengeID)
	if old.State != impl.ChallengeSuperseded {
		t.Fatalf("old challenge state = %q, want superseded", old.State)
	}
	active, ok := l.ActiveChallenge("acct")
	if !ok || active.ChallengeID != second.ChallengeID {
		t.Fatalf("ActiveChallenge = %+v, %v; want %q", active, ok, second.ChallengeID)
	}
}

func TestChallengeFieldsAndExpiry(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	if len(challenge.MatchCode) != 2 {
		t.Fatalf("match code %q length = %d, want 2", challenge.MatchCode, len(challenge.MatchCode))
	}
	if challenge.AccountID != "acct" || challenge.DeviceID != "device-a" {
		t.Fatalf("challenge owner = %s/%s, want acct/device-a", challenge.AccountID, challenge.DeviceID)
	}
	if !challenge.IssuedAt.Equal(pushNow) {
		t.Fatalf("issued at = %v, want %v", challenge.IssuedAt, pushNow)
	}
	if want := pushNow.Add(5 * time.Minute); !challenge.ExpiresAt.Equal(want) {
		t.Fatalf("expires at = %v, want %v", challenge.ExpiresAt, want)
	}
	status := mustChallengeStatus(t, l, challenge.ChallengeID)
	if status.State != impl.ChallengePending || status.AttemptsLeft != 3 {
		t.Fatalf("status = %+v, want pending with 3 attempts", status)
	}
}

func TestApproveExpiredChallenge(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	l.SetNow(pushNow.Add(5 * time.Minute))
	if _, err := l.Approve(challenge.ChallengeID, challenge.MatchCode); !errors.Is(err, impl.ErrChallengeExpired) {
		t.Fatalf("expired approve error = %v, want ErrChallengeExpired", err)
	}
	status := mustChallengeStatus(t, l, challenge.ChallengeID)
	if status.State != impl.ChallengeExpired {
		t.Fatalf("status after expired approve = %q, want expired", status.State)
	}
}

func TestApproveWrongCodeConsumesAttempt(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	if _, err := l.Approve(challenge.ChallengeID, wrongPushCode(challenge.MatchCode)); !errors.Is(err, impl.ErrMatchCodeMismatch) {
		t.Fatalf("wrong code error = %v, want ErrMatchCodeMismatch", err)
	}
	status := mustChallengeStatus(t, l, challenge.ChallengeID)
	if status.State != impl.ChallengePending || status.AttemptsUsed != 1 || status.AttemptsLeft != 2 {
		t.Fatalf("status after wrong code = %+v, want pending with 1 used", status)
	}
}

func TestApproveLocksAfterAttemptBudget(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	wrong := wrongPushCode(challenge.MatchCode)
	for i := 0; i < 2; i++ {
		if _, err := l.Approve(challenge.ChallengeID, wrong); !errors.Is(err, impl.ErrMatchCodeMismatch) {
			t.Fatalf("wrong attempt %d error = %v, want ErrMatchCodeMismatch", i, err)
		}
	}
	if _, err := l.Approve(challenge.ChallengeID, wrong); !errors.Is(err, impl.ErrAttemptsExhausted) {
		t.Fatalf("budget-ending attempt error = %v, want ErrAttemptsExhausted", err)
	}
	status := mustChallengeStatus(t, l, challenge.ChallengeID)
	if status.State != impl.ChallengeLocked || status.AttemptsLeft != 0 {
		t.Fatalf("locked status = %+v, want locked with zero left", status)
	}
	if _, err := l.Approve(challenge.ChallengeID, challenge.MatchCode); !errors.Is(err, impl.ErrAttemptsExhausted) {
		t.Fatalf("correct code after lock error = %v, want ErrAttemptsExhausted", err)
	}
}

func TestApproveSuccessOnce(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	result, err := l.Approve(challenge.ChallengeID, challenge.MatchCode)
	if err != nil {
		t.Fatalf("Approve(correct code) failed: %v", err)
	}
	if result.State != impl.ChallengeApproved || result.DeviceID != "device-a" {
		t.Fatalf("approve result = %+v, want approved device-a", result)
	}
	if _, err := l.Approve(challenge.ChallengeID, challenge.MatchCode); !errors.Is(err, impl.ErrChallengeClosed) {
		t.Fatalf("second approve error = %v, want ErrChallengeClosed", err)
	}
	if status := mustChallengeStatus(t, l, challenge.ChallengeID); status.State != impl.ChallengeApproved {
		t.Fatalf("status after second approve = %q, want approved", status.State)
	}
	if _, ok := l.ActiveChallenge("acct"); ok {
		t.Fatal("ActiveChallenge found an approved challenge")
	}
}

func TestApproveClosedChallenge(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	first := mustPushChallenge(t, l, "acct", "device-a")
	second := mustPushChallenge(t, l, "acct", "device-a")
	if _, err := l.Approve(first.ChallengeID, first.MatchCode); !errors.Is(err, impl.ErrChallengeClosed) {
		t.Fatalf("superseded approve error = %v, want ErrChallengeClosed", err)
	}
	if _, err := l.Deny(second.ChallengeID, false); err != nil {
		t.Fatalf("Deny(second) failed: %v", err)
	}
	if _, err := l.Approve(second.ChallengeID, second.MatchCode); !errors.Is(err, impl.ErrChallengeClosed) {
		t.Fatalf("denied approve error = %v, want ErrChallengeClosed", err)
	}
	if status := mustChallengeStatus(t, l, second.ChallengeID); status.State != impl.ChallengeDenied {
		t.Fatalf("denied status = %q, want denied", status.State)
	}
}

func TestDenyPendingKeepsDeviceActive(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	result, err := l.Deny(challenge.ChallengeID, false)
	if err != nil {
		t.Fatalf("Deny failed: %v", err)
	}
	if result.State != impl.ChallengeDenied {
		t.Fatalf("deny result = %+v, want denied", result)
	}
	device, ok := l.DeviceState("acct", "device-a")
	if !ok || device.State != impl.DeviceActive {
		t.Fatalf("device state after plain deny = %+v, %v; want active", device, ok)
	}
	if _, err := l.Deny(challenge.ChallengeID, false); !errors.Is(err, impl.ErrChallengeClosed) {
		t.Fatalf("second deny error = %v, want ErrChallengeClosed", err)
	}
}

func TestRevokeDeviceClosesChallenge(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	closed, err := l.RevokeDevice("acct", "device-a")
	if err != nil || closed != 1 {
		t.Fatalf("RevokeDevice = %d, %v; want 1, nil", closed, err)
	}
	if status := mustChallengeStatus(t, l, challenge.ChallengeID); status.State != impl.ChallengeRevoked {
		t.Fatalf("status after revoke = %q, want revoked", status.State)
	}
	if _, err := l.Approve(challenge.ChallengeID, challenge.MatchCode); !errors.Is(err, impl.ErrChallengeClosed) {
		t.Fatalf("approve revoked challenge error = %v, want ErrChallengeClosed", err)
	}
	if closed, err := l.RevokeDevice("acct", "device-a"); err != nil || closed != 0 {
		t.Fatalf("second RevokeDevice = %d, %v; want 0, nil", closed, err)
	}
	if _, err := l.Challenge("acct", "device-a"); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("challenge revoked device error = %v, want ErrDeviceRevoked", err)
	}
}

func TestSweepExpiredChallenges(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct-a", "device-a")
	mustEnrollDevice(t, l, "acct-b", "device-b")
	mustPushChallenge(t, l, "acct-a", "device-a")
	mustPushChallenge(t, l, "acct-b", "device-b")
	l.SetNow(pushNow.Add(5 * time.Minute))
	if got := l.SweepExpired(); got != 2 {
		t.Fatalf("SweepExpired = %d, want 2", got)
	}
	if got := l.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	if device, ok := l.DeviceState("acct-a", "device-a"); !ok || device.State != impl.DeviceActive {
		t.Fatalf("device after sweep = %+v, %v; want active", device, ok)
	}
}

func TestConcurrentApproveSingleWinner(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Approve(challenge.ChallengeID, challenge.MatchCode)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	closed := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrChallengeClosed):
			closed++
		default:
			t.Fatalf("concurrent approve error = %v, want nil or ErrChallengeClosed", err)
		}
	}
	if success != 1 || closed != workers-1 {
		t.Fatalf("concurrent outcomes = %d success / %d closed, want 1 / %d", success, closed, workers-1)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	l := newPushLedger()
	mustEnrollDevice(t, l, "acct", "device-a")
	challenge := mustPushChallenge(t, l, "acct", "device-a")
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPushApprovalLedger(l.Config())
	restored.SetNow(pushNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	result, err := restored.Approve(challenge.ChallengeID, challenge.MatchCode)
	if err != nil {
		t.Fatalf("Approve after restore failed: %v", err)
	}
	if result.State != impl.ChallengeApproved {
		t.Fatalf("restored approve result = %+v, want approved", result)
	}
	bad := newPushLedger()
	mustEnrollDevice(t, bad, "acct-b", "device-b")
	if err := bad.Restore([]byte("not-a-push-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := bad.DeviceState("acct-b", "device-b"); !ok {
		t.Fatal("bad restore removed existing device state")
	}
}
