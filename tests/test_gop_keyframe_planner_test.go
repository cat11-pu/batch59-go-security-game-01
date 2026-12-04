package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-av-05"
)

func newPlanner(t *testing.T, cfg impl.GopConfig) *impl.GopKeyframePlanner {
	t.Helper()
	p, err := impl.NewGopKeyframePlanner(cfg)
	if err != nil {
		t.Fatalf("NewGopKeyframePlanner(%+v) failed: %v", cfg, err)
	}
	return p
}

func mustAdvance(t *testing.T, p *impl.GopKeyframePlanner, frame uint64) impl.FrameDecision {
	t.Helper()
	d, err := p.Advance(frame)
	if err != nil {
		t.Fatalf("Advance(%d) failed: %v", frame, err)
	}
	return d
}

func mustRequest(t *testing.T, p *impl.GopKeyframePlanner, req impl.KeyframeRequest) {
	t.Helper()
	if err := p.RequestKeyframe(req); err != nil {
		t.Fatalf("RequestKeyframe(%q) failed: %v", req.ID, err)
	}
}

func baseConfig() impl.GopConfig {
	return impl.GopConfig{MinInterval: 2, MaxInterval: 10, MaxPending: 4, Window: 8, ForcedBudget: 2}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	bad := []impl.GopConfig{
		{MinInterval: 0, MaxInterval: 10, MaxPending: 4, Window: 8, ForcedBudget: 2},
		{MinInterval: 5, MaxInterval: 4, MaxPending: 4, Window: 8, ForcedBudget: 2},
		{MinInterval: 2, MaxInterval: 10, MaxPending: 0, Window: 8, ForcedBudget: 2},
		{MinInterval: 2, MaxInterval: 10, MaxPending: 4, Window: 0, ForcedBudget: 2},
		{MinInterval: 2, MaxInterval: 10, MaxPending: 4, Window: 8, ForcedBudget: -1},
	}
	for i, cfg := range bad {
		if _, err := impl.NewGopKeyframePlanner(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	if _, err := impl.NewGopKeyframePlanner(baseConfig()); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestInitialFrameIsKeyframe(t *testing.T) {
	p := newPlanner(t, baseConfig())
	d := mustAdvance(t, p, 1)
	if !d.Keyframe || d.Forced || d.Frame != 1 || d.Reason == "" {
		t.Fatalf("first decision = %+v, want initial keyframe", d)
	}
	last, ok := p.LastDecision()
	if !ok || !last.Keyframe || last.Frame != 1 {
		t.Fatalf("LastDecision = %+v/%v, want frame 1 keyframe", last, ok)
	}
	stats := p.Stats()
	if stats.Frames != 1 || stats.Keyframes != 1 || stats.Forced != 0 {
		t.Fatalf("stats = %+v, want 1 frame and 1 non-forced keyframe", stats)
	}
}

func TestAdvanceRequiresConsecutiveFrames(t *testing.T) {
	p := newPlanner(t, baseConfig())
	if _, err := p.Advance(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("Advance(0) error = %v, want ErrFrameOrder", err)
	}
	mustAdvance(t, p, 1)
	if _, err := p.Advance(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := p.Advance(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("skipped frame error = %v, want ErrFrameOrder", err)
	}
	mustAdvance(t, p, 2)
}

func TestRequestValidation(t *testing.T) {
	p := newPlanner(t, baseConfig())
	bad := []impl.KeyframeRequest{
		{ID: "", AtFrame: 2, ExpireAt: 3, Reason: "scene"},
		{ID: "r1", AtFrame: 0, ExpireAt: 3, Reason: "scene"},
		{ID: "r1", AtFrame: 3, ExpireAt: 2, Reason: "scene"},
		{ID: "r1", AtFrame: 2, ExpireAt: 3, Reason: ""},
	}
	for i, req := range bad {
		if err := p.RequestKeyframe(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("bad request %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	mustAdvance(t, p, 1)
	past := impl.KeyframeRequest{ID: "old", AtFrame: 1, ExpireAt: 5, Reason: "scene"}
	if err := p.RequestKeyframe(past); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("past request error = %v, want ErrInvalidRequest", err)
	}
}

func TestRequestIdempotentAndCompleted(t *testing.T) {
	p := newPlanner(t, baseConfig())
	req := impl.KeyframeRequest{ID: "scene-1", AtFrame: 4, ExpireAt: 8, Reason: "scene-cut"}
	mustRequest(t, p, req)
	mustRequest(t, p, req)
	changed := req
	changed.Reason = "chapter"
	if err := p.RequestKeyframe(changed); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("conflicting duplicate error = %v, want ErrRequestExists", err)
	}
	mustAdvance(t, p, 1)
	d := mustAdvance(t, p, 2)
	if d.Keyframe {
		t.Fatalf("frame 2 unexpectedly keyframe: %+v", d)
	}
	d = mustAdvance(t, p, 3)
	if d.Keyframe {
		t.Fatalf("frame 3 unexpectedly keyframe: %+v", d)
	}
	d = mustAdvance(t, p, 4)
	if !d.Keyframe || !d.Forced || d.Reason != "scene-cut" {
		t.Fatalf("frame 4 = %+v, want forced scene-cut keyframe", d)
	}
	if err := p.RequestKeyframe(req); !errors.Is(err, impl.ErrRequestDone) {
		t.Fatalf("completed request re-registration error = %v, want ErrRequestDone", err)
	}
}

func TestForcedKeyframeWhenAlreadyPastMinInterval(t *testing.T) {
	p := newPlanner(t, baseConfig())
	mustAdvance(t, p, 1)
	mustRequest(t, p, impl.KeyframeRequest{ID: "r-late", AtFrame: 5, ExpireAt: 9, Reason: "scene-cut"})
	for frame := uint64(2); frame <= 4; frame++ {
		if d := mustAdvance(t, p, frame); d.Keyframe {
			t.Fatalf("frame %d unexpectedly keyframe: %+v", frame, d)
		}
	}
	d := mustAdvance(t, p, 5)
	if !d.Keyframe || !d.Forced || d.Reason != "scene-cut" {
		t.Fatalf("frame 5 = %+v, want forced keyframe", d)
	}
}

func TestEarlyRequestDeferredToMinInterval(t *testing.T) {
	cfg := baseConfig()
	cfg.MinInterval = 4
	cfg.MaxInterval = 12
	p := newPlanner(t, cfg)
	mustAdvance(t, p, 1)
	mustRequest(t, p, impl.KeyframeRequest{ID: "early", AtFrame: 2, ExpireAt: 9, Reason: "scene-cut"})
	for frame := uint64(2); frame <= 3; frame++ {
		if d := mustAdvance(t, p, frame); d.Keyframe {
			t.Fatalf("frame %d keyed before min interval: %+v", frame, d)
		}
	}
	d := mustAdvance(t, p, 4)
	if !d.Keyframe || !d.Forced || d.Reason != "scene-cut" {
		t.Fatalf("frame 4 = %+v, want deferred request fired at min interval", d)
	}
	if p.Stats().Deferred == 0 {
		t.Fatal("deferred counter stayed zero")
	}
}

func TestMaxIntervalKeyframe(t *testing.T) {
	cfg := baseConfig()
	cfg.MinInterval = 2
	cfg.MaxInterval = 5
	p := newPlanner(t, cfg)
	mustAdvance(t, p, 1)
	for frame := uint64(2); frame <= 5; frame++ {
		if d := mustAdvance(t, p, frame); d.Keyframe {
			t.Fatalf("frame %d unexpectedly keyframe before max interval: %+v", frame, d)
		}
	}
	d := mustAdvance(t, p, 6)
	if !d.Keyframe || d.Forced {
		t.Fatalf("frame 6 = %+v, want non-forced max-interval keyframe", d)
	}
	if d.Reason == "" {
		t.Fatal("max-interval decision has empty reason")
	}
	if got := p.Stats().Keyframes; got != 2 {
		t.Fatalf("keyframe count = %d, want 2", got)
	}
}

func TestForcedBudgetLimitsEarlyKeyframes(t *testing.T) {
	cfg := impl.GopConfig{MinInterval: 1, MaxInterval: 20, MaxPending: 4, Window: 6, ForcedBudget: 1}
	p := newPlanner(t, cfg)
	mustAdvance(t, p, 1)
	mustRequest(t, p, impl.KeyframeRequest{ID: "a", AtFrame: 3, ExpireAt: 10, Reason: "scene-cut"})
	mustAdvance(t, p, 2)
	if d := mustAdvance(t, p, 3); !d.Keyframe || !d.Forced {
		t.Fatalf("frame 3 = %+v, want first forced keyframe", d)
	}
	mustRequest(t, p, impl.KeyframeRequest{ID: "b", AtFrame: 5, ExpireAt: 12, Reason: "chapter"})
	mustAdvance(t, p, 4)
	if d := mustAdvance(t, p, 5); d.Keyframe {
		t.Fatalf("frame 5 = %+v, want budget-limited non-keyframe", d)
	}
	if p.Stats().Deferred == 0 {
		t.Fatal("budget deferral was not counted")
	}
}

func TestRequestExpiryDrops(t *testing.T) {
	cfg := baseConfig()
	cfg.MinInterval = 4
	cfg.MaxInterval = 12
	p := newPlanner(t, cfg)
	mustAdvance(t, p, 1)
	mustRequest(t, p, impl.KeyframeRequest{ID: "short", AtFrame: 2, ExpireAt: 3, Reason: "scene-cut"})
	mustAdvance(t, p, 2)
	mustAdvance(t, p, 3)
	d := mustAdvance(t, p, 4)
	if d.Keyframe {
		t.Fatalf("frame 4 = %+v, want no keyframe after request expired", d)
	}
	if p.Stats().Dropped != 1 {
		t.Fatalf("dropped = %d, want 1", p.Stats().Dropped)
	}
	if got := len(p.Pending()); got != 0 {
		t.Fatalf("pending after expiry = %d, want 0", got)
	}
}

func TestMaxPendingAndCancel(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxPending = 2
	p := newPlanner(t, cfg)
	mustRequest(t, p, impl.KeyframeRequest{ID: "a", AtFrame: 3, ExpireAt: 9, Reason: "scene"})
	mustRequest(t, p, impl.KeyframeRequest{ID: "b", AtFrame: 4, ExpireAt: 9, Reason: "scene"})
	over := impl.KeyframeRequest{ID: "c", AtFrame: 5, ExpireAt: 9, Reason: "scene"}
	if err := p.RequestKeyframe(over); !errors.Is(err, impl.ErrRequestLimit) {
		t.Fatalf("third pending error = %v, want ErrRequestLimit", err)
	}
	if err := p.CancelRequest("a"); err != nil {
		t.Fatalf("CancelRequest(a) failed: %v", err)
	}
	if err := p.CancelRequest("a"); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("second cancel error = %v, want ErrUnknownRequest", err)
	}
	mustRequest(t, p, over)
	if got := len(p.Pending()); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}
}

func TestPendingOrderingAndCopy(t *testing.T) {
	p := newPlanner(t, baseConfig())
	mustRequest(t, p, impl.KeyframeRequest{ID: "z", AtFrame: 5, ExpireAt: 9, Reason: "scene"})
	mustRequest(t, p, impl.KeyframeRequest{ID: "a", AtFrame: 5, ExpireAt: 9, Reason: "scene"})
	mustRequest(t, p, impl.KeyframeRequest{ID: "m", AtFrame: 3, ExpireAt: 9, Reason: "scene"})
	got := p.Pending()
	if len(got) != 3 || got[0].ID != "m" || got[1].ID != "a" || got[2].ID != "z" {
		t.Fatalf("Pending order = %+v, want m,a,z", got)
	}
	got[0].ID = "mutated"
	again := p.Pending()
	if again[0].ID != "m" {
		t.Fatalf("Pending exposed internal slice: %+v", again)
	}
}

func TestStatsCounters(t *testing.T) {
	p := newPlanner(t, baseConfig())
	mustRequest(t, p, impl.KeyframeRequest{ID: "r", AtFrame: 3, ExpireAt: 9, Reason: "scene"})
	mustAdvance(t, p, 1)
	mustAdvance(t, p, 2)
	mustAdvance(t, p, 3)
	stats := p.Stats()
	if stats.Frames != 3 || stats.Keyframes != 2 || stats.Forced != 1 {
		t.Fatalf("stats = %+v, want 3 frames, 2 keyframes, 1 forced", stats)
	}
	if stats.Pending != 0 {
		t.Fatalf("pending in stats = %d, want 0", stats.Pending)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	p := newPlanner(t, baseConfig())
	mustAdvance(t, p, 1)
	mustAdvance(t, p, 2)
	mustRequest(t, p, impl.KeyframeRequest{ID: "s", AtFrame: 6, ExpireAt: 12, Reason: "scene-cut"})
	snap, err := p.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	mustAdvance(t, p, 3)
	mustRequest(t, p, impl.KeyframeRequest{ID: "t", AtFrame: 4, ExpireAt: 9, Reason: "other"})
	if err := p.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	last, ok := p.LastDecision()
	if !ok || last.Frame != 2 {
		t.Fatalf("last after restore = %+v/%v, want frame 2", last, ok)
	}
	pending := p.Pending()
	if len(pending) != 1 || pending[0].ID != "s" {
		t.Fatalf("pending after restore = %+v, want [s]", pending)
	}
	if st := p.Stats(); st.Frames != 2 || st.Pending != 1 {
		t.Fatalf("stats after restore = %+v, want 2 frames/1 pending", st)
	}
	if d := mustAdvance(t, p, 3); d.Keyframe {
		t.Fatalf("resumed frame 3 = %+v, want non-keyframe", d)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	p := newPlanner(t, baseConfig())
	mustAdvance(t, p, 1)
	before := p.Stats()
	for _, bad := range [][]byte{nil, []byte("{not json"), []byte("[]"), []byte(`{"config":`)} {
		if err := p.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", bad, err)
		}
	}
	after := p.Stats()
	if after.Frames != before.Frames || after.Keyframes != before.Keyframes {
		t.Fatalf("state changed after failed restore: %+v vs %+v", after, before)
	}
}
