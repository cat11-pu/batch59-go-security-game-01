package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-auth-09"
)

var linkNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func newLinkRegistry() *impl.AccountLinkRegistry {
	r := impl.NewAccountLinkRegistry(impl.AccountLinkConfig{
		MaxIdentitiesPerAccount: 4,
		MaxProofAttempts:        3,
		DefaultGrantTTL:         10 * time.Minute,
	})
	r.SetNow(linkNow)
	return r
}

func linkIdentity(provider, subject string) impl.Identity {
	return impl.Identity{Provider: provider, Subject: subject, TenantID: "tenant-a"}
}

func TestCreateAccountValidatesAndDetectsDuplicates(t *testing.T) {
	bad := impl.NewAccountLinkRegistry(impl.AccountLinkConfig{MaxIdentitiesPerAccount: 0, MaxProofAttempts: 3, DefaultGrantTTL: time.Minute})
	if err := bad.CreateAccount("acct", "tenant-a"); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("bad config error = %v, want ErrBadConfig", err)
	}
	r := newLinkRegistry()
	if err := r.CreateAccount("", "tenant-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty account error = %v, want ErrInvalidRequest", err)
	}
	if err := r.CreateAccount("acct", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty tenant error = %v, want ErrInvalidRequest", err)
	}
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	if err := r.CreateAccount("acct", "tenant-a"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if _, ok := r.AccountInfo("missing"); ok {
		t.Fatal("AccountInfo(missing) reported an account")
	}
}

func TestStartLinkValidatesAndReportsGrant(t *testing.T) {
	r := newLinkRegistry()
	if _, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("unknown account error = %v, want ErrUnknownAccount", err)
	}
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	if _, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty proof error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.StartLink("acct", linkIdentity("", "sub-1"), "proof-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty provider error = %v, want ErrInvalidRequest", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	if grant.GrantID == "" || grant.AccountID != "acct" {
		t.Fatalf("grant = %+v, want a grant id and account acct", grant)
	}
	if grant.Identity != linkIdentity("oidc", "sub-1") {
		t.Fatalf("grant identity = %+v, want the submitted identity", grant.Identity)
	}
	if !grant.ExpiresAt.Equal(linkNow.Add(10 * time.Minute)) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, linkNow.Add(10*time.Minute))
	}
	if grant.Attempts != 0 || grant.Locked || grant.Used {
		t.Fatalf("fresh grant = %+v, want zero attempts and no lock or use", grant)
	}
	stored, ok := r.LinkGrantInfo(grant.GrantID)
	if !ok || stored.GrantID != grant.GrantID {
		t.Fatalf("LinkGrantInfo(%s) = %+v, %v; want the issued grant", grant.GrantID, stored, ok)
	}
}

func TestStartLinkRejectsIdentityBoundElsewhere(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct-a", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount(a) failed: %v", err)
	}
	if err := r.CreateAccount("acct-b", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount(b) failed: %v", err)
	}
	grant, err := r.StartLink("acct-a", linkIdentity("oidc", "shared"), "proof-a")
	if err != nil {
		t.Fatalf("StartLink(a) failed: %v", err)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "proof-a"); err != nil {
		t.Fatalf("ConfirmLink(a) failed: %v", err)
	}
	if _, err := r.StartLink("acct-b", linkIdentity("oidc", "shared"), "proof-b"); !errors.Is(err, impl.ErrIdentityBound) {
		t.Fatalf("identity bound error = %v, want ErrIdentityBound", err)
	}
}

func TestStartLinkIsIdempotentForPendingGrant(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	first, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("first StartLink failed: %v", err)
	}
	second, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("second StartLink failed: %v", err)
	}
	if first.GrantID != second.GrantID {
		t.Fatalf("pending grant ids = %s and %s, want the same grant", first.GrantID, second.GrantID)
	}
	if got := r.Stats().GrantsIssued; got != 1 {
		t.Fatalf("issued grants = %d, want 1", got)
	}
}

func TestStartLinkEnforcesTenantBoundary(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	foreign := impl.Identity{Provider: "oidc", Subject: "sub-1", TenantID: "tenant-b"}
	if _, err := r.StartLink("acct", foreign, "proof-1"); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("foreign tenant error = %v, want ErrTenantMismatch", err)
	}
	if _, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1"); err != nil {
		t.Fatalf("same tenant StartLink failed: %v", err)
	}
}

func TestStartLinkEnforcesIdentityBudget(t *testing.T) {
	r := impl.NewAccountLinkRegistry(impl.AccountLinkConfig{MaxIdentitiesPerAccount: 1, MaxProofAttempts: 3, DefaultGrantTTL: 10 * time.Minute})
	r.SetNow(linkNow)
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink(sub-1) failed: %v", err)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "proof-1"); err != nil {
		t.Fatalf("ConfirmLink(sub-1) failed: %v", err)
	}
	if _, err := r.StartLink("acct", linkIdentity("oidc", "sub-2"), "proof-2"); !errors.Is(err, impl.ErrIdentityBudget) {
		t.Fatalf("identity budget error = %v, want ErrIdentityBudget", err)
	}
}

func TestConfirmLinkLinksIdentityAndSetsPrimary(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	record, err := r.ConfirmLink(grant.GrantID, "proof-1")
	if err != nil {
		t.Fatalf("ConfirmLink failed: %v", err)
	}
	if record.AccountID != "acct" || record.Identity != linkIdentity("oidc", "sub-1") {
		t.Fatalf("record = %+v, want account acct with the submitted identity", record)
	}
	info, ok := r.AccountInfo("acct")
	if !ok || len(info.Identities) != 1 || info.Identities[0] != linkIdentity("oidc", "sub-1") {
		t.Fatalf("account info = %+v, %v; want one linked identity", info, ok)
	}
	if !info.HasPrimary || info.Primary != linkIdentity("oidc", "sub-1") {
		t.Fatalf("primary = %+v, want the first linked identity", info.Primary)
	}
	stats := r.Stats()
	if stats.Linked != 1 || stats.Confirmations != 1 {
		t.Fatalf("stats = %+v, want one binding and one confirmation", stats)
	}
}

func TestConfirmLinkIsOneTime(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "proof-1"); err != nil {
		t.Fatalf("first ConfirmLink failed: %v", err)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "proof-1"); !errors.Is(err, impl.ErrGrantUsed) {
		t.Fatalf("second ConfirmLink error = %v, want ErrGrantUsed", err)
	}
	info, _ := r.AccountInfo("acct")
	if len(info.Identities) != 1 {
		t.Fatalf("identity count = %d, want 1", len(info.Identities))
	}
}

func TestConfirmLinkRejectsExpiredGrant(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	r.SetNow(linkNow.Add(10 * time.Minute))
	if _, err := r.ConfirmLink(grant.GrantID, "proof-1"); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("expired grant error = %v, want ErrGrantExpired", err)
	}
	if got := r.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := r.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	if _, ok := r.LinkGrantInfo(grant.GrantID); ok {
		t.Fatal("expired grant survived the sweep")
	}
}

func TestConfirmLinkWrongProofThenCorrect(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "wrong"); !errors.Is(err, impl.ErrBadProof) {
		t.Fatalf("wrong proof error = %v, want ErrBadProof", err)
	}
	stored, ok := r.LinkGrantInfo(grant.GrantID)
	if !ok || stored.Attempts != 1 || stored.Used || stored.Locked {
		t.Fatalf("grant after wrong proof = %+v, %v; want one attempt and still usable", stored, ok)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "proof-1"); err != nil {
		t.Fatalf("correct proof failed: %v", err)
	}
}

func TestUnlinkProtectsLastIdentity(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "proof-1"); err != nil {
		t.Fatalf("ConfirmLink failed: %v", err)
	}
	if err := r.Unlink("acct", linkIdentity("oidc", "sub-1")); !errors.Is(err, impl.ErrLastIdentity) {
		t.Fatalf("unlink last identity error = %v, want ErrLastIdentity", err)
	}
	second, err := r.StartLink("acct", linkIdentity("oidc", "sub-2"), "proof-2")
	if err != nil {
		t.Fatalf("StartLink(sub-2) failed: %v", err)
	}
	if _, err := r.ConfirmLink(second.GrantID, "proof-2"); err != nil {
		t.Fatalf("ConfirmLink(sub-2) failed: %v", err)
	}
	if err := r.Unlink("acct", linkIdentity("oidc", "sub-2")); err != nil {
		t.Fatalf("Unlink(non-primary) failed: %v", err)
	}
	if err := r.Unlink("acct", linkIdentity("oidc", "sub-1")); !errors.Is(err, impl.ErrLastIdentity) {
		t.Fatalf("unlink remaining identity error = %v, want ErrLastIdentity", err)
	}
}

func TestUnlinkPrimaryRequiresReassignment(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	for _, sub := range []string{"sub-1", "sub-2"} {
		grant, err := r.StartLink("acct", linkIdentity("oidc", sub), "proof-"+sub)
		if err != nil {
			t.Fatalf("StartLink(%s) failed: %v", sub, err)
		}
		if _, err := r.ConfirmLink(grant.GrantID, "proof-"+sub); err != nil {
			t.Fatalf("ConfirmLink(%s) failed: %v", sub, err)
		}
	}
	if err := r.Unlink("acct", linkIdentity("oidc", "sub-1")); !errors.Is(err, impl.ErrPrimaryIdentity) {
		t.Fatalf("unlink primary error = %v, want ErrPrimaryIdentity", err)
	}
	if err := r.SetPrimary("acct", linkIdentity("oidc", "sub-2")); err != nil {
		t.Fatalf("SetPrimary failed: %v", err)
	}
	if primary, ok := r.Primary("acct"); !ok || primary.Subject != "sub-2" {
		t.Fatalf("primary = %+v, %v; want sub-2", primary, ok)
	}
	if err := r.Unlink("acct", linkIdentity("oidc", "sub-1")); err != nil {
		t.Fatalf("Unlink(former primary) failed: %v", err)
	}
	if got := r.Stats().Unlinks; got != 1 {
		t.Fatalf("unlinks = %d, want 1", got)
	}
}

func TestConcurrentConfirmSingleWinner(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	used := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.ConfirmLink(grant.GrantID, "proof-1")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else if errors.Is(err, impl.ErrGrantUsed) {
				used++
			}
		}()
	}
	wg.Wait()
	if wins != 1 || used != workers-1 {
		t.Fatalf("confirm results = %d wins / %d used, want 1 / %d", wins, used, workers-1)
	}
	info, _ := r.AccountInfo("acct")
	if len(info.Identities) != 1 {
		t.Fatalf("identity count = %d, want 1", len(info.Identities))
	}
}

func TestConcurrentLinkSameIdentityAcrossAccounts(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct-a", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount(a) failed: %v", err)
	}
	if err := r.CreateAccount("acct-b", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount(b) failed: %v", err)
	}
	id := linkIdentity("oidc", "shared")
	grantA, err := r.StartLink("acct-a", id, "proof-a")
	if err != nil {
		t.Fatalf("StartLink(a) failed: %v", err)
	}
	grantB, err := r.StartLink("acct-b", id, "proof-b")
	if err != nil {
		t.Fatalf("StartLink(b) failed: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	bound := 0
	confirm := func(grantID, proof string) {
		defer wg.Done()
		_, err := r.ConfirmLink(grantID, proof)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			wins++
		} else if errors.Is(err, impl.ErrIdentityBound) {
			bound++
		}
	}
	wg.Add(2)
	go confirm(grantA.GrantID, "proof-a")
	go confirm(grantB.GrantID, "proof-b")
	wg.Wait()
	if wins != 1 || bound != 1 {
		t.Fatalf("cross-account confirm = %d wins / %d bound, want 1 / 1", wins, bound)
	}
	linked := 0
	for _, acct := range []string{"acct-a", "acct-b"} {
		info, ok := r.AccountInfo(acct)
		if !ok {
			t.Fatalf("AccountInfo(%s) not found", acct)
		}
		for _, got := range info.Identities {
			if got == id {
				linked++
			}
		}
	}
	if linked != 1 {
		t.Fatalf("identity bound to %d accounts, want 1", linked)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	r := newLinkRegistry()
	if err := r.CreateAccount("acct", "tenant-a"); err != nil {
		t.Fatalf("CreateAccount failed: %v", err)
	}
	grant, err := r.StartLink("acct", linkIdentity("oidc", "sub-1"), "proof-1")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	if _, err := r.ConfirmLink(grant.GrantID, "proof-1"); err != nil {
		t.Fatalf("ConfirmLink failed: %v", err)
	}
	pending, err := r.StartLink("acct", linkIdentity("oidc", "sub-2"), "proof-2")
	if err != nil {
		t.Fatalf("StartLink(pending) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewAccountLinkRegistry(impl.AccountLinkConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != (impl.AccountLinkConfig{MaxIdentitiesPerAccount: 4, MaxProofAttempts: 3, DefaultGrantTTL: 10 * time.Minute}) {
		t.Fatalf("restored config = %+v, want original config", got)
	}
	info, ok := restored.AccountInfo("acct")
	if !ok || len(info.Identities) != 1 || info.Identities[0].Subject != "sub-1" {
		t.Fatalf("restored account = %+v, %v; want sub-1 linked", info, ok)
	}
	stored, ok := restored.LinkGrantInfo(pending.GrantID)
	if !ok || stored.Used || !stored.ExpiresAt.Equal(pending.ExpiresAt) {
		t.Fatalf("restored pending grant = %+v, %v; want unused with the original expiry", stored, ok)
	}
	if _, err := restored.ConfirmLink(pending.GrantID, "proof-2"); err != nil {
		t.Fatalf("ConfirmLink after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	info, _ = restored.AccountInfo("acct")
	if len(info.Identities) != 2 {
		t.Fatalf("identity count after failed restore = %d, want 2", len(info.Identities))
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
}
