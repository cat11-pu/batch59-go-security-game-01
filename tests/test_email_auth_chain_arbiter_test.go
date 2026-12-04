package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-vuln-03"
)

func newMailArbiter(maxLookups, maxVoid, maxSigs int) *impl.EmailAuthChainArbiter {
	return impl.NewEmailAuthChainArbiter(impl.AuthChainConfig{
		MaxLookups:     maxLookups,
		MaxVoidLookups: maxVoid,
		MaxSignatures:  maxSigs,
	})
}

func spfTerm(kind, value, qualifier string) impl.SPFTerm {
	return impl.SPFTerm{Kind: kind, Value: value, Qualifier: qualifier}
}

func mustSetSPF(t *testing.T, a *impl.EmailAuthChainArbiter, domain string, terms ...impl.SPFTerm) {
	t.Helper()
	if err := a.SetSPFRecord(domain, terms); err != nil {
		t.Fatalf("SetSPFRecord(%q) failed: %v", domain, err)
	}
}

func mustSetPolicy(t *testing.T, a *impl.EmailAuthChainArbiter, domain string, policy impl.DMARCPolicy) {
	t.Helper()
	if err := a.SetDMARCPolicy(domain, policy); err != nil {
		t.Fatalf("SetDMARCPolicy(%q) failed: %v", domain, err)
	}
}

func mustCheckSPF(t *testing.T, a *impl.EmailAuthChainArbiter, domain, ip string) impl.SPFResult {
	t.Helper()
	res, err := a.SPFCheck(domain, ip)
	if err != nil {
		t.Fatalf("SPFCheck(%q, %q) failed: %v", domain, ip, err)
	}
	return res
}

func rejectPolicy() impl.DMARCPolicy {
	return impl.DMARCPolicy{Policy: impl.PolicyReject, Pct: 100, ADKIM: "s", ASPF: "s"}
}

func failMessage(id string) impl.AuthMessage {
	return impl.AuthMessage{ID: id, FromDomain: "example.com", RemoteIP: "192.0.2.10"}
}

func TestSPFAllIP4AndHostTerms(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "+"))
	res := mustCheckSPF(t, a, "example.com", "192.0.2.10")
	if res.Result != impl.SPFPass || res.AuthDomain != "example.com" || res.Lookups != 0 {
		t.Fatalf("all result = %+v, want pass at example.com", res)
	}

	mustSetSPF(t, a, "ip.example",
		spfTerm("ip4", "192.0.2.0/24", "-"),
		spfTerm("all", "", "~"),
	)
	if res := mustCheckSPF(t, a, "ip.example", "192.0.2.44"); res.Result != impl.SPFFail {
		t.Fatalf("ip4 inside result = %+v, want fail", res)
	}
	if res := mustCheckSPF(t, a, "ip.example", "198.51.100.4"); res.Result != impl.SPFSoftfail {
		t.Fatalf("ip4 outside result = %+v, want softfail", res)
	}

	if err := a.SetHostAddresses("host.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("SetHostAddresses failed: %v", err)
	}
	mustSetSPF(t, a, "a.example", spfTerm("a", "host.example", "+"), spfTerm("all", "", "-"))
	if res := mustCheckSPF(t, a, "a.example", "203.0.113.7"); res.Result != impl.SPFPass || res.Lookups != 1 {
		t.Fatalf("a term result = %+v, want pass with one lookup", res)
	}

	if err := a.SetMX("mx.example", []string{"mail.mx.example"}); err != nil {
		t.Fatalf("SetMX failed: %v", err)
	}
	if err := a.SetHostAddresses("mail.mx.example", []string{"198.51.100.5"}); err != nil {
		t.Fatalf("SetHostAddresses mx failed: %v", err)
	}
	mustSetSPF(t, a, "mx.example", spfTerm("mx", "", "+"), spfTerm("all", "", "-"))
	if res := mustCheckSPF(t, a, "mx.example", "198.51.100.5"); res.Result != impl.SPFPass || res.Lookups != 1 {
		t.Fatalf("mx term result = %+v, want pass with one lookup", res)
	}
}

func TestSPFIncludeUsesIncludedAuthDomain(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetSPF(t, a, "example.com", spfTerm("include", "_spf.example.net", ""))
	mustSetSPF(t, a, "_spf.example.net", spfTerm("all", "", "+"))
	res := mustCheckSPF(t, a, "example.com", "192.0.2.10")
	if res.Result != impl.SPFPass || res.AuthDomain != "_spf.example.net" || res.Lookups != 1 {
		t.Fatalf("include result = %+v, want pass with included auth domain", res)
	}
}

func TestSPFIncludeFailureFallsThrough(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetSPF(t, a, "_bad.example", spfTerm("all", "", "-"))
	mustSetSPF(t, a, "example.com",
		spfTerm("include", "_bad.example", ""),
		spfTerm("ip4", "192.0.2.0/24", "~"),
		spfTerm("all", "", "-"),
	)
	res := mustCheckSPF(t, a, "example.com", "192.0.2.10")
	if res.Result != impl.SPFSoftfail || res.AuthDomain != "example.com" || res.Lookups != 1 {
		t.Fatalf("include fallthrough result = %+v, want softfail at parent domain", res)
	}
}

func TestSPFRedirectAfterUnmatchedTerms(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetSPF(t, a, "example.com",
		spfTerm("ip4", "198.51.100.0/24", "-"),
		spfTerm("redirect", "_redirect.example", ""),
	)
	mustSetSPF(t, a, "_redirect.example", spfTerm("all", "", "+"))
	res := mustCheckSPF(t, a, "example.com", "192.0.2.10")
	if res.Result != impl.SPFPass || res.AuthDomain != "_redirect.example" || res.Lookups != 1 {
		t.Fatalf("redirect result = %+v, want pass at redirect target", res)
	}
}

func TestSPFLookupBudgetBecomesPermerror(t *testing.T) {
	a := newMailArbiter(1, 2, 4)
	mustSetSPF(t, a, "example.com", spfTerm("include", "a.example", ""))
	mustSetSPF(t, a, "a.example", spfTerm("include", "b.example", ""))
	mustSetSPF(t, a, "b.example", spfTerm("all", "", "+"))
	res := mustCheckSPF(t, a, "example.com", "192.0.2.10")
	if res.Result != impl.SPFPermerror {
		t.Fatalf("budget result = %+v, want permerror", res)
	}
	if res.Lookups != 2 {
		t.Fatalf("budget lookups = %d, want 2", res.Lookups)
	}
}

func TestSPFAllPlusRedirectIsPermerror(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetSPF(t, a, "example.com",
		spfTerm("all", "", "-"),
		spfTerm("redirect", "_redirect.example", ""),
	)
	mustSetSPF(t, a, "_redirect.example", spfTerm("all", "", "+"))
	res := mustCheckSPF(t, a, "example.com", "192.0.2.10")
	if res.Result != impl.SPFPermerror {
		t.Fatalf("all plus redirect result = %+v, want permerror", res)
	}
}

func TestDKIMStrictAlignment(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetPolicy(t, a, "example.com", rejectPolicy())
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "-"))

	msg := failMessage("strict-1")
	msg.Signatures = []impl.DKIMSignature{{Domain: "mail.example.com", Selector: "s1", Result: "pass"}}
	verdict, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.DKIMAligned || verdict.DMARCPass || verdict.Disposition != impl.PolicyReject || !verdict.Applied {
		t.Fatalf("strict unaligned verdict = %+v", verdict)
	}

	aligned := failMessage("strict-2")
	aligned.Signatures = []impl.DKIMSignature{{Domain: "example.com", Selector: "s1", Result: "pass"}}
	verdict, err = a.Evaluate(aligned)
	if err != nil {
		t.Fatalf("Evaluate aligned failed: %v", err)
	}
	if !verdict.DKIMAligned || !verdict.DMARCPass || verdict.Disposition != impl.PolicyNone {
		t.Fatalf("strict aligned verdict = %+v", verdict)
	}
}

func TestDKIMRelaxedAlignment(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	if err := a.SetOrganizationalDomain("mail.example.com", "example.com"); err != nil {
		t.Fatalf("SetOrganizationalDomain failed: %v", err)
	}
	policy := rejectPolicy()
	policy.ADKIM = "r"
	mustSetPolicy(t, a, "example.com", policy)
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "-"))

	msg := failMessage("relaxed-1")
	msg.Signatures = []impl.DKIMSignature{{Domain: "mail.example.com", Selector: "s1", Result: "pass"}}
	verdict, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !verdict.DKIMAligned || !verdict.DMARCPass || verdict.Disposition != impl.PolicyNone {
		t.Fatalf("relaxed aligned verdict = %+v", verdict)
	}

	other := failMessage("relaxed-2")
	other.Signatures = []impl.DKIMSignature{{Domain: "mail.other.net", Selector: "s1", Result: "pass"}}
	verdict, err = a.Evaluate(other)
	if err != nil {
		t.Fatalf("Evaluate other failed: %v", err)
	}
	if verdict.DKIMAligned || verdict.DMARCPass || verdict.Disposition != impl.PolicyReject {
		t.Fatalf("relaxed unaligned verdict = %+v", verdict)
	}
}

func TestSPFAlignmentStrictAndRelaxed(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	if err := a.SetOrganizationalDomain("mail.example.com", "example.com"); err != nil {
		t.Fatalf("SetOrganizationalDomain failed: %v", err)
	}
	mustSetPolicy(t, a, "example.com", rejectPolicy())
	mustSetSPF(t, a, "example.com", spfTerm("include", "mail.example.com", ""))
	mustSetSPF(t, a, "mail.example.com", spfTerm("all", "", "+"))

	msg := failMessage("aspf-1")
	verdict, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate strict SPF failed: %v", err)
	}
	if verdict.SPF != impl.SPFPass || verdict.SPFAuthDomain != "mail.example.com" {
		t.Fatalf("SPF pass detail = %+v", verdict)
	}
	if verdict.SPFAligned || verdict.DMARCPass || verdict.Disposition != impl.PolicyReject {
		t.Fatalf("strict SPF alignment verdict = %+v", verdict)
	}

	relaxed := rejectPolicy()
	relaxed.ASPF = "r"
	mustSetPolicy(t, a, "example.com", relaxed)
	verdict, err = a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate relaxed SPF failed: %v", err)
	}
	if !verdict.SPFAligned || !verdict.DMARCPass || verdict.Disposition != impl.PolicyNone {
		t.Fatalf("relaxed SPF alignment verdict = %+v", verdict)
	}
}

func TestDMARCPolicySelectionForSubdomain(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	if err := a.SetOrganizationalDomain("a.example.com", "example.com"); err != nil {
		t.Fatalf("SetOrganizationalDomain failed: %v", err)
	}
	policy := impl.DMARCPolicy{
		Policy:          impl.PolicyReject,
		SubdomainPolicy: impl.PolicyQuarantine,
		Pct:             100,
		ADKIM:           "s",
		ASPF:            "s",
	}
	mustSetPolicy(t, a, "example.com", policy)
	mustSetSPF(t, a, "a.example.com", spfTerm("all", "", "-"))

	sub := failMessage("sub-1")
	sub.FromDomain = "a.example.com"
	verdict, err := a.Evaluate(sub)
	if err != nil {
		t.Fatalf("Evaluate subdomain failed: %v", err)
	}
	if verdict.Policy != impl.PolicyQuarantine || verdict.Disposition != impl.PolicyQuarantine || !verdict.Applied {
		t.Fatalf("subdomain verdict = %+v, want quarantine", verdict)
	}

	apex := failMessage("sub-2")
	verdict, err = a.Evaluate(apex)
	if err != nil {
		t.Fatalf("Evaluate apex failed: %v", err)
	}
	if verdict.Policy != impl.PolicyReject || verdict.Disposition != impl.PolicyReject || !verdict.Applied {
		t.Fatalf("apex verdict = %+v, want reject", verdict)
	}
}

func TestDMARCPctBoundariesAndStableVerdict(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetPolicy(t, a, "example.com", rejectPolicy())
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "-"))

	msg := failMessage("pct-1")
	full, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate pct=100 failed: %v", err)
	}
	if !full.Applied || full.Disposition != impl.PolicyReject {
		t.Fatalf("pct=100 verdict = %+v", full)
	}
	if full.Bucket < 0 || full.Bucket > 99 {
		t.Fatalf("bucket = %d, want 0..99", full.Bucket)
	}
	again, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("repeated Evaluate failed: %v", err)
	}
	if !reflect.DeepEqual(full, again) {
		t.Fatalf("repeated verdict = %+v, want %+v", again, full)
	}

	zero := rejectPolicy()
	zero.Pct = 0
	mustSetPolicy(t, a, "example.com", zero)
	skipped, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate pct=0 failed: %v", err)
	}
	if skipped.Applied || skipped.Disposition != impl.PolicyNone || skipped.Bucket != full.Bucket {
		t.Fatalf("pct=0 verdict = %+v, want no disposition", skipped)
	}
}

func TestNoPolicyStillReportsAuthentication(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "+"))
	verdict, err := a.Evaluate(failMessage("none-1"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !verdict.DMARCPass || verdict.Policy != impl.PolicyNone || verdict.Disposition != impl.PolicyNone || verdict.Applied {
		t.Fatalf("no policy verdict = %+v", verdict)
	}
}

func TestSignatureBudgetAndRepeatedVerdict(t *testing.T) {
	a := newMailArbiter(10, 2, 2)
	mustSetPolicy(t, a, "example.com", rejectPolicy())
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "-"))

	tooMany := failMessage("sigs-1")
	tooMany.Signatures = []impl.DKIMSignature{
		{Domain: "example.com", Result: "fail"},
		{Domain: "example.com", Result: "fail"},
		{Domain: "example.com", Result: "fail"},
	}
	if _, err := a.Evaluate(tooMany); !errors.Is(err, impl.ErrSignatureBudget) {
		t.Fatalf("signature budget error = %v, want ErrSignatureBudget", err)
	}

	ok := failMessage("sigs-2")
	ok.Signatures = []impl.DKIMSignature{{Domain: "other.example", Result: "fail"}}
	first, err := a.Evaluate(ok)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	second, err := a.Evaluate(ok)
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated verdict = %+v, want %+v", second, first)
	}
	if stats := a.Stats(); stats.Evaluations != 2 {
		t.Fatalf("evaluations = %d, want 2", stats.Evaluations)
	}
}

func TestSnapshotRestoreKeepsVerdict(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetPolicy(t, a, "example.com", rejectPolicy())
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "-"))
	msg := failMessage("snap-1")
	before, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	if err := a.SetDMARCPolicy("example.com", impl.DMARCPolicy{Policy: impl.PolicyNone, Pct: 100}); err != nil {
		t.Fatalf("SetDMARCPolicy failed: %v", err)
	}
	changed, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate changed failed: %v", err)
	}
	if changed.Disposition != impl.PolicyNone {
		t.Fatalf("changed verdict = %+v, want none", changed)
	}

	if err := a.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("Evaluate after restore failed: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("restored verdict = %+v, want %+v", after, before)
	}
	if err := a.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if policy, ok := a.LookupPolicy("example.com"); !ok || policy.Policy != impl.PolicyReject {
		t.Fatalf("policy after bad restore = %+v ok=%v", policy, ok)
	}
}

func TestConcurrentEvaluateIsConsistent(t *testing.T) {
	a := newMailArbiter(10, 2, 4)
	mustSetPolicy(t, a, "example.com", rejectPolicy())
	mustSetSPF(t, a, "example.com", spfTerm("all", "", "+"))
	msg := failMessage("parallel-1")

	first, err := a.Evaluate(msg)
	if err != nil {
		t.Fatalf("baseline Evaluate failed: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := a.Evaluate(msg)
			if err != nil {
				errs <- err
				return
			}
			if !reflect.DeepEqual(got, first) {
				errs <- errors.New("unstable verdict")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Evaluate failed: %v", err)
	}
	if stats := a.Stats(); stats.Evaluations != workers+1 {
		t.Fatalf("evaluations = %d, want %d", stats.Evaluations, workers+1)
	}
}
