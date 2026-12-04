package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-net-03"
)

func newGuard(t *testing.T, defaultBudget int, maxAge int64) *impl.EarlyDataCredentialGuard {
	t.Helper()
	g, err := impl.NewEarlyDataCredentialGuard(defaultBudget, maxAge)
	if err != nil {
		t.Fatalf("NewEarlyDataCredentialGuard(%d, %d) failed: %v", defaultBudget, maxAge, err)
	}
	return g
}

func issueCredential(t *testing.T, g *impl.EarlyDataCredentialGuard, id string, issuedAt int64, budget int) impl.CredentialInfo {
	t.Helper()
	info, err := g.IssueCredential(id, issuedAt, budget)
	if err != nil {
		t.Fatalf("IssueCredential(%q) failed: %v", id, err)
	}
	return info
}

func TestNewGuardRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		budget int
		age    int64
	}{
		{0, 60},
		{4194305, 60},
		{100, 0},
		{100, 601},
	}
	for i, tc := range cases {
		if _, err := impl.NewEarlyDataCredentialGuard(tc.budget, tc.age); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestIssueRejectsInvalidCredential(t *testing.T) {
	g := newGuard(t, 1000, 60)
	cases := []struct {
		id     string
		issued int64
		budget int
	}{
		{"short", 1000, 100},
		{"cred 0001", 1000, 100},
		{"cred-0001", -1, 100},
		{"cred-0001", 1000, 0},
		{"cred-0001", 1000, 1001},
	}
	for i, tc := range cases {
		if _, err := g.IssueCredential(tc.id, tc.issued, tc.budget); !errors.Is(err, impl.ErrInvalidCredential) {
			t.Fatalf("case %d error = %v, want ErrInvalidCredential", i, err)
		}
	}
}

func TestIssueRejectsDuplicateCredential(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 500)
	if _, err := g.IssueCredential("cred-0001", 1001, 500); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
}

func TestIssueAndStatus(t *testing.T) {
	g := newGuard(t, 1000, 60)
	info := issueCredential(t, g, "cred-0001", 1000, 800)
	if info.IssuedAt != 1000 || info.ExpiresAt != 1060 || info.ByteBudget != 800 || info.Remaining != 800 || info.Status != impl.CredentialIssued {
		t.Fatalf("issued info = %+v, want expiry 1060, remaining 800, issued", info)
	}
	status, ok := g.CredentialStatus("cred-0001", 1000)
	if !ok || status.State != impl.CredentialIssued || status.ExpiresAt != 1060 || status.Remaining != 800 {
		t.Fatalf("status = %+v, %v, want issued with expiry 1060", status, ok)
	}
}

func TestAcceptEarlyDataSuccess(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 1000)
	got, err := g.AcceptEarlyData("cred-0001", 1010, 100)
	if err != nil {
		t.Fatalf("AcceptEarlyData failed: %v", err)
	}
	if got.AcceptedBytes != 100 || got.Remaining != 900 || got.AcceptedAt != 1010 {
		t.Fatalf("acceptance = %+v, want 100 bytes, 900 remaining at 1010", got)
	}
	status, ok := g.CredentialStatus("cred-0001", 1010)
	if !ok || status.State != impl.CredentialAccepted || status.Remaining != 900 || status.AcceptedAt != 1010 {
		t.Fatalf("status = %+v, %v, want accepted with 900 remaining", status, ok)
	}
	stats := g.Stats()
	if stats.Issued != 1 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want issued 1 and accepted 1", stats)
	}
}

func TestAcceptEarlyDataRejectsReplay(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 500)
	if _, err := g.AcceptEarlyData("cred-0001", 1010, 100); err != nil {
		t.Fatalf("first accept failed: %v", err)
	}
	if _, err := g.AcceptEarlyData("cred-0001", 1011, 100); !errors.Is(err, impl.ErrCredentialReplayed) {
		t.Fatalf("replay error = %v, want ErrCredentialReplayed", err)
	}
	if stats := g.Stats(); stats.Replays != 1 {
		t.Fatalf("replays = %d, want 1", stats.Replays)
	}
}

func TestAcceptRejectsUnknownCredential(t *testing.T) {
	g := newGuard(t, 1000, 60)
	if _, err := g.AcceptEarlyData("cred-9999", 1000, 100); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown accept error = %v, want ErrUnknownCredential", err)
	}
	if err := g.RejectEarlyData("cred-9999", 1000, "policy"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown reject error = %v, want ErrUnknownCredential", err)
	}
}

func TestAcceptRejectsClockSkew(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 500)
	if _, err := g.AcceptEarlyData("cred-0001", 999, 100); !errors.Is(err, impl.ErrClockSkew) {
		t.Fatalf("clock skew error = %v, want ErrClockSkew", err)
	}
}

func TestAcceptRejectsExpiredCredential(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 500)
	if _, err := g.AcceptEarlyData("cred-0001", 1061, 100); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("expired error = %v, want ErrCredentialExpired", err)
	}
	status, ok := g.CredentialStatus("cred-0001", 1061)
	if !ok || status.State != impl.CredentialExpired {
		t.Fatalf("status = %+v, %v, want expired", status, ok)
	}
}

func TestBudgetExceededRejectsWholeCredential(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 100)
	if _, err := g.AcceptEarlyData("cred-0001", 1010, 101); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("over budget error = %v, want ErrBudgetExceeded", err)
	}
	status, ok := g.CredentialStatus("cred-0001", 1010)
	if !ok || status.State != impl.CredentialRejected || status.Remaining != 100 {
		t.Fatalf("status = %+v, %v, want rejected with 100 remaining", status, ok)
	}
	if _, err := g.AcceptEarlyData("cred-0001", 1011, 10); !errors.Is(err, impl.ErrCredentialRejected) {
		t.Fatalf("accept after budget rejection error = %v, want ErrCredentialRejected", err)
	}
}

func TestExplicitRejectMarksCredential(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 500)
	if err := g.RejectEarlyData("cred-0001", 1010, " "); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank reason error = %v, want ErrInvalidCredential", err)
	}
	if err := g.RejectEarlyData("cred-0001", 1010, "policy"); err != nil {
		t.Fatalf("RejectEarlyData failed: %v", err)
	}
	if _, err := g.AcceptEarlyData("cred-0001", 1011, 10); !errors.Is(err, impl.ErrCredentialRejected) {
		t.Fatalf("accept after reject error = %v, want ErrCredentialRejected", err)
	}
	if err := g.RejectEarlyData("cred-0001", 1011, "again"); !errors.Is(err, impl.ErrCredentialRejected) {
		t.Fatalf("second reject error = %v, want ErrCredentialRejected", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}

func TestSetLimitsAffectAdmission(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 600)
	if err := g.SetDefaultBudget(500); err != nil {
		t.Fatalf("SetDefaultBudget failed: %v", err)
	}
	if _, err := g.IssueCredential("cred-0002", 1000, 600); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("budget above new default error = %v, want ErrInvalidCredential", err)
	}
	issueCredential(t, g, "cred-0002", 1000, 500)
	if err := g.SetMaxAge(10); err != nil {
		t.Fatalf("SetMaxAge failed: %v", err)
	}
	if _, err := g.AcceptEarlyData("cred-0001", 1011, 100); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("expired after max age shrink error = %v, want ErrCredentialExpired", err)
	}
}

func TestSnapshotRestoreKeepsAcceptedState(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 500)
	issueCredential(t, g, "cred-0002", 1000, 500)
	if _, err := g.AcceptEarlyData("cred-0001", 1010, 100); err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	snapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	q := newGuard(t, 1000, 60)
	if err := q.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := q.AcceptEarlyData("cred-0001", 1011, 10); !errors.Is(err, impl.ErrCredentialReplayed) {
		t.Fatalf("accepted replay after restore error = %v, want ErrCredentialReplayed", err)
	}
	got, err := q.AcceptEarlyData("cred-0002", 1011, 200)
	if err != nil {
		t.Fatalf("pending accept after restore failed: %v", err)
	}
	if got.Remaining != 300 {
		t.Fatalf("remaining after restore accept = %d, want 300", got.Remaining)
	}
}

func TestSnapshotIsDeepCopy(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 1000, 500)
	if _, err := g.AcceptEarlyData("cred-0001", 1010, 100); err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	snapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	record := snapshot.Credentials["cred-0001"]
	record.State = impl.CredentialIssued
	record.UsedBytes = 0
	snapshot.Credentials["cred-0001"] = record
	if _, err := g.AcceptEarlyData("cred-0001", 1011, 10); !errors.Is(err, impl.ErrCredentialReplayed) {
		t.Fatalf("original changed by snapshot mutation: error = %v, want ErrCredentialReplayed", err)
	}
}

func TestPruneAllowsReissueAndKeepsStats(t *testing.T) {
	g := newGuard(t, 1000, 60)
	issueCredential(t, g, "cred-0001", 0, 500)
	if _, err := g.AcceptEarlyData("cred-0001", 10, 100); err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	if removed := g.Prune(3661); removed != 1 {
		t.Fatalf("pruned = %d, want 1", removed)
	}
	issueCredential(t, g, "cred-0001", 3661, 500)
	stats := g.Stats()
	if stats.Issued != 2 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want issued 2 and accepted 1", stats)
	}
}
