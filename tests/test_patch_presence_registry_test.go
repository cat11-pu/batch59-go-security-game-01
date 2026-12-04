package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-vuln-09"
)

func newPresenceRegistry() *impl.PatchPresenceRegistry {
	return impl.NewPatchPresenceRegistry(impl.PresenceConfig{MaxPatches: 8, MaxArtifactsPerHost: 8})
}

func patchEntry(id string, fixed, affected []string) impl.PatchEntry {
	return impl.PatchEntry{
		PatchID:              id,
		FixedFingerprints:    fixed,
		AffectedFingerprints: affected,
		FixVersion:           "2.4.1",
	}
}

func buildArtifact(name, digest, label string) impl.Artifact {
	return impl.Artifact{Name: name, Digest: digest, VersionLabel: label}
}

func TestConfigAndPatchValidation(t *testing.T) {
	bad := impl.NewPatchPresenceRegistry(impl.PresenceConfig{MaxPatches: 0, MaxArtifactsPerHost: 4})
	if _, err := bad.Publish(patchEntry("p1", []string{"deadbeef01"}, nil), 0); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("bad config error = %v, want ErrBadConfig", err)
	}
	r := newPresenceRegistry()
	cases := []impl.PatchEntry{
		patchEntry("", []string{"deadbeef01"}, nil),
		patchEntry("p1", nil, nil),
		patchEntry("p1", []string{"nothex"}, nil),
		patchEntry("p1", []string{"deadbeef01"}, []string{"deadbeef01"}),
	}
	for i, patch := range cases {
		if _, err := r.Publish(patch, 0); !errors.Is(err, impl.ErrBadPatch) {
			t.Fatalf("invalid patch %d error = %v, want ErrBadPatch", i, err)
		}
	}
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, []string{"cafebabe01"}), 0); err != nil {
		t.Fatalf("valid patch after rejections failed: %v", err)
	}
}

func TestPublishRevisionAndInfo(t *testing.T) {
	r := newPresenceRegistry()
	info, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, []string{"cafebabe01"}), 0)
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if info.PatchID != "p1" || info.Sequence != 1 || info.Revoked {
		t.Fatalf("patch info = %+v, want p1 at sequence 1 and not revoked", info)
	}
	if len(info.FixedFingerprints) != 1 || info.FixedFingerprints[0] != "deadbeef01" {
		t.Fatalf("fixed fingerprints = %v, want deadbeef01", info.FixedFingerprints)
	}
	info.FixedFingerprints[0] = "tampered"
	stored, ok := r.PatchInfo("p1")
	if !ok || stored.FixedFingerprints[0] != "deadbeef01" {
		t.Fatalf("stored patch after caller mutation = %+v, %v; want isolated copy", stored, ok)
	}
	if got := r.Revision(); got != 1 {
		t.Fatalf("revision = %d, want 1", got)
	}
	if got := r.Stats().Publishes; got != 1 {
		t.Fatalf("publishes = %d, want 1", got)
	}
}

func TestPublishDuplicateStaleAndBudget(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, nil), 0); err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef02"}, nil), 1); !errors.Is(err, impl.ErrPatchExists) {
		t.Fatalf("duplicate patch error = %v, want ErrPatchExists", err)
	}
	if _, err := r.Publish(patchEntry("p2", []string{"deadbeef02"}, nil), 0); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("stale publish error = %v, want ErrRevisionStale", err)
	}
	small := impl.NewPatchPresenceRegistry(impl.PresenceConfig{MaxPatches: 1, MaxArtifactsPerHost: 4})
	if _, err := small.Publish(patchEntry("one", []string{"deadbeef01"}, nil), 0); err != nil {
		t.Fatalf("first small Publish failed: %v", err)
	}
	if _, err := small.Publish(patchEntry("two", []string{"deadbeef02"}, nil), 1); !errors.Is(err, impl.ErrPatchBudget) {
		t.Fatalf("patch budget error = %v, want ErrPatchBudget", err)
	}
}

func TestRevokePatch(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Revoke("missing", 0); !errors.Is(err, impl.ErrPatchNotFound) {
		t.Fatalf("revoke missing error = %v, want ErrPatchNotFound", err)
	}
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, nil), 0); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	info, err := r.Revoke("p1", 1)
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if !info.Revoked || info.Sequence != 2 {
		t.Fatalf("revoked patch = %+v, want revoked at sequence 2", info)
	}
	if got := r.Revision(); got != 2 {
		t.Fatalf("revision after revoke = %d, want 2", got)
	}
	if _, err := r.Revoke("p1", 2); !errors.Is(err, impl.ErrPatchRevoked) {
		t.Fatalf("second revoke error = %v, want ErrPatchRevoked", err)
	}
	if _, err := r.Publish(patchEntry("p2", []string{"deadbeef02"}, nil), 2); err != nil {
		t.Fatalf("Publish(p2) failed: %v", err)
	}
	if _, err := r.Revoke("p2", 1); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("stale revoke error = %v, want ErrRevisionStale", err)
	}
}

func TestRegisterArtifactAndHosts(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.RegisterArtifact("", buildArtifact("app", "deadbeef01", "1.0")); !errors.Is(err, impl.ErrBadArtifact) {
		t.Fatalf("empty host error = %v, want ErrBadArtifact", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("", "deadbeef01", "1.0")); !errors.Is(err, impl.ErrBadArtifact) {
		t.Fatalf("empty name error = %v, want ErrBadArtifact", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "zzzzzzzz", "1.0")); !errors.Is(err, impl.ErrBadArtifact) {
		t.Fatalf("invalid digest error = %v, want ErrBadArtifact", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("beta", "deadbeef02", "2.0")); err != nil {
		t.Fatalf("RegisterArtifact(beta) failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("alpha", "deadbeef01", "1.0")); err != nil {
		t.Fatalf("RegisterArtifact(alpha) failed: %v", err)
	}
	arts, ok := r.HostArtifacts("h1")
	if !ok || len(arts) != 2 {
		t.Fatalf("host artifacts = %+v, %v; want two artifacts", arts, ok)
	}
	if arts[0].Name != "alpha" || arts[1].Name != "beta" {
		t.Fatalf("artifact order = %s,%s; want alpha,beta", arts[0].Name, arts[1].Name)
	}
	if _, ok := r.HostArtifacts("missing"); ok {
		t.Fatal("HostArtifacts(missing) reported a host")
	}
}

func TestArtifactBudgetAndReplace(t *testing.T) {
	r := impl.NewPatchPresenceRegistry(impl.PresenceConfig{MaxPatches: 4, MaxArtifactsPerHost: 1})
	if _, err := r.RegisterArtifact("h1", buildArtifact("alpha", "deadbeef01", "1.0")); err != nil {
		t.Fatalf("RegisterArtifact(alpha) failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("beta", "deadbeef02", "2.0")); !errors.Is(err, impl.ErrArtifactBudget) {
		t.Fatalf("artifact budget error = %v, want ErrArtifactBudget", err)
	}
	replaced, err := r.RegisterArtifact("h1", buildArtifact("alpha", "deadbeef03", "1.1"))
	if err != nil {
		t.Fatalf("replace artifact failed: %v", err)
	}
	if replaced.Digest != "deadbeef03" || replaced.VersionLabel != "1.1" {
		t.Fatalf("replaced artifact = %+v, want the new digest and label", replaced)
	}
	arts, _ := r.HostArtifacts("h1")
	if len(arts) != 1 || arts[0].Digest != "deadbeef03" {
		t.Fatalf("host artifacts after replace = %+v, want one replaced artifact", arts)
	}
	if err := r.RemoveArtifact("h1", "missing"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("remove missing artifact error = %v, want ErrArtifactNotFound", err)
	}
	if err := r.RemoveArtifact("h1", "alpha"); err != nil {
		t.Fatalf("RemoveArtifact failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("beta", "deadbeef02", "2.0")); err != nil {
		t.Fatalf("RegisterArtifact(beta) after removal failed: %v", err)
	}
}

func TestEvaluateFixedByFingerprint(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, []string{"cafebabe01"}), 0); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "deadbeef01", "2.4.1")); err != nil {
		t.Fatalf("RegisterArtifact failed: %v", err)
	}
	verdict, err := r.Evaluate("h1", "app")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.State != impl.StateFixed || verdict.Reason != impl.ReasonFixedByPatch || verdict.PatchID != "p1" {
		t.Fatalf("verdict = %+v, want fixed by p1", verdict)
	}
	if verdict.CatalogRevision != 1 || verdict.Cached {
		t.Fatalf("verdict revision/cache = %d/%v, want 1/false", verdict.CatalogRevision, verdict.Cached)
	}
	cached, err := r.Evaluate("h1", "app")
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	if !cached.Cached {
		t.Fatalf("second verdict = %+v, want a cached result", cached)
	}
	if got := r.Stats().CacheHits; got != 1 {
		t.Fatalf("cache hits = %d, want 1", got)
	}
}

func TestEvaluateKnownVulnerable(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, []string{"cafebabe01"}), 0); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "cafebabe01", "2.3.0")); err != nil {
		t.Fatalf("RegisterArtifact failed: %v", err)
	}
	verdict, err := r.Evaluate("h1", "app")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.State != impl.StateVulnerable || verdict.Reason != impl.ReasonKnownVulnerable || verdict.PatchID != "p1" {
		t.Fatalf("verdict = %+v, want vulnerable by known affected fingerprint", verdict)
	}
}

func TestEvaluateUnknown(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, []string{"cafebabe01"}), 0); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "01234567", "9.9.9")); err != nil {
		t.Fatalf("RegisterArtifact failed: %v", err)
	}
	verdict, err := r.Evaluate("h1", "app")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.State != impl.StateUnknown || verdict.Reason != impl.ReasonNoMatch || verdict.PatchID != "" {
		t.Fatalf("verdict = %+v, want unknown with no patch", verdict)
	}
	if got := r.Stats().Unknown; got != 1 {
		t.Fatalf("unknown count = %d, want 1", got)
	}
}

func TestEvaluateLatestActivePatchWins(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, nil), 0); err != nil {
		t.Fatalf("Publish(p1) failed: %v", err)
	}
	if _, err := r.Publish(patchEntry("p2", []string{"deadbeef01"}, nil), 1); err != nil {
		t.Fatalf("Publish(p2) failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "deadbeef01", "2.4.1")); err != nil {
		t.Fatalf("RegisterArtifact failed: %v", err)
	}
	verdict, err := r.Evaluate("h1", "app")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.PatchID != "p2" || verdict.CatalogRevision != 2 {
		t.Fatalf("verdict = %+v, want the later patch p2 at revision 2", verdict)
	}
}

func TestConcurrentPublishSingleWinner(t *testing.T) {
	r := newPresenceRegistry()
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	stale := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := r.Publish(patchEntry("p"+fmt.Sprintf("%02d", idx), []string{"deadbeef01"}, nil), 0)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else if errors.Is(err, impl.ErrRevisionStale) {
				stale++
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 || stale != workers-1 {
		t.Fatalf("concurrent publish = %d wins / %d stale, want 1 / %d", wins, stale, workers-1)
	}
	if got := r.Revision(); got != 1 {
		t.Fatalf("revision = %d, want 1", got)
	}
}

func TestConcurrentRegisterArtifactSameName(t *testing.T) {
	r := newPresenceRegistry()
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			digest := fmt.Sprintf("%08x", idx+1)
			_, err := r.RegisterArtifact("h1", buildArtifact("app", digest, "same-name"))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent RegisterArtifact failed: %v", err)
		}
	}
	arts, ok := r.HostArtifacts("h1")
	if !ok || len(arts) != 1 {
		t.Fatalf("host artifacts = %+v, %v; want one artifact", arts, ok)
	}
	if arts[0].Name != "app" || arts[0].VersionLabel != "same-name" {
		t.Fatalf("stored artifact = %+v, want app with the last label", arts[0])
	}
}

func TestSnapshotRestore(t *testing.T) {
	r := impl.NewPatchPresenceRegistry(impl.PresenceConfig{MaxPatches: 5, MaxArtifactsPerHost: 3})
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, []string{"cafebabe01"}), 0); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "deadbeef01", "2.4.1")); err != nil {
		t.Fatalf("RegisterArtifact failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPatchPresenceRegistry(impl.PresenceConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != (impl.PresenceConfig{MaxPatches: 5, MaxArtifactsPerHost: 3}) {
		t.Fatalf("restored config = %+v, want original config", got)
	}
	if got := restored.Revision(); got != 1 {
		t.Fatalf("restored revision = %d, want 1", got)
	}
	if _, ok := restored.PatchInfo("p1"); !ok {
		t.Fatal("restored patch is missing")
	}
	verdict, err := restored.Evaluate("h1", "app")
	if err != nil {
		t.Fatalf("Evaluate after restore failed: %v", err)
	}
	if verdict.State != impl.StateFixed || verdict.PatchID != "p1" {
		t.Fatalf("restored verdict = %+v, want fixed by p1", verdict)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.PatchInfo("p1"); !ok {
		t.Fatal("failed restore cleared the catalog")
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
}

func TestStatsAccumulate(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Publish(patchEntry("p1", []string{"deadbeef01"}, nil), 0); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "deadbeef01", "2.4.1")); err != nil {
		t.Fatalf("RegisterArtifact failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := r.Evaluate("h1", "app"); err != nil {
			t.Fatalf("Evaluate %d failed: %v", i, err)
		}
	}
	stats := r.Stats()
	if stats.Publishes != 1 || stats.Evaluations != 2 || stats.CacheHits != 1 || stats.Fixed != 2 {
		t.Fatalf("stats = %+v, want 1 publish, 2 evaluations, 1 cache hit, 2 fixed", stats)
	}
}

func TestEvaluateRequiresKnownHostAndArtifact(t *testing.T) {
	r := newPresenceRegistry()
	if _, err := r.Evaluate("h1", "app"); !errors.Is(err, impl.ErrUnknownHost) {
		t.Fatalf("unknown host error = %v, want ErrUnknownHost", err)
	}
	if _, err := r.RegisterArtifact("h1", buildArtifact("app", "deadbeef01", "1.0")); err != nil {
		t.Fatalf("RegisterArtifact failed: %v", err)
	}
	if _, err := r.Evaluate("h1", "missing"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("unknown artifact error = %v, want ErrArtifactNotFound", err)
	}
	if err := r.RemoveArtifact("missing-host", "app"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("remove unknown host error = %v, want ErrArtifactNotFound", err)
	}
}
