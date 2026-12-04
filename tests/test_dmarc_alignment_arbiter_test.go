package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-net-09"
)

func newDmarcArbiter() *impl.DmarcAlignmentArbiter {
	return impl.NewDmarcAlignmentArbiter(impl.DmarcConfig{MaxPolicies: 8, MaxPolicyProbes: 5})
}

func dmarcPolicy(domain string, mode, subdomain impl.Mode, align impl.Alignment) impl.Policy {
	return impl.Policy{Domain: domain, Mode: mode, SubdomainMode: subdomain, Alignment: align}
}

func dmarcMessage(from, spfDomain string, dkimDomains ...string) impl.Message {
	return impl.Message{
		MessageID:   "msg-1",
		FromDomain:  from,
		SPFPass:     spfDomain != "",
		SPFDomain:   spfDomain,
		DKIMPass:    len(dkimDomains) > 0,
		DKIMDomains: dkimDomains,
	}
}

func TestConfigAndPolicyValidation(t *testing.T) {
	bad := impl.NewDmarcAlignmentArbiter(impl.DmarcConfig{MaxPolicies: 0, MaxPolicyProbes: 4})
	if _, err := bad.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("bad config error = %v, want ErrBadConfig", err)
	}
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("nodot", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); !errors.Is(err, impl.ErrBadPolicy) {
		t.Fatalf("domain without dot error = %v, want ErrBadPolicy", err)
	}
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.Mode("block"), impl.ModeReject, impl.AlignmentRelaxed)); !errors.Is(err, impl.ErrBadPolicy) {
		t.Fatalf("invalid mode error = %v, want ErrBadPolicy", err)
	}
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.Mode("block"), impl.AlignmentRelaxed)); !errors.Is(err, impl.ErrBadPolicy) {
		t.Fatalf("invalid subdomain mode error = %v, want ErrBadPolicy", err)
	}
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.Alignment("loose"))); !errors.Is(err, impl.ErrBadPolicy) {
		t.Fatalf("invalid alignment error = %v, want ErrBadPolicy", err)
	}
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("valid policy after rejections failed: %v", err)
	}
}

func TestRegisterPolicyReturnsVersionOne(t *testing.T) {
	a := newDmarcArbiter()
	info, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeQuarantine, impl.ModeReject, impl.AlignmentStrict))
	if err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	if info.Domain != "example.com" || info.Mode != impl.ModeQuarantine || info.SubdomainMode != impl.ModeReject {
		t.Fatalf("policy info = %+v, want example.com quarantine with reject subdomains", info)
	}
	if info.Alignment != impl.AlignmentStrict || info.Version != 1 {
		t.Fatalf("policy alignment/version = %v/%d, want strict/1", info.Alignment, info.Version)
	}
	stored, ok := a.PolicyInfo("example.com")
	if !ok || stored != info {
		t.Fatalf("PolicyInfo = %+v, %v; want the stored policy", stored, ok)
	}
	if got := a.DomainCount(); got != 1 {
		t.Fatalf("domain count = %d, want 1", got)
	}
	if got := a.Stats().PolicyWrites; got != 1 {
		t.Fatalf("policy writes = %d, want 1", got)
	}
}

func TestRegisterRejectsDuplicateAndBudget(t *testing.T) {
	a := newDmarcArbiter()
	policy := dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)
	if _, err := a.RegisterPolicy(policy); err != nil {
		t.Fatalf("first RegisterPolicy failed: %v", err)
	}
	if _, err := a.RegisterPolicy(policy); !errors.Is(err, impl.ErrPolicyExists) {
		t.Fatalf("duplicate policy error = %v, want ErrPolicyExists", err)
	}
	small := impl.NewDmarcAlignmentArbiter(impl.DmarcConfig{MaxPolicies: 1, MaxPolicyProbes: 4})
	if _, err := small.RegisterPolicy(policy); err != nil {
		t.Fatalf("first policy in small arbiter failed: %v", err)
	}
	if _, err := small.RegisterPolicy(dmarcPolicy("other.com", impl.ModeNone, impl.ModeNone, impl.AlignmentRelaxed)); !errors.Is(err, impl.ErrPolicyBudget) {
		t.Fatalf("policy budget error = %v, want ErrPolicyBudget", err)
	}
}

func TestUpdatePolicyVersioning(t *testing.T) {
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	updated, err := a.UpdatePolicy("example.com", dmarcPolicy("example.com", impl.ModeQuarantine, impl.ModeNone, impl.AlignmentStrict), 1)
	if err != nil {
		t.Fatalf("UpdatePolicy failed: %v", err)
	}
	if updated.Version != 2 || updated.Mode != impl.ModeQuarantine || updated.SubdomainMode != impl.ModeNone {
		t.Fatalf("updated policy = %+v, want version 2 with quarantine and none", updated)
	}
	if _, err := a.UpdatePolicy("example.com", dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed), 1); !errors.Is(err, impl.ErrPolicyStale) {
		t.Fatalf("stale update error = %v, want ErrPolicyStale", err)
	}
	if _, err := a.UpdatePolicy("missing.com", dmarcPolicy("missing.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed), 1); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("unknown update error = %v, want ErrPolicyNotFound", err)
	}
	if _, err := a.UpdatePolicy("example.com", dmarcPolicy("other.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed), 2); !errors.Is(err, impl.ErrBadPolicy) {
		t.Fatalf("mismatched domain update error = %v, want ErrBadPolicy", err)
	}
}

func TestRemovePolicy(t *testing.T) {
	a := newDmarcArbiter()
	if err := a.RemovePolicy("missing.com"); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("remove missing error = %v, want ErrPolicyNotFound", err)
	}
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	if err := a.RemovePolicy("example.com"); err != nil {
		t.Fatalf("RemovePolicy failed: %v", err)
	}
	if _, ok := a.PolicyInfo("example.com"); ok {
		t.Fatal("removed policy is still reported")
	}
	again, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeNone, impl.ModeNone, impl.AlignmentRelaxed))
	if err != nil {
		t.Fatalf("re-register failed: %v", err)
	}
	if again.Version != 1 {
		t.Fatalf("re-registered version = %d, want 1", again.Version)
	}
}

func TestEvaluateAlignedSPF(t *testing.T) {
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentStrict)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	verdict, err := a.Evaluate(dmarcMessage("example.com", "example.com"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Disposition != impl.ModeNone || verdict.Reason != impl.ReasonAlignedSPF {
		t.Fatalf("verdict = %+v, want none/aligned-spf", verdict)
	}
	if !verdict.SPFAligned || verdict.DKIMAligned || verdict.PolicyDomain != "example.com" || verdict.Probes != 1 {
		t.Fatalf("alignment details = %+v, want exact SPF alignment in one probe", verdict)
	}
	stats := a.Stats()
	if stats.Evaluations != 1 || stats.None != 1 || stats.Probes != 1 {
		t.Fatalf("stats = %+v, want one evaluation with one probe and none", stats)
	}
}

func TestEvaluateAlignedDKIMSubdomainRelaxed(t *testing.T) {
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	verdict, err := a.Evaluate(dmarcMessage("mail.example.com", "", "dkim.example.com"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Disposition != impl.ModeNone || verdict.Reason != impl.ReasonAlignedDKIM {
		t.Fatalf("verdict = %+v, want none/aligned-dkim", verdict)
	}
	if verdict.SPFAligned || !verdict.DKIMAligned || verdict.PolicyDomain != "example.com" {
		t.Fatalf("alignment details = %+v, want relaxed DKIM alignment on example.com", verdict)
	}
	if verdict.Probes != 2 {
		t.Fatalf("probes = %d, want 2 for mail.example.com", verdict.Probes)
	}
}

func TestEvaluateNoAlignedAuthUsesMode(t *testing.T) {
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	verdict, err := a.Evaluate(dmarcMessage("example.com", "other.com"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Disposition != impl.ModeReject || verdict.Reason != impl.ReasonNoAlignedAuth {
		t.Fatalf("verdict = %+v, want reject/no-aligned-auth", verdict)
	}
	if verdict.SPFAligned || verdict.DKIMAligned {
		t.Fatalf("alignment flags = %+v, want both false", verdict)
	}
	if got := a.Stats().Reject; got != 1 {
		t.Fatalf("reject count = %d, want 1", got)
	}
}

func TestEvaluateSubdomainUsesSubdomainMode(t *testing.T) {
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeQuarantine, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	sub, err := a.Evaluate(dmarcMessage("news.example.com", "other.com"))
	if err != nil {
		t.Fatalf("Evaluate(subdomain) failed: %v", err)
	}
	if sub.Disposition != impl.ModeQuarantine || sub.Reason != impl.ReasonNoAlignedAuth || sub.PolicyDomain != "example.com" {
		t.Fatalf("subdomain verdict = %+v, want quarantine on example.com", sub)
	}
	exact, err := a.Evaluate(dmarcMessage("example.com", "other.com"))
	if err != nil {
		t.Fatalf("Evaluate(exact) failed: %v", err)
	}
	if exact.Disposition != impl.ModeReject {
		t.Fatalf("exact verdict = %+v, want reject", exact)
	}
	stats := a.Stats()
	if stats.Quarantine != 1 || stats.Reject != 1 {
		t.Fatalf("stats = %+v, want one quarantine and one reject", stats)
	}
}

func TestEvaluateStrictVsRelaxedAlignment(t *testing.T) {
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("strict.example", impl.ModeReject, impl.ModeReject, impl.AlignmentStrict)); err != nil {
		t.Fatalf("RegisterPolicy(strict) failed: %v", err)
	}
	if _, err := a.RegisterPolicy(dmarcPolicy("relaxed.example", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy(relaxed) failed: %v", err)
	}
	strict, err := a.Evaluate(dmarcMessage("strict.example", "sub.strict.example"))
	if err != nil {
		t.Fatalf("Evaluate(strict) failed: %v", err)
	}
	if strict.Disposition != impl.ModeReject || strict.SPFAligned {
		t.Fatalf("strict verdict = %+v, want reject without alignment", strict)
	}
	relaxed, err := a.Evaluate(dmarcMessage("relaxed.example", "sub.relaxed.example"))
	if err != nil {
		t.Fatalf("Evaluate(relaxed) failed: %v", err)
	}
	if relaxed.Disposition != impl.ModeNone || !relaxed.SPFAligned || relaxed.Reason != impl.ReasonAlignedSPF {
		t.Fatalf("relaxed verdict = %+v, want aligned SPF and none", relaxed)
	}
}

func TestEvaluateNoPolicy(t *testing.T) {
	a := newDmarcArbiter()
	verdict, err := a.Evaluate(dmarcMessage("unknown.test", "other.test"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Disposition != impl.ModeNone || verdict.Reason != impl.ReasonNoPolicy {
		t.Fatalf("verdict = %+v, want none/no-policy", verdict)
	}
	if verdict.PolicyDomain != "" || verdict.Probes != 2 {
		t.Fatalf("verdict = %+v, want no policy domain and two probes", verdict)
	}
	if got := a.Stats().None; got != 1 {
		t.Fatalf("none count = %d, want 1", got)
	}
}

func TestEvaluateProbeBudget(t *testing.T) {
	a := impl.NewDmarcAlignmentArbiter(impl.DmarcConfig{MaxPolicies: 4, MaxPolicyProbes: 2})
	if _, err := a.Evaluate(dmarcMessage("a.b.example.com", "other.com")); !errors.Is(err, impl.ErrProbeBudget) {
		t.Fatalf("probe budget error = %v, want ErrProbeBudget", err)
	}
	if got := a.Stats().Rejections; got != 1 {
		t.Fatalf("rejections = %d, want 1", got)
	}
	if _, err := a.RegisterPolicy(dmarcPolicy("a.b.example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	verdict, err := a.Evaluate(dmarcMessage("a.b.example.com", "other.com"))
	if err != nil {
		t.Fatalf("exact policy evaluation failed: %v", err)
	}
	if verdict.Probes != 1 || verdict.Disposition != impl.ModeReject {
		t.Fatalf("verdict = %+v, want one probe and reject", verdict)
	}
}

func TestEvaluateRejectsInvalidMessage(t *testing.T) {
	a := newDmarcArbiter()
	invalid := []impl.Message{
		{MessageID: "", FromDomain: "example.com"},
		{MessageID: "m", FromDomain: ""},
		{MessageID: "m", FromDomain: "example.com", SPFPass: true},
		{MessageID: "m", FromDomain: "example.com", DKIMPass: true},
	}
	for i, m := range invalid {
		if _, err := a.Evaluate(m); !errors.Is(err, impl.ErrInvalidMessage) {
			t.Fatalf("invalid message %d error = %v, want ErrInvalidMessage", i, err)
		}
	}
	if _, err := a.Evaluate(dmarcMessage("example.com", "example.com")); err != nil {
		t.Fatalf("valid message failed: %v", err)
	}
}

func TestSnapshotRestorePoliciesAndVersions(t *testing.T) {
	a := newDmarcArbiter()
	if _, err := a.RegisterPolicy(dmarcPolicy("example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	if _, err := a.UpdatePolicy("example.com", dmarcPolicy("example.com", impl.ModeQuarantine, impl.ModeNone, impl.AlignmentStrict), 1); err != nil {
		t.Fatalf("UpdatePolicy failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDmarcAlignmentArbiter(impl.DmarcConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != (impl.DmarcConfig{MaxPolicies: 8, MaxPolicyProbes: 5}) {
		t.Fatalf("restored config = %+v, want original config", got)
	}
	info, ok := restored.PolicyInfo("example.com")
	if !ok || info.Version != 2 || info.Mode != impl.ModeQuarantine || info.Alignment != impl.AlignmentStrict {
		t.Fatalf("restored policy = %+v, %v; want version 2 quarantine strict", info, ok)
	}
	verdict, err := restored.Evaluate(dmarcMessage("example.com", "other.com"))
	if err != nil {
		t.Fatalf("Evaluate after restore failed: %v", err)
	}
	if verdict.Disposition != impl.ModeQuarantine {
		t.Fatalf("restored disposition = %v, want quarantine", verdict.Disposition)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.PolicyInfo("example.com"); !ok {
		t.Fatal("failed restore cleared the previous policies")
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentPolicyWrites(t *testing.T) {
	a := impl.NewDmarcAlignmentArbiter(impl.DmarcConfig{MaxPolicies: 8, MaxPolicyProbes: 5})
	if _, err := a.RegisterPolicy(dmarcPolicy("base.example.com", impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed)); err != nil {
		t.Fatalf("RegisterPolicy(base) failed: %v", err)
	}
	const workers = 32
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	budget := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			domain := "d" + strconv.Itoa(idx) + ".example.com"
			_, err := a.RegisterPolicy(dmarcPolicy(domain, impl.ModeReject, impl.ModeReject, impl.AlignmentRelaxed))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				accepted++
			} else if errors.Is(err, impl.ErrPolicyBudget) {
				budget++
			}
		}(i)
	}
	wg.Wait()
	if accepted != 7 || budget != workers-7 {
		t.Fatalf("concurrent register = %d accepted / %d budget, want 7 / %d", accepted, budget, workers-7)
	}
	if got := a.DomainCount(); got != 8 {
		t.Fatalf("domain count = %d, want 8", got)
	}
	var updates sync.WaitGroup
	var updateMu sync.Mutex
	wins := 0
	stale := 0
	for i := 0; i < 16; i++ {
		updates.Add(1)
		go func() {
			defer updates.Done()
			_, err := a.UpdatePolicy("base.example.com", dmarcPolicy("base.example.com", impl.ModeQuarantine, impl.ModeNone, impl.AlignmentStrict), 1)
			updateMu.Lock()
			defer updateMu.Unlock()
			if err == nil {
				wins++
			} else if errors.Is(err, impl.ErrPolicyStale) {
				stale++
			}
		}()
	}
	updates.Wait()
	if wins != 1 || stale != 15 {
		t.Fatalf("concurrent update = %d wins / %d stale, want 1 / 15", wins, stale)
	}
	info, _ := a.PolicyInfo("base.example.com")
	if info.Version != 2 {
		t.Fatalf("base version = %d, want 2", info.Version)
	}
}
