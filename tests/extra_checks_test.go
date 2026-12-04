package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-12"
)

func extraClaims(state string) impl.LoginClaims {
	return impl.LoginClaims{
		Issuer:   "issuer-a",
		Audience: "client-a",
		Nonce:    "nonce-" + state,
		Subject:  "subject",
		AuthTime: 5,
	}
}

func TestExtraExpiredTombstoneSurvivesRestore(t *testing.T) {
	b := impl.NewLoginTransactionBinder(2, 10, 10)
	if _, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "nonce-s1", nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PurgeExpired(10); err != nil {
		t.Fatal(err)
	}
	snap, err := b.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "nonce-s1", nil, 11); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("Begin after restored expiry = %v", err)
	}
	if _, err := b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", extraClaims("s1"), 11); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("Verify after restored expiry = %v", err)
	}
}

func TestExtraFailureDoesNotAdvanceSessionSequence(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 10)
	if _, err := b.Begin("bad", "client-a", "issuer-b", "https://app.example/cb", "nonce-bad", nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.VerifyResponse("bad", "issuer-a", "client-a", "https://app.example/cb", extraClaims("bad"), 5); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("mismatch = %v", err)
	}
	if _, err := b.Begin("ok", "client-a", "issuer-a", "https://app.example/cb", "nonce-ok", nil, 0); err != nil {
		t.Fatal(err)
	}
	claims := extraClaims("ok")
	session, err := b.VerifyResponse("ok", "issuer-a", "client-a", "https://app.example/cb", claims, 5)
	if err != nil {
		t.Fatal(err)
	}
	if session.SessionID != "1" {
		t.Fatalf("first successful session ID = %q, want 1", session.SessionID)
	}
}

func TestExtraConcurrentVerifySingleWinner(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 10)
	if _, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "nonce-s1", []string{"openid"}, 0); err != nil {
		t.Fatal(err)
	}
	const workers = 32
	results := make([]error, workers)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = b.VerifyResponse("s1", "issuer-a", "client-a", "https://app.example/cb", extraClaims("s1"), 5)
		}(i)
	}
	wg.Wait()
	wins := 0
	consumed := 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrConsumed):
			consumed++
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if wins != 1 || consumed != workers-1 {
		t.Fatalf("wins=%d consumed=%d", wins, consumed)
	}
	snap, err := b.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 1 || snap.NextSession != 2 {
		t.Fatalf("sessions=%d next=%d", len(snap.Sessions), snap.NextSession)
	}
}

func TestExtraInvalidRestoreDoesNotChangeState(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 10)
	if _, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "nonce-s1", nil, 0); err != nil {
		t.Fatal(err)
	}
	before, err := b.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	bad := before
	bad.Consumed = append(bad.Consumed, "s1")
	if err := b.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore bad = %v", err)
	}
	after, err := b.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("state changed after bad restore")
	}
}

func TestExtraSnapshotCopiesAreDetached(t *testing.T) {
	b := impl.NewLoginTransactionBinder(3, 100, 10)
	binding, err := b.Begin("s1", "client-a", "issuer-a", "https://app.example/cb", "nonce-s1", []string{"profile", "openid"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	binding.Scopes[0] = "mutated"
	inspected, err := b.Inspect("s1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if inspected.Scopes[0] != "openid" || inspected.Scopes[1] != "profile" {
		t.Fatalf("stored scopes mutated: %v", inspected.Scopes)
	}
	snap, err := b.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	snap.Pending[0].Scopes[0] = "snapshot-mutated"
	inspected, err = b.Inspect("s1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if inspected.Scopes[0] != "openid" {
		t.Fatalf("snapshot mutation leaked: %v", inspected.Scopes)
	}
}
