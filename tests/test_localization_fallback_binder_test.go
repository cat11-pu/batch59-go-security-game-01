package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-other-03"
)

func newBinder() *impl.LocalizationFallbackBinder {
	return impl.NewLocalizationFallbackBinder(impl.LocaleConfig{
		MaxFallbackDepth: 3,
		MaxEntriesPerGen: 16,
		MaxLocales:       6,
	})
}

func mustLocale(t *testing.T, b *impl.LocalizationFallbackBinder, tag, parent string) {
	t.Helper()
	if err := b.RegisterLocale(tag, parent); err != nil {
		t.Fatalf("RegisterLocale(%q, %q) failed: %v", tag, parent, err)
	}
}

func mustStage(t *testing.T, b *impl.LocalizationFallbackBinder, gen uint64, tag string, entries map[string]string) {
	t.Helper()
	if err := b.StageBundle(gen, tag, entries); err != nil {
		t.Fatalf("StageBundle(%d, %q) failed: %v", gen, tag, err)
	}
}

func mustCommit(t *testing.T, b *impl.LocalizationFallbackBinder, gen uint64) {
	t.Helper()
	if err := b.Commit(gen); err != nil {
		t.Fatalf("Commit(%d) failed: %v", gen, err)
	}
}

func TestRegisterLocaleNormalizesAndReportsParent(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustLocale(t, b, "en_US", "en")
	mustLocale(t, b, "fr", "")
	info, ok := b.LocaleInfo("en-us")
	if !ok || info.Tag != "en-us" || info.Parent != "en" || info.Depth != 1 {
		t.Fatalf("LocaleInfo(en-us) = %+v/%v, want normalized tag under en", info, ok)
	}
	root, ok := b.LocaleInfo("EN")
	if !ok || root.Tag != "en" || root.Depth != 0 || root.Parent != "" {
		t.Fatalf("LocaleInfo(en) = %+v/%v, want root locale", root, ok)
	}
}

func TestRegisterLocaleRejectsInvalidAndDuplicateTags(t *testing.T) {
	b := newBinder()
	for _, tag := range []string{"", "en us", "-en", "en--us", "en-", "en.$"} {
		if err := b.RegisterLocale(tag, ""); !errors.Is(err, impl.ErrInvalidLocale) {
			t.Fatalf("RegisterLocale(%q) error = %v, want ErrInvalidLocale", tag, err)
		}
	}
	mustLocale(t, b, "en", "")
	if err := b.RegisterLocale("EN", ""); !errors.Is(err, impl.ErrLocaleExists) {
		t.Fatalf("duplicate locale error = %v, want ErrLocaleExists", err)
	}
	if err := b.RegisterLocale("fr", "missing"); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("unknown parent error = %v, want ErrUnknownLocale", err)
	}
}

func TestReparentLocaleRejectsCycleAndUnknownParent(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustLocale(t, b, "fr", "en")
	if err := b.ReparentLocale("en", "fr"); !errors.Is(err, impl.ErrLocaleCycle) {
		t.Fatalf("cycle reparent error = %v, want ErrLocaleCycle", err)
	}
	if err := b.ReparentLocale("en", "missing"); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("unknown parent reparent error = %v, want ErrUnknownLocale", err)
	}
	if err := b.ReparentLocale("missing", "en"); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("unknown locale reparent error = %v, want ErrUnknownLocale", err)
	}
}

func TestFallbackDepthAndLocaleBudgets(t *testing.T) {
	b := impl.NewLocalizationFallbackBinder(impl.LocaleConfig{
		MaxFallbackDepth: 1,
		MaxEntriesPerGen: 8,
		MaxLocales:       2,
	})
	mustLocale(t, b, "en", "")
	mustLocale(t, b, "en-gb", "en")
	if err := b.RegisterLocale("en-gb-x", "en-gb"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("depth two error = %v, want ErrDepthExceeded", err)
	}
	if err := b.RegisterLocale("fr", ""); !errors.Is(err, impl.ErrLocaleBudget) {
		t.Fatalf("third locale error = %v, want ErrLocaleBudget", err)
	}
}

func TestStageCommitAndResolveExactLocale(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustStage(t, b, 1, "en", map[string]string{"greet": "hello", "title": "Game"})
	mustCommit(t, b, 1)
	res, err := b.Resolve("en", "title")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if res.Text != "Game" || res.Source != "en" || res.Locale != "en" || res.Fallbacks != 0 {
		t.Fatalf("resolved = %+v, want exact en match with no fallback", res)
	}
	if b.Generation() != 1 {
		t.Fatalf("generation = %d, want 1", b.Generation())
	}
}

func TestResolveFallsBackThroughParentChain(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustLocale(t, b, "en-us", "en")
	mustStage(t, b, 1, "en", map[string]string{"title": "Game"})
	mustCommit(t, b, 1)
	res, err := b.Resolve("en-us", "title")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if res.Text != "Game" || res.Source != "en" || res.Fallbacks != 1 {
		t.Fatalf("resolved = %+v, want one hop to en", res)
	}
	mustStage(t, b, 2, "en-us", map[string]string{"title": "Local"})
	mustCommit(t, b, 2)
	res, err = b.Resolve("en-us", "title")
	if err != nil {
		t.Fatalf("Resolve after override failed: %v", err)
	}
	if res.Text != "Local" || res.Source != "en-us" || res.Fallbacks != 0 {
		t.Fatalf("override = %+v, want exact en-us match", res)
	}
}

func TestMissingKeysAreRecordedAndSorted(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustStage(t, b, 1, "en", map[string]string{"title": "Game"})
	mustCommit(t, b, 1)
	if _, err := b.Resolve("en", "zeta"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("missing zeta error = %v, want ErrKeyMissing", err)
	}
	if _, err := b.Resolve("en", "alpha"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("missing alpha error = %v, want ErrKeyMissing", err)
	}
	missing := b.MissingKeys("en")
	if len(missing) != 2 || missing[0] != "alpha" || missing[1] != "zeta" {
		t.Fatalf("MissingKeys = %v, want [alpha zeta]", missing)
	}
	if stats := b.Stats(); stats.MissingHits != 2 {
		t.Fatalf("missing hits = %d, want 2", stats.MissingHits)
	}
}

func TestPlaceholderMismatchRejectsWholeBundle(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustLocale(t, b, "fr", "")
	mustStage(t, b, 1, "en", map[string]string{"greet": "hello {name}"})
	mustCommit(t, b, 1)
	if err := b.StageBundle(2, "fr", map[string]string{"greet": "salut {nom}"}); !errors.Is(err, impl.ErrPlaceholderMismatch) {
		t.Fatalf("placeholder mismatch error = %v, want ErrPlaceholderMismatch", err)
	}
	if err := b.Commit(2); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("commit after rejected bundle error = %v, want ErrNoStaging", err)
	}
}

func TestBadPlaceholderIsRejected(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	if err := b.StageBundle(1, "en", map[string]string{"bad": "hello {name"}); !errors.Is(err, impl.ErrBadPlaceholder) {
		t.Fatalf("unclosed placeholder error = %v, want ErrBadPlaceholder", err)
	}
	if err := b.StageBundle(1, "en", map[string]string{"bad": "hello }"}); !errors.Is(err, impl.ErrBadPlaceholder) {
		t.Fatalf("stray closing brace error = %v, want ErrBadPlaceholder", err)
	}
	if err := b.StageBundle(1, "en", map[string]string{"bad": "hello {}"}); !errors.Is(err, impl.ErrBadPlaceholder) {
		t.Fatalf("empty placeholder error = %v, want ErrBadPlaceholder", err)
	}
	if err := b.Commit(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("commit after bad bundles error = %v, want ErrNoStaging", err)
	}
}

func TestStagingGenerationAndEntryBudget(t *testing.T) {
	b := impl.NewLocalizationFallbackBinder(impl.LocaleConfig{
		MaxFallbackDepth: 2,
		MaxEntriesPerGen: 2,
		MaxLocales:       2,
	})
	mustLocale(t, b, "en", "")
	if err := b.StageBundle(2, "en", map[string]string{"a": "1"}); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("future generation error = %v, want ErrGenerationMismatch", err)
	}
	if err := b.StageBundle(1, "fr", map[string]string{"a": "1"}); !errors.Is(err, impl.ErrUnknownLocale) {
		t.Fatalf("unknown locale error = %v, want ErrUnknownLocale", err)
	}
	if err := b.StageBundle(1, "en", map[string]string{"a": "1", "b": "2", "c": "3"}); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("entry budget error = %v, want ErrEntryBudget", err)
	}
	if err := b.Commit(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("commit after failed stages error = %v, want ErrNoStaging", err)
	}
}

func TestDuplicateBundleAndAbort(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustStage(t, b, 1, "en", map[string]string{"title": "Game"})
	if err := b.StageBundle(1, "en", map[string]string{"title": "Other"}); !errors.Is(err, impl.ErrBundleExists) {
		t.Fatalf("duplicate bundle error = %v, want ErrBundleExists", err)
	}
	if err := b.Abort(1); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if err := b.Commit(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("commit after abort error = %v, want ErrNoStaging", err)
	}
	if err := b.Abort(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("second abort error = %v, want ErrNoStaging", err)
	}
}

func TestStagedBundleIsInvisibleUntilCommit(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustStage(t, b, 1, "en", map[string]string{"greet": "old"})
	mustCommit(t, b, 1)
	mustStage(t, b, 2, "en", map[string]string{"greet": "new"})
	res, err := b.Resolve("en", "greet")
	if err != nil {
		t.Fatalf("Resolve before commit failed: %v", err)
	}
	if res.Text != "old" {
		t.Fatalf("text before commit = %q, want old", res.Text)
	}
	mustCommit(t, b, 2)
	res, err = b.Resolve("en", "greet")
	if err != nil {
		t.Fatalf("Resolve after commit failed: %v", err)
	}
	if res.Text != "new" {
		t.Fatalf("text after commit = %q, want new", res.Text)
	}
}

func TestCommitRequiresMatchingStagingGeneration(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	if err := b.Commit(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("commit without staging error = %v, want ErrNoStaging", err)
	}
	if err := b.Abort(1); !errors.Is(err, impl.ErrNoStaging) {
		t.Fatalf("abort without staging error = %v, want ErrNoStaging", err)
	}
	mustStage(t, b, 1, "en", map[string]string{"a": "1"})
	if err := b.Commit(0); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("wrong commit generation error = %v, want ErrGenerationMismatch", err)
	}
	mustCommit(t, b, 1)
}

func TestConcurrentCommitHasSingleWinner(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustStage(t, b, 1, "en", map[string]string{"a": "1"})
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- b.Commit(1)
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
	if b.Generation() != 1 {
		t.Fatalf("generation = %d, want 1", b.Generation())
	}
}

func TestSnapshotRestorePreservesResolvedText(t *testing.T) {
	b := newBinder()
	mustLocale(t, b, "en", "")
	mustLocale(t, b, "en-us", "en")
	mustStage(t, b, 1, "en", map[string]string{"greet": "hello {name}", "title": "Game"})
	mustCommit(t, b, 1)
	before, err := b.Resolve("en-us", "greet")
	if err != nil {
		t.Fatalf("Resolve before snapshot failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBinder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, err := restored.Resolve("en-us", "greet")
	if err != nil {
		t.Fatalf("Resolve after restore failed: %v", err)
	}
	if after.Text != before.Text || after.Source != before.Source || after.Fallbacks != before.Fallbacks {
		t.Fatalf("restored resolution = %+v, want %+v", after, before)
	}
	if restored.Generation() != 1 {
		t.Fatalf("restored generation = %d, want 1", restored.Generation())
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Resolve("en-us", "greet"); err != nil {
		t.Fatalf("resolution after rejected restore failed: %v", err)
	}
}
