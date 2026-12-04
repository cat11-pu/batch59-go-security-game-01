package task

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch59-go-safety-vuln-06"
)

func xNew(t *testing.T, cfg impl.HoneytokenConfig) *impl.HoneytokenRegistry {
	t.Helper()
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 8
	}
	if cfg.MaxPerLocation == 0 {
		cfg.MaxPerLocation = 4
	}
	r, err := impl.NewHoneytokenRegistry(cfg)
	if err != nil {
		t.Fatalf("NewHoneytokenRegistry(%+v) error = %v", cfg, err)
	}
	return r
}

func xSpec(id, location, fingerprint string) impl.HoneytokenSpec {
	return impl.HoneytokenSpec{ID: id, Kind: impl.TokenCredential, Fingerprint: fingerprint, Location: location}
}

func xPlace(t *testing.T, r *impl.HoneytokenRegistry, spec impl.HoneytokenSpec) {
	t.Helper()
	if err := r.Place(spec); err != nil {
		t.Fatalf("Place(%q) error = %v", spec.ID, err)
	}
}

func xTrip(t *testing.T, r *impl.HoneytokenRegistry, ev impl.TripEvent) impl.TripResult {
	t.Helper()
	res, err := r.Trip(ev)
	if err != nil {
		t.Fatalf("Trip(%q) error = %v", ev.EventID, err)
	}
	return res
}

func TestExtraBlankEventIDRejected(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "loc", "fp-1"))
	if _, err := r.Trip(impl.TripEvent{Fingerprint: "fp-1", Tick: 1}); !errors.Is(err, impl.ErrEventInvalid) {
		t.Fatalf("blank event id error = %v, want ErrEventInvalid", err)
	}
	if stats := r.Stats(); stats.Events != 0 {
		t.Fatalf("blank event counted: %+v", stats)
	}
}

func TestExtraIdentityPermanentAfterRetire(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-1"))
	if err := r.Retire("t1"); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	if err := r.Place(xSpec("t1", "loc-b", "fp-9")); !errors.Is(err, impl.ErrTokenExists) {
		t.Fatalf("reuse retired id error = %v, want ErrTokenExists", err)
	}
	if err := r.Place(xSpec("t2", "loc-b", "fp-1")); !errors.Is(err, impl.ErrFingerprintUsed) {
		t.Fatalf("reuse retired fingerprint error = %v, want ErrFingerprintUsed", err)
	}
}

func TestExtraRotateArgumentsAndTrippedSource(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-1"))
	xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Tick: 1})
	xPlace(t, r, xSpec("t2", "loc-a", "fp-2"))

	if _, err := r.Rotate("t1", "", "fp-3"); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("blank new id error = %v, want ErrInvalidToken", err)
	}
	if _, err := r.Rotate("t1", "t3", ""); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("blank new fingerprint error = %v, want ErrInvalidToken", err)
	}
	if _, err := r.Rotate("t1", "t2", "fp-3"); !errors.Is(err, impl.ErrTokenExists) {
		t.Fatalf("rotate to existing id error = %v, want ErrTokenExists", err)
	}
	if _, err := r.Rotate("t1", "t3", "fp-2"); !errors.Is(err, impl.ErrFingerprintUsed) {
		t.Fatalf("rotate to used fingerprint error = %v, want ErrFingerprintUsed", err)
	}
	if _, err := r.Rotate("t1", "t3", "fp-1"); !errors.Is(err, impl.ErrFingerprintUsed) {
		t.Fatalf("rotate reusing old fingerprint error = %v, want ErrFingerprintUsed", err)
	}

	next, err := r.Rotate("t1", "t3", "fp-3")
	if err != nil {
		t.Fatalf("Rotate tripped token failed: %v", err)
	}
	if next.Generation != 2 || next.State != impl.TokenArmed || next.Location != "loc-a" ||
		next.Kind != impl.TokenCredential || next.Fingerprint != "fp-3" {
		t.Fatalf("successor = %+v", next)
	}
	old, ok := r.Lookup("t1")
	if !ok || old.State != impl.TokenRetired {
		t.Fatalf("old record = %+v ok=%v, want retired", old, ok)
	}
	if _, err := r.Rotate("t3", "t4", "fp-4"); err != nil {
		t.Fatalf("rotate successor should be allowed: %v", err)
	}
	if got, _ := r.Lookup("t3"); got.State != impl.TokenRetired || got.Generation != 2 {
		t.Fatalf("t3 after second rotate = %+v", got)
	}
	if got, _ := r.Lookup("t4"); got.Generation != 3 || got.State != impl.TokenArmed {
		t.Fatalf("t4 = %+v, want gen3 armed", got)
	}
}

func TestExtraBudgetsReleasedByRetireAndRotate(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{MaxTokens: 1, MaxPerLocation: 1})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-1"))
	if err := r.Retire("t1"); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	xPlace(t, r, xSpec("t2", "loc-a", "fp-2"))
	if _, err := r.Rotate("t2", "t3", "fp-3"); err != nil {
		t.Fatalf("Rotate at cap should free and refill slot: %v", err)
	}
	if stats := r.Stats(); stats.Armed != 1 || stats.Retired != 2 {
		t.Fatalf("stats = %+v, want 1 armed/2 retired", stats)
	}
	if err := r.Place(xSpec("t4", "loc-b", "fp-4")); !errors.Is(err, impl.ErrTokenLimit) {
		t.Fatalf("global cap after rotate error = %v, want ErrTokenLimit", err)
	}
}

func TestExtraDuplicatePrecedenceOverOrder(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-1"))
	first := xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Tick: 10})
	replay := xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Tick: 0})
	if !replay.Duplicate || replay.Alert != first.Alert || replay.TokenID != first.TokenID {
		t.Fatalf("old-tick replay = %+v (first %+v)", replay, first)
	}
	if stats := r.Stats(); stats.Events != 1 || stats.Duplicates != 1 || stats.Alerts != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestExtraOrderWatermarkAdvancesOnMiss(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-1"))
	xTrip(t, r, impl.TripEvent{EventID: "e-miss", Fingerprint: "nope", Tick: 10})
	if _, err := r.Trip(impl.TripEvent{EventID: "e-old", Fingerprint: "fp-1", Tick: 9}); !errors.Is(err, impl.ErrEventOrder) {
		t.Fatalf("tick 9 after miss@10 error = %v, want ErrEventOrder", err)
	}
	if res, err := r.Trip(impl.TripEvent{EventID: "e-equal", Fingerprint: "fp-1", Tick: 10}); err != nil || !res.Matched {
		t.Fatalf("equal tick event failed: res=%+v err=%v", res, err)
	}
}

func TestExtraRetiredFingerprintHit(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-old"))
	first := xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-old", Tick: 1})
	if !first.Alert {
		t.Fatalf("first trip should alert: %+v", first)
	}
	if err := r.Retire("t1"); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	hit := xTrip(t, r, impl.TripEvent{EventID: "e2", Fingerprint: "fp-old", Tick: 2})
	if !hit.Matched || hit.TokenID != "t1" || hit.State != impl.TokenRetired || !hit.RetiredHit || hit.Alert {
		t.Fatalf("retired hit = %+v, want matched retired-hit without alert", hit)
	}
	stats := r.Stats()
	if stats.Alerts != 1 || stats.Trips != 2 || stats.RetiredHits != 1 || stats.Events != 2 || stats.Retired != 1 || stats.Tripped != 0 {
		t.Fatalf("stats after retired hit = %+v", stats)
	}

	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := r.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	replay := xTrip(t, r, impl.TripEvent{EventID: "e2", Fingerprint: "fp-old", Tick: 2})
	if !replay.Duplicate || !replay.RetiredHit || replay.State != impl.TokenRetired {
		t.Fatalf("restored replay = %+v", replay)
	}
	stats = r.Stats()
	if stats.RetiredHits != 1 || stats.Duplicates != 1 || stats.Alerts != 1 || stats.Events != 2 {
		t.Fatalf("stats after restored replay = %+v", stats)
	}
}

func TestExtraDedupeTableRestoredAndConclusionReplayed(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "deploy", "fp-1"))
	first := xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Source: "host-a", Tick: 5})
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	xPlace(t, r, xSpec("t4", "new-loc", "fp-4"))
	xTrip(t, r, impl.TripEvent{EventID: "e2", Fingerprint: "fp-4", Tick: 7})
	if err := r.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, ok := r.Lookup("t4"); ok {
		t.Fatal("post-snapshot token survived restore")
	}
	if tok, _ := r.Lookup("t1"); tok.State != impl.TokenTripped {
		t.Fatalf("sticky tripped state lost: %+v", tok)
	}

	replay := xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Tick: 5})
	if !replay.Duplicate || replay.Matched != first.Matched || replay.TokenID != first.TokenID ||
		replay.State != first.State || replay.Alert != first.Alert || replay.RetiredHit != first.RetiredHit {
		t.Fatalf("restored duplicate = %+v, first = %+v", replay, first)
	}
	stats := r.Stats()
	if stats.Events != 1 || stats.Trips != 1 || stats.Alerts != 1 || stats.Duplicates != 1 {
		t.Fatalf("stats after restored replay = %+v", stats)
	}

	olderReplay := xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Tick: 1})
	if !olderReplay.Duplicate {
		t.Fatalf("older-tick replay after restore not deduped: %+v", olderReplay)
	}
	if r.Stats().Duplicates != 2 {
		t.Fatalf("Duplicates = %d, want 2", r.Stats().Duplicates)
	}
}

func TestExtraRestoreCorruptionKeepsState(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-1"))
	xTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Tick: 5})
	good, err := r.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	before := r.Stats()

	bad := [][]byte{
		nil,
		{},
		[]byte("{not json"),
		[]byte("[]"),
		[]byte(`{"format":"other","version":1}`),
		[]byte(`{"format":"gsb/batch59-go-safety-vuln-06/honeytoken-registry","version":99}`),
		[]byte(`{"format":"gsb/batch59-go-safety-vuln-06/honeytoken-registry","version":1,"tokens":{"t1":{"id":"tX","kind":"credential","fingerprint":"fp-1","location":"loc-a","generation":1,"state":"armed"}},"fingerprints":{"fp-1":"t1"},"events":{}}`),
	}
	for i, payload := range bad {
		if err := r.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("bad payload %d error = %v, want ErrBadSnapshot", i, err)
		}
	}
	if after := r.Stats(); after != before {
		t.Fatalf("state changed after corrupt restores: before=%+v after=%+v", before, after)
	}
	if err := r.Restore(good); err != nil {
		t.Fatalf("valid snapshot restore after corruption failed: %v", err)
	}
}

func TestExtraConcurrentSameEventExactlyOneAlert(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{MaxTokens: 4, MaxPerLocation: 2})
	xPlace(t, r, xSpec("t1", "loc-a", "fp-1"))

	const goroutines = 64
	var wg sync.WaitGroup
	var duplicates int64
	var matched int64
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res, err := r.Trip(impl.TripEvent{EventID: "same-e", Fingerprint: "fp-1", Tick: 1})
			if err != nil {
				t.Errorf("concurrent Trip error: %v", err)
				return
			}
			if !res.Matched || res.TokenID != "t1" {
				t.Errorf("concurrent trip result = %+v", res)
			}
			if res.Duplicate {
				atomic.AddInt64(&duplicates, 1)
			} else {
				atomic.AddInt64(&matched, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	stats := r.Stats()
	if stats.Alerts != 1 || stats.Trips != 1 || stats.Events != 1 || stats.Duplicates != goroutines-1 {
		t.Fatalf("stats = %+v; winners=%d duplicates=%d", stats, matched, duplicates)
	}
	if duplicates != int64(goroutines-1) || matched != 1 {
		t.Fatalf("counts winners=%d duplicates=%d", matched, duplicates)
	}
	if tok, _ := r.Lookup("t1"); tok.State != impl.TokenTripped {
		t.Fatalf("final state = %q, want tripped", tok.State)
	}
}

func TestExtraConcurrentSameIDExactlyOnePlace(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{MaxTokens: 64, MaxPerLocation: 64})
	const goroutines = 32
	var wg sync.WaitGroup
	var successes, exists int64
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := r.Place(xSpec("race-id", "race-loc", "race-fp"))
			switch {
			case err == nil:
				atomic.AddInt64(&successes, 1)
			case errors.Is(err, impl.ErrTokenExists):
				atomic.AddInt64(&exists, 1)
			default:
				t.Errorf("unexpected Place error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if successes != 1 || exists != goroutines-1 {
		t.Fatalf("successes=%d exists=%d, want 1/%d", successes, exists, goroutines-1)
	}
	if stats := r.Stats(); stats.Armed != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestExtraConcurrentMixedWorkloadAndSnapshot(t *testing.T) {
	r := xNew(t, impl.HoneytokenConfig{MaxTokens: 256, MaxPerLocation: 16})
	for i := 0; i < 16; i++ {
		xPlace(t, r, xSpec(fmt.Sprintf("seed-%d", i), fmt.Sprintf("loc-%d", i%4), fmt.Sprintf("seed-fp-%d", i)))
	}

	var idCounter uint64
	var tickCounter uint64
	var wg sync.WaitGroup
	workers := 12
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				kind := i % 4
				switch kind {
				case 0:
					n := atomic.AddUint64(&idCounter, 1)
					id := fmt.Sprintf("w%d-tok-%d", worker, n)
					fp := fmt.Sprintf("w%d-fp-%d", worker, n)
					_ = r.Place(xSpec(id, fmt.Sprintf("loc-%d", i%4), fp))
				case 1:
					fp := fmt.Sprintf("seed-fp-%d", i%16)
					tick := atomic.AddUint64(&tickCounter, 1)
					eid := fmt.Sprintf("w%d-e-%d", worker, tick)
					_, _ = r.Trip(impl.TripEvent{EventID: eid, Fingerprint: fp, Tick: tick})
				case 2:
					id := fmt.Sprintf("seed-%d", i%16)
					_ = r.Retire(id)
				case 3:
					_, _ = r.Snapshot()
					_ = r.Stats()
					_, _ = r.Lookup(fmt.Sprintf("seed-%d", i%16))
					_ = r.ListByLocation(fmt.Sprintf("loc-%d", i%4))
				}
			}
		}(w)
	}

	var snapWg sync.WaitGroup
	snapWg.Add(1)
	go func() {
		defer snapWg.Done()
		for i := 0; i < 100; i++ {
			if _, err := r.Snapshot(); err != nil {
				t.Errorf("concurrent Snapshot error: %v", err)
				return
			}
		}
	}()
	wg.Wait()
	snapWg.Wait()

	stats := r.Stats()
	if stats.Armed+stats.Tripped+stats.Retired == 0 {
		t.Fatalf("empty registry after workload: %+v", stats)
	}
	if stats.Trips < stats.Alerts {
		t.Fatalf("trips %d < alerts %d", stats.Trips, stats.Alerts)
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("final Snapshot: %v", err)
	}
	before := r.Stats()
	if err := r.Restore(snap); err != nil {
		t.Fatalf("final Restore: %v", err)
	}
	if after := r.Stats(); after != before {
		t.Fatalf("stats mismatch after snapshot restore: before=%+v after=%+v", before, after)
	}
}
