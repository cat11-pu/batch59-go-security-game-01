package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-vuln-06"
)

func newRegistry(t *testing.T, cfg impl.HoneytokenConfig) *impl.HoneytokenRegistry {
	t.Helper()
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 8
	}
	if cfg.MaxPerLocation == 0 {
		cfg.MaxPerLocation = 4
	}
	r, err := impl.NewHoneytokenRegistry(cfg)
	if err != nil {
		t.Fatalf("NewHoneytokenRegistry(%+v) failed: %v", cfg, err)
	}
	return r
}

func mustPlace(t *testing.T, r *impl.HoneytokenRegistry, spec impl.HoneytokenSpec) {
	t.Helper()
	if err := r.Place(spec); err != nil {
		t.Fatalf("Place(%q) failed: %v", spec.ID, err)
	}
}

func spec(id, location, fingerprint string) impl.HoneytokenSpec {
	return impl.HoneytokenSpec{ID: id, Kind: impl.TokenCredential, Fingerprint: fingerprint, Location: location}
}

func mustTrip(t *testing.T, r *impl.HoneytokenRegistry, event impl.TripEvent) impl.TripResult {
	t.Helper()
	res, err := r.Trip(event)
	if err != nil {
		t.Fatalf("Trip(%q) failed: %v", event.EventID, err)
	}
	return res
}

func mustLookup(t *testing.T, r *impl.HoneytokenRegistry, id string) impl.Honeytoken {
	t.Helper()
	tok, ok := r.Lookup(id)
	if !ok {
		t.Fatalf("Lookup(%q) not found", id)
	}
	return tok
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	bad := []impl.HoneytokenConfig{
		{MaxTokens: 0, MaxPerLocation: 2},
		{MaxTokens: 2, MaxPerLocation: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewHoneytokenRegistry(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	if _, err := impl.NewHoneytokenRegistry(impl.HoneytokenConfig{MaxTokens: 2, MaxPerLocation: 2}); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestPlaceValidation(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	bad := []impl.HoneytokenSpec{
		{ID: "", Kind: impl.TokenCredential, Fingerprint: "fp", Location: "loc"},
		{ID: "t1", Kind: "bogus", Fingerprint: "fp", Location: "loc"},
		{ID: "t1", Kind: impl.TokenCredential, Fingerprint: "", Location: "loc"},
		{ID: "t1", Kind: impl.TokenCredential, Fingerprint: "fp", Location: "   "},
	}
	for i, s := range bad {
		if err := r.Place(s); !errors.Is(err, impl.ErrInvalidToken) {
			t.Fatalf("bad spec %d error = %v, want ErrInvalidToken", i, err)
		}
	}
}

func TestPlaceDuplicateIDAndFingerprint(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "db-config", "fp-1"))
	if err := r.Place(spec("t1", "db-config", "fp-2")); !errors.Is(err, impl.ErrTokenExists) {
		t.Fatalf("duplicate id error = %v, want ErrTokenExists", err)
	}
	if err := r.Place(spec("t2", "db-config", "fp-1")); !errors.Is(err, impl.ErrFingerprintUsed) {
		t.Fatalf("duplicate fingerprint error = %v, want ErrFingerprintUsed", err)
	}
}

func TestLocationBudget(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{MaxTokens: 8, MaxPerLocation: 2})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	mustPlace(t, r, spec("t2", "repo-a", "fp-2"))
	if err := r.Place(spec("t3", "repo-a", "fp-3")); !errors.Is(err, impl.ErrLocationLimit) {
		t.Fatalf("third location token error = %v, want ErrLocationLimit", err)
	}
	mustPlace(t, r, spec("t4", "repo-b", "fp-4"))
}

func TestGlobalBudget(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{MaxTokens: 2, MaxPerLocation: 4})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	mustPlace(t, r, spec("t2", "repo-a", "fp-2"))
	if err := r.Place(spec("t3", "repo-b", "fp-3")); !errors.Is(err, impl.ErrTokenLimit) {
		t.Fatalf("third global token error = %v, want ErrTokenLimit", err)
	}
}

func TestLookupAndListByLocation(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("b", "repo-a", "fp-b"))
	mustPlace(t, r, spec("a", "repo-a", "fp-a"))
	mustPlace(t, r, spec("c", "repo-c", "fp-c"))
	list := r.ListByLocation("repo-a")
	if len(list) != 2 || list[0].ID != "a" || list[1].ID != "b" {
		t.Fatalf("ListByLocation = %+v, want a,b", list)
	}
	list[0].State = "mutated"
	if again := r.ListByLocation("repo-a"); again[0].State != impl.TokenArmed {
		t.Fatalf("ListByLocation exposed internal token: %+v", again)
	}
	tok := mustLookup(t, r, "a")
	if tok.Fingerprint != "fp-a" || tok.Location != "repo-a" || tok.Generation != 1 || tok.State != impl.TokenArmed {
		t.Fatalf("Lookup(a) = %+v", tok)
	}
	if _, ok := r.Lookup("missing"); ok {
		t.Fatal("Lookup(missing) reported true")
	}
	if got := r.ListByLocation("missing"); len(got) != 0 {
		t.Fatalf("ListByLocation(missing) = %+v, want empty", got)
	}
}

func TestTripArmed(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	res := mustTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Source: "host-1", Tick: 5})
	if !res.Matched || res.TokenID != "t1" || res.State != impl.TokenTripped || !res.Alert || res.Duplicate {
		t.Fatalf("trip result = %+v, want fresh alert", res)
	}
	if tok := mustLookup(t, r, "t1"); tok.State != impl.TokenTripped {
		t.Fatalf("token state after trip = %q, want tripped", tok.State)
	}
	stats := r.Stats()
	if stats.Trips != 1 || stats.Alerts != 1 || stats.Armed != 0 || stats.Tripped != 1 {
		t.Fatalf("stats = %+v, want 1 trip/1 alert/0 armed/1 tripped", stats)
	}
}

func TestTripAlreadyTripped(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	mustTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Source: "host-1", Tick: 5})
	res := mustTrip(t, r, impl.TripEvent{EventID: "e2", Fingerprint: "fp-1", Source: "host-2", Tick: 6})
	if !res.Matched || res.TokenID != "t1" || res.State != impl.TokenTripped || res.Alert {
		t.Fatalf("second trip result = %+v, want matched without a second alert", res)
	}
	if stats := r.Stats(); stats.Alerts != 1 || stats.Trips != 2 {
		t.Fatalf("stats = %+v, want 1 alert/2 trips", stats)
	}
}

func TestTripUnknownFingerprint(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	res := mustTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-unknown", Source: "host-1", Tick: 1})
	if res.Matched || res.Alert || res.TokenID != "" {
		t.Fatalf("unknown trip result = %+v, want no match", res)
	}
	if stats := r.Stats(); stats.Trips != 0 || stats.Alerts != 0 {
		t.Fatalf("stats after unknown = %+v, want zero trips", stats)
	}
}

func TestEventDedupe(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	event := impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Source: "host-1", Tick: 5}
	first := mustTrip(t, r, event)
	second := mustTrip(t, r, event)
	if !second.Duplicate || second.Matched != first.Matched || second.TokenID != first.TokenID || second.Alert != first.Alert {
		t.Fatalf("duplicate result = %+v, want cached %+v with Duplicate", second, first)
	}
	stats := r.Stats()
	if stats.Duplicates != 1 || stats.Trips != 1 || stats.Alerts != 1 || stats.Events != 1 {
		t.Fatalf("stats = %+v, want 1 duplicate/1 trip/1 alert/1 event", stats)
	}
}

func TestEventOrder(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	mustPlace(t, r, spec("t2", "repo-a", "fp-2"))
	mustTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Source: "host-1", Tick: 5})
	if _, err := r.Trip(impl.TripEvent{EventID: "e2", Fingerprint: "fp-2", Source: "host-2", Tick: 4}); !errors.Is(err, impl.ErrEventOrder) {
		t.Fatalf("older event error = %v, want ErrEventOrder", err)
	}
	if _, err := r.Trip(impl.TripEvent{EventID: "e2", Fingerprint: "fp-2", Source: "host-2", Tick: 6}); err != nil {
		t.Fatalf("newer event rejected: %v", err)
	}
}

func TestRetire(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	if err := r.Retire("t1"); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if tok := mustLookup(t, r, "t1"); tok.State != impl.TokenRetired {
		t.Fatalf("state after retire = %q, want retired", tok.State)
	}
	if err := r.Retire("t1"); !errors.Is(err, impl.ErrTokenRetired) {
		t.Fatalf("second retire error = %v, want ErrTokenRetired", err)
	}
	if err := r.Retire("missing"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("retire missing error = %v, want ErrUnknownToken", err)
	}
	if stats := r.Stats(); stats.Armed != 0 || stats.Retired != 1 {
		t.Fatalf("stats = %+v, want 0 armed/1 retired", stats)
	}
}

func TestRotate(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	replacement, err := r.Rotate("t1", "t2", "fp-2")
	if err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if replacement.ID != "t2" || replacement.Generation != 2 || replacement.State != impl.TokenArmed ||
		replacement.Location != "repo-a" || replacement.Kind != impl.TokenCredential || replacement.Fingerprint != "fp-2" {
		t.Fatalf("replacement = %+v, want armed generation 2 in repo-a", replacement)
	}
	if old := mustLookup(t, r, "t1"); old.State != impl.TokenRetired {
		t.Fatalf("old state = %q, want retired", old.State)
	}
	if _, err := r.Rotate("t1", "t3", "fp-3"); !errors.Is(err, impl.ErrTokenRetired) {
		t.Fatalf("rotate retired error = %v, want ErrTokenRetired", err)
	}
	if _, err := r.Rotate("missing", "t4", "fp-4"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("rotate missing error = %v, want ErrUnknownToken", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	mustPlace(t, r, spec("t2", "repo-b", "fp-2"))
	mustTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Source: "host-1", Tick: 5})
	if _, err := r.Rotate("t2", "t3", "fp-3"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	snap, err := r.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	mustPlace(t, r, spec("t4", "repo-c", "fp-4"))
	if _, err := r.Trip(impl.TripEvent{EventID: "e2", Fingerprint: "fp-4", Source: "host-2", Tick: 7}); err != nil {
		t.Fatalf("trip before restore failed: %v", err)
	}
	if err := r.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if tok := mustLookup(t, r, "t1"); tok.State != impl.TokenTripped {
		t.Fatalf("t1 after restore = %q, want tripped", tok.State)
	}
	if tok := mustLookup(t, r, "t2"); tok.State != impl.TokenRetired {
		t.Fatalf("t2 after restore = %q, want retired", tok.State)
	}
	if tok := mustLookup(t, r, "t3"); tok.State != impl.TokenArmed || tok.Generation != 2 {
		t.Fatalf("t3 after restore = %+v, want armed generation 2", tok)
	}
	if _, ok := r.Lookup("t4"); ok {
		t.Fatal("t4 survived restore")
	}
	if stats := r.Stats(); stats.Tripped != 1 || stats.Retired != 1 || stats.Armed != 1 || stats.Alerts != 1 || stats.Events != 1 {
		t.Fatalf("stats after restore = %+v", stats)
	}
}

func TestRestoreMalformedAndStats(t *testing.T) {
	r := newRegistry(t, impl.HoneytokenConfig{})
	mustPlace(t, r, spec("t1", "repo-a", "fp-1"))
	mustTrip(t, r, impl.TripEvent{EventID: "e1", Fingerprint: "fp-1", Source: "host-1", Tick: 5})
	before := r.Stats()
	for _, bad := range [][]byte{nil, []byte("{not json"), []byte("[]")} {
		if err := r.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", bad, err)
		}
	}
	if after := r.Stats(); after.Tripped != before.Tripped || after.Trips != before.Trips {
		t.Fatalf("state changed after failed restore: %+v vs %+v", after, before)
	}
	if res := mustTrip(t, r, impl.TripEvent{EventID: "e2", Fingerprint: "fp-1", Source: "host-2", Tick: 6}); res.Alert {
		t.Fatalf("trip after failed restore alerted again: %+v", res)
	}
	stats := r.Stats()
	if stats.Tripped != 1 || stats.Trips != 2 || stats.Alerts != 1 || stats.Events != 2 {
		t.Fatalf("stats = %+v, want 1 tripped/2 trips/1 alert/2 events", stats)
	}
}
