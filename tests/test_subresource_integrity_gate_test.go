package task

import (
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-net-06"
)

func newGate(t *testing.T, cfg impl.SriConfig) *impl.SubresourceIntegrityGate {
	t.Helper()
	if cfg.MaxHashes == 0 {
		cfg.MaxHashes = 4
	}
	if cfg.MaxResourcesPerDocument == 0 {
		cfg.MaxResourcesPerDocument = 5
	}
	if cfg.MaxDocuments == 0 {
		cfg.MaxDocuments = 2
	}
	g, err := impl.NewSubresourceIntegrityGate(cfg)
	if err != nil {
		t.Fatalf("NewSubresourceIntegrityGate(%+v) failed: %v", cfg, err)
	}
	return g
}

func mustDocument(t *testing.T, g *impl.SubresourceIntegrityGate, id string) {
	t.Helper()
	if err := g.StartDocument(id); err != nil {
		t.Fatalf("StartDocument(%q) failed: %v", id, err)
	}
}

func sha256Hash(data []byte) impl.IntegrityHash {
	sum := sha256.Sum256(data)
	return impl.IntegrityHash{Algorithm: "sha256", Digest: sum[:]}
}

func sha384Hash(data []byte) impl.IntegrityHash {
	sum := sha512.Sum384(data)
	return impl.IntegrityHash{Algorithm: "sha384", Digest: sum[:]}
}

func sha512Hash(data []byte) impl.IntegrityHash {
	sum := sha512.Sum512(data)
	return impl.IntegrityHash{Algorithm: "sha512", Digest: sum[:]}
}

func load(doc, url, kind string, content []byte, hashes ...impl.IntegrityHash) impl.ResourceLoad {
	return impl.ResourceLoad{DocumentID: doc, URL: url, Kind: kind, Content: content, Hashes: hashes}
}

func mustLoad(t *testing.T, g *impl.SubresourceIntegrityGate, req impl.ResourceLoad) impl.ResourceVerdict {
	t.Helper()
	v, err := g.Load(req)
	if err != nil {
		t.Fatalf("Load(%q) failed: %v", req.URL, err)
	}
	return v
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	bad := []impl.SriConfig{
		{MaxHashes: 0, MaxResourcesPerDocument: 4, MaxDocuments: 2},
		{MaxHashes: 2, MaxResourcesPerDocument: 0, MaxDocuments: 2},
		{MaxHashes: 2, MaxResourcesPerDocument: 4, MaxDocuments: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewSubresourceIntegrityGate(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	if _, err := impl.NewSubresourceIntegrityGate(impl.SriConfig{MaxHashes: 2, MaxResourcesPerDocument: 4, MaxDocuments: 2}); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestDocumentSessionValidation(t *testing.T) {
	g := newGate(t, impl.SriConfig{MaxDocuments: 2})
	for _, id := range []string{"", "   "} {
		if err := g.StartDocument(id); !errors.Is(err, impl.ErrInvalidDocument) {
			t.Fatalf("blank document %q error = %v, want ErrInvalidDocument", id, err)
		}
	}
	mustDocument(t, g, "doc-1")
	if err := g.StartDocument("doc-1"); !errors.Is(err, impl.ErrDocumentExists) {
		t.Fatalf("duplicate document error = %v, want ErrDocumentExists", err)
	}
	mustDocument(t, g, "doc-2")
	if err := g.StartDocument("doc-3"); !errors.Is(err, impl.ErrDocumentLimit) {
		t.Fatalf("third document error = %v, want ErrDocumentLimit", err)
	}
	if err := g.CloseDocument("missing"); !errors.Is(err, impl.ErrUnknownDocument) {
		t.Fatalf("close missing document error = %v, want ErrUnknownDocument", err)
	}
	if err := g.CloseDocument("doc-2"); err != nil {
		t.Fatalf("CloseDocument failed: %v", err)
	}
	if _, err := g.ResourceCount("doc-2"); !errors.Is(err, impl.ErrUnknownDocument) {
		t.Fatalf("count closed document error = %v, want ErrUnknownDocument", err)
	}
}

func TestLoadRequestValidation(t *testing.T) {
	g := newGate(t, impl.SriConfig{})
	if _, err := g.Load(load("missing", "https://cdn.example.com/a.js", "script", []byte("x"))); !errors.Is(err, impl.ErrUnknownDocument) {
		t.Fatalf("unknown document load error = %v, want ErrUnknownDocument", err)
	}
	mustDocument(t, g, "doc-1")
	bad := []impl.ResourceLoad{
		{DocumentID: "doc-1", URL: "", Kind: "script", Content: []byte("x")},
		{DocumentID: "doc-1", URL: "   ", Kind: "script", Content: []byte("x")},
		{DocumentID: "doc-1", URL: "https://cdn.example.com/a.js", Kind: "style", Content: []byte("x")},
		{DocumentID: "doc-1", URL: "https://cdn.example.com/a.js", Kind: "image", Content: []byte("x")},
	}
	for i, req := range bad {
		if _, err := g.Load(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("bad request %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if n, err := g.ResourceCount("doc-1"); err != nil || n != 0 {
		t.Fatalf("resource count after invalid loads = %d/%v, want 0/nil", n, err)
	}
}

func TestUncheckedWhenIntegrityNotRequired(t *testing.T) {
	g := newGate(t, impl.SriConfig{})
	mustDocument(t, g, "doc-1")
	v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.css", "style", []byte("body{}")))
	if v.State != "unchecked" || v.Reason == "" {
		t.Fatalf("optional style verdict = %+v, want unchecked", v)
	}
}

func TestRequiredKindsBlockMissingIntegrity(t *testing.T) {
	g := newGate(t, impl.SriConfig{RequireScripts: true, RequireStyles: true})
	mustDocument(t, g, "doc-1")
	if v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", []byte("x"))); v.State != "blocked" {
		t.Fatalf("script without integrity = %+v, want blocked", v)
	}
	if v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.css", "style", []byte("x"))); v.State != "blocked" {
		t.Fatalf("style without integrity = %+v, want blocked", v)
	}
	if v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.json", "other", []byte("x"))); v.State != "unchecked" {
		t.Fatalf("other without integrity = %+v, want unchecked", v)
	}
}

func TestSha256MatchAllowed(t *testing.T) {
	g := newGate(t, impl.SriConfig{RequireScripts: true})
	mustDocument(t, g, "doc-1")
	content := []byte("console.log(1)")
	v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", content, sha256Hash(content)))
	if v.State != "allowed" || v.Algorithm != "sha256" || v.Reason == "" {
		t.Fatalf("sha256 match verdict = %+v, want allowed sha256", v)
	}
}

func TestSha256MismatchBlocked(t *testing.T) {
	g := newGate(t, impl.SriConfig{RequireScripts: true})
	mustDocument(t, g, "doc-1")
	v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", []byte("content"), sha256Hash([]byte("other"))))
	if v.State != "blocked" || v.Algorithm != "sha256" || v.Reason == "" {
		t.Fatalf("mismatch verdict = %+v, want blocked sha256", v)
	}
}

func TestSha384MatchAllowed(t *testing.T) {
	g := newGate(t, impl.SriConfig{})
	mustDocument(t, g, "doc-1")
	content := []byte("body { color: red }")
	v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.css", "style", content, sha384Hash(content)))
	if v.State != "allowed" || v.Algorithm != "sha384" {
		t.Fatalf("sha384 verdict = %+v, want allowed sha384", v)
	}
}

func TestSha512MatchAllowed(t *testing.T) {
	g := newGate(t, impl.SriConfig{})
	mustDocument(t, g, "doc-1")
	content := []byte("module.exports = {}")
	v := mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", content, sha512Hash(content)))
	if v.State != "allowed" || v.Algorithm != "sha512" {
		t.Fatalf("sha512 verdict = %+v, want allowed sha512", v)
	}
}

func TestInvalidIntegrityMetadata(t *testing.T) {
	g := newGate(t, impl.SriConfig{})
	mustDocument(t, g, "doc-1")
	bad := [][]impl.IntegrityHash{
		{{Algorithm: "md5", Digest: make([]byte, 16)}},
		{{Algorithm: "", Digest: make([]byte, 32)}},
		{{Algorithm: "sha256", Digest: make([]byte, 3)}},
		{{Algorithm: "sha512", Digest: make([]byte, 32)}},
	}
	for i, hashes := range bad {
		req := impl.ResourceLoad{DocumentID: "doc-1", URL: "https://cdn.example.com/a.js", Kind: "script", Content: []byte("x"), Hashes: hashes}
		if _, err := g.Load(req); !errors.Is(err, impl.ErrInvalidIntegrity) {
			t.Fatalf("bad metadata %d error = %v, want ErrInvalidIntegrity", i, err)
		}
	}
	if n, _ := g.ResourceCount("doc-1"); n != 0 {
		t.Fatalf("failed metadata loads counted %d resources", n)
	}
}

func TestHashBudget(t *testing.T) {
	g := newGate(t, impl.SriConfig{MaxHashes: 1})
	mustDocument(t, g, "doc-1")
	content := []byte("x")
	req := impl.ResourceLoad{
		DocumentID: "doc-1",
		URL:        "https://cdn.example.com/a.js",
		Kind:       "script",
		Content:    content,
		Hashes:     []impl.IntegrityHash{sha256Hash(content), sha384Hash(content)},
	}
	if _, err := g.Load(req); !errors.Is(err, impl.ErrHashLimit) {
		t.Fatalf("hash budget error = %v, want ErrHashLimit", err)
	}
	if n, _ := g.ResourceCount("doc-1"); n != 0 {
		t.Fatalf("hash-limited load counted %d resources", n)
	}
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", content, sha256Hash(content)))
}

func TestResourceBudget(t *testing.T) {
	g := newGate(t, impl.SriConfig{MaxResourcesPerDocument: 2})
	mustDocument(t, g, "doc-1")
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "other", []byte("a")))
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/b.js", "other", []byte("b")))
	third := load("doc-1", "https://cdn.example.com/c.js", "other", []byte("c"))
	if _, err := g.Load(third); !errors.Is(err, impl.ErrResourceLimit) {
		t.Fatalf("third resource error = %v, want ErrResourceLimit", err)
	}
	if n, err := g.ResourceCount("doc-1"); err != nil || n != 2 {
		t.Fatalf("resource count = %d/%v, want 2/nil", n, err)
	}
}

func TestVerdictLookupAndDocumentClose(t *testing.T) {
	g := newGate(t, impl.SriConfig{})
	mustDocument(t, g, "doc-1")
	content := []byte("payload")
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", content, sha256Hash(content)))
	if v, ok := g.Verdict("doc-1", "https://cdn.example.com/a.js"); !ok || v.State != "allowed" {
		t.Fatalf("Verdict = %+v/%v, want allowed/true", v, ok)
	}
	if _, ok := g.Verdict("doc-1", "https://cdn.example.com/missing.js"); ok {
		t.Fatal("Verdict(missing) reported true")
	}
	if err := g.CloseDocument("doc-1"); err != nil {
		t.Fatalf("CloseDocument failed: %v", err)
	}
	if _, ok := g.Verdict("doc-1", "https://cdn.example.com/a.js"); ok {
		t.Fatal("verdict survived document close")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newGate(t, impl.SriConfig{RequireScripts: true})
	mustDocument(t, g, "doc-1")
	content := []byte("payload")
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", content, sha256Hash(content)))
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/b.js", "script", []byte("tampered"), sha256Hash([]byte("expected"))))
	snap, err := g.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	if err := g.CloseDocument("doc-1"); err != nil {
		t.Fatalf("CloseDocument failed: %v", err)
	}
	mustDocument(t, g, "doc-2")
	mustLoad(t, g, load("doc-2", "https://cdn.example.com/c.js", "script", content, sha256Hash(content)))
	if err := g.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if v, ok := g.Verdict("doc-1", "https://cdn.example.com/a.js"); !ok || v.State != "allowed" {
		t.Fatalf("allowed verdict after restore = %+v/%v", v, ok)
	}
	if v, ok := g.Verdict("doc-1", "https://cdn.example.com/b.js"); !ok || v.State != "blocked" {
		t.Fatalf("blocked verdict after restore = %+v/%v", v, ok)
	}
	if n, err := g.ResourceCount("doc-1"); err != nil || n != 2 {
		t.Fatalf("resource count after restore = %d/%v, want 2/nil", n, err)
	}
	if _, ok := g.Verdict("doc-2", "https://cdn.example.com/c.js"); ok {
		t.Fatal("doc-2 survived restore")
	}
}

func TestRestoreMalformedAndStats(t *testing.T) {
	g := newGate(t, impl.SriConfig{RequireScripts: true})
	mustDocument(t, g, "doc-1")
	content := []byte("payload")
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/a.js", "script", content, sha256Hash(content)))
	mustLoad(t, g, load("doc-1", "https://cdn.example.com/b.js", "script", []byte("bad"), sha256Hash([]byte("good"))))
	before := g.Stats()
	for _, bad := range [][]byte{nil, []byte("{not json"), []byte("[]")} {
		if err := g.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", bad, err)
		}
	}
	after := g.Stats()
	if after.Documents != before.Documents || after.Loads != before.Loads {
		t.Fatalf("state changed after failed restore: %+v vs %+v", after, before)
	}
	if after.Documents != 1 || after.Loads != 2 || after.Allowed != 1 || after.Blocked != 1 {
		t.Fatalf("stats = %+v, want 1 document/2 loads/1 allowed/1 blocked", after)
	}
}
