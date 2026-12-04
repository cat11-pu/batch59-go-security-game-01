package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-sys-04"
)

var ruleNow = time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)

const (
	deployCommand = "/usr/local/bin/deploy"
	digestA       = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB       = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func newEvaluator() *impl.SudoRuleEvaluator {
	e := impl.NewSudoRuleEvaluator(impl.SudoConfig{
		MaxRules:     8,
		DefaultRunAs: "build",
		Hostname:     "ci-01",
	})
	e.SetNow(ruleNow)
	return e
}

func allowRule(id string) impl.SudoRule {
	return impl.SudoRule{
		RuleID:    id,
		Principal: "alice",
		Host:      "*",
		Command:   deployCommand,
		Args:      []string{"status", "*"},
	}
}

func deployRequest() impl.SudoRequest {
	return impl.SudoRequest{
		User:    "alice",
		Groups:  []string{"ops"},
		Host:    "ci-01",
		Command: deployCommand,
		Args:    []string{"status", "nginx"},
	}
}

func stageRules(t *testing.T, e *impl.SudoRuleEvaluator, gen uint64, rules []impl.SudoRule) {
	t.Helper()
	if err := e.StageRules(gen, rules); err != nil {
		t.Fatalf("StageRules(%d) failed: %v", gen, err)
	}
}

func commitRules(t *testing.T, e *impl.SudoRuleEvaluator, gen uint64) {
	t.Helper()
	if err := e.Commit(gen); err != nil {
		t.Fatalf("Commit(%d) failed: %v", gen, err)
	}
}

func TestStageCommitAndEvaluateAllowedRequest(t *testing.T) {
	e := newEvaluator()
	stageRules(t, e, 1, []impl.SudoRule{allowRule("r1")})
	commitRules(t, e, 1)
	decision, err := e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Allowed || !decision.Matched || decision.Deny {
		t.Fatalf("decision = %+v, want allowed match", decision)
	}
	if decision.RunAs != "build" || decision.RuleID != "r1" || decision.Index != 0 {
		t.Fatalf("decision detail = %+v, want default run-as from r1 at index 0", decision)
	}
	if e.Generation() != 1 || e.RuleCount(1) != 1 {
		t.Fatalf("generation = %d count = %d, want 1 and 1", e.Generation(), e.RuleCount(1))
	}
	stats := e.Stats()
	if stats.Evaluations != 1 || stats.Allowed != 1 {
		t.Fatalf("stats = %+v, want one allowed evaluation", stats)
	}
}

func TestEvaluateWithoutMatchingRule(t *testing.T) {
	e := newEvaluator()
	stageRules(t, e, 1, []impl.SudoRule{allowRule("r1")})
	commitRules(t, e, 1)
	req := deployRequest()
	req.Command = "/usr/local/bin/restart"
	decision, err := e.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed || decision.Matched || decision.Deny {
		t.Fatalf("decision = %+v, want unmatched decision", decision)
	}
	if decision.RuleID != "" {
		t.Fatalf("unmatched decision rule = %q, want empty", decision.RuleID)
	}
}

func TestLastMatchingRuleWins(t *testing.T) {
	e := newEvaluator()
	allow := allowRule("r-allow")
	deny := allowRule("r-deny")
	deny.Deny = true
	stageRules(t, e, 1, []impl.SudoRule{allow, deny})
	commitRules(t, e, 1)
	decision, err := e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed || !decision.Deny || !decision.Matched {
		t.Fatalf("decision = %+v, want last deny rule to win", decision)
	}
	stageRules(t, e, 2, []impl.SudoRule{deny, allow})
	commitRules(t, e, 2)
	decision, err = e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate after reorder failed: %v", err)
	}
	if !decision.Allowed || decision.Deny {
		t.Fatalf("decision after reorder = %+v, want last allow rule to win", decision)
	}
}

func TestGroupPrincipalMatching(t *testing.T) {
	e := newEvaluator()
	rule := allowRule("r-group")
	rule.Principal = "%ops"
	stageRules(t, e, 1, []impl.SudoRule{rule})
	commitRules(t, e, 1)
	decision, err := e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("group member decision = %+v, want allowed", decision)
	}
	req := deployRequest()
	req.Groups = []string{"dev"}
	decision, err = e.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate non-member failed: %v", err)
	}
	if decision.Allowed || decision.Matched {
		t.Fatalf("non-member decision = %+v, want unmatched", decision)
	}
}

func TestHostAndRunAsMatching(t *testing.T) {
	e := newEvaluator()
	rule := allowRule("r-host")
	rule.Host = "ci-01"
	stageRules(t, e, 1, []impl.SudoRule{rule})
	commitRules(t, e, 1)
	req := deployRequest()
	req.Host = "ci-02"
	decision, err := e.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if decision.Allowed || decision.Matched {
		t.Fatalf("other host decision = %+v, want unmatched", decision)
	}
	decision, err = e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate default run-as failed: %v", err)
	}
	if !decision.Allowed || decision.RunAs != "build" {
		t.Fatalf("default run-as decision = %+v, want build", decision)
	}
}

func TestArgumentPatternsMatchPositionally(t *testing.T) {
	e := newEvaluator()
	stageRules(t, e, 1, []impl.SudoRule{allowRule("r1")})
	commitRules(t, e, 1)
	for _, args := range [][]string{
		{"status"},
		{"status", "nginx", "extra"},
		{"restart", "nginx"},
		{"status", "NGINX"},
	} {
		req := deployRequest()
		req.Args = args
		decision, err := e.Evaluate(req)
		if err != nil {
			t.Fatalf("Evaluate(%v) failed: %v", args, err)
		}
		if decision.Allowed || decision.Matched {
			t.Fatalf("args %v decision = %+v, want unmatched", args, decision)
		}
	}
}

func TestBadCommandPathsAreRejected(t *testing.T) {
	e := newEvaluator()
	for _, command := range []string{
		"bin/deploy",
		"/usr/local/../bin/deploy",
		"/usr//local/bin/deploy",
		"/usr/local/bin/deploy*",
	} {
		rule := allowRule("r1")
		rule.Command = command
		if err := e.StageRules(1, []impl.SudoRule{rule}); !errors.Is(err, impl.ErrBadRule) {
			t.Fatalf("command %q error = %v, want ErrBadRule", command, err)
		}
	}
	req := deployRequest()
	req.Command = "bin/deploy"
	if _, err := e.Evaluate(req); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad request command error = %v, want ErrInvalidRequest", err)
	}
}

func TestDuplicateRulesAndRuleBudget(t *testing.T) {
	e := newEvaluator()
	dup := allowRule("r1")
	if err := e.StageRules(1, []impl.SudoRule{dup, dup}); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("duplicate rule error = %v, want ErrDuplicateRule", err)
	}
	small := impl.NewSudoRuleEvaluator(impl.SudoConfig{MaxRules: 1, DefaultRunAs: "build"})
	small.SetNow(ruleNow)
	if err := small.StageRules(1, []impl.SudoRule{allowRule("r1"), allowRule("r2")}); !errors.Is(err, impl.ErrRuleBudget) {
		t.Fatalf("rule budget error = %v, want ErrRuleBudget", err)
	}
	if err := small.Commit(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("commit after rejected batch error = %v, want ErrNoStaging", err)
	}
}

func TestDigestPinningRequiresMatchingRequestDigest(t *testing.T) {
	e := newEvaluator()
	rule := allowRule("r1")
	rule.Digest = digestA
	stageRules(t, e, 1, []impl.SudoRule{rule})
	commitRules(t, e, 1)
	req := deployRequest()
	req.Digest = digestA
	decision, err := e.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate with digest failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("digest match decision = %+v, want allowed", decision)
	}
	req.Digest = ""
	decision, err = e.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate without digest failed: %v", err)
	}
	if decision.Allowed || decision.Matched {
		t.Fatalf("missing digest decision = %+v, want unmatched", decision)
	}
	req.Digest = digestB
	decision, err = e.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate with other digest failed: %v", err)
	}
	if decision.Allowed || decision.Matched {
		t.Fatalf("other digest decision = %+v, want unmatched", decision)
	}
	bad := allowRule("r-bad")
	bad.Digest = "sha256:xyz"
	if err := e.StageRules(2, []impl.SudoRule{bad}); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("bad digest error = %v, want ErrBadRule", err)
	}
}

func TestRuleTimeWindowIsLeftClosedRightOpen(t *testing.T) {
	e := newEvaluator()
	rule := allowRule("r1")
	rule.NotBefore = ruleNow
	rule.NotAfter = ruleNow.Add(time.Hour)
	stageRules(t, e, 1, []impl.SudoRule{rule})
	commitRules(t, e, 1)
	e.SetNow(ruleNow.Add(-time.Minute))
	decision, err := e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate before window failed: %v", err)
	}
	if decision.Matched {
		t.Fatalf("before window decision = %+v, want unmatched", decision)
	}
	e.SetNow(ruleNow)
	decision, err = e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate at window start failed: %v", err)
	}
	if !decision.Matched {
		t.Fatalf("window start decision = %+v, want matched", decision)
	}
	e.SetNow(ruleNow.Add(time.Hour))
	decision, err = e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate at window end failed: %v", err)
	}
	if decision.Matched {
		t.Fatalf("window end decision = %+v, want unmatched", decision)
	}
}

func TestStagingGenerationFlow(t *testing.T) {
	e := newEvaluator()
	if err := e.StageRules(2, []impl.SudoRule{allowRule("r1")}); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("future generation error = %v, want ErrGenerationMismatch", err)
	}
	stageRules(t, e, 1, []impl.SudoRule{allowRule("r1")})
	if err := e.StageRules(1, []impl.SudoRule{allowRule("r2")}); !errors.Is(err, impl.ErrStagingBusy) {
		t.Fatalf("second stage error = %v, want ErrStagingBusy", err)
	}
	if err := e.Commit(0); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("wrong commit generation error = %v, want ErrGenerationMismatch", err)
	}
	if err := e.Abort(1); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if err := e.Commit(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("commit after abort error = %v, want ErrNoStaging", err)
	}
}

func TestExplicitDenyDecision(t *testing.T) {
	e := newEvaluator()
	allow := allowRule("r-allow")
	deny := allowRule("r-deny")
	deny.Deny = true
	deny.Password = true
	stageRules(t, e, 1, []impl.SudoRule{allow, deny})
	commitRules(t, e, 1)
	decision, err := e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !decision.Matched || !decision.Deny || decision.Allowed {
		t.Fatalf("deny decision = %+v, want matched explicit deny", decision)
	}
	if decision.RunAs != "build" {
		t.Fatalf("deny run-as = %q, want default build", decision.RunAs)
	}
}

func TestConcurrentCommitHasSingleWinner(t *testing.T) {
	e := newEvaluator()
	stageRules(t, e, 1, []impl.SudoRule{allowRule("r1")})
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- e.Commit(1)
		}()
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrNoStaging):
		default:
			t.Fatalf("concurrent commit error = %v, want nil or ErrNoStaging", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful commits = %d, want exactly 1", successes)
	}
	if e.Generation() != 1 || e.RuleCount(1) != 1 {
		t.Fatalf("generation = %d count = %d, want 1 and 1", e.Generation(), e.RuleCount(1))
	}
}

func TestSnapshotRestorePreservesDecision(t *testing.T) {
	e := newEvaluator()
	stageRules(t, e, 1, []impl.SudoRule{allowRule("r1")})
	commitRules(t, e, 1)
	before, err := e.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate before snapshot failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEvaluator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, err := restored.Evaluate(deployRequest())
	if err != nil {
		t.Fatalf("Evaluate after restore failed: %v", err)
	}
	if after.Allowed != before.Allowed || after.RunAs != before.RunAs || after.RuleID != before.RuleID {
		t.Fatalf("restored decision = %+v, want %+v", after, before)
	}
	if restored.Generation() != 1 {
		t.Fatalf("restored generation = %d, want 1", restored.Generation())
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if decision, err := restored.Evaluate(deployRequest()); err != nil || !decision.Allowed {
		t.Fatalf("decision after rejected restore = %+v/%v, want allowed", decision, err)
	}
}

func TestExplainTracesEveryRuleWithoutCounting(t *testing.T) {
	e := newEvaluator()
	allow := allowRule("r-allow")
	other := allowRule("r-other")
	other.Command = "/usr/local/bin/restart"
	deny := allowRule("r-deny")
	deny.Deny = true
	stageRules(t, e, 1, []impl.SudoRule{allow, other, deny})
	commitRules(t, e, 1)
	trace, err := e.Explain(deployRequest())
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if len(trace.Matches) != 3 {
		t.Fatalf("trace matches = %d, want 3", len(trace.Matches))
	}
	if !trace.Matches[0].Matched || trace.Matches[1].Matched || !trace.Matches[2].Matched {
		t.Fatalf("trace matches = %+v, want matched, unmatched, matched", trace.Matches)
	}
	if trace.Decision.Allowed || !trace.Decision.Deny {
		t.Fatalf("trace decision = %+v, want deny", trace.Decision)
	}
	if stats := e.Stats(); stats.Evaluations != 0 {
		t.Fatalf("stats after Explain = %+v, want no evaluation counted", stats)
	}
	if _, err := e.Evaluate(deployRequest()); err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if stats := e.Stats(); stats.Evaluations != 1 {
		t.Fatalf("stats after Evaluate = %+v, want one evaluation", stats)
	}
}
