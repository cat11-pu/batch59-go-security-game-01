package task

import (
	"errors"
	"reflect"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-sys-09"
)

func newWatchRegistry() *impl.AuditWatchRegistry {
	return impl.NewAuditWatchRegistry(impl.WatchConfig{MaxRules: 8, MaxMatchesPerEvent: 16})
}

func watchRule(path, key string, mask uint32, subtree bool) impl.WatchRule {
	return impl.WatchRule{Path: path, Key: key, Mask: mask, Subtree: subtree}
}

func TestConfigAndRuleValidation(t *testing.T) {
	bad := impl.NewAuditWatchRegistry(impl.WatchConfig{MaxRules: 0, MaxMatchesPerEvent: 4})
	if _, _, err := bad.Add(watchRule("/var/log/app", "log", impl.MaskRead, false)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("bad config error = %v, want ErrBadConfig", err)
	}
	r := newWatchRegistry()
	if _, _, err := r.Add(watchRule("var/log/app", "log", impl.MaskRead, false)); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("relative path error = %v, want ErrBadRule", err)
	}
	if _, _, err := r.Add(watchRule("", "log", impl.MaskRead, false)); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("empty path error = %v, want ErrBadRule", err)
	}
	if _, _, err := r.Add(watchRule("/var/log/app", "", impl.MaskRead, false)); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("empty key error = %v, want ErrBadRule", err)
	}
	if _, _, err := r.Add(watchRule("/var/log/app", "log", 0, false)); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("zero mask error = %v, want ErrBadRule", err)
	}
	if _, _, err := r.Add(watchRule("/var/log/app", "log", 1<<7, false)); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("unknown mask bit error = %v, want ErrBadRule", err)
	}
	if _, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskRead, false)); err != nil {
		t.Fatalf("valid rule after rejections failed: %v", err)
	}
}

func TestAddStoresNormalizedRule(t *testing.T) {
	r := newWatchRegistry()
	stored, merged, err := r.Add(watchRule("/srv/app/../app", "  exec  ", impl.MaskRead|impl.MaskExec, true))
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if merged {
		t.Fatal("first Add reported a merge")
	}
	if stored.Path != "/srv/app" {
		t.Fatalf("stored path = %s, want /srv/app", stored.Path)
	}
	if stored.Key != "exec" || stored.Mask != impl.MaskRead|impl.MaskExec || !stored.Subtree {
		t.Fatalf("stored rule = %+v, want trimmed key, both masks and subtree", stored)
	}
	if got, ok := r.Rule("/srv/app", "exec"); !ok || got != stored {
		t.Fatalf("Rule = %+v, %v; want the stored rule", got, ok)
	}
	if got := r.RuleCount(); got != 1 {
		t.Fatalf("rule count = %d, want 1", got)
	}
	if got := r.Stats().Adds; got != 1 {
		t.Fatalf("adds = %d, want 1", got)
	}
	if r.Locked() {
		t.Fatal("new registry reports itself as locked")
	}
}

func TestAddMergesDuplicateRule(t *testing.T) {
	r := newWatchRegistry()
	if _, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskRead, false)); err != nil {
		t.Fatalf("first Add failed: %v", err)
	}
	stored, merged, err := r.Add(watchRule("/var/log/app", "log", impl.MaskWrite, false))
	if err != nil {
		t.Fatalf("second Add failed: %v", err)
	}
	if !merged {
		t.Fatal("duplicate Add did not report a merge")
	}
	if stored.Mask != impl.MaskRead|impl.MaskWrite {
		t.Fatalf("merged mask = %d, want %d", stored.Mask, impl.MaskRead|impl.MaskWrite)
	}
	if got := r.RuleCount(); got != 1 {
		t.Fatalf("rule count after merge = %d, want 1", got)
	}
	stats := r.Stats()
	if stats.Adds != 1 || stats.Merges != 1 {
		t.Fatalf("stats = %+v, want one add and one merge", stats)
	}
}

func TestAddConflictsOnSubtreeDifference(t *testing.T) {
	r := newWatchRegistry()
	if _, _, err := r.Add(watchRule("/srv/app", "app", impl.MaskRead, true)); err != nil {
		t.Fatalf("first Add failed: %v", err)
	}
	if _, _, err := r.Add(watchRule("/srv/app", "app", impl.MaskWrite, false)); !errors.Is(err, impl.ErrRuleConflict) {
		t.Fatalf("subtree conflict error = %v, want ErrRuleConflict", err)
	}
	stored, ok := r.Rule("/srv/app", "app")
	if !ok || !stored.Subtree || stored.Mask != impl.MaskRead {
		t.Fatalf("rule after conflict = %+v, %v; want the original subtree rule", stored, ok)
	}
}

func TestAddRuleBudget(t *testing.T) {
	r := impl.NewAuditWatchRegistry(impl.WatchConfig{MaxRules: 1, MaxMatchesPerEvent: 4})
	if _, _, err := r.Add(watchRule("/var/log/app", "one", impl.MaskRead, false)); err != nil {
		t.Fatalf("first Add failed: %v", err)
	}
	if _, _, err := r.Add(watchRule("/var/log/other", "two", impl.MaskRead, false)); !errors.Is(err, impl.ErrRuleBudget) {
		t.Fatalf("rule budget error = %v, want ErrRuleBudget", err)
	}
	if got := r.RuleCount(); got != 1 {
		t.Fatalf("rule count = %d, want 1", got)
	}
	if err := r.Remove("/var/log/app", "one"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, _, err := r.Add(watchRule("/var/log/other", "two", impl.MaskRead, false)); err != nil {
		t.Fatalf("Add after freeing budget failed: %v", err)
	}
}

func TestRemoveRule(t *testing.T) {
	r := newWatchRegistry()
	if err := r.Remove("/var/log/app", "log"); !errors.Is(err, impl.ErrRuleNotFound) {
		t.Fatalf("remove missing error = %v, want ErrRuleNotFound", err)
	}
	if _, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskRead, false)); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if err := r.Remove("/var/log/app", "log"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, ok := r.Rule("/var/log/app", "log"); ok {
		t.Fatal("removed rule is still reported")
	}
	if got := r.RuleCount(); got != 0 {
		t.Fatalf("rule count = %d, want 0", got)
	}
	if got := r.Stats().Removes; got != 1 {
		t.Fatalf("removes = %d, want 1", got)
	}
	if _, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskWrite, false)); err != nil {
		t.Fatalf("re-add failed: %v", err)
	}
}

func TestLockBlocksMutations(t *testing.T) {
	r := newWatchRegistry()
	if _, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskRead, false)); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if err := r.Lock(); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}
	if !r.Locked() {
		t.Fatal("Locked reported false after Lock")
	}
	if _, _, err := r.Add(watchRule("/var/log/other", "other", impl.MaskRead, false)); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("Add after lock error = %v, want ErrLocked", err)
	}
	if err := r.Remove("/var/log/app", "log"); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("Remove after lock error = %v, want ErrLocked", err)
	}
	if err := r.Lock(); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("second Lock error = %v, want ErrLocked", err)
	}
	if got := r.RuleCount(); got != 1 {
		t.Fatalf("rule count after blocked mutations = %d, want 1", got)
	}
}

func TestRulesSortedDeterministically(t *testing.T) {
	r := newWatchRegistry()
	for _, rule := range []impl.WatchRule{
		watchRule("/srv/b", "k2", impl.MaskRead, false),
		watchRule("/srv/a", "z", impl.MaskRead, false),
		watchRule("/srv/a", "a", impl.MaskRead, false),
		watchRule("/srv/c", "k1", impl.MaskRead, false),
	} {
		if _, _, err := r.Add(rule); err != nil {
			t.Fatalf("Add(%s/%s) failed: %v", rule.Path, rule.Key, err)
		}
	}
	rules := r.Rules()
	want := []impl.WatchRule{
		watchRule("/srv/a", "a", impl.MaskRead, false),
		watchRule("/srv/a", "z", impl.MaskRead, false),
		watchRule("/srv/b", "k2", impl.MaskRead, false),
		watchRule("/srv/c", "k1", impl.MaskRead, false),
	}
	if !reflect.DeepEqual(rules, want) {
		t.Fatalf("Rules() = %+v, want %+v", rules, want)
	}
}

func TestMatchExactPath(t *testing.T) {
	r := newWatchRegistry()
	if _, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskRead, false)); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	hits, err := r.Match("/var/log/app")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if hits.Count != 1 || len(hits.Rules) != 1 || hits.Rules[0].Key != "log" {
		t.Fatalf("exact match = %+v, want one log rule", hits)
	}
	child, err := r.Match("/var/log/app/child")
	if err != nil {
		t.Fatalf("Match(child) failed: %v", err)
	}
	if child.Count != 0 || len(child.Rules) != 0 {
		t.Fatalf("non-subtree child match = %+v, want no rules", child)
	}
	parent, err := r.Match("/var/log")
	if err != nil {
		t.Fatalf("Match(parent) failed: %v", err)
	}
	if parent.Count != 0 {
		t.Fatalf("parent match count = %d, want 0", parent.Count)
	}
}

func TestMatchSubtree(t *testing.T) {
	r := newWatchRegistry()
	if _, _, err := r.Add(watchRule("/srv/app", "app", impl.MaskRead|impl.MaskWrite, true)); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	for _, event := range []string{"/srv/app", "/srv/app/x", "/srv/app/x/y"} {
		hits, err := r.Match(event)
		if err != nil {
			t.Fatalf("Match(%s) failed: %v", event, err)
		}
		if hits.Count != 1 || hits.Rules[0].Key != "app" {
			t.Fatalf("subtree match(%s) = %+v, want the app rule", event, hits)
		}
	}
	other, err := r.Match("/srv/other")
	if err != nil {
		t.Fatalf("Match(other) failed: %v", err)
	}
	if other.Count != 0 {
		t.Fatalf("unrelated event matched %d rules, want 0", other.Count)
	}
}

func TestMatchBudget(t *testing.T) {
	r := impl.NewAuditWatchRegistry(impl.WatchConfig{MaxRules: 8, MaxMatchesPerEvent: 2})
	for _, key := range []string{"a", "b", "c"} {
		if _, _, err := r.Add(watchRule("/var/log/app", key, impl.MaskRead, false)); err != nil {
			t.Fatalf("Add(%s) failed: %v", key, err)
		}
	}
	if _, err := r.Match("/var/log/app"); !errors.Is(err, impl.ErrMatchBudget) {
		t.Fatalf("match budget error = %v, want ErrMatchBudget", err)
	}
	if got := r.Stats().MatchRejections; got != 1 {
		t.Fatalf("match rejections = %d, want 1", got)
	}
	wide := impl.NewAuditWatchRegistry(impl.WatchConfig{MaxRules: 8, MaxMatchesPerEvent: 3})
	for _, key := range []string{"a", "b", "c"} {
		if _, _, err := wide.Add(watchRule("/var/log/app", key, impl.MaskRead, false)); err != nil {
			t.Fatalf("wide Add(%s) failed: %v", key, err)
		}
	}
	hits, err := wide.Match("/var/log/app")
	if err != nil {
		t.Fatalf("wide Match failed: %v", err)
	}
	if hits.Count != 3 || len(hits.Rules) != 3 {
		t.Fatalf("wide match = %+v, want three rules", hits)
	}
}

func TestMatchRejectsInvalidEvent(t *testing.T) {
	r := newWatchRegistry()
	if _, err := r.Match(""); !errors.Is(err, impl.ErrBadEvent) {
		t.Fatalf("empty event error = %v, want ErrBadEvent", err)
	}
	if _, err := r.Match("var/log/app"); !errors.Is(err, impl.ErrBadEvent) {
		t.Fatalf("relative event error = %v, want ErrBadEvent", err)
	}
	hits, err := r.Match("/var/log/app")
	if err != nil {
		t.Fatalf("absolute event failed: %v", err)
	}
	if hits.Count != 0 {
		t.Fatalf("empty registry match count = %d, want 0", hits.Count)
	}
}

func TestSnapshotRestoreRulesAndLock(t *testing.T) {
	r := impl.NewAuditWatchRegistry(impl.WatchConfig{MaxRules: 5, MaxMatchesPerEvent: 6})
	if _, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskRead, false)); err != nil {
		t.Fatalf("Add(log) failed: %v", err)
	}
	if _, _, err := r.Add(watchRule("/srv/app", "app", impl.MaskWrite|impl.MaskAttr, true)); err != nil {
		t.Fatalf("Add(app) failed: %v", err)
	}
	if err := r.Lock(); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewAuditWatchRegistry(impl.WatchConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != (impl.WatchConfig{MaxRules: 5, MaxMatchesPerEvent: 6}) {
		t.Fatalf("restored config = %+v, want original config", got)
	}
	if !restored.Locked() {
		t.Fatal("restored registry is not locked")
	}
	if !reflect.DeepEqual(restored.Rules(), r.Rules()) {
		t.Fatalf("restored rules = %+v, want %+v", restored.Rules(), r.Rules())
	}
	if _, _, err := restored.Add(watchRule("/var/log/other", "other", impl.MaskRead, false)); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("Add after restore error = %v, want ErrLocked", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.RuleCount(); got != 2 {
		t.Fatalf("rule count after failed restore = %d, want 2", got)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentAddRespectsRuleBudget(t *testing.T) {
	r := impl.NewAuditWatchRegistry(impl.WatchConfig{MaxRules: 6, MaxMatchesPerEvent: 4})
	const workers = 32
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	budget := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, err := r.Add(watchRule("/srv/w"+strconv.Itoa(idx), "w", impl.MaskRead, false))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				accepted++
			} else if errors.Is(err, impl.ErrRuleBudget) {
				budget++
			}
		}(i)
	}
	wg.Wait()
	if accepted != 6 || budget != workers-6 {
		t.Fatalf("concurrent add = %d accepted / %d budget, want 6 / %d", accepted, budget, workers-6)
	}
	if got := r.RuleCount(); got != 6 {
		t.Fatalf("rule count = %d, want 6", got)
	}
}

func TestConcurrentAddMergesSameKey(t *testing.T) {
	r := newWatchRegistry()
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := r.Add(watchRule("/var/log/app", "log", impl.MaskRead, false))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Add failed: %v", err)
		}
	}
	if got := r.RuleCount(); got != 1 {
		t.Fatalf("rule count = %d, want 1", got)
	}
	stats := r.Stats()
	if stats.Adds != 1 || stats.Merges != workers-1 {
		t.Fatalf("stats = %+v, want one add and %d merges", stats, workers-1)
	}
	stored, ok := r.Rule("/var/log/app", "log")
	if !ok || stored.Mask != impl.MaskRead {
		t.Fatalf("stored rule = %+v, %v; want read mask only", stored, ok)
	}
}
