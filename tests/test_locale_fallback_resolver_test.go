package task

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	impl "gsb/batch59-go-game-other-02"
)

func newResolver(t *testing.T, defaultLocale string, maxDepth int) *impl.LocaleFallbackResolver {
	t.Helper()
	r, err := impl.NewLocaleFallbackResolver(defaultLocale, maxDepth)
	if err != nil {
		t.Fatalf("NewLocaleFallbackResolver(%q, %d) failed: %v", defaultLocale, maxDepth, err)
	}
	return r
}

func stageCatalog(t *testing.T, r *impl.LocaleFallbackResolver, locale string, entries map[string]string) {
	t.Helper()
	if err := r.StageCatalog(locale, entries); err != nil {
		t.Fatalf("StageCatalog(%q) failed: %v", locale, err)
	}
}

func publishCatalog(t *testing.T, r *impl.LocaleFallbackResolver, version uint64) impl.CatalogInfo {
	t.Helper()
	info, err := r.PublishCatalog(version)
	if err != nil {
		t.Fatalf("PublishCatalog(%d) failed: %v", version, err)
	}
	return info
}

func TestNewResolverRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		locale string
		depth  int
	}{
		{"", 4},
		{"zh tw", 4},
		{"en", 0},
		{"en", 9},
	}
	for i, tc := range cases {
		if _, err := impl.NewLocaleFallbackResolver(tc.locale, tc.depth); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestNormalizeLocale(t *testing.T) {
	r := newResolver(t, "en", 4)
	cases := map[string]string{
		" ZH_TW ":    "zh-tw",
		"zh-Hant-TW": "zh-hant-tw",
		"EN-us":      "en-us",
	}
	for input, want := range cases {
		got, err := r.NormalizeLocale(input)
		if err != nil {
			t.Fatalf("NormalizeLocale(%q) failed: %v", input, err)
		}
		if got != want {
			t.Fatalf("NormalizeLocale(%q) = %q, want %q", input, got, want)
		}
	}
	bad := []string{"", "zh tw", "zh--tw", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	for _, input := range bad {
		if _, err := r.NormalizeLocale(input); !errors.Is(err, impl.ErrInvalidLocale) {
			t.Fatalf("NormalizeLocale(%q) error = %v, want ErrInvalidLocale", input, err)
		}
	}
}

func TestFallbackChainOrder(t *testing.T) {
	r := newResolver(t, "en", 4)
	chain, err := r.FallbackChain("zh-Hant-TW")
	if err != nil {
		t.Fatalf("FallbackChain failed: %v", err)
	}
	want := []string{"zh-hant-tw", "zh-hant", "zh", "en"}
	if !reflect.DeepEqual(chain, want) {
		t.Fatalf("chain = %v, want %v", chain, want)
	}
}

func TestFallbackChainRejectsDepthOverflow(t *testing.T) {
	r := newResolver(t, "en", 2)
	if _, err := r.FallbackChain("zh-Hant-TW"); !errors.Is(err, impl.ErrFallbackDepth) {
		t.Fatalf("deep chain error = %v, want ErrFallbackDepth", err)
	}
}

func TestPublishAndResolveExactLocale(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"hello": "你好"})
	info := publishCatalog(t, r, 1)
	if info.Version != 1 || info.Keys != 1 || !reflect.DeepEqual(info.Locales, []string{"zh"}) {
		t.Fatalf("catalog info = %+v, want version 1, one zh key", info)
	}
	got, err := r.Resolve("zh", "hello")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if got.Text != "你好" || got.Locale != "zh" || got.Depth != 0 || len(got.Missing) != 0 {
		t.Fatalf("resolved = %+v, want exact zh hit at depth 0", got)
	}
}

func TestResolveFallsBackThroughChain(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"hello": "你好"})
	stageCatalog(t, r, "en", map[string]string{"hello": "Hello"})
	publishCatalog(t, r, 1)
	got, err := r.Resolve("zh-Hant-TW", "hello")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if got.Text != "你好" || got.Locale != "zh" || got.Depth != 2 {
		t.Fatalf("resolved = %+v, want zh hit at depth 2", got)
	}
	wantMissing := []string{"zh-hant-tw", "zh-hant"}
	if !reflect.DeepEqual(got.Missing, wantMissing) {
		t.Fatalf("missing = %v, want %v", got.Missing, wantMissing)
	}
}

func TestResolveMissingKey(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"hello": "你好"})
	publishCatalog(t, r, 1)
	if _, err := r.Resolve("zh", "bye"); !errors.Is(err, impl.ErrMissingKey) {
		t.Fatalf("missing key error = %v, want ErrMissingKey", err)
	}
	if stats := r.Stats(); stats.Misses != 1 {
		t.Fatalf("misses = %d, want 1", stats.Misses)
	}
}

func TestInvalidEntryKeepsPreviousDraft(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"hello": "你好"})
	if err := r.StageCatalog("zh", map[string]string{"": "bad"}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("empty key error = %v, want ErrInvalidEntry", err)
	}
	if err := r.StageCatalog("zh", map[string]string{"blank": "   "}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank value error = %v, want ErrInvalidEntry", err)
	}
	publishCatalog(t, r, 1)
	got, err := r.Resolve("zh", "hello")
	if err != nil {
		t.Fatalf("Resolve after failed stages failed: %v", err)
	}
	if got.Text != "你好" {
		t.Fatalf("text = %q, want previous draft text", got.Text)
	}
}

func TestCatalogKeyLimit(t *testing.T) {
	r := newResolver(t, "en", 4)
	entries := make(map[string]string, 4097)
	for i := 0; i < 4097; i++ {
		entries[fmt.Sprintf("key-%d", i)] = "value"
	}
	if err := r.StageCatalog("zh", entries); !errors.Is(err, impl.ErrCatalogLimit) {
		t.Fatalf("key cap error = %v, want ErrCatalogLimit", err)
	}
}

func TestPublishRequiresStagedAndIncreasingVersion(t *testing.T) {
	r := newResolver(t, "en", 4)
	if _, err := r.PublishCatalog(1); !errors.Is(err, impl.ErrNothingToPublish) {
		t.Fatalf("publish without stage error = %v, want ErrNothingToPublish", err)
	}
	stageCatalog(t, r, "en", map[string]string{"a": "A"})
	if _, err := r.PublishCatalog(0); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("version 0 error = %v, want ErrVersionOrder", err)
	}
	publishCatalog(t, r, 1)
	stageCatalog(t, r, "en", map[string]string{"a": "A2"})
	if _, err := r.PublishCatalog(1); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("reused version error = %v, want ErrVersionOrder", err)
	}
}

func TestPublishReplacesWholeGeneration(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"a": "1"})
	publishCatalog(t, r, 1)
	stageCatalog(t, r, "zh", map[string]string{"b": "2"})
	stageCatalog(t, r, "en", map[string]string{"a": "A"})
	publishCatalog(t, r, 2)
	old, err := r.Resolve("zh", "a")
	if err != nil {
		t.Fatalf("Resolve old key failed: %v", err)
	}
	if old.Text != "A" || old.Locale != "en" || old.Depth != 1 {
		t.Fatalf("old key resolved = %+v, want en fallback at depth 1", old)
	}
	got, err := r.Resolve("zh", "b")
	if err != nil {
		t.Fatalf("Resolve new key failed: %v", err)
	}
	if got.Text != "2" {
		t.Fatalf("new key text = %q, want 2", got.Text)
	}
}

func TestPlayerLocaleBinding(t *testing.T) {
	r := newResolver(t, "en", 4)
	if err := r.SetActiveLocale("p1", "zh-Hant-TW"); err != nil {
		t.Fatalf("SetActiveLocale failed: %v", err)
	}
	locale, ok := r.ActiveLocale("p1")
	if !ok || locale != "zh-hant-tw" {
		t.Fatalf("active locale = %q, %v, want zh-hant-tw true", locale, ok)
	}
	if err := r.SetActiveLocale("", "zh"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("empty player error = %v, want ErrInvalidPlayer", err)
	}
	if err := r.SetActiveLocale("p1", "zh tw"); !errors.Is(err, impl.ErrInvalidLocale) {
		t.Fatalf("bad locale error = %v, want ErrInvalidLocale", err)
	}
	if _, ok := r.ActiveLocale("p2"); ok {
		t.Fatal("unbound player reported as bound")
	}
}

func TestSnapshotRestoreKeepsGeneration(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"a": "1"})
	publishCatalog(t, r, 1)
	snapshot, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	q := newResolver(t, "en", 4)
	if err := q.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got, err := q.Resolve("zh", "a")
	if err != nil {
		t.Fatalf("Resolve after restore failed: %v", err)
	}
	if got.Text != "1" {
		t.Fatalf("text after restore = %q, want 1", got.Text)
	}
	if _, err := q.PublishCatalog(1); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("reused version after restore error = %v, want ErrVersionOrder", err)
	}
	stageCatalog(t, q, "en", map[string]string{"a": "A"})
	publishCatalog(t, q, 2)
}

func TestSnapshotIsDeepCopy(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"a": "1"})
	publishCatalog(t, r, 1)
	snapshot, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	snapshot.Catalogs["zh"]["a"] = "HACK"
	got, err := r.Resolve("zh", "a")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if got.Text != "1" {
		t.Fatalf("original text changed to %q after snapshot mutation", got.Text)
	}
}

func TestStatsCountsGenerationResolveAndMiss(t *testing.T) {
	r := newResolver(t, "en", 4)
	stageCatalog(t, r, "zh", map[string]string{"a": "1"})
	publishCatalog(t, r, 1)
	if _, err := r.Resolve("zh", "a"); err != nil {
		t.Fatalf("Resolve hit failed: %v", err)
	}
	if _, err := r.Resolve("zh", "b"); !errors.Is(err, impl.ErrMissingKey) {
		t.Fatalf("Resolve miss error = %v, want ErrMissingKey", err)
	}
	stats := r.Stats()
	if stats.Generations != 1 || stats.Locales != 1 || stats.Keys != 1 || stats.Resolves != 1 || stats.Misses != 1 {
		t.Fatalf("stats = %+v, want generation 1, locale 1, key 1, resolve 1, miss 1", stats)
	}
}
