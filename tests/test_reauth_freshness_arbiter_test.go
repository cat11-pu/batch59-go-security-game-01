package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-auth-07"
)

func newTestArbiter() *impl.ReauthFreshnessArbiter {
	return impl.NewReauthFreshnessArbiter(impl.Config{
		MaxSkew:    30,
		MaxPending: 8,
		PendingTTL: 10,
		ACRRanks:   map[string]int{"pwd": 1, "mfa": 2},
	})
}

func mustAuth(t *testing.T, a *impl.ReauthFreshnessArbiter, id string, authTime int64, acr string) {
	t.Helper()
	if err := a.Authenticate(id, authTime, acr); err != nil {
		t.Fatalf("Authenticate(%s): %v", id, err)
	}
}

func mustBegin(t *testing.T, a *impl.ReauthFreshnessArbiter, sessionID, requestID string, maxAge int64, hasMaxAge bool, prompts impl.PromptMask, requiredACR string, now int64) impl.Decision {
	t.Helper()
	d, err := a.Begin(sessionID, requestID, maxAge, hasMaxAge, prompts, requiredACR, now)
	if err != nil {
		t.Fatalf("Begin(%s,%s): %v", sessionID, requestID, err)
	}
	return d
}

func TestAuthenticateAndSession(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")

	s, ok := a.Session("s1")
	if !ok {
		t.Fatal("s1 should exist")
	}
	if s.ID != "s1" || s.AuthTime != 100 || s.ACR != "pwd" || s.Generation != 1 {
		t.Fatalf("unexpected session: %+v", s)
	}
	if got := a.Generation("s1"); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
	if _, ok := a.Session("missing"); ok {
		t.Fatal("missing session should not exist")
	}
}

func TestDuplicateAuthenticateRejected(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	if err := a.Authenticate("s1", 200, "mfa"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("second Authenticate error = %v, want ErrSessionExists", err)
	}
}

func TestInvalidAuthenticateRejected(t *testing.T) {
	a := newTestArbiter()
	if err := a.Authenticate("", 100, "pwd"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty id error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Authenticate("s1", -1, "pwd"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative time error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Authenticate("s2", 100, "gold"); !errors.Is(err, impl.ErrUnknownACR) {
		t.Fatalf("unknown acr error = %v, want ErrUnknownACR", err)
	}
}

func TestUnknownSessionRequiresLogin(t *testing.T) {
	a := newTestArbiter()
	d := mustBegin(t, a, "missing", "r1", 0, false, 0, "", 100)
	if d.Kind != impl.DecisionLogin {
		t.Fatalf("decision = %v, want DecisionLogin", d.Kind)
	}
}

func TestFreshWithoutMaxAgeAllowed(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	d := mustBegin(t, a, "s1", "r1", 0, false, 0, "", 200)
	if d.Kind != impl.DecisionAllow {
		t.Fatalf("decision = %v, want DecisionAllow", d.Kind)
	}
	if got := a.Stats().Allowed; got != 1 {
		t.Fatalf("Allowed = %d, want 1", got)
	}
}

func TestFreshWithinMaxAgeAllowed(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	d := mustBegin(t, a, "s1", "r1", 100, true, 0, "", 199)
	if d.Kind != impl.DecisionAllow {
		t.Fatalf("decision = %v, want DecisionAllow at age 99/100", d.Kind)
	}
}

func TestStaleSessionNeedsReauth(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	d := mustBegin(t, a, "s1", "r1", 100, true, 0, "", 201)
	if d.Kind != impl.DecisionReauth || d.ChallengeID == "" {
		t.Fatalf("decision = %+v, want reauth with challenge", d)
	}
	p, ok := a.Pending("s1")
	if !ok || p.ChallengeID != d.ChallengeID || p.RequestID != "r1" {
		t.Fatalf("pending = %+v,%v", p, ok)
	}
	if got := a.Stats().Reauth; got != 1 {
		t.Fatalf("Reauth = %d, want 1", got)
	}
}

func TestPromptLoginForcesReauth(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	d := mustBegin(t, a, "s1", "r1", 0, false, impl.PromptLogin, "", 100)
	if d.Kind != impl.DecisionReauth {
		t.Fatalf("decision = %v, want DecisionReauth", d.Kind)
	}
}

func TestConflictingPromptsRejected(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	_, err := a.Begin("s1", "r1", 0, false, impl.PromptNone|impl.PromptLogin, "", 100)
	if !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("conflicting prompts error = %v, want ErrInvalidRequest", err)
	}
}

func TestStaleWithSilentPromptRequiresLogin(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	d := mustBegin(t, a, "s1", "r1", 100, true, impl.PromptNone, "", 201)
	if d.Kind != impl.DecisionLogin {
		t.Fatalf("decision = %v, want DecisionLogin", d.Kind)
	}
	if got := a.Stats().Login; got != 1 {
		t.Fatalf("Login = %d, want 1", got)
	}
}

func TestPendingChallengeCoalesced(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	first := mustBegin(t, a, "s1", "r1", 100, true, 0, "", 201)
	second := mustBegin(t, a, "s1", "r2", 100, true, 0, "", 202)
	if first.ChallengeID == "" || second.ChallengeID != first.ChallengeID {
		t.Fatalf("challenges = %q / %q, want the same non-empty challenge", first.ChallengeID, second.ChallengeID)
	}
	p, ok := a.Pending("s1")
	if !ok || p.ChallengeID != first.ChallengeID || p.RequestID != "r1" {
		t.Fatalf("pending = %+v,%v, want original request to remain", p, ok)
	}
}

func TestCompleteReauth(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	d := mustBegin(t, a, "s1", "r1", 100, true, 0, "", 201)

	if err := a.Complete("s1", d.ChallengeID, 99, "pwd", 201); !errors.Is(err, impl.ErrStaleAuth) {
		t.Fatalf("stale completion error = %v, want ErrStaleAuth", err)
	}
	if _, ok := a.Pending("s1"); !ok {
		t.Fatal("pending challenge should survive a rejected completion")
	}
	if err := a.Complete("s1", d.ChallengeID, 201, "pwd", 201); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if _, ok := a.Pending("s1"); ok {
		t.Fatal("pending challenge should be cleared after completion")
	}
	if got := a.Generation("s1"); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
	if got := a.Stats().Completed; got != 1 {
		t.Fatalf("Completed = %d, want 1", got)
	}
	next := mustBegin(t, a, "s1", "r2", 100, true, 0, "", 202)
	if next.Kind != impl.DecisionAllow {
		t.Fatalf("after completion decision = %v, want DecisionAllow", next.Kind)
	}
}

func TestAssuranceLevelGate(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	d := mustBegin(t, a, "s1", "r1", 0, false, 0, "mfa", 100)
	if d.Kind != impl.DecisionReauth {
		t.Fatalf("decision = %v, want DecisionReauth for weak assurance", d.Kind)
	}
	if err := a.Complete("s1", d.ChallengeID, 100, "pwd", 100); !errors.Is(err, impl.ErrACRTooWeak) {
		t.Fatalf("weak completion error = %v, want ErrACRTooWeak", err)
	}
	if err := a.Complete("s1", d.ChallengeID, 100, "mfa", 100); err != nil {
		t.Fatalf("mfa completion: %v", err)
	}
	next := mustBegin(t, a, "s1", "r2", 0, false, 0, "mfa", 101)
	if next.Kind != impl.DecisionAllow {
		t.Fatalf("after mfa decision = %v, want DecisionAllow", next.Kind)
	}
}

func TestPendingLimit(t *testing.T) {
	a := impl.NewReauthFreshnessArbiter(impl.Config{
		MaxSkew: 30, MaxPending: 1, PendingTTL: 10,
		ACRRanks: map[string]int{"pwd": 1, "mfa": 2},
	})
	mustAuth(t, a, "s1", 100, "pwd")
	mustAuth(t, a, "s2", 100, "pwd")
	if d := mustBegin(t, a, "s1", "r1", 100, true, 0, "", 201); d.Kind != impl.DecisionReauth {
		t.Fatalf("s1 decision = %v, want DecisionReauth", d.Kind)
	}
	_, err := a.Begin("s2", "r2", 100, true, 0, "", 201)
	if !errors.Is(err, impl.ErrPendingFull) {
		t.Fatalf("s2 Begin error = %v, want ErrPendingFull", err)
	}
}

func TestSnapshotRestoreAndExpire(t *testing.T) {
	a := newTestArbiter()
	mustAuth(t, a, "s1", 100, "pwd")
	mustAuth(t, a, "s2", 100, "pwd")
	mustBegin(t, a, "s1", "r1", 100, true, 0, "", 201)
	mustBegin(t, a, "s2", "r2", 100, true, 0, "", 201)

	snap := a.Snapshot()
	if len(snap.Sessions) != 2 || len(snap.Pending) != 2 {
		t.Fatalf("snapshot sessions=%d pending=%d, want 2/2", len(snap.Sessions), len(snap.Pending))
	}
	if got := a.Expire(212); got != 2 {
		t.Fatalf("Expire = %d, want 2", got)
	}
	if _, ok := a.Pending("s1"); ok {
		t.Fatal("s1 pending should be expired")
	}
	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, ok := a.Pending("s1"); !ok {
		t.Fatal("restored s1 pending should exist")
	}
	if _, ok := a.Pending("s2"); !ok {
		t.Fatal("restored s2 pending should exist")
	}
	bad := snap
	bad.NextChallenge = 0
	if err := a.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("invalid Restore error = %v, want ErrInvalidSnapshot", err)
	}
}
