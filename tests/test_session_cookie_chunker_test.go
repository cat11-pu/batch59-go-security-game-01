package task

import (
	"bytes"
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-auth-06"
)

func newChunker(t *testing.T, cfg impl.ChunkConfig) *impl.SessionCookieChunker {
	t.Helper()
	if cfg.MaxChunks == 0 {
		cfg.MaxChunks = 4
	}
	if cfg.MaxChunkBytes == 0 {
		cfg.MaxChunkBytes = 4
	}
	if cfg.MaxSessions == 0 {
		cfg.MaxSessions = 4
	}
	if cfg.GraceTicks == 0 {
		cfg.GraceTicks = 5
	}
	c, err := impl.NewSessionCookieChunker(cfg)
	if err != nil {
		t.Fatalf("NewSessionCookieChunker(%+v) failed: %v", cfg, err)
	}
	return c
}

func mustWrite(t *testing.T, c *impl.SessionCookieChunker, id string, payload []byte, now, ttl uint64) []impl.SessionCookie {
	t.Helper()
	cookies, err := c.Write(id, payload, now, ttl)
	if err != nil {
		t.Fatalf("Write(%q) failed: %v", id, err)
	}
	return cookies
}

func mustRead(t *testing.T, c *impl.SessionCookieChunker, id string, cookies []impl.SessionCookie, now uint64) []byte {
	t.Helper()
	got, err := c.Read(id, cookies, now)
	if err != nil {
		t.Fatalf("Read(%q) failed: %v", id, err)
	}
	return got
}

func copyCookies(in []impl.SessionCookie) []impl.SessionCookie {
	out := make([]impl.SessionCookie, len(in))
	copy(out, in)
	return out
}

func cookieAt(cookies []impl.SessionCookie, name string) (impl.SessionCookie, int, bool) {
	for i, c := range cookies {
		if c.Name == name {
			return c, i, true
		}
	}
	return impl.SessionCookie{}, -1, false
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	bad := []impl.ChunkConfig{
		{MaxChunks: 0, MaxChunkBytes: 4, MaxSessions: 2, GraceTicks: 1},
		{MaxChunks: 2, MaxChunkBytes: 0, MaxSessions: 2, GraceTicks: 1},
		{MaxChunks: 2, MaxChunkBytes: 4, MaxSessions: 0, GraceTicks: 1},
		{MaxChunks: 2, MaxChunkBytes: 4, MaxSessions: 2, GraceTicks: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewSessionCookieChunker(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	if _, err := impl.NewSessionCookieChunker(impl.ChunkConfig{MaxChunks: 2, MaxChunkBytes: 4, MaxSessions: 2, GraceTicks: 1}); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestWriteValidation(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{MaxChunks: 2, MaxChunkBytes: 4})
	for _, id := range []string{"", "   "} {
		if _, err := c.Write(id, []byte("x"), 1, 10); !errors.Is(err, impl.ErrInvalidSession) {
			t.Fatalf("blank session %q error = %v, want ErrInvalidSession", id, err)
		}
	}
	if _, err := c.Write("s1", []byte("x"), 0, 10); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("zero now error = %v, want ErrInvalidSession", err)
	}
	if _, err := c.Write("s1", []byte("x"), 1, 0); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidSession", err)
	}
	if _, err := c.Write("s1", []byte("123456789"), 1, 10); !errors.Is(err, impl.ErrPayloadTooLarge) {
		t.Fatalf("three chunks error = %v, want ErrPayloadTooLarge", err)
	}
	if _, err := c.Write("s1", []byte("12345678"), 1, 10); err != nil {
		t.Fatalf("two-chunk payload rejected: %v", err)
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	payload := []byte("abcdefghij")
	cookies := mustWrite(t, c, "s1", payload, 10, 100)
	got := mustRead(t, c, "s1", cookies, 11)
	if !bytes.Equal(got, payload) {
		t.Fatalf("read payload = %q, want %q", got, payload)
	}
	got[0] = 'z'
	if again := mustRead(t, c, "s1", cookies, 12); !bytes.Equal(again, payload) {
		t.Fatalf("Read exposed internal payload: %q", again)
	}
}

func TestCookieNamesAndCount(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	payload := []byte("abcdefghij")
	cookies := mustWrite(t, c, "sess", payload, 10, 100)
	if len(cookies) != 4 {
		t.Fatalf("cookie count = %d, want manifest plus 3 chunks", len(cookies))
	}
	names := map[string]bool{}
	for _, ck := range cookies {
		if names[ck.Name] {
			t.Fatalf("duplicate cookie name %q", ck.Name)
		}
		names[ck.Name] = true
	}
	for _, name := range []string{"sess.m", "sess.0", "sess.1", "sess.2"} {
		if !names[name] {
			t.Fatalf("missing cookie %q in %v", name, names)
		}
	}
}

func TestReadRejectsMissingChunk(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	cookies := mustWrite(t, c, "s1", []byte("abcdefghij"), 10, 100)
	_, idx, ok := cookieAt(cookies, "s1.1")
	if !ok {
		t.Fatal("chunk s1.1 not produced")
	}
	broken := append(copyCookies(cookies[:idx]), cookies[idx+1:]...)
	if _, err := c.Read("s1", broken, 11); !errors.Is(err, impl.ErrInvalidCookies) {
		t.Fatalf("missing chunk error = %v, want ErrInvalidCookies", err)
	}
}

func TestReadRejectsDuplicateAndExtraChunks(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	cookies := mustWrite(t, c, "s1", []byte("abcdefghij"), 10, 100)
	duplicated := append(copyCookies(cookies), cookies[1])
	if _, err := c.Read("s1", duplicated, 11); !errors.Is(err, impl.ErrInvalidCookies) {
		t.Fatalf("duplicate chunk error = %v, want ErrInvalidCookies", err)
	}
	extra := append(copyCookies(cookies), impl.SessionCookie{Name: "s1.9", Value: "AAAA"})
	if _, err := c.Read("s1", extra, 11); !errors.Is(err, impl.ErrInvalidCookies) {
		t.Fatalf("extra chunk error = %v, want ErrInvalidCookies", err)
	}
}

func TestReadRejectsMalformedManifest(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	cookies := mustWrite(t, c, "s1", []byte("abcdefghij"), 10, 100)
	broken := copyCookies(cookies)
	_, idx, ok := cookieAt(broken, "s1.m")
	if !ok {
		t.Fatal("manifest cookie not produced")
	}
	broken[idx].Value = "garbage"
	if _, err := c.Read("s1", broken, 11); !errors.Is(err, impl.ErrInvalidCookies) {
		t.Fatalf("malformed manifest error = %v, want ErrInvalidCookies", err)
	}
}

func TestReadRejectsTamperedChunk(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	cookies := mustWrite(t, c, "s1", []byte("abcdefghij"), 10, 100)
	broken := copyCookies(cookies)
	_, idx, ok := cookieAt(broken, "s1.0")
	if !ok {
		t.Fatal("chunk s1.0 not produced")
	}
	broken[idx].Value = "AAAA"
	if _, err := c.Read("s1", broken, 11); !errors.Is(err, impl.ErrInvalidCookies) {
		t.Fatalf("tampered chunk error = %v, want ErrInvalidCookies", err)
	}
}

func TestOldGenerationRejectedAfterAnotherRotation(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	first := mustWrite(t, c, "s1", []byte("generation-one"), 10, 100)
	mustWrite(t, c, "s1", []byte("generation-two"), 11, 100)
	mustWrite(t, c, "s1", []byte("generation-three"), 12, 100)
	if _, err := c.Read("s1", first, 13); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("two-generations-old cookies error = %v, want ErrStaleGeneration", err)
	}
}

func TestPreviousGenerationGrace(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{GraceTicks: 5})
	first := mustWrite(t, c, "s1", []byte("generation-one"), 10, 100)
	mustWrite(t, c, "s1", []byte("generation-two"), 11, 100)
	if got := mustRead(t, c, "s1", first, 15); !bytes.Equal(got, []byte("generation-one")) {
		t.Fatalf("grace read = %q, want generation-one", got)
	}
	if _, err := c.Read("s1", first, 17); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("read after grace error = %v, want ErrStaleGeneration", err)
	}
}

func TestExpirationAndExpire(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	cookies := mustWrite(t, c, "s1", []byte("payload"), 10, 10)
	if _, err := c.Read("s1", cookies, 20); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("expired read error = %v, want ErrSessionExpired", err)
	}
	if got := c.Expire(19); got != 0 {
		t.Fatalf("early Expire removed %d sessions", got)
	}
	if got := c.Expire(20); got != 1 {
		t.Fatalf("Expire removed %d sessions, want 1", got)
	}
	if _, ok := c.Session("s1"); ok {
		t.Fatal("expired session still present")
	}
	if got := c.Expire(21); got != 0 {
		t.Fatalf("second Expire removed %d sessions", got)
	}
}

func TestSessionBudget(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{MaxSessions: 1})
	mustWrite(t, c, "s1", []byte("a"), 10, 100)
	if _, err := c.Write("s2", []byte("b"), 10, 100); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("second session error = %v, want ErrSessionLimit", err)
	}
	if _, err := c.Write("s1", []byte("c"), 11, 100); err != nil {
		t.Fatalf("rotation within budget failed: %v", err)
	}
}

func TestCookiesAndClose(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	if _, err := c.Cookies("missing"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("cookies unknown error = %v, want ErrUnknownSession", err)
	}
	if err := c.Close("missing"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("close unknown error = %v, want ErrUnknownSession", err)
	}
	mustWrite(t, c, "s1", []byte("payload"), 10, 100)
	cookies, err := c.Cookies("s1")
	if err != nil || len(cookies) == 0 {
		t.Fatalf("Cookies = %d/%v, want non-empty/nil", len(cookies), err)
	}
	if err := c.Close("s1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := c.Read("s1", cookies, 11); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("read after close error = %v, want ErrUnknownSession", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	first := mustWrite(t, c, "s1", []byte("generation-one"), 10, 100)
	second := mustWrite(t, c, "s1", []byte("generation-two"), 11, 100)
	if _, err := c.Write("s2", []byte("other"), 11, 100); err != nil {
		t.Fatalf("second session failed: %v", err)
	}
	snap, err := c.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	mustWrite(t, c, "s1", []byte("generation-three"), 12, 100)
	if err := c.Close("s2"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := c.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustRead(t, c, "s1", second, 13); !bytes.Equal(got, []byte("generation-two")) {
		t.Fatalf("current generation after restore = %q", got)
	}
	if got := mustRead(t, c, "s1", first, 13); !bytes.Equal(got, []byte("generation-one")) {
		t.Fatalf("previous generation after restore = %q", got)
	}
	if _, ok := c.Session("s2"); !ok {
		t.Fatal("s2 did not survive restore")
	}
	if rec, _ := c.Session("s1"); rec.Generation != 2 || rec.PreviousGeneration != 1 {
		t.Fatalf("session record after restore = %+v, want generation 2 with previous 1", rec)
	}
}

func TestRestoreMalformedAndStats(t *testing.T) {
	c := newChunker(t, impl.ChunkConfig{})
	cookies := mustWrite(t, c, "s1", []byte("payload"), 10, 100)
	mustRead(t, c, "s1", cookies, 11)
	before := c.Stats()
	for _, bad := range [][]byte{nil, []byte("{not json"), []byte("[]")} {
		if err := c.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", bad, err)
		}
	}
	after := c.Stats()
	if after.Sessions != before.Sessions || after.Writes != before.Writes || after.Reads != before.Reads {
		t.Fatalf("state changed after failed restore: %+v vs %+v", after, before)
	}
	if _, err := c.Read("s1", cookies[:1], 12); !errors.Is(err, impl.ErrInvalidCookies) {
		t.Fatalf("missing chunks error = %v, want ErrInvalidCookies", err)
	}
	if after.Rejected != before.Rejected+1 {
		t.Fatalf("rejected count = %d, want %d", after.Rejected, before.Rejected+1)
	}
	if after.Sessions != 1 || after.Writes != 1 || after.Reads != 1 {
		t.Fatalf("stats = %+v, want 1 session/1 write/1 read", after)
	}
}
