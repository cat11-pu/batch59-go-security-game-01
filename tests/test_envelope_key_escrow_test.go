package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-other-01"
)

var escrowNow = time.Date(2026, 9, 14, 16, 0, 0, 0, time.UTC)

func newEscrow(maxVersions, maxEnvelopes int) *impl.EnvelopeKeyEscrow {
	e := impl.NewEnvelopeKeyEscrow(impl.EscrowConfig{MaxVersions: maxVersions, MaxEnvelopes: maxEnvelopes})
	e.SetNow(escrowNow)
	return e
}

func mustTenant(t *testing.T, e *impl.EnvelopeKeyEscrow, tenantID string) {
	t.Helper()
	if err := e.RegisterTenant(tenantID); err != nil {
		t.Fatalf("RegisterTenant(%q) failed: %v", tenantID, err)
	}
}

func mustEnvelope(t *testing.T, e *impl.EnvelopeKeyEscrow, req impl.EnvelopeRequest) impl.Envelope {
	t.Helper()
	envelope, err := e.CreateEnvelope(req)
	if err != nil {
		t.Fatalf("CreateEnvelope(%+v) failed: %v", req, err)
	}
	return envelope
}

func TestRegisterTenantValidatesAndCreatesFirstVersion(t *testing.T) {
	e := newEscrow(0, 0)
	if err := e.RegisterTenant(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	mustTenant(t, e, "tenant-a")
	if err := e.RegisterTenant("tenant-a"); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate tenant error = %v, want ErrTenantExists", err)
	}
	versions, err := e.Versions("tenant-a")
	if err != nil || len(versions) != 1 {
		t.Fatalf("Versions = %+v/%v, want one version", versions, err)
	}
	if versions[0].Version != 1 || versions[0].State != impl.KekActive {
		t.Fatalf("first version = %+v, want active version 1", versions[0])
	}
	if !versions[0].CreatedAt.Equal(escrowNow) {
		t.Fatalf("first version created at = %v, want %v", versions[0].CreatedAt, escrowNow)
	}
	if _, err := e.Versions("tenant-missing"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant versions error = %v, want ErrTenantNotFound", err)
	}
	stats := e.Stats()
	if stats.Tenants != 1 || stats.Versions != 1 || stats.ActiveVersions != 1 || stats.Envelopes != 0 {
		t.Fatalf("stats = %+v, want one tenant with one active version", stats)
	}
}

func TestRotateCreatesNewActiveVersion(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	second, err := e.Rotate("tenant-a")
	if err != nil || second.Version != 2 || second.State != impl.KekActive {
		t.Fatalf("first Rotate = %+v/%v, want active version 2", second, err)
	}
	versions, err := e.Versions("tenant-a")
	if err != nil || len(versions) != 2 {
		t.Fatalf("Versions = %+v/%v, want two versions", versions, err)
	}
	if versions[0].Version != 1 || versions[0].State != impl.KekDecryptOnly {
		t.Fatalf("first version = %+v, want decrypt-only version 1", versions[0])
	}
	if versions[1].Version != 2 || versions[1].State != impl.KekActive {
		t.Fatalf("second version = %+v, want active version 2", versions[1])
	}
	third, err := e.Rotate("tenant-a")
	if err != nil || third.Version != 3 {
		t.Fatalf("second Rotate = %+v/%v, want version 3", third, err)
	}
	if stats := e.Stats(); stats.Versions != 3 || stats.ActiveVersions != 1 {
		t.Fatalf("stats = %+v, want three versions with one active", stats)
	}
}

func TestRotateEnforcesVersionBudget(t *testing.T) {
	e := newEscrow(2, 0)
	mustTenant(t, e, "tenant-a")
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("first Rotate failed: %v", err)
	}
	if _, err := e.Rotate("tenant-a"); !errors.Is(err, impl.ErrVersionBudget) {
		t.Fatalf("second Rotate error = %v, want ErrVersionBudget", err)
	}
	versions, err := e.Versions("tenant-a")
	if err != nil || len(versions) != 2 || versions[1].State != impl.KekActive {
		t.Fatalf("Versions after budget rejection = %+v/%v, want version 2 active", versions, err)
	}
	if _, err := e.Rotate("tenant-missing"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant rotate error = %v, want ErrTenantNotFound", err)
	}
}

func TestCreateEnvelopeValidates(t *testing.T) {
	e := newEscrow(0, 1)
	if _, err := e.CreateEnvelope(impl.EnvelopeRequest{TenantID: "tenant-missing", RequestID: "req", DekDigest: "dek"}); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant error = %v, want ErrTenantNotFound", err)
	}
	mustTenant(t, e, "tenant-a")
	if _, err := e.CreateEnvelope(impl.EnvelopeRequest{TenantID: " ", RequestID: "req", DekDigest: "dek"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.CreateEnvelope(impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: " ", DekDigest: "dek"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.CreateEnvelope(impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req", DekDigest: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank data key error = %v, want ErrInvalidRequest", err)
	}
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	if first.EnvelopeID == "" || first.TenantID != "tenant-a" || first.KekVersion != 1 {
		t.Fatalf("first envelope = %+v, want tenant-a under version 1", first)
	}
	if first.WrappedBlob == "" || first.Destroyed || first.RewrapCount != 0 {
		t.Fatalf("first envelope state = %+v, want a live fresh envelope", first)
	}
	if !first.CreatedAt.Equal(escrowNow) {
		t.Fatalf("created at = %v, want %v", first.CreatedAt, escrowNow)
	}
	if _, err := e.CreateEnvelope(impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-2", DekDigest: "dek-b"}); !errors.Is(err, impl.ErrEnvelopeBudget) {
		t.Fatalf("envelope budget error = %v, want ErrEnvelopeBudget", err)
	}
	if stats := e.Stats(); stats.Envelopes != 1 || stats.LiveEnvelopes != 1 {
		t.Fatalf("stats = %+v, want one live envelope", stats)
	}
}

func TestCreateEnvelopeIdempotentByRequest(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	req := impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"}
	first := mustEnvelope(t, e, req)
	again := mustEnvelope(t, e, req)
	if again.EnvelopeID != first.EnvelopeID {
		t.Fatalf("replayed request returned %q, want %q", again.EnvelopeID, first.EnvelopeID)
	}
	if stats := e.Stats(); stats.Envelopes != 1 {
		t.Fatalf("envelopes after replay = %d, want 1", stats.Envelopes)
	}
	conflict := req
	conflict.DekDigest = "dek-b"
	if _, err := e.CreateEnvelope(conflict); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting replay error = %v, want ErrRequestConflict", err)
	}
	if stats := e.Stats(); stats.Envelopes != 1 {
		t.Fatalf("envelopes after conflict = %d, want 1", stats.Envelopes)
	}
	second := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-2", DekDigest: "dek-a"})
	if second.EnvelopeID == first.EnvelopeID {
		t.Fatal("a new request reused the previous envelope identifier")
	}
	if stats := e.Stats(); stats.Envelopes != 2 {
		t.Fatalf("envelopes = %d, want 2", stats.Envelopes)
	}
}

func TestCreateEnvelopeUsesActiveVersion(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	rotated, err := e.Rotate("tenant-a")
	if err != nil || rotated.Version != 2 {
		t.Fatalf("Rotate = %+v/%v, want version 2", rotated, err)
	}
	second := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-2", DekDigest: "dek-b"})
	if second.KekVersion != 2 {
		t.Fatalf("second envelope version = %d, want 2", second.KekVersion)
	}
	secret, err := e.Unwrap(second.EnvelopeID)
	if err != nil || secret.KekVersion != 2 {
		t.Fatalf("Unwrap second = %+v/%v, want version 2", secret, err)
	}
	info, ok := e.EnvelopeInfo(first.EnvelopeID)
	if !ok || info.KekVersion != 1 {
		t.Fatalf("first envelope after rotation = %+v/%v, want version 1", info, ok)
	}
}

func TestUnwrapAcrossVersionStates(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	secret, err := e.Unwrap(first.EnvelopeID)
	if err != nil {
		t.Fatalf("Unwrap failed: %v", err)
	}
	if secret.DekDigest != "dek-a" || secret.KekVersion != 1 || secret.WrappedBlob != first.WrappedBlob {
		t.Fatalf("secret = %+v, want the version 1 material", secret)
	}
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	secret, err = e.Unwrap(first.EnvelopeID)
	if err != nil || secret.KekVersion != 1 {
		t.Fatalf("unwrap after rotation = %+v/%v, want the decrypt-only version 1", secret, err)
	}
	second := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-2", DekDigest: "dek-b"})
	if _, err := e.Unwrap(second.EnvelopeID); err != nil {
		t.Fatalf("unwrap of the active version failed: %v", err)
	}
	if _, err := e.Unwrap("envelope-missing"); !errors.Is(err, impl.ErrEnvelopeNotFound) {
		t.Fatalf("unknown envelope error = %v, want ErrEnvelopeNotFound", err)
	}
}

func TestRewrapMovesEnvelopeToActiveVersion(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	rewrapped, err := e.Rewrap(first.EnvelopeID)
	if err != nil {
		t.Fatalf("Rewrap failed: %v", err)
	}
	if rewrapped.KekVersion != 2 || rewrapped.RewrapCount != 1 || rewrapped.WrappedBlob == first.WrappedBlob {
		t.Fatalf("rewrapped envelope = %+v, want version 2 with fresh material", rewrapped)
	}
	again, err := e.Rewrap(first.EnvelopeID)
	if err != nil || again.KekVersion != 2 || again.RewrapCount != 1 {
		t.Fatalf("second Rewrap = %+v/%v, want an idempotent result", again, err)
	}
	if stats := e.Stats(); stats.Rewraps != 1 {
		t.Fatalf("rewrap transitions = %d, want 1", stats.Rewraps)
	}
	secret, err := e.Unwrap(first.EnvelopeID)
	if err != nil || secret.KekVersion != 2 {
		t.Fatalf("unwrap after rewrap = %+v/%v, want version 2", secret, err)
	}
}

func TestRewrapRejectsDestroyedEnvelope(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	destroyed, err := e.DestroyVersion("tenant-a", 1)
	if err != nil || destroyed != 1 {
		t.Fatalf("DestroyVersion = %d/%v, want one destroyed envelope", destroyed, err)
	}
	if _, err := e.Rewrap(first.EnvelopeID); !errors.Is(err, impl.ErrEnvelopeDestroyed) {
		t.Fatalf("rewrap destroyed envelope error = %v, want ErrEnvelopeDestroyed", err)
	}
	if _, err := e.Unwrap(first.EnvelopeID); !errors.Is(err, impl.ErrEnvelopeDestroyed) {
		t.Fatalf("unwrap destroyed envelope error = %v, want ErrEnvelopeDestroyed", err)
	}
	info, ok := e.EnvelopeInfo(first.EnvelopeID)
	if !ok || !info.Destroyed {
		t.Fatalf("destroyed envelope = %+v/%v, want destroyed", info, ok)
	}
}

func TestDestroyVersionCascadesAndIsPermanent(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-2", DekDigest: "dek-b"})
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	destroyed, err := e.DestroyVersion("tenant-a", 1)
	if err != nil || destroyed != 2 {
		t.Fatalf("DestroyVersion = %d/%v, want two destroyed envelopes", destroyed, err)
	}
	stats := e.Stats()
	if stats.DestroyedEnvelopes != 2 || stats.LiveEnvelopes != 0 {
		t.Fatalf("stats after destroy = %+v, want two destroyed and no live envelope", stats)
	}
	versions, err := e.Versions("tenant-a")
	if err != nil || len(versions) != 2 || versions[0].State != impl.KekDestroyed {
		t.Fatalf("versions after destroy = %+v/%v, want version 1 destroyed", versions, err)
	}
	if _, err := e.DestroyVersion("tenant-a", 1); !errors.Is(err, impl.ErrVersionDestroyed) {
		t.Fatalf("second destroy error = %v, want ErrVersionDestroyed", err)
	}
	fresh := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-3", DekDigest: "dek-c"})
	if fresh.KekVersion != 2 {
		t.Fatalf("new envelope version = %d, want the active version 2", fresh.KekVersion)
	}
}

func TestDestroyVersionRejectsActiveAndUnknown(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	if _, err := e.DestroyVersion("tenant-a", 1); !errors.Is(err, impl.ErrVersionActive) {
		t.Fatalf("destroy active version error = %v, want ErrVersionActive", err)
	}
	if _, err := e.DestroyVersion("tenant-a", 99); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("destroy unknown version error = %v, want ErrVersionNotFound", err)
	}
	if _, err := e.DestroyVersion("tenant-missing", 1); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("destroy for unknown tenant error = %v, want ErrTenantNotFound", err)
	}
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if destroyed, err := e.DestroyVersion("tenant-a", 1); err != nil || destroyed != 0 {
		t.Fatalf("destroy of an unused version = %d/%v, want zero destroyed envelopes", destroyed, err)
	}
	if _, err := e.DestroyVersion("tenant-a", 1); !errors.Is(err, impl.ErrVersionDestroyed) {
		t.Fatalf("second destroy of the same version error = %v, want ErrVersionDestroyed", err)
	}
}

func TestEnvelopeBudgetAndInfoCopy(t *testing.T) {
	e := newEscrow(0, 2)
	mustTenant(t, e, "tenant-a")
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-2", DekDigest: "dek-b"})
	if _, err := e.CreateEnvelope(impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-3", DekDigest: "dek-c"}); !errors.Is(err, impl.ErrEnvelopeBudget) {
		t.Fatalf("third envelope error = %v, want ErrEnvelopeBudget", err)
	}
	info, ok := e.EnvelopeInfo(first.EnvelopeID)
	if !ok {
		t.Fatal("EnvelopeInfo missed the envelope")
	}
	info.DekDigest = "tampered"
	info.WrappedBlob = "tampered"
	again, ok := e.EnvelopeInfo(first.EnvelopeID)
	if !ok || again.DekDigest != "dek-a" || again.WrappedBlob != first.WrappedBlob {
		t.Fatalf("EnvelopeInfo copy = %+v/%v, want the original material", again, ok)
	}
	if _, ok := e.EnvelopeInfo("envelope-missing"); ok {
		t.Fatal("EnvelopeInfo found an unknown envelope")
	}
	if stats := e.Stats(); stats.Envelopes != 2 || stats.LiveEnvelopes != 2 {
		t.Fatalf("stats = %+v, want two live envelopes", stats)
	}
}

func TestConcurrentRewrapSingleTransition(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.Rewrap(first.EnvelopeID)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent rewrap error = %v, want nil", err)
		}
	}
	if stats := e.Stats(); stats.Rewraps != 1 {
		t.Fatalf("rewrap transitions = %d, want exactly 1", stats.Rewraps)
	}
	info, ok := e.EnvelopeInfo(first.EnvelopeID)
	if !ok || info.KekVersion != 2 || info.RewrapCount != 1 {
		t.Fatalf("envelope after concurrent rewrap = %+v/%v, want one transition to version 2", info, ok)
	}
}

func TestConcurrentCreateDuringRotate(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	const workers = 16
	var wg sync.WaitGroup
	envelopes := make(chan impl.Envelope, workers)
	errs := make(chan error, workers)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := e.Rotate("tenant-a"); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			envelope, err := e.CreateEnvelope(impl.EnvelopeRequest{
				TenantID:  "tenant-a",
				RequestID: "req-" + string(rune('a'+index)),
				DekDigest: "dek-" + string(rune('a'+index)),
			})
			if err != nil {
				errs <- err
				return
			}
			envelopes <- envelope
		}(i)
	}
	wg.Wait()
	close(errs)
	close(envelopes)
	for err := range errs {
		t.Fatalf("concurrent create or rotate error = %v, want nil", err)
	}
	count := 0
	for envelope := range envelopes {
		count++
		if envelope.KekVersion != 1 && envelope.KekVersion != 2 {
			t.Fatalf("envelope version = %d, want 1 or 2", envelope.KekVersion)
		}
		if _, err := e.Unwrap(envelope.EnvelopeID); err != nil {
			t.Fatalf("unwrap after concurrent creation failed: %v", err)
		}
	}
	if count != workers {
		t.Fatalf("envelopes = %d, want %d", count, workers)
	}
	if stats := e.Stats(); stats.LiveEnvelopes != workers || stats.ActiveVersions != 1 {
		t.Fatalf("stats after concurrent creation = %+v, want %d live envelopes and one active version", stats, workers)
	}
	third, err := e.Rotate("tenant-a")
	if err != nil || third.Version != 3 {
		t.Fatalf("rotation after concurrency = %+v/%v, want version 3", third, err)
	}
}

func TestSnapshotRestoreAndIdempotentReplay(t *testing.T) {
	e := newEscrow(0, 0)
	mustTenant(t, e, "tenant-a")
	first := mustEnvelope(t, e, impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-1", DekDigest: "dek-a"})
	req2 := impl.EnvelopeRequest{TenantID: "tenant-a", RequestID: "req-2", DekDigest: "dek-b"}
	second := mustEnvelope(t, e, req2)
	if _, err := e.Rotate("tenant-a"); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if _, err := e.DestroyVersion("tenant-a", 1); err != nil {
		t.Fatalf("DestroyVersion failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEscrow(0, 0)
	restored.SetNow(escrowNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != e.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), e.Stats())
	}
	info, ok := restored.EnvelopeInfo(first.EnvelopeID)
	if !ok || !info.Destroyed {
		t.Fatalf("restored destroyed envelope = %+v/%v, want destroyed", info, ok)
	}
	if _, err := restored.Unwrap(first.EnvelopeID); !errors.Is(err, impl.ErrEnvelopeDestroyed) {
		t.Fatalf("restored destroyed unwrap error = %v, want ErrEnvelopeDestroyed", err)
	}
	replayed := mustEnvelope(t, restored, req2)
	if replayed.EnvelopeID != second.EnvelopeID {
		t.Fatalf("idempotent replay after restore = %q, want %q", replayed.EnvelopeID, second.EnvelopeID)
	}
	if stats := restored.Stats(); stats.Envelopes != 2 {
		t.Fatalf("envelopes after replay = %d, want 2", stats.Envelopes)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.EnvelopeInfo(second.EnvelopeID); !ok {
		t.Fatal("envelope lost after bad restore")
	}
}
