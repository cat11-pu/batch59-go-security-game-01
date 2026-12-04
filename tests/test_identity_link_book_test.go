package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-auth-13"
)

var linkBase = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

func newLinkBook() *impl.IdentityLinkBook {
	b := impl.NewIdentityLinkBook(impl.LinkConfig{
		MaxLinksPerAccount:   2,
		MaxPendingPerAccount: 2,
		PendingTTL:           10 * time.Minute,
		MaxVerifyAttempts:    3,
	})
	b.SetNow(linkBase)
	return b
}

func mustRegister(t *testing.T, b *impl.IdentityLinkBook, account string, local bool) {
	t.Helper()
	if err := b.RegisterAccount(account, local); err != nil {
		t.Fatalf("RegisterAccount(%q) failed: %v", account, err)
	}
}

func mustBegin(t *testing.T, b *impl.IdentityLinkBook, account, issuer, subject, proof string) impl.PendingLink {
	t.Helper()
	pending, err := b.BeginLink(account, issuer, subject, proof)
	if err != nil {
		t.Fatalf("BeginLink(%q, %q, %q) failed: %v", account, issuer, subject, err)
	}
	return pending
}

func mustComplete(t *testing.T, b *impl.IdentityLinkBook, pendingID, proof string) impl.LinkedIdentity {
	t.Helper()
	identity, err := b.CompleteLink(pendingID, proof)
	if err != nil {
		t.Fatalf("CompleteLink(%q) failed: %v", pendingID, err)
	}
	return identity
}

func TestRegisterAccountValidation(t *testing.T) {
	b := newLinkBook()
	if _, ok := b.AccountInfo("acc1"); ok {
		t.Fatal("AccountInfo before registration = found, want missing")
	}
	mustRegister(t, b, "acc1", true)
	if err := b.RegisterAccount("acc1", false); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if err := b.RegisterAccount("", true); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty account error = %v, want ErrInvalidRequest", err)
	}
	info, ok := b.AccountInfo("acc1")
	if !ok || !info.HasLocalCredential || info.ActiveLinks != 0 || info.PendingLinks != 0 {
		t.Fatalf("account info = %+v, %v; want local credential and no links", info, ok)
	}
}

func TestBeginLinkCreatesPending(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	if pending.PendingID == "" || pending.AccountID != "acc1" {
		t.Fatalf("pending = %+v, want populated identifier and owner", pending)
	}
	if pending.AttemptsLeft != 3 {
		t.Fatalf("attempts left = %d, want 3", pending.AttemptsLeft)
	}
	wantExpiry := linkBase.Add(10 * time.Minute)
	if !pending.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("expiry = %v, want %v", pending.ExpiresAt, wantExpiry)
	}
	info, _ := b.AccountInfo("acc1")
	if info.PendingLinks != 1 || info.ActiveLinks != 0 {
		t.Fatalf("account info = %+v, want one pending link", info)
	}
	if _, ok := b.Resolve("https://idp.example", "user-1"); ok {
		t.Fatal("pending identity resolved as active, want missing")
	}
}

func TestCompleteLinkActivates(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	identity := mustComplete(t, b, pending.PendingID, "proof-1")
	if identity.Issuer != "https://idp.example" || identity.Subject != "user-1" {
		t.Fatalf("activated identity = %+v, want issuer and subject", identity)
	}
	account, ok := b.Resolve("https://idp.example", "user-1")
	if !ok || account != "acc1" {
		t.Fatalf("resolve = %q, %v; want acc1", account, ok)
	}
	links := b.Links("acc1")
	if len(links) != 1 {
		t.Fatalf("links = %+v, want one activated link", links)
	}
	info, _ := b.AccountInfo("acc1")
	if info.ActiveLinks != 1 || info.PendingLinks != 0 {
		t.Fatalf("account info = %+v, want one active and no pending", info)
	}
	if _, err := b.CompleteLink(pending.PendingID, "proof-1"); !errors.Is(err, impl.ErrUnknownPending) {
		t.Fatalf("complete after activation error = %v, want ErrUnknownPending", err)
	}
}

func TestWrongProofConsumesAttempts(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	mustRegister(t, b, "acc2", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	for i := 0; i < 2; i++ {
		if _, err := b.CompleteLink(pending.PendingID, "wrong"); !errors.Is(err, impl.ErrProofMismatch) {
			t.Fatalf("wrong proof %d error = %v, want ErrProofMismatch", i+1, err)
		}
	}
	if _, err := b.CompleteLink(pending.PendingID, "wrong"); !errors.Is(err, impl.ErrAttemptsExhausted) {
		t.Fatalf("exhausted error = %v, want ErrAttemptsExhausted", err)
	}
	info, _ := b.AccountInfo("acc1")
	if info.PendingLinks != 0 {
		t.Fatalf("pending links after exhaustion = %d, want 0", info.PendingLinks)
	}
	if _, ok := b.Resolve("https://idp.example", "user-1"); ok {
		t.Fatal("identity still resolves after exhaustion, want released")
	}
	if _, err := b.BeginLink("acc2", "https://idp.example", "user-1", "proof-2"); err != nil {
		t.Fatalf("begin after release failed: %v", err)
	}
}

func TestExpiredPendingRejectedAtBoundary(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	mustRegister(t, b, "acc2", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	b.SetNow(pending.ExpiresAt)
	if _, err := b.CompleteLink(pending.PendingID, "proof-1"); !errors.Is(err, impl.ErrPendingExpired) {
		t.Fatalf("expired completion error = %v, want ErrPendingExpired", err)
	}
	info, _ := b.AccountInfo("acc1")
	if info.PendingLinks != 0 {
		t.Fatalf("pending links after expiry = %d, want 0", info.PendingLinks)
	}
	if _, err := b.BeginLink("acc2", "https://idp.example", "user-1", "proof-2"); err != nil {
		t.Fatalf("begin after expiry failed: %v", err)
	}
}

func TestIdentityIsGloballyExclusive(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	mustRegister(t, b, "acc2", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	mustComplete(t, b, pending.PendingID, "proof-1")
	if _, err := b.BeginLink("acc2", "https://idp.example", "user-1", "proof-2"); !errors.Is(err, impl.ErrIdentityTaken) {
		t.Fatalf("active identity reuse error = %v, want ErrIdentityTaken", err)
	}
	if _, err := b.BeginLink("acc1", "https://other.example", "user-2", "proof-3"); err != nil {
		t.Fatalf("begin second identity failed: %v", err)
	}
	if _, err := b.BeginLink("acc2", "https://other.example", "user-2", "proof-4"); !errors.Is(err, impl.ErrIdentityTaken) {
		t.Fatalf("pending identity reuse error = %v, want ErrIdentityTaken", err)
	}
}

func TestPendingLimitPerAccount(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	first := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	mustBegin(t, b, "acc1", "https://idp.example", "user-2", "proof-2")
	if _, err := b.BeginLink("acc1", "https://idp.example", "user-3", "proof-3"); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("third pending error = %v, want ErrPendingLimit", err)
	}
	if err := b.CancelLink(first.PendingID); err != nil {
		t.Fatalf("CancelLink failed: %v", err)
	}
	if _, err := b.BeginLink("acc1", "https://idp.example", "user-3", "proof-3"); err != nil {
		t.Fatalf("begin after cancel failed: %v", err)
	}
}

func TestLinkLimitCheckedAtCompletion(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	for i := 0; i < 2; i++ {
		subject := fmt.Sprintf("user-%d", i+1)
		pending := mustBegin(t, b, "acc1", "https://idp.example", subject, "proof")
		mustComplete(t, b, pending.PendingID, "proof")
	}
	third := mustBegin(t, b, "acc1", "https://idp.example", "user-3", "proof-3")
	if _, err := b.CompleteLink(third.PendingID, "proof-3"); !errors.Is(err, impl.ErrLinkLimit) {
		t.Fatalf("third activation error = %v, want ErrLinkLimit", err)
	}
	info, _ := b.AccountInfo("acc1")
	if info.ActiveLinks != 2 || info.PendingLinks != 1 {
		t.Fatalf("account info after link limit = %+v, want 2 active 1 pending", info)
	}
	if err := b.CancelLink(third.PendingID); err != nil {
		t.Fatalf("cancel after limit failed: %v", err)
	}
}

func TestUnlinkProtectsLastLink(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "nolocal", false)
	mustRegister(t, b, "withlocal", true)
	first := mustBegin(t, b, "nolocal", "https://idp.example", "user-1", "proof")
	mustComplete(t, b, first.PendingID, "proof")
	if err := b.Unlink("nolocal", "https://idp.example", "user-1"); !errors.Is(err, impl.ErrLastLink) {
		t.Fatalf("unlink only link error = %v, want ErrLastLink", err)
	}
	second := mustBegin(t, b, "nolocal", "https://idp.example", "user-2", "proof")
	mustComplete(t, b, second.PendingID, "proof")
	if err := b.Unlink("nolocal", "https://idp.example", "user-1"); err != nil {
		t.Fatalf("unlink one of two failed: %v", err)
	}
	if links := b.Links("nolocal"); len(links) != 1 || links[0].Subject != "user-2" {
		t.Fatalf("links after unlink = %+v, want only user-2", links)
	}
	if err := b.Unlink("nolocal", "https://idp.example", "user-2"); !errors.Is(err, impl.ErrLastLink) {
		t.Fatalf("unlink last remaining error = %v, want ErrLastLink", err)
	}
	local := mustBegin(t, b, "withlocal", "https://idp.example", "user-9", "proof")
	mustComplete(t, b, local.PendingID, "proof")
	if err := b.Unlink("withlocal", "https://idp.example", "user-9"); err != nil {
		t.Fatalf("unlink with local credential failed: %v", err)
	}
}

func TestUnlinkAndResolveUnknown(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof")
	mustComplete(t, b, pending.PendingID, "proof")
	if err := b.Unlink("acc1", "https://other.example", "user-1"); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("unknown unlink error = %v, want ErrLinkNotFound", err)
	}
	if account, ok := b.Resolve("https://idp.example", "user-1"); !ok || account != "acc1" {
		t.Fatalf("resolve before unlink = %q, %v; want acc1", account, ok)
	}
	if err := b.Unlink("acc1", "https://idp.example", "user-1"); err != nil {
		t.Fatalf("unlink failed: %v", err)
	}
	if _, ok := b.Resolve("https://idp.example", "user-1"); ok {
		t.Fatal("identity still resolves after unlink, want missing")
	}
	if err := b.Unlink("acc1", "https://idp.example", "user-1"); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("second unlink error = %v, want ErrLinkNotFound", err)
	}
}

func TestConcurrentCompleteSingleWinner(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof")
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.CompleteLink(pending.PendingID, "proof")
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
		case errors.Is(err, impl.ErrUnknownPending):
		default:
			t.Fatalf("concurrent completion error = %v, want nil or ErrUnknownPending", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted completions = %d, want exactly 1", accepted)
	}
	if links := b.Links("acc1"); len(links) != 1 {
		t.Fatalf("links after race = %+v, want one", links)
	}
}

func TestConcurrentBeginSameIdentitySingleWinner(t *testing.T) {
	b := newLinkBook()
	const accounts = 12
	for i := 0; i < accounts; i++ {
		mustRegister(t, b, fmt.Sprintf("acc-%d", i), true)
	}
	var wg sync.WaitGroup
	errs := make(chan error, accounts)
	for i := 0; i < accounts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := b.BeginLink(fmt.Sprintf("acc-%d", i), "https://idp.example", "user-1", fmt.Sprintf("proof-%d", i))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrIdentityTaken):
		default:
			t.Fatalf("concurrent begin error = %v, want nil or ErrIdentityTaken", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted begins = %d, want exactly 1", accepted)
	}
	stats := b.Stats()
	if stats.PendingLinks != 1 {
		t.Fatalf("pending links after race = %d, want 1", stats.PendingLinks)
	}
}

func TestSnapshotRestorePreservesPendingAndLinks(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	mustRegister(t, b, "acc2", true)
	active := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	mustComplete(t, b, active.PendingID, "proof-1")
	pending := mustBegin(t, b, "acc2", "https://idp.example", "user-2", "proof-2")
	if _, err := b.CompleteLink(pending.PendingID, "wrong"); !errors.Is(err, impl.ErrProofMismatch) {
		t.Fatalf("wrong proof error = %v, want ErrProofMismatch", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLinkBook()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if account, ok := restored.Resolve("https://idp.example", "user-1"); !ok || account != "acc1" {
		t.Fatalf("restored resolve = %q, %v; want acc1", account, ok)
	}
	info, ok := restored.AccountInfo("acc2")
	if !ok || info.PendingLinks != 1 {
		t.Fatalf("restored pending info = %+v, %v; want one pending", info, ok)
	}
	if _, err := restored.CompleteLink(pending.PendingID, "proof-2"); err != nil {
		t.Fatalf("completion after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	pending := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof")
	mustComplete(t, b, pending.PendingID, "proof")
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if account, ok := b.Resolve("https://idp.example", "user-1"); !ok || account != "acc1" {
		t.Fatalf("resolve after bad restore = %q, %v; want acc1", account, ok)
	}
}

func TestSweepExpiredAndStats(t *testing.T) {
	b := newLinkBook()
	mustRegister(t, b, "acc1", true)
	mustRegister(t, b, "acc2", true)
	mustRegister(t, b, "acc3", true)
	base := mustBegin(t, b, "acc1", "https://idp.example", "base", "proof")
	mustComplete(t, b, base.PendingID, "proof")
	first := mustBegin(t, b, "acc1", "https://idp.example", "user-1", "proof-1")
	b.SetNow(linkBase.Add(5 * time.Minute))
	mustBegin(t, b, "acc1", "https://idp.example", "user-3", "proof-3")
	mustBegin(t, b, "acc2", "https://idp.example", "user-2", "proof-2")
	b.SetNow(first.ExpiresAt)
	if got := b.SweepExpired(); got != 1 {
		t.Fatalf("sweep expired = %d, want 1", got)
	}
	info, _ := b.AccountInfo("acc1")
	if info.PendingLinks != 1 || info.ActiveLinks != 1 {
		t.Fatalf("acc1 info after sweep = %+v, want one active one pending", info)
	}
	if _, ok := b.Resolve("https://idp.example", "user-1"); ok {
		t.Fatal("expired pending identity resolved, want missing")
	}
	stats := b.Stats()
	if stats.Accounts != 3 || stats.ActiveLinks != 1 || stats.PendingLinks != 2 {
		t.Fatalf("stats = %+v, want 3 accounts 1 active 2 pending", stats)
	}
	if _, err := b.BeginLink("acc3", "https://idp.example", "user-1", "proof-4"); err != nil {
		t.Fatalf("begin after sweep failed: %v", err)
	}
}
