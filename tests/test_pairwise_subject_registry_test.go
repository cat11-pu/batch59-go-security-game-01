package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-auth-01"
)

var pairwiseNow = time.Date(2026, 9, 14, 8, 30, 0, 0, time.UTC)

func newPairwiseRegistry(max int) *impl.PairwiseSubjectRegistry {
	r := impl.NewPairwiseSubjectRegistry(impl.PairwiseConfig{MaxPairingsPerSubject: max})
	r.SetNow(pairwiseNow)
	return r
}

func mustSector(t *testing.T, r *impl.PairwiseSubjectRegistry, sectorID string) {
	t.Helper()
	if err := r.CreateSector(sectorID); err != nil {
		t.Fatalf("CreateSector(%q) failed: %v", sectorID, err)
	}
}

func mustClient(t *testing.T, r *impl.PairwiseSubjectRegistry, sectorID, clientID string) {
	t.Helper()
	if err := r.AssignClient(sectorID, clientID); err != nil {
		t.Fatalf("AssignClient(%q, %q) failed: %v", sectorID, clientID, err)
	}
}

func mustPairing(t *testing.T, r *impl.PairwiseSubjectRegistry, subjectID, clientID string) impl.Pairing {
	t.Helper()
	pairing, err := r.Resolve(subjectID, clientID)
	if err != nil {
		t.Fatalf("Resolve(%q, %q) failed: %v", subjectID, clientID, err)
	}
	return pairing
}

func TestCreateSectorValidatesAndRejectsDuplicates(t *testing.T) {
	r := newPairwiseRegistry(4)
	if err := r.CreateSector(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank sector error = %v, want ErrInvalidRequest", err)
	}
	mustSector(t, r, "sector-a")
	if err := r.CreateSector("sector-a"); !errors.Is(err, impl.ErrSectorExists) {
		t.Fatalf("duplicate sector error = %v, want ErrSectorExists", err)
	}
	if _, err := r.RotateSector("sector-missing"); !errors.Is(err, impl.ErrSectorNotFound) {
		t.Fatalf("rotate unknown sector error = %v, want ErrSectorNotFound", err)
	}
	if err := r.AssignClient("sector-missing", "client-1"); !errors.Is(err, impl.ErrSectorNotFound) {
		t.Fatalf("assign to unknown sector error = %v, want ErrSectorNotFound", err)
	}
}

func TestAssignClientRequiresSectorAndSingleMembership(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustSector(t, r, "sector-b")
	if err := r.AssignClient("sector-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client error = %v, want ErrInvalidRequest", err)
	}
	mustClient(t, r, "sector-a", "client-1")
	if err := r.AssignClient("sector-a", "client-1"); err != nil {
		t.Fatalf("idempotent assignment failed: %v", err)
	}
	if err := r.AssignClient("sector-b", "client-1"); !errors.Is(err, impl.ErrClientInAnotherSector) {
		t.Fatalf("second sector assignment error = %v, want ErrClientInAnotherSector", err)
	}
	stats := r.Stats()
	if stats.Sectors != 2 || stats.Clients != 1 {
		t.Fatalf("stats = %+v, want two sectors and one client", stats)
	}
}

func TestResolveCreatesStablePairing(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustClient(t, r, "sector-a", "client-1")
	first := mustPairing(t, r, "subject-1", "client-1")
	if first.Pseudonym == "" || first.Generation != 1 || !first.Active {
		t.Fatalf("first pairing = %+v, want active generation 1 with a pseudonym", first)
	}
	if first.SectorID != "sector-a" || first.SubjectID != "subject-1" {
		t.Fatalf("pairing identity = %+v, want sector-a and subject-1", first)
	}
	if !first.CreatedAt.Equal(pairwiseNow) {
		t.Fatalf("created at = %v, want %v", first.CreatedAt, pairwiseNow)
	}
	second := mustPairing(t, r, "subject-1", "client-1")
	if second.Pseudonym != first.Pseudonym || !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("second pairing = %+v, want the same pseudonym and creation time", second)
	}
	info, ok := r.Lookup("subject-1", "sector-a")
	if !ok || info.Pseudonym != first.Pseudonym || info.Generation != 1 {
		t.Fatalf("Lookup = %+v/%v, want %q", info, ok, first.Pseudonym)
	}
	stats := r.Stats()
	if stats.Sectors != 1 || stats.Clients != 1 || stats.ActivePairings != 1 || stats.Tombstones != 0 || stats.ForgottenSubjects != 0 {
		t.Fatalf("stats = %+v, want one sector, one client and one active pairing", stats)
	}
}

func TestResolveRejectsBadInput(t *testing.T) {
	r := newPairwiseRegistry(4)
	if _, err := r.Resolve("", "client-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.Resolve("subject-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client error = %v, want ErrInvalidRequest", err)
	}
	mustSector(t, r, "sector-a")
	if _, err := r.Resolve("subject-1", "client-ghost"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("unknown client error = %v, want ErrClientNotFound", err)
	}
	if stats := r.Stats(); stats.ActivePairings != 0 || stats.Tombstones != 0 {
		t.Fatalf("stats after rejected resolutions = %+v, want no pairings", stats)
	}
}

func TestPairingsAreIsolatedPerSector(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustSector(t, r, "sector-b")
	mustClient(t, r, "sector-a", "client-1")
	mustClient(t, r, "sector-b", "client-2")
	first := mustPairing(t, r, "subject-1", "client-1")
	second := mustPairing(t, r, "subject-1", "client-2")
	if first.Pseudonym == second.Pseudonym {
		t.Fatalf("two sectors produced the same pseudonym %q", first.Pseudonym)
	}
	if first.SectorID != "sector-a" || second.SectorID != "sector-b" {
		t.Fatalf("pairing sectors = %q/%q, want sector-a/sector-b", first.SectorID, second.SectorID)
	}
	if _, ok := r.Lookup("subject-1", "sector-b"); !ok {
		t.Fatal("Lookup missed the active pairing of sector-b")
	}
	if stats := r.Stats(); stats.ActivePairings != 2 {
		t.Fatalf("active pairings = %d, want 2", stats.ActivePairings)
	}
}

func TestMoveClientSwitchesResolutionSector(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustSector(t, r, "sector-b")
	mustClient(t, r, "sector-a", "client-1")
	first := mustPairing(t, r, "subject-1", "client-1")
	if err := r.MoveClient("client-1", "sector-b"); err != nil {
		t.Fatalf("MoveClient failed: %v", err)
	}
	second := mustPairing(t, r, "subject-1", "client-1")
	if second.SectorID != "sector-b" || second.Pseudonym == first.Pseudonym {
		t.Fatalf("pairing after move = %+v, want a fresh sector-b pseudonym", second)
	}
	if _, ok := r.Lookup("subject-1", "sector-a"); !ok {
		t.Fatal("moving a client retired the previous sector pairing")
	}
	if err := r.MoveClient("client-1", "sector-b"); err != nil {
		t.Fatalf("same-sector move failed: %v", err)
	}
	if err := r.MoveClient("client-ghost", "sector-b"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("unknown client move error = %v, want ErrClientNotFound", err)
	}
	if err := r.MoveClient("client-1", "sector-missing"); !errors.Is(err, impl.ErrSectorNotFound) {
		t.Fatalf("unknown target sector error = %v, want ErrSectorNotFound", err)
	}
	if err := r.MoveClient("client-1", "sector-a"); err != nil {
		t.Fatalf("move back failed: %v", err)
	}
	again := mustPairing(t, r, "subject-1", "client-1")
	if again.Pseudonym != first.Pseudonym || again.SectorID != "sector-a" {
		t.Fatalf("pairing after moving back = %+v, want %q", again, first.Pseudonym)
	}
}

func TestRotateSectorTombstonesActivePairings(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustClient(t, r, "sector-a", "client-1")
	first := mustPairing(t, r, "subject-1", "client-1")
	generation, err := r.RotateSector("sector-a")
	if err != nil || generation != 2 {
		t.Fatalf("RotateSector = %d/%v, want generation 2", generation, err)
	}
	if _, ok := r.Lookup("subject-1", "sector-a"); ok {
		t.Fatal("retired generation still reports an active pairing")
	}
	stats := r.Stats()
	if stats.ActivePairings != 0 || stats.Tombstones != 1 {
		t.Fatalf("stats after rotation = %+v, want zero active and one tombstone", stats)
	}
	second := mustPairing(t, r, "subject-1", "client-1")
	if second.Generation != 2 || second.Pseudonym == first.Pseudonym {
		t.Fatalf("pairing after rotation = %+v, want generation 2 with a fresh pseudonym", second)
	}
	if _, err := r.RotateSector("sector-a"); err != nil {
		t.Fatalf("second rotation failed: %v", err)
	}
	if stats := r.Stats(); stats.ActivePairings != 0 || stats.Tombstones != 2 {
		t.Fatalf("stats after second rotation = %+v, want two tombstones", stats)
	}
}

func TestPairingBudgetCapsActivePairings(t *testing.T) {
	r := newPairwiseRegistry(1)
	mustSector(t, r, "sector-a")
	mustSector(t, r, "sector-b")
	mustClient(t, r, "sector-a", "client-1")
	mustClient(t, r, "sector-b", "client-2")
	mustPairing(t, r, "subject-1", "client-1")
	if _, err := r.Resolve("subject-1", "client-2"); !errors.Is(err, impl.ErrPairingBudget) {
		t.Fatalf("second sector resolve error = %v, want ErrPairingBudget", err)
	}
	if _, ok := r.Lookup("subject-1", "sector-b"); ok {
		t.Fatal("budget rejection still created a pairing")
	}
	if stats := r.Stats(); stats.ActivePairings != 1 || stats.Tombstones != 0 {
		t.Fatalf("stats at budget = %+v, want one active pairing", stats)
	}
	if _, err := r.RotateSector("sector-a"); err != nil {
		t.Fatalf("RotateSector failed: %v", err)
	}
	if _, err := r.Resolve("subject-1", "client-2"); err != nil {
		t.Fatalf("resolve after freeing budget failed: %v", err)
	}
	if stats := r.Stats(); stats.ActivePairings != 1 || stats.Tombstones != 1 {
		t.Fatalf("stats after budget release = %+v, want one active and one tombstone", stats)
	}
}

func TestForgetSubjectBlocksFurtherResolution(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustSector(t, r, "sector-b")
	mustClient(t, r, "sector-a", "client-1")
	mustClient(t, r, "sector-b", "client-2")
	mustPairing(t, r, "subject-1", "client-1")
	if err := r.ForgetSubject("subject-1"); err != nil {
		t.Fatalf("ForgetSubject failed: %v", err)
	}
	if _, ok := r.Lookup("subject-1", "sector-a"); ok {
		t.Fatal("forgotten subject still has an active pairing")
	}
	if _, err := r.Resolve("subject-1", "client-1"); !errors.Is(err, impl.ErrSubjectForgotten) {
		t.Fatalf("resolve after forget error = %v, want ErrSubjectForgotten", err)
	}
	if _, err := r.Resolve("subject-1", "client-2"); !errors.Is(err, impl.ErrSubjectForgotten) {
		t.Fatalf("resolve in another sector error = %v, want ErrSubjectForgotten", err)
	}
	stats := r.Stats()
	if stats.ForgottenSubjects != 1 || stats.ActivePairings != 0 || stats.Tombstones != 1 {
		t.Fatalf("stats after forget = %+v, want one forgotten subject and one tombstone", stats)
	}
	if err := r.ForgetSubject("subject-1"); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("second forget error = %v, want ErrSubjectUnknown", err)
	}
	if err := r.ForgetSubject("subject-never-seen"); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("unknown subject forget error = %v, want ErrSubjectUnknown", err)
	}
}

func TestConcurrentResolveCreatesOnePairing(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustClient(t, r, "sector-a", "client-1")

	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.Pairing, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pairing, err := r.Resolve("subject-1", "client-1")
			results <- pairing
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent resolve error = %v, want nil", err)
		}
	}
	var pseudonym string
	for pairing := range results {
		if pairing.Pseudonym == "" {
			t.Fatal("concurrent resolve returned an empty pseudonym")
		}
		if pseudonym == "" {
			pseudonym = pairing.Pseudonym
		}
		if pairing.Pseudonym != pseudonym {
			t.Fatalf("pseudonyms diverged: %q vs %q", pairing.Pseudonym, pseudonym)
		}
	}
	if stats := r.Stats(); stats.ActivePairings != 1 || stats.Tombstones != 0 {
		t.Fatalf("stats after concurrent resolve = %+v, want exactly one pairing", stats)
	}
}

func TestSnapshotRestorePreservesRegistry(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustSector(t, r, "sector-b")
	mustClient(t, r, "sector-a", "client-1")
	mustClient(t, r, "sector-b", "client-2")
	first := mustPairing(t, r, "subject-1", "client-1")
	second := mustPairing(t, r, "subject-1", "client-2")
	if _, err := r.RotateSector("sector-a"); err != nil {
		t.Fatalf("RotateSector failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPairwiseRegistry(4)
	restored.SetNow(pairwiseNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if _, ok := restored.Lookup("subject-1", "sector-a"); ok {
		t.Fatalf("restored registry revived the retired pairing %q", first.Pseudonym)
	}
	info, ok := restored.Lookup("subject-1", "sector-b")
	if !ok || info.Pseudonym != second.Pseudonym {
		t.Fatalf("restored active pairing = %+v/%v, want %q", info, ok, second.Pseudonym)
	}
	again, err := restored.Resolve("subject-1", "client-2")
	if err != nil || again.Pseudonym != second.Pseudonym {
		t.Fatalf("resolve after restore = %+v/%v, want %q", again, err, second.Pseudonym)
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustClient(t, r, "sector-a", "client-1")
	first := mustPairing(t, r, "subject-1", "client-1")
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := r.Lookup("subject-1", "sector-a")
	if !ok || info.Pseudonym != first.Pseudonym {
		t.Fatalf("pairing after bad restore = %+v/%v, want %q", info, ok, first.Pseudonym)
	}
	again := mustPairing(t, r, "subject-1", "client-1")
	if again.Pseudonym != first.Pseudonym {
		t.Fatalf("resolve after bad restore = %q, want %q", again.Pseudonym, first.Pseudonym)
	}
}

func TestConfigAndClock(t *testing.T) {
	r := impl.NewPairwiseSubjectRegistry(impl.PairwiseConfig{MaxPairingsPerSubject: 3})
	if r.Config().MaxPairingsPerSubject != 3 {
		t.Fatalf("Config = %+v, want bound 3", r.Config())
	}
	late := pairwiseNow.Add(90 * time.Minute)
	r.SetNow(pairwiseNow)
	mustSector(t, r, "sector-a")
	mustClient(t, r, "sector-a", "client-1")
	first := mustPairing(t, r, "subject-1", "client-1")
	if !first.CreatedAt.Equal(pairwiseNow) {
		t.Fatalf("first created at = %v, want %v", first.CreatedAt, pairwiseNow)
	}
	r.SetNow(late)
	second := mustPairing(t, r, "subject-2", "client-1")
	if !second.CreatedAt.Equal(late) {
		t.Fatalf("second created at = %v, want %v", second.CreatedAt, late)
	}
	if stats := r.Stats(); stats.Sectors != 1 || stats.Clients != 1 || stats.ActivePairings != 2 {
		t.Fatalf("stats = %+v, want one sector, one client and two pairings", stats)
	}
}

func TestSectorStateSurvivesRotationErrors(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustClient(t, r, "sector-a", "client-1")
	mustPairing(t, r, "subject-1", "client-1")
	before := r.Stats()
	if _, err := r.RotateSector("sector-missing"); !errors.Is(err, impl.ErrSectorNotFound) {
		t.Fatalf("unknown rotation error = %v, want ErrSectorNotFound", err)
	}
	if after := r.Stats(); after != before {
		t.Fatalf("stats after failed rotation = %+v, want %+v", after, before)
	}
	generation, err := r.RotateSector("sector-a")
	if err != nil || generation != 2 {
		t.Fatalf("rotation = %d/%v, want generation 2", generation, err)
	}
	mustClient(t, r, "sector-a", "client-2")
	second := mustPairing(t, r, "subject-2", "client-2")
	if second.Generation != 2 {
		t.Fatalf("new pairing generation = %d, want 2", second.Generation)
	}
	stats := r.Stats()
	if stats.Clients != 2 || stats.ActivePairings != 1 || stats.Tombstones != 1 {
		t.Fatalf("stats after rotation = %+v, want two clients, one active and one tombstone", stats)
	}
}

func TestConcurrentRotateAndResolve(t *testing.T) {
	r := newPairwiseRegistry(4)
	mustSector(t, r, "sector-a")
	mustClient(t, r, "sector-a", "client-1")
	oldPairing := mustPairing(t, r, "subject-1", "client-1")

	const workers = 16
	var wg sync.WaitGroup
	pseudonyms := make(chan string, workers)
	errs := make(chan error, workers)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := r.RotateSector("sector-a"); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pairing, err := r.Resolve("subject-1", "client-1")
			if err != nil {
				errs <- err
				return
			}
			pseudonyms <- pairing.Pseudonym
		}()
	}
	wg.Wait()
	close(errs)
	close(pseudonyms)
	for err := range errs {
		t.Fatalf("concurrent rotation or resolve error = %v, want nil", err)
	}
	final, ok := r.Lookup("subject-1", "sector-a")
	if !ok || final.Generation != 2 {
		t.Fatalf("final pairing = %+v/%v, want an active generation 2 pairing", final, ok)
	}
	count := 0
	for pseudonym := range pseudonyms {
		count++
		if pseudonym != oldPairing.Pseudonym && pseudonym != final.Pseudonym {
			t.Fatalf("resolve returned pseudonym %q outside the old and new generations", pseudonym)
		}
	}
	if count != workers {
		t.Fatalf("resolved pairings = %d, want %d", count, workers)
	}
	if stats := r.Stats(); stats.ActivePairings != 1 || stats.Tombstones != 1 {
		t.Fatalf("stats after concurrent rotation = %+v, want one active and one tombstone", stats)
	}
}
