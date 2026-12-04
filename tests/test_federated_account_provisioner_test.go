package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-auth-17"
)

func newProvisioner(t *testing.T, seats int) *impl.FederatedAccountProvisioner {
	t.Helper()
	p, err := impl.NewFederatedAccountProvisioner(impl.ProvisionConfig{SeatsPerTenant: seats, DefaultRole: "viewer"})
	if err != nil {
		t.Fatalf("NewFederatedAccountProvisioner failed: %v", err)
	}
	return p
}

func setupTenant(t *testing.T, p *impl.FederatedAccountProvisioner, tenant, issuer, domain string) {
	t.Helper()
	if err := p.TrustIssuer(issuer); err != nil {
		t.Fatalf("TrustIssuer(%q) failed: %v", issuer, err)
	}
	if err := p.ClaimDomain(tenant, domain); err != nil {
		t.Fatalf("ClaimDomain(%q, %q) failed: %v", tenant, domain, err)
	}
}

func validAssertion(subject string) impl.Assertion {
	return impl.Assertion{
		Issuer:        "idp-a",
		Subject:       subject,
		Email:         subject + "@example.com",
		EmailVerified: true,
	}
}

func mustProvision(t *testing.T, p *impl.FederatedAccountProvisioner, tenant, requestID string, assertion impl.Assertion) impl.AccountView {
	t.Helper()
	view, err := p.Provision(tenant, assertion, requestID)
	if err != nil {
		t.Fatalf("Provision(%q, %q) failed: %v", tenant, requestID, err)
	}
	return view
}

func TestNewProvisionerAndTrustIssuerValidation(t *testing.T) {
	invalid := []impl.ProvisionConfig{
		{SeatsPerTenant: 0, DefaultRole: "viewer"},
		{SeatsPerTenant: 1, DefaultRole: ""},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewFederatedAccountProvisioner(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	p := newProvisioner(t, 3)
	if err := p.TrustIssuer(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	if err := p.TrustIssuer("idp-a"); err != nil {
		t.Fatalf("TrustIssuer failed: %v", err)
	}
	if err := p.TrustIssuer("idp-a"); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate issuer error = %v, want ErrIssuerExists", err)
	}
}

func TestClaimDomainNormalizesAndRejectsConflicts(t *testing.T) {
	p := newProvisioner(t, 3)
	if err := p.ClaimDomain("", "example.com"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	if err := p.ClaimDomain("t1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank domain error = %v, want ErrInvalidRequest", err)
	}
	if err := p.TrustIssuer("idp-a"); err != nil {
		t.Fatalf("TrustIssuer failed: %v", err)
	}
	if err := p.ClaimDomain("t1", "Example.COM."); err != nil {
		t.Fatalf("ClaimDomain failed: %v", err)
	}
	if err := p.ClaimDomain("t1", "example.com"); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate claim error = %v, want ErrDomainExists", err)
	}
	if err := p.ClaimDomain("t2", "example.com"); !errors.Is(err, impl.ErrDomainClaimed) {
		t.Fatalf("cross tenant claim error = %v, want ErrDomainClaimed", err)
	}
	view := mustProvision(t, p, "t1", "req-1", validAssertion("alice"))
	if view.Email != "alice@example.com" {
		t.Fatalf("email = %q, want normalized domain to be accepted", view.Email)
	}
}

func TestSetGroupRoleValidationAndOverwrite(t *testing.T) {
	p := newProvisioner(t, 3)
	if err := p.SetGroupRole("", "g1", "editor"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	if err := p.SetGroupRole("t1", "", "editor"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	if err := p.SetGroupRole("t1", "g1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank role error = %v, want ErrInvalidRequest", err)
	}
	setupTenant(t, p, "t1", "idp-a", "example.com")
	if err := p.SetGroupRole("t1", "g1", "editor"); err != nil {
		t.Fatalf("SetGroupRole failed: %v", err)
	}
	if err := p.SetGroupRole("t1", "g1", "owner"); err != nil {
		t.Fatalf("overwrite group role failed: %v", err)
	}
	assertion := validAssertion("alice")
	assertion.Groups = []string{"g1"}
	view := mustProvision(t, p, "t1", "req-1", assertion)
	if len(view.Roles) != 1 || view.Roles[0] != "owner" {
		t.Fatalf("roles = %+v, want the overwritten owner role", view.Roles)
	}
}

func TestProvisionValidatesRequestAndAssertion(t *testing.T) {
	p := newProvisioner(t, 4)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	base := validAssertion("alice")
	cases := []struct {
		tenant    string
		requestID string
		assertion impl.Assertion
	}{
		{"", "req", base},
		{"t1", "", base},
		{"t1", "req", impl.Assertion{Issuer: "", Subject: "alice", Email: "alice@example.com", EmailVerified: true}},
		{"t1", "req", impl.Assertion{Issuer: "idp-a", Subject: "", Email: "alice@example.com", EmailVerified: true}},
		{"t1", "req", impl.Assertion{Issuer: "idp-a", Subject: "alice", Email: "", EmailVerified: true}},
	}
	for i, tc := range cases {
		if _, err := p.Provision(tc.tenant, tc.assertion, tc.requestID); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid request %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	unverified := validAssertion("alice")
	unverified.EmailVerified = false
	if _, err := p.Provision("t1", unverified, "req"); !errors.Is(err, impl.ErrEmailUnverified) {
		t.Fatalf("unverified email error = %v, want ErrEmailUnverified", err)
	}
	unknownIssuer := validAssertion("alice")
	unknownIssuer.Issuer = "idp-b"
	if _, err := p.Provision("t1", unknownIssuer, "req"); !errors.Is(err, impl.ErrUnknownIssuer) {
		t.Fatalf("unknown issuer error = %v, want ErrUnknownIssuer", err)
	}
}

func TestProvisionRejectsUnclaimedDomain(t *testing.T) {
	p := newProvisioner(t, 4)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	other := validAssertion("alice")
	other.Email = "alice@other.com"
	if _, err := p.Provision("t1", other, "req-1"); !errors.Is(err, impl.ErrDomainNotClaimed) {
		t.Fatalf("other domain error = %v, want ErrDomainNotClaimed", err)
	}
	malformed := validAssertion("alice")
	malformed.Email = "alice.example.com"
	if _, err := p.Provision("t1", malformed, "req-2"); !errors.Is(err, impl.ErrDomainNotClaimed) {
		t.Fatalf("malformed email error = %v, want ErrDomainNotClaimed", err)
	}
}

func TestProvisionMapsRolesInStableOrder(t *testing.T) {
	p := newProvisioner(t, 4)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	if err := p.SetGroupRole("t1", "g2", "viewer"); err != nil {
		t.Fatalf("SetGroupRole failed: %v", err)
	}
	if err := p.SetGroupRole("t1", "g1", "editor"); err != nil {
		t.Fatalf("SetGroupRole failed: %v", err)
	}
	assertion := validAssertion("alice")
	assertion.Groups = []string{"g2", "g1", "g1"}
	view := mustProvision(t, p, "t1", "req-1", assertion)
	if view.AccountID != "acct-1" || view.State != "active" || view.TenantID != "t1" {
		t.Fatalf("view = %+v, want acct-1 active in t1", view)
	}
	if len(view.Roles) != 2 || view.Roles[0] != "editor" || view.Roles[1] != "viewer" {
		t.Fatalf("roles = %+v, want [editor viewer]", view.Roles)
	}
	usage := p.SeatUsage("t1")
	if usage.Limit != 4 || usage.Used != 1 || usage.Remaining != 3 || usage.Suspended != 0 {
		t.Fatalf("seat usage = %+v, want 4/1/3/0", usage)
	}
}

func TestProvisionUsesDefaultRole(t *testing.T) {
	p := newProvisioner(t, 4)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	first := validAssertion("alice")
	first.Groups = []string{"unmapped"}
	view := mustProvision(t, p, "t1", "req-1", first)
	if len(view.Roles) != 1 || view.Roles[0] != "viewer" {
		t.Fatalf("roles = %+v, want [viewer]", view.Roles)
	}
	second := validAssertion("bob")
	view = mustProvision(t, p, "t1", "req-2", second)
	if len(view.Roles) != 1 || view.Roles[0] != "viewer" {
		t.Fatalf("roles without groups = %+v, want [viewer]", view.Roles)
	}
}

func TestProvisionExistingSubjectReturnsSameAccount(t *testing.T) {
	p := newProvisioner(t, 4)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	first := mustProvision(t, p, "t1", "req-1", validAssertion("alice"))
	second := mustProvision(t, p, "t1", "req-2", validAssertion("alice"))
	if second.AccountID != first.AccountID {
		t.Fatalf("second account = %q, want %q", second.AccountID, first.AccountID)
	}
	if usage := p.SeatUsage("t1"); usage.Used != 1 {
		t.Fatalf("seats used = %d, want 1", usage.Used)
	}
	if list := p.ListByTenant("t1"); len(list) != 1 {
		t.Fatalf("accounts = %+v, want one", list)
	}
}

func TestRequestIDReplayReturnsFirstAccount(t *testing.T) {
	p := newProvisioner(t, 4)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	first := mustProvision(t, p, "t1", "req-shared", validAssertion("alice"))
	second := mustProvision(t, p, "t1", "req-shared", validAssertion("bob"))
	if second.AccountID != first.AccountID {
		t.Fatalf("replayed account = %q, want %q", second.AccountID, first.AccountID)
	}
	if usage := p.SeatUsage("t1"); usage.Used != 1 {
		t.Fatalf("seats used = %d, want 1", usage.Used)
	}
	if list := p.ListByTenant("t1"); len(list) != 1 {
		t.Fatalf("accounts = %+v, want one", list)
	}
}

func TestSeatBudgetRejectsNewSubject(t *testing.T) {
	p := newProvisioner(t, 1)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	mustProvision(t, p, "t1", "req-1", validAssertion("alice"))
	if _, err := p.Provision("t1", validAssertion("bob"), "req-2"); !errors.Is(err, impl.ErrSeatBudget) {
		t.Fatalf("seat budget error = %v, want ErrSeatBudget", err)
	}
	usage := p.SeatUsage("t1")
	if usage.Used != 1 || usage.Remaining != 0 {
		t.Fatalf("seat usage = %+v, want one used and none remaining", usage)
	}
	if list := p.ListByTenant("t1"); len(list) != 1 {
		t.Fatalf("accounts = %+v, want one", list)
	}
}

func TestConcurrentSameSubjectKeepsOneAccount(t *testing.T) {
	p := newProvisioner(t, 3)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	const workers = 16
	var wg sync.WaitGroup
	views := make(chan impl.AccountView, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			view, err := p.Provision("t1", validAssertion("alice"), fmt.Sprintf("req-%02d", index))
			views <- view
			errs <- err
		}(i)
	}
	wg.Wait()
	close(views)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent provision error = %v, want nil", err)
		}
	}
	for view := range views {
		if view.AccountID != "acct-1" {
			t.Fatalf("account id = %q, want acct-1", view.AccountID)
		}
	}
	if list := p.ListByTenant("t1"); len(list) != 1 {
		t.Fatalf("accounts = %+v, want one", list)
	}
	if usage := p.SeatUsage("t1"); usage.Used != 1 {
		t.Fatalf("seats used = %d, want 1", usage.Used)
	}
}

func TestConcurrentSeatBudgetHasSingleWinner(t *testing.T) {
	p := newProvisioner(t, 1)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := p.Provision("t1", validAssertion(fmt.Sprintf("user-%02d", index)), fmt.Sprintf("req-%02d", index))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success := 0
	budget := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrSeatBudget):
			budget++
		default:
			t.Fatalf("unexpected provision error = %v", err)
		}
	}
	if success != 1 || budget != workers-1 {
		t.Fatalf("concurrent outcomes = %d success / %d budget, want 1 / %d", success, budget, workers-1)
	}
	if list := p.ListByTenant("t1"); len(list) != 1 {
		t.Fatalf("accounts = %+v, want one", list)
	}
	if usage := p.SeatUsage("t1"); usage.Used != 1 {
		t.Fatalf("seats used = %d, want 1", usage.Used)
	}
}

func TestSuspendAndReinstate(t *testing.T) {
	p := newProvisioner(t, 3)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	account := mustProvision(t, p, "t1", "req-1", validAssertion("alice"))
	if err := p.Suspend("t1", "acct-9", "review"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("unknown account error = %v, want ErrUnknownAccount", err)
	}
	if err := p.Suspend("t1", account.AccountID, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank reason error = %v, want ErrInvalidRequest", err)
	}
	if err := p.Suspend("t1", account.AccountID, "review"); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	if _, err := p.Provision("t1", validAssertion("alice"), "req-2"); !errors.Is(err, impl.ErrAccountSuspended) {
		t.Fatalf("suspended provision error = %v, want ErrAccountSuspended", err)
	}
	if usage := p.SeatUsage("t1"); usage.Used != 1 || usage.Suspended != 1 {
		t.Fatalf("seat usage = %+v, want one used and one suspended", usage)
	}
	if err := p.Reinstate("t1", "acct-9"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("unknown reinstate error = %v, want ErrUnknownAccount", err)
	}
	if err := p.Reinstate("t1", account.AccountID); err != nil {
		t.Fatalf("Reinstate failed: %v", err)
	}
	if err := p.Reinstate("t1", account.AccountID); !errors.Is(err, impl.ErrAccountActive) {
		t.Fatalf("second reinstate error = %v, want ErrAccountActive", err)
	}
	view := mustProvision(t, p, "t1", "req-3", validAssertion("alice"))
	if view.AccountID != account.AccountID || view.State != "active" {
		t.Fatalf("view after reinstate = %+v, want the same active account", view)
	}
}

func TestDeprovisionFreesSeatAndKeepsTombstone(t *testing.T) {
	p := newProvisioner(t, 3)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	account := mustProvision(t, p, "t1", "req-1", validAssertion("alice"))
	if err := p.Deprovision("t1", "acct-9"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("unknown account error = %v, want ErrUnknownAccount", err)
	}
	if err := p.Deprovision("t1", account.AccountID); err != nil {
		t.Fatalf("Deprovision failed: %v", err)
	}
	if usage := p.SeatUsage("t1"); usage.Used != 0 || usage.Remaining != 3 {
		t.Fatalf("seat usage = %+v, want no seats used", usage)
	}
	view, ok := p.Lookup("t1", "idp-a", "alice")
	if !ok || view.State != "retired" {
		t.Fatalf("lookup = %+v, %v; want retired tombstone", view, ok)
	}
	if err := p.Deprovision("t1", account.AccountID); !errors.Is(err, impl.ErrAccountRetired) {
		t.Fatalf("second deprovision error = %v, want ErrAccountRetired", err)
	}
	if usage := p.SeatUsage("t1"); usage.Used != 0 {
		t.Fatalf("seats used after second deprovision = %d, want 0", usage.Used)
	}
}

func TestSnapshotRestoreKeepsSeatsAndCounter(t *testing.T) {
	p := newProvisioner(t, 3)
	setupTenant(t, p, "t1", "idp-a", "example.com")
	if err := p.SetGroupRole("t1", "g1", "editor"); err != nil {
		t.Fatalf("SetGroupRole failed: %v", err)
	}
	alice := validAssertion("alice")
	alice.Groups = []string{"g1"}
	first := mustProvision(t, p, "t1", "req-1", alice)
	second := mustProvision(t, p, "t1", "req-2", validAssertion("bob"))
	if err := p.Suspend("t1", second.AccountID, "review"); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProvisioner(t, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, ok := restored.Lookup("t1", "idp-a", "alice")
	if !ok || view.AccountID != first.AccountID || len(view.Roles) != 1 || view.Roles[0] != "editor" {
		t.Fatalf("restored alice = %+v, %v; want acct-1 with editor role", view, ok)
	}
	if usage := restored.SeatUsage("t1"); usage.Used != 2 || usage.Remaining != 1 || usage.Suspended != 1 {
		t.Fatalf("restored usage = %+v, want 2 used / 1 remaining / 1 suspended", usage)
	}
	if err := restored.Deprovision("t1", first.AccountID); err != nil {
		t.Fatalf("Deprovision after restore failed: %v", err)
	}
	third := mustProvision(t, restored, "t1", "req-3", validAssertion("carol"))
	if third.AccountID != "acct-3" {
		t.Fatalf("third account = %q, want acct-3 from the preserved counter", third.AccountID)
	}
	if err := restored.Restore([]byte("broken-provision-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if view, ok := restored.Lookup("t1", "idp-a", "carol"); !ok || view.AccountID != "acct-3" {
		t.Fatalf("lookup after bad restore = %+v, %v; want acct-3 preserved", view, ok)
	}
}
