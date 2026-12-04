package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-auth-04"
)

var logoutNow = time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)

func newLogoutPropagator() *impl.SamlLogoutPropagator {
	p := impl.NewSamlLogoutPropagator(impl.LogoutConfig{
		LogoutTTL:   10 * time.Minute,
		MaxSessions: 8,
		MaxTargets:  8,
	})
	p.SetNow(logoutNow)
	return p
}

func registerSession(t *testing.T, p *impl.SamlLogoutPropagator, sessionID, principal, serviceID, index string) {
	t.Helper()
	if err := p.RegisterSession(impl.Session{
		SessionID:    sessionID,
		Principal:    principal,
		ServiceID:    serviceID,
		SessionIndex: index,
	}); err != nil {
		t.Fatalf("RegisterSession(%q) failed: %v", sessionID, err)
	}
}

func beginLogout(t *testing.T, p *impl.SamlLogoutPropagator, principal string) impl.LogoutTxn {
	t.Helper()
	txn, err := p.BeginLogout(principal)
	if err != nil {
		t.Fatalf("BeginLogout(%q) failed: %v", principal, err)
	}
	return txn
}

func TestRegisterSessionStoresActiveSession(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-1", "alice", "sp-one", "idx-1")
	info, ok := p.SessionInfo("sess-1")
	if !ok || info.Principal != "alice" || info.State != "active" {
		t.Fatalf("SessionInfo = %+v/%v, want active alice session", info, ok)
	}
	if !info.CreatedAt.Equal(logoutNow) {
		t.Fatalf("created at = %v, want %v", info.CreatedAt, logoutNow)
	}
	if stats := p.Stats(); stats.Sessions != 1 || stats.Revoked != 0 {
		t.Fatalf("stats = %+v, want one active session", stats)
	}
}

func TestRegisterSessionRejectsDuplicateIdentifierAndIndex(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-1", "alice", "sp-one", "idx-1")
	if err := p.RegisterSession(impl.Session{
		SessionID: "sess-1", Principal: "bob", ServiceID: "sp-two", SessionIndex: "idx-2",
	}); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate identifier error = %v, want ErrSessionExists", err)
	}
	if err := p.RegisterSession(impl.Session{
		SessionID: "sess-2", Principal: "bob", ServiceID: "sp-two", SessionIndex: "idx-1",
	}); !errors.Is(err, impl.ErrIndexReused) {
		t.Fatalf("duplicate index error = %v, want ErrIndexReused", err)
	}
}

func TestRegisterSessionRejectsInvalidFieldsAndBudget(t *testing.T) {
	p := impl.NewSamlLogoutPropagator(impl.LogoutConfig{LogoutTTL: time.Minute, MaxSessions: 1, MaxTargets: 4})
	p.SetNow(logoutNow)
	for _, session := range []impl.Session{
		{SessionID: "", Principal: "alice", ServiceID: "sp", SessionIndex: "idx"},
		{SessionID: "s", Principal: " ", ServiceID: "sp", SessionIndex: "idx"},
		{SessionID: "s", Principal: "alice", ServiceID: "", SessionIndex: "idx"},
		{SessionID: "s", Principal: "alice", ServiceID: "sp", SessionIndex: ""},
	} {
		if err := p.RegisterSession(session); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid session error = %v, want ErrInvalidRequest", err)
		}
	}
	registerSession(t, p, "sess-1", "alice", "sp-one", "idx-1")
	if err := p.RegisterSession(impl.Session{
		SessionID: "sess-2", Principal: "alice", ServiceID: "sp-two", SessionIndex: "idx-2",
	}); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("session budget error = %v, want ErrSessionBudget", err)
	}
}

func TestBeginLogoutBuildsSortedTargets(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	registerSession(t, p, "sess-other", "bob", "sp-a", "idx-other")
	txn := beginLogout(t, p, "alice")
	if txn.TxnID == "" || txn.State != "collecting" || txn.Principal != "alice" {
		t.Fatalf("txn = %+v, want collecting transaction for alice", txn)
	}
	if len(txn.Targets) != 2 || txn.Targets[0].ServiceID != "sp-a" || txn.Targets[1].ServiceID != "sp-b" {
		t.Fatalf("targets = %+v, want sp-a before sp-b", txn.Targets)
	}
	if !txn.Deadline.Equal(logoutNow.Add(10 * time.Minute)) {
		t.Fatalf("deadline = %v, want %v", txn.Deadline, logoutNow.Add(10*time.Minute))
	}
}

func TestBeginLogoutRequiresSessionAndSingleOpenTransaction(t *testing.T) {
	p := newLogoutPropagator()
	if _, err := p.BeginLogout("alice"); !errors.Is(err, impl.ErrNoSessions) {
		t.Fatalf("no session error = %v, want ErrNoSessions", err)
	}
	registerSession(t, p, "sess-1", "alice", "sp-one", "idx-1")
	beginLogout(t, p, "alice")
	if _, err := p.BeginLogout("alice"); !errors.Is(err, impl.ErrLogoutInFlight) {
		t.Fatalf("second logout error = %v, want ErrLogoutInFlight", err)
	}
}

func TestSuccessfulReceiptsSealAllRevoked(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	txn := beginLogout(t, p, "alice")
	first, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success")
	if err != nil {
		t.Fatalf("first receipt failed: %v", err)
	}
	if first.Duplicate || first.Remaining != 1 || first.State != "collecting" {
		t.Fatalf("first receipt = %+v, want one target remaining", first)
	}
	second, err := p.SubmitReceipt(txn.TxnID, "sp-b", "success")
	if err != nil {
		t.Fatalf("second receipt failed: %v", err)
	}
	if second.State != "sealed" || second.Outcome != "all-revoked" {
		t.Fatalf("second receipt = %+v, want sealed all-revoked", second)
	}
	for _, id := range []string{"sess-a", "sess-b"} {
		info, ok := p.SessionInfo(id)
		if !ok || info.State != "revoked" || !info.RevokedAt.Equal(logoutNow) {
			t.Fatalf("session %q = %+v/%v, want revoked at %v", id, info, ok, logoutNow)
		}
	}
	if stats := p.Stats(); stats.Revoked != 2 || stats.SealedTxns != 1 || stats.OpenTxns != 0 {
		t.Fatalf("stats after all revoked = %+v", stats)
	}
}

func TestFailedReceiptSealsPartialTransaction(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	txn := beginLogout(t, p, "alice")
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); err != nil {
		t.Fatalf("success receipt failed: %v", err)
	}
	res, err := p.SubmitReceipt(txn.TxnID, "sp-b", "failure")
	if err != nil {
		t.Fatalf("failure receipt failed: %v", err)
	}
	if res.State != "sealed" || res.Outcome != "partial" {
		t.Fatalf("failure receipt = %+v, want sealed partial", res)
	}
	stored, ok := p.Txn(txn.TxnID)
	if !ok {
		t.Fatal("sealed transaction is not queryable")
	}
	if stored.Targets[0].State != "revoked" || stored.Targets[1].State != "failed" {
		t.Fatalf("target states = %+v, want revoked then failed", stored.Targets)
	}
}

func TestSubmitReceiptRejectsUnknownTxnTargetAndReceipt(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	txn := beginLogout(t, p, "alice")
	if _, err := p.SubmitReceipt("missing", "sp-a", "success"); !errors.Is(err, impl.ErrUnknownTxn) {
		t.Fatalf("unknown txn error = %v, want ErrUnknownTxn", err)
	}
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-x", "success"); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("unknown target error = %v, want ErrUnknownTarget", err)
	}
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "maybe"); !errors.Is(err, impl.ErrInvalidReceipt) {
		t.Fatalf("invalid receipt error = %v, want ErrInvalidReceipt", err)
	}
}

func TestDuplicateReceiptIsIdempotent(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	txn := beginLogout(t, p, "alice")
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); err != nil {
		t.Fatalf("first receipt failed: %v", err)
	}
	dup, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success")
	if err != nil {
		t.Fatalf("duplicate receipt failed: %v", err)
	}
	if !dup.Duplicate || dup.Remaining != 1 {
		t.Fatalf("duplicate result = %+v, want duplicate with one target remaining", dup)
	}
	if stats := p.Stats(); stats.Duplicates != 1 || stats.Revoked != 1 {
		t.Fatalf("stats after duplicate = %+v, want one duplicate and one revoked", stats)
	}
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-b", "success"); err != nil {
		t.Fatalf("final receipt failed: %v", err)
	}
}

func TestConflictingReceiptAndClosedTransaction(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	txn := beginLogout(t, p, "alice")
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); err != nil {
		t.Fatalf("success receipt failed: %v", err)
	}
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "failure"); !errors.Is(err, impl.ErrReceiptConflict) {
		t.Fatalf("conflicting receipt error = %v, want ErrReceiptConflict", err)
	}
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-b", "success"); err != nil {
		t.Fatalf("final receipt failed: %v", err)
	}
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); !errors.Is(err, impl.ErrTxnClosed) {
		t.Fatalf("receipt after seal error = %v, want ErrTxnClosed", err)
	}
}

func TestSealClosesWithPendingTargetsAsPartial(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	txn := beginLogout(t, p, "alice")
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); err != nil {
		t.Fatalf("success receipt failed: %v", err)
	}
	sealed, err := p.Seal(txn.TxnID)
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if sealed.State != "sealed" || sealed.Outcome != "partial" {
		t.Fatalf("sealed = %+v, want sealed partial", sealed)
	}
	if sealed.Targets[1].State != "pending" {
		t.Fatalf("pending target = %+v, want still pending", sealed.Targets[1])
	}
	if _, err := p.Seal(txn.TxnID); !errors.Is(err, impl.ErrTxnClosed) {
		t.Fatalf("second seal error = %v, want ErrTxnClosed", err)
	}
}

func TestSessionRegisteredAfterBeginStaysOutOfTransaction(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	txn := beginLogout(t, p, "alice")
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	stored, ok := p.Txn(txn.TxnID)
	if !ok || len(stored.Targets) != 1 || stored.Targets[0].SessionID != "sess-a" {
		t.Fatalf("txn targets = %+v/%v, want only sess-a", stored.Targets, ok)
	}
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); err != nil {
		t.Fatalf("receipt failed: %v", err)
	}
	info, ok := p.SessionInfo("sess-b")
	if !ok || info.State != "active" {
		t.Fatalf("later session = %+v/%v, want still active", info, ok)
	}
	second := beginLogout(t, p, "alice")
	if len(second.Targets) != 1 || second.Targets[0].SessionID != "sess-b" {
		t.Fatalf("second txn targets = %+v, want only sess-b", second.Targets)
	}
}

func TestReceiptAfterDeadlineExpiresTransaction(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	txn := beginLogout(t, p, "alice")
	p.SetNow(logoutNow.Add(10 * time.Minute))
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); !errors.Is(err, impl.ErrTxnExpired) {
		t.Fatalf("late receipt error = %v, want ErrTxnExpired", err)
	}
	stored, ok := p.Txn(txn.TxnID)
	if !ok || stored.State != "sealed" || stored.Outcome != "expired" {
		t.Fatalf("expired txn = %+v/%v, want sealed expired", stored, ok)
	}
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	second := beginLogout(t, p, "alice")
	if err := p.SweepExpired(); err != 0 {
		t.Fatalf("sweep before deadline = %d, want 0", err)
	}
	p.SetNow(logoutNow.Add(20 * time.Minute))
	if n := p.SweepExpired(); n != 1 {
		t.Fatalf("SweepExpired = %d, want 1", n)
	}
	if n := p.SweepExpired(); n != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", n)
	}
	expired, _ := p.Txn(second.TxnID)
	if expired.Outcome != "expired" {
		t.Fatalf("swept txn = %+v, want expired outcome", expired)
	}
}

func TestConcurrentBeginLogoutHasSingleWinner(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.BeginLogout("alice")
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
		case errors.Is(err, impl.ErrLogoutInFlight):
		default:
			t.Fatalf("concurrent begin error = %v, want nil or ErrLogoutInFlight", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted transactions = %d, want exactly 1", accepted)
	}
	if stats := p.Stats(); stats.OpenTxns != 1 {
		t.Fatalf("open transactions = %d, want 1", stats.OpenTxns)
	}
}

func TestSnapshotRestorePreservesOpenTransaction(t *testing.T) {
	p := newLogoutPropagator()
	registerSession(t, p, "sess-a", "alice", "sp-a", "idx-a")
	registerSession(t, p, "sess-b", "alice", "sp-b", "idx-b")
	txn := beginLogout(t, p, "alice")
	if _, err := p.SubmitReceipt(txn.TxnID, "sp-a", "success"); err != nil {
		t.Fatalf("receipt failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLogoutPropagator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	res, err := restored.SubmitReceipt(txn.TxnID, "sp-b", "success")
	if err != nil {
		t.Fatalf("receipt after restore failed: %v", err)
	}
	if res.State != "sealed" || res.Outcome != "all-revoked" {
		t.Fatalf("restored receipt result = %+v, want sealed all-revoked", res)
	}
	if stats := restored.Stats(); stats.Revoked != 2 {
		t.Fatalf("restored stats = %+v, want two revoked sessions", stats)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Txn(txn.TxnID); !ok {
		t.Fatal("transaction lost after a rejected restore")
	}
}
