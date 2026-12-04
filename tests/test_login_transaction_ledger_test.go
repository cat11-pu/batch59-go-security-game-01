package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-auth-05"
)

func loginMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func loginLedger(t *testing.T) *impl.LoginTransactionLedger {
	t.Helper()
	return impl.NewLoginTransactionLedger(impl.Config{
		TTL:                 30,
		MaxPending:          10,
		MaxPendingPerClient: 3,
		MaxRecords:          20,
	})
}

func loginBegin(t *testing.T, l *impl.LoginTransactionLedger, state string, now int64) impl.Transaction {
	t.Helper()
	tx, err := l.Begin("client-a", "https://issuer.example", "https://app.example/callback", "nonce-"+state, state, now)
	loginMust(t, err)
	return tx
}

func TestLoginBeginPending(t *testing.T) {
	l := loginLedger(t)
	tx := loginBegin(t, l, "state-1", 100)
	if tx.Status != "pending" {
		t.Fatalf("status = %q, want pending", tx.Status)
	}
	if tx.ExpiresAt != 130 {
		t.Fatalf("expires at = %d, want 130", tx.ExpiresAt)
	}
}

func TestLoginDuplicateState(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-2", 0)
	_, err := l.Begin("client-a", "https://issuer.example", "https://app.example/callback", "nonce-other", "state-2", 1)
	if !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestLoginBeginInvalid(t *testing.T) {
	l := loginLedger(t)
	_, err := l.Begin("", "https://issuer.example", "https://app.example/callback", "nonce", "state-3", 0)
	if !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("err = %v, want invalid", err)
	}
}

func TestLoginConsumeSuccess(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-4", 0)
	tx, err := l.Consume("state-4", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-4", 10)
	loginMust(t, err)
	if tx.Status != "completed" || tx.ConsumedAt != 10 {
		t.Fatalf("transaction = %#v", tx)
	}
}

func TestLoginSecondConsumeRejected(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-5", 0)
	_, err := l.Consume("state-5", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-5", 10)
	loginMust(t, err)
	_, err = l.Consume("state-5", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-5", 11)
	if !errors.Is(err, impl.ErrConsumed) {
		t.Fatalf("err = %v, want consumed", err)
	}
}

func TestLoginBindingMismatch(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-6", 0)
	_, err := l.Consume("state-6", "client-a", "https://other.example", "https://app.example/callback", "nonce-state-6", 10)
	if !errors.Is(err, impl.ErrMismatch) {
		t.Fatalf("err = %v, want binding", err)
	}
	tx, ok := l.Get("state-6")
	if !ok || tx.Status != "failed" || tx.Failure == "" {
		t.Fatalf("transaction = %#v, ok=%v", tx, ok)
	}
}

func TestLoginConsumeAfterFailure(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-7", 0)
	_, err := l.Consume("state-7", "client-b", "https://issuer.example", "https://app.example/callback", "nonce-state-7", 10)
	if !errors.Is(err, impl.ErrMismatch) {
		t.Fatalf("err = %v, want binding", err)
	}
	_, err = l.Consume("state-7", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-7", 11)
	if !errors.Is(err, impl.ErrClosed) {
		t.Fatalf("err = %v, want closed", err)
	}
}

func TestLoginConsumeExpired(t *testing.T) {
	l := impl.NewLoginTransactionLedger(impl.Config{TTL: 10, MaxPending: 10, MaxPendingPerClient: 3, MaxRecords: 20})
	loginBegin(t, l, "state-8", 0)
	_, err := l.Consume("state-8", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-8", 10)
	if !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("err = %v, want expired", err)
	}
	tx, _ := l.Get("state-8")
	if tx.Status != "expired" {
		t.Fatalf("status = %q, want expired", tx.Status)
	}
}

func TestLoginSweepExpires(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-9", 0)
	loginBegin(t, l, "state-10", 0)
	if got := l.Sweep(30); got != 2 {
		t.Fatalf("swept = %d, want 2", got)
	}
	if l.PendingCount() != 0 {
		t.Fatalf("pending = %d, want 0", l.PendingCount())
	}
}

func TestLoginCancelThenConsume(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-11", 0)
	loginMust(t, l.Cancel("state-11", 5))
	_, err := l.Consume("state-11", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-11", 6)
	if !errors.Is(err, impl.ErrClosed) {
		t.Fatalf("err = %v, want closed", err)
	}
}

func TestLoginCancelIdempotent(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-12", 0)
	loginMust(t, l.Cancel("state-12", 5))
	loginMust(t, l.Cancel("state-12", 6))
}

func TestLoginPerClientLimit(t *testing.T) {
	l := impl.NewLoginTransactionLedger(impl.Config{TTL: 30, MaxPending: 10, MaxPendingPerClient: 1, MaxRecords: 20})
	loginBegin(t, l, "state-13", 0)
	_, err := l.Begin("client-a", "https://issuer.example", "https://app.example/callback", "nonce-2", "state-14", 1)
	if !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("err = %v, want limit", err)
	}
}

func TestLoginRecordLimit(t *testing.T) {
	l := impl.NewLoginTransactionLedger(impl.Config{TTL: 30, MaxPending: 10, MaxPendingPerClient: 10, MaxRecords: 2})
	loginBegin(t, l, "state-15", 0)
	loginBegin(t, l, "state-16", 0)
	_, err := l.Begin("client-c", "https://issuer.example", "https://app.example/callback", "nonce-3", "state-17", 1)
	if !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("err = %v, want limit", err)
	}
}

func TestLoginSnapshotRestore(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-18", 0)
	_, err := l.Consume("state-18", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-18", 10)
	loginMust(t, err)
	state, err := l.Snapshot()
	loginMust(t, err)

	restored := impl.NewLoginTransactionLedger(impl.Config{TTL: 30, MaxPending: 10, MaxPendingPerClient: 3, MaxRecords: 20})
	loginMust(t, restored.Restore(state))
	tx, ok := restored.Get("state-18")
	if !ok || tx.Status != "completed" {
		t.Fatalf("transaction after restore = %#v, ok=%v", tx, ok)
	}
	_, err = restored.Consume("state-18", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-18", 11)
	if !errors.Is(err, impl.ErrConsumed) {
		t.Fatalf("err = %v, want consumed", err)
	}
}

func TestLoginStats(t *testing.T) {
	l := loginLedger(t)
	loginBegin(t, l, "state-19", 0)
	loginBegin(t, l, "state-20", 0)
	_, err := l.Consume("state-20", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-20", 5)
	loginMust(t, err)
	loginBegin(t, l, "state-21", 0)
	_, err = l.Consume("state-21", "client-b", "https://issuer.example", "https://app.example/callback", "nonce-state-21", 5)
	if !errors.Is(err, impl.ErrMismatch) {
		t.Fatalf("err = %v, want binding", err)
	}
	loginBegin(t, l, "state-22", 0)
	_, err = l.Consume("state-22", "client-a", "https://issuer.example", "https://app.example/callback", "nonce-state-22", 30)
	if !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("err = %v, want expired", err)
	}
	stats := l.Stats()
	if stats.Pending != 1 || stats.Completed != 1 || stats.Failed != 1 || stats.Expired != 1 {
		t.Fatalf("stats = %#v", stats)
	}
}
