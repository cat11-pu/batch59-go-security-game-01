package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-vuln-04"
)

func smashMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func smashArbiter(t *testing.T) *impl.SmuggleBoundaryArbiter {
	t.Helper()
	a := impl.NewSmuggleBoundaryArbiter(impl.Limits{MaxHops: 8, MaxHeaders: 16, MaxFindings: 32})
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "edge", Mode: impl.FrameStrict, Order: 1}))
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "origin", Mode: impl.FrameStrict, Order: 2}))
	return a
}

func TestSmuggleCleanChain(t *testing.T) {
	a := smashArbiter(t)
	id, err := a.Submit(impl.Request{
		ID:     "req-1",
		Method: "POST",
		Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"12"}},
			{HopID: "origin", ContentLength: []string{"12"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if verdict.Status != "clean" {
		t.Fatalf("status = %q, want clean", verdict.Status)
	}
	if len(verdict.Decisions) != 2 {
		t.Fatalf("decisions = %d, want 2", len(verdict.Decisions))
	}
}

func TestSmuggleConflictingLength(t *testing.T) {
	a := smashArbiter(t)
	id, err := a.Submit(impl.Request{
		ID: "req-2", Method: "POST", Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"5", "6"}},
			{HopID: "origin", ContentLength: []string{"5"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if verdict.Status != "blocked" {
		t.Fatalf("status = %q, want blocked", verdict.Status)
	}
	found := false
	for _, f := range a.Findings(0) {
		if f.Code == "ambiguous_framing" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing ambiguous_framing finding")
	}
}

func TestSmuggleStrictLengthAndTransfer(t *testing.T) {
	a := smashArbiter(t)
	id, err := a.Submit(impl.Request{
		ID: "req-3", Method: "POST", Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"9"}, TransferEncoding: []string{"chunked"}},
			{HopID: "origin", ContentLength: []string{"9"}, TransferEncoding: []string{"chunked"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if verdict.Status != "blocked" {
		t.Fatalf("status = %q, want blocked", verdict.Status)
	}
}

func TestSmugglePreferTransfer(t *testing.T) {
	a := impl.NewSmuggleBoundaryArbiter(impl.Limits{MaxHops: 4, MaxHeaders: 16, MaxFindings: 16})
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "edge", Mode: impl.FramePreferTransfer, Order: 1}))
	id, err := a.Submit(impl.Request{
		ID: "req-4", Method: "POST", Target: "/upload",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"40"}, TransferEncoding: []string{"chunked"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if verdict.Status != "clean" {
		t.Fatalf("status = %q, want clean", verdict.Status)
	}
	if verdict.Decisions[0].FramedBy != "chunked" {
		t.Fatalf("framed by %q, want chunked", verdict.Decisions[0].FramedBy)
	}
}

func TestSmugglePreferLength(t *testing.T) {
	a := impl.NewSmuggleBoundaryArbiter(impl.Limits{MaxHops: 4, MaxHeaders: 16, MaxFindings: 16})
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "edge", Mode: impl.FramePreferLength, Order: 1}))
	id, err := a.Submit(impl.Request{
		ID: "req-5", Method: "POST", Target: "/upload",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"9"}, TransferEncoding: []string{"chunked"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if verdict.Decisions[0].FramedBy != "length" {
		t.Fatalf("framed by %q, want length", verdict.Decisions[0].FramedBy)
	}
	if verdict.Decisions[0].Length != 9 {
		t.Fatalf("length = %d, want 9", verdict.Decisions[0].Length)
	}
}

func TestSmuggleChunkedNotLast(t *testing.T) {
	a := smashArbiter(t)
	id, err := a.Submit(impl.Request{
		ID: "req-6", Method: "POST", Target: "/upload",
		Hops: []impl.HopObservation{
			{HopID: "edge", TransferEncoding: []string{"chunked, gzip"}},
			{HopID: "origin", TransferEncoding: []string{"chunked, gzip"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if verdict.Status != "blocked" {
		t.Fatalf("status = %q, want blocked", verdict.Status)
	}
}

func TestSmuggleFramingDivergence(t *testing.T) {
	a := impl.NewSmuggleBoundaryArbiter(impl.Limits{MaxHops: 4, MaxHeaders: 16, MaxFindings: 16})
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "edge", Mode: impl.FramePreferTransfer, Order: 1}))
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "origin", Mode: impl.FramePreferLength, Order: 2}))
	id, err := a.Submit(impl.Request{
		ID: "req-7", Method: "POST", Target: "/upload",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"40"}, TransferEncoding: []string{"chunked"}},
			{HopID: "origin", ContentLength: []string{"40"}, TransferEncoding: []string{"chunked"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if verdict.Status != "suspect" {
		t.Fatalf("status = %q, want suspect", verdict.Status)
	}
	found := false
	for _, f := range a.Findings(0) {
		if f.Code == "framing_divergence" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing framing_divergence finding")
	}
}

func TestSmuggleUnknownHop(t *testing.T) {
	a := smashArbiter(t)
	_, err := a.Submit(impl.Request{
		ID: "req-8", Method: "POST", Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"1"}},
			{HopID: "mirror", ContentLength: []string{"1"}},
		},
	})
	if !errors.Is(err, impl.ErrUnknownHop) {
		t.Fatalf("err = %v, want unknown hop", err)
	}
}

func TestSmuggleDuplicateHop(t *testing.T) {
	a := impl.NewSmuggleBoundaryArbiter(impl.Limits{MaxHops: 4, MaxHeaders: 8, MaxFindings: 8})
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "edge", Mode: impl.FrameStrict, Order: 1}))
	err := a.RegisterHop(impl.HopPolicy{ID: "edge", Mode: impl.FrameStrict, Order: 2})
	if !errors.Is(err, impl.ErrDuplicateHop) {
		t.Fatalf("err = %v, want duplicate hop", err)
	}
}

func TestSmuggleEvaluationOrder(t *testing.T) {
	a := impl.NewSmuggleBoundaryArbiter(impl.Limits{MaxHops: 4, MaxHeaders: 8, MaxFindings: 8})
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "z", Mode: impl.FrameStrict, Order: 3}))
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "a", Mode: impl.FrameStrict, Order: 1}))
	smashMust(t, a.RegisterHop(impl.HopPolicy{ID: "m", Mode: impl.FrameStrict, Order: 2}))
	id, err := a.Submit(impl.Request{
		ID: "req-9", Method: "GET", Target: "/x",
		Hops: []impl.HopObservation{
			{HopID: "z", ContentLength: []string{"3"}},
			{HopID: "a", ContentLength: []string{"3"}},
			{HopID: "m", ContentLength: []string{"3"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	if len(verdict.Decisions) != 3 {
		t.Fatalf("decisions = %d, want 3", len(verdict.Decisions))
	}
	want := []string{"a", "m", "z"}
	for i, id := range want {
		if verdict.Decisions[i].HopID != id {
			t.Fatalf("decision %d = %q, want %q", i, verdict.Decisions[i].HopID, id)
		}
	}
}

func TestSmuggleSubmitIdempotent(t *testing.T) {
	a := smashArbiter(t)
	req := impl.Request{
		ID: "req-10", Method: "POST", Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"2"}},
			{HopID: "origin", ContentLength: []string{"2"}},
		},
	}
	first, err := a.Submit(req)
	smashMust(t, err)
	second, err := a.Submit(req)
	smashMust(t, err)
	if first != second {
		t.Fatalf("audit ids differ: %q and %q", first, second)
	}
	if a.Stats().Requests != 1 {
		t.Fatalf("requests = %d, want 1", a.Stats().Requests)
	}
	v1, err := a.Evaluate(first)
	smashMust(t, err)
	v2, err := a.Evaluate(first)
	smashMust(t, err)
	if v1.Status != v2.Status || len(v2.Decisions) != 2 {
		t.Fatalf("repeated evaluation changed: %#v vs %#v", v1, v2)
	}
}

func TestSmuggleSnapshotRestore(t *testing.T) {
	a := smashArbiter(t)
	id, err := a.Submit(impl.Request{
		ID: "req-11", Method: "POST", Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"5", "6"}},
			{HopID: "origin", ContentLength: []string{"5"}},
		},
	})
	smashMust(t, err)
	_, err = a.Evaluate(id)
	smashMust(t, err)
	state, err := a.Snapshot()
	smashMust(t, err)

	restored := impl.NewSmuggleBoundaryArbiter(impl.Limits{MaxHops: 8, MaxHeaders: 16, MaxFindings: 32})
	smashMust(t, restored.Restore(state))
	verdict, ok := restored.VerdictFor("req-11")
	if !ok {
		t.Fatal("verdict missing after restore")
	}
	if verdict.Status != "blocked" {
		t.Fatalf("status = %q, want blocked", verdict.Status)
	}
	if len(restored.Findings(0)) == 0 {
		t.Fatal("findings missing after restore")
	}
}

func TestSmuggleSuppression(t *testing.T) {
	a := smashArbiter(t)
	id, err := a.Submit(impl.Request{
		ID: "req-12", Method: "POST", Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"5", "6"}},
			{HopID: "origin", ContentLength: []string{"5"}},
		},
	})
	smashMust(t, err)
	verdict, err := a.Evaluate(id)
	smashMust(t, err)
	findings := a.Findings(0)
	if len(findings) == 0 {
		t.Fatal("expected a finding before suppression")
	}
	smashMust(t, a.Suppress(findings[0].Fingerprint, 100, "known proxy"))
	if len(a.Findings(5)) != 0 {
		t.Fatal("finding is still visible before suppression expiry")
	}
	after, err := a.Evaluate(id)
	smashMust(t, err)
	if after.Status != verdict.Status {
		t.Fatalf("suppression changed status: %q -> %q", verdict.Status, after.Status)
	}
}

func TestSmuggleReset(t *testing.T) {
	a := smashArbiter(t)
	id, err := a.Submit(impl.Request{
		ID: "req-13", Method: "POST", Target: "/pay",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"4"}},
			{HopID: "origin", ContentLength: []string{"4"}},
		},
	})
	smashMust(t, err)
	_, err = a.Evaluate(id)
	smashMust(t, err)
	a.Reset()
	if a.Stats().Requests != 0 || a.Stats().Findings != 0 {
		t.Fatalf("stats not cleared: %#v", a.Stats())
	}
	if _, ok := a.VerdictFor("req-13"); ok {
		t.Fatal("verdict survived reset")
	}
	err = a.RegisterHop(impl.HopPolicy{ID: "edge", Mode: impl.FrameStrict, Order: 1})
	if !errors.Is(err, impl.ErrDuplicateHop) {
		t.Fatalf("err = %v, want duplicate hop after reset", err)
	}
}

func TestSmuggleStats(t *testing.T) {
	a := smashArbiter(t)
	clean := impl.Request{
		ID: "req-14", Method: "POST", Target: "/ok",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"1"}},
			{HopID: "origin", ContentLength: []string{"1"}},
		},
	}
	blocked := impl.Request{
		ID: "req-15", Method: "POST", Target: "/bad",
		Hops: []impl.HopObservation{
			{HopID: "edge", ContentLength: []string{"1", "2"}},
			{HopID: "origin", ContentLength: []string{"1"}},
		},
	}
	for _, req := range []impl.Request{clean, blocked} {
		id, err := a.Submit(req)
		smashMust(t, err)
		_, err = a.Evaluate(id)
		smashMust(t, err)
	}
	stats := a.Stats()
	if stats.Requests != 2 || stats.Clean != 1 || stats.Blocked != 1 {
		t.Fatalf("stats = %#v", stats)
	}
	if stats.Findings < 1 {
		t.Fatalf("findings = %d, want at least 1", stats.Findings)
	}
}
