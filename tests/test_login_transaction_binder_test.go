package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-12"
)

func beginLogin(t *testing.T, b *impl.LoginTransactionBinder, state string, now int64) impl.LoginBinding {
	t.Helper()
	binding, err := b.Begin(state, "client-a", "issuer-a", "https://app.example/cb", "nonce-"+state, []string{"openid", "profile"}, now)
	if err != nil {
		t.Fatalf("Begin(%q) failed: %v", state, err)
	}
	return binding
}

func claimsFor(state string, authTime int64) impl.LoginClaims {
	return impl.LoginClaims{
		Issuer:   "issuer-a",
		Audience: "client-a",
		Nonce:    "nonce-" + state,
		Subject:  "subject-1",
		AuthTime: authTime,
	}
}

func TestBeginNormalizesScopesAndBindsFields(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	binding, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "n1", []string{"profile", "openid", "openid", ""}, 100)
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if binding.ExpiresAt != 200 {
		t.Fatalf("ExpiresAt = %d, want 200", binding.ExpiresAt)
	}
	if len(binding.Scopes) != 2 || binding.Scopes[0] != "openid" || binding.Scopes[1] != "profile" {
		t.Fatalf("Scopes = %v, want [openid profile]", binding.Scopes)
	}
}

func TestBeginRejectsInvalidFieldsAndDuplicateState(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	if _, err := b.Begin("", "client-a", "issuer-a", "https://app.example/cb", "n1", nil, 0); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("empty state error = %v, want ErrInvalidBinding", err)
	}
	if _, err := b.Begin("s1", "", "issuer-a", "https://app.example/cb", "n1", nil, 0); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("empty client error = %v, want ErrInvalidBinding", err)
	}
	beginLogin(t, b, "s1", 0)
	if _, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "n1", nil, 1); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("duplicate state error = %v, want ErrStateExists", err)
	}
}

func TestPendingLimitAfterPurgingExpired(t *testing.T) {
	b := impl.NewLoginTransactionBinder(2, 10, 60)
	beginLogin(t, b, "s1", 0)
	beginLogin(t, b, "s2", 0)
	if _, err := b.Begin("s3", "client-a", "issuer-a", "https://app.example/cb", "nonce-s3", nil, 0); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("third Begin error = %v, want ErrPendingLimit", err)
	}
	if _, err := b.Begin("s3", "client-a", "issuer-a", "https://app.example/cb", "nonce-s3", nil, 10); err != nil {
		t.Fatalf("Begin after expiry failed: %v", err)
	}
}

func TestInspectReturnsBindingAndExpiry(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 10, 60)
	beginLogin(t, b, "s1", 0)
	binding, err := b.Inspect("s1", 5)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if binding.State != "s1" || binding.ClientID != "client-a" {
		t.Fatalf("Inspect = %+v, want state s1 client client-a", binding)
	}
	if _, err := b.Inspect("s1", 10); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("Inspect expired error = %v, want ErrExpired", err)
	}
	if _, err := b.Inspect("missing", 5); !errors.Is(err, impl.ErrUnknownState) {
		t.Fatalf("Inspect missing error = %v, want ErrUnknownState", err)
	}
}

func TestVerifySuccessConsumesAndIssuesSession(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	beginLogin(t, b, "s1", 0)
	session, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 10)
	if err != nil {
		t.Fatalf("VerifyResponse failed: %v", err)
	}
	if session.SessionID == "" || session.Subject != "subject-1" || session.Issuer != "issuer-a" {
		t.Fatalf("session = %+v, want a bound session", session)
	}
	if _, err := b.Inspect("s1", 11); !errors.Is(err, impl.ErrConsumed) {
		t.Fatalf("Inspect consumed error = %v, want ErrConsumed", err)
	}
}

func TestReplayAfterSuccessReturnsConsumed(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	beginLogin(t, b, "s1", 0)
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 10); err != nil {
		t.Fatalf("first VerifyResponse failed: %v", err)
	}
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 11); !errors.Is(err, impl.ErrConsumed) {
		t.Fatalf("replay error = %v, want ErrConsumed", err)
	}
}

func TestIssuerMismatchBurnsState(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	beginLogin(t, b, "s1", 0)
	if _, err := b.VerifyResponse("s1", "issuer-b", "client-a", "https://app.example/cb", claimsFor("s1", 5), 10); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("issuer mismatch error = %v, want ErrIssuerMismatch", err)
	}
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 11); !errors.Is(err, impl.ErrBurned) {
		t.Fatalf("after issuer mismatch error = %v, want ErrBurned", err)
	}
}

func TestClientAndRedirectMismatchBurnState(t *testing.T) {
	b := impl.NewLoginTransactionBinder(4, 100, 60)
	beginLogin(t, b, "s1", 0)
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-b", "https://app.example/cb", claimsFor("s1", 5), 10); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("client mismatch error = %v, want ErrBindingMismatch", err)
	}
	beginLogin(t, b, "s2", 0)
	if _, err := b.VerifyResponse("s2", "issuer-a", "client-a", "https://app.example/other", claimsFor("s2", 5), 10); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("redirect mismatch error = %v, want ErrBindingMismatch", err)
	}
}

func TestNonceAndAudienceMismatchBurnState(t *testing.T) {
	b := impl.NewLoginTransactionBinder(4, 100, 60)
	beginLogin(t, b, "s1", 0)
	claims := claimsFor("s1", 5)
	claims.Nonce = "wrong"
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claims, 10); !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("nonce mismatch error = %v, want ErrNonceMismatch", err)
	}
	beginLogin(t, b, "s2", 0)
	claims = claimsFor("s2", 5)
	claims.Audience = "client-b"
	if _, err := b.VerifyResponse("s2", "issuer-a", "client-a", "https://app.example/cb", claims, 10); !errors.Is(err, impl.ErrAudienceMismatch) {
		t.Fatalf("audience mismatch error = %v, want ErrAudienceMismatch", err)
	}
}

func TestStaleAndFutureAuthTimeRejected(t *testing.T) {
	b := impl.NewLoginTransactionBinder(4, 100, 30)
	beginLogin(t, b, "s1", 0)
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 50), 100); !errors.Is(err, impl.ErrStaleAuth) {
		t.Fatalf("stale auth error = %v, want ErrStaleAuth", err)
	}
	beginLogin(t, b, "s2", 0)
	if _, err := b.VerifyResponse("s2", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s2", 101), 100); !errors.Is(err, impl.ErrStaleAuth) {
		t.Fatalf("future auth error = %v, want ErrStaleAuth", err)
	}
}

func TestConcurrentVerifyHasSingleWinner(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	beginLogin(t, b, "s1", 0)
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, results[idx] = b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 10)
		}(i)
	}
	wg.Wait()
	successes := 0
	consumed := 0
	for _, err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, impl.ErrConsumed) {
			consumed++
		}
	}
	if successes != 1 || consumed != 1 {
		t.Fatalf("results = %v, want one success and one ErrConsumed", results)
	}
}

func TestCancelBlocksStateReuse(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	beginLogin(t, b, "s1", 0)
	if err := b.Cancel("s1"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if _, err := b.Inspect("s1", 1); !errors.Is(err, impl.ErrBurned) {
		t.Fatalf("Inspect after cancel error = %v, want ErrBurned", err)
	}
	if _, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "nonce-s1", nil, 1); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("Begin after cancel error = %v, want ErrStateExists", err)
	}
}

func TestSnapshotRestoreKeepsConsumedStateAndSession(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	beginLogin(t, b, "s1", 0)
	session, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 10)
	if err != nil {
		t.Fatalf("VerifyResponse failed: %v", err)
	}
	snap, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := b.RevokeSession(session.SessionID); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	if err := b.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	resolved, err := b.ResolveSession(session.SessionID)
	if err != nil || resolved.Subject != "subject-1" {
		t.Fatalf("ResolveSession after restore = %+v, %v; want subject-1", resolved, err)
	}
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 12); !errors.Is(err, impl.ErrConsumed) {
		t.Fatalf("replay after restore error = %v, want ErrConsumed", err)
	}
}

func TestPurgeExpiredCreatesTombstone(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 10, 60)
	beginLogin(t, b, "s1", 0)
	count, err := b.PurgeExpired(10)
	if err != nil {
		t.Fatalf("PurgeExpired failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("PurgeExpired count = %d, want 1", count)
	}
	if _, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "nonce-s1", nil, 11); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("Begin after purge error = %v, want ErrStateExists", err)
	}
	stats, err := b.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Expired != 1 {
		t.Fatalf("Stats.Expired = %d, want 1", stats.Expired)
	}
}

func TestSessionResolveRevokeAndPendingLimit(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 60)
	beginLogin(t, b, "s1", 0)
	session, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", claimsFor("s1", 5), 10)
	if err != nil {
		t.Fatalf("VerifyResponse failed: %v", err)
	}
	resolved, err := b.ResolveSession(session.SessionID)
	if err != nil || resolved.ClientID != "client-a" || resolved.Issuer != "issuer-a" {
		t.Fatalf("ResolveSession = %+v, %v; want client-a issuer-a", resolved, err)
	}
	if err := b.RevokeSession(session.SessionID); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	if _, err := b.ResolveSession(session.SessionID); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("ResolveSession after revoke error = %v, want ErrUnknownSession", err)
	}
	if err := b.RevokeSession(session.SessionID); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("second RevokeSession error = %v, want ErrUnknownSession", err)
	}
	if err := b.SetMaxPending(0); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("SetMaxPending(0) error = %v, want ErrInvalidBinding", err)
	}
	if err := b.SetMaxPending(5); err != nil {
		t.Fatalf("SetMaxPending(5) failed: %v", err)
	}
}
