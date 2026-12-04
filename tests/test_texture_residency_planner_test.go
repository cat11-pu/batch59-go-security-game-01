package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-render-10"
)

func plannerConfig() impl.ResidencyConfig {
	return impl.ResidencyConfig{
		MaxResidentBytes:       10000,
		MaxUploadsPerFrame:     8,
		MaxUploadBytesPerFrame: 10000,
		HysteresisFrames:       2,
	}
}

func newPlanner(t *testing.T, cfg impl.ResidencyConfig) *impl.TextureResidencyPlanner {
	t.Helper()
	p, err := impl.NewTextureResidencyPlanner(cfg)
	if err != nil {
		t.Fatalf("NewTextureResidencyPlanner failed: %v", err)
	}
	return p
}

func mustRegister(t *testing.T, p *impl.TextureResidencyPlanner, d impl.TextureDesc) {
	t.Helper()
	if err := p.Register(d); err != nil {
		t.Fatalf("Register(%q) failed: %v", d.ID, err)
	}
}

func mustBeginFrame(t *testing.T, p *impl.TextureResidencyPlanner, frame int) {
	t.Helper()
	if err := p.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func mustRequest(t *testing.T, p *impl.TextureResidencyPlanner, req impl.StreamRequest) {
	t.Helper()
	if err := p.Request(req); err != nil {
		t.Fatalf("Request(%+v) failed: %v", req, err)
	}
}

func mustResolve(t *testing.T, p *impl.TextureResidencyPlanner) impl.FramePlan {
	t.Helper()
	plan, err := p.Resolve()
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	return plan
}

func TestRegisterRejectsInvalidTexture(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	cases := []impl.TextureDesc{
		{ID: "", MipSizes: []int{10}, StartMip: 0},
		{ID: "a", MipSizes: nil, StartMip: 0},
		{ID: "b", MipSizes: []int{10, 0}, StartMip: 0},
		{ID: "c", MipSizes: []int{10}, StartMip: 1},
		{ID: "d", MipSizes: []int{10}, StartMip: 0, Priority: -1},
	}
	for i, d := range cases {
		if err := p.Register(d); !errors.Is(err, impl.ErrInvalidTexture) {
			t.Fatalf("case %d: Register error = %v, want ErrInvalidTexture", i, err)
		}
	}
	if got := p.Registered(); len(got) != 0 {
		t.Fatalf("registered after invalid descriptors = %v, want empty", got)
	}
}

func TestRegisterRejectsDuplicateAndResidentBudget(t *testing.T) {
	cfg := plannerConfig()
	cfg.MaxResidentBytes = 25
	p := newPlanner(t, cfg)
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{10}, StartMip: 0})
	if err := p.Register(impl.TextureDesc{ID: "a", MipSizes: []int{10}, StartMip: 0}); !errors.Is(err, impl.ErrDuplicateTexture) {
		t.Fatalf("duplicate error = %v, want ErrDuplicateTexture", err)
	}
	if err := p.Register(impl.TextureDesc{ID: "b", MipSizes: []int{30}, StartMip: 0}); !errors.Is(err, impl.ErrResidentBudget) {
		t.Fatalf("resident budget error = %v, want ErrResidentBudget", err)
	}
	registered := p.Registered()
	if len(registered) != 1 || registered[0] != "a" {
		t.Fatalf("registered = %v, want [a]", registered)
	}
}

func TestBeginFrameOrder(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustBeginFrame(t, p, 2)
	mustBeginFrame(t, p, 2)
	if err := p.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backwards frame error = %v, want ErrFrameOrder", err)
	}
	if got := p.Frame(); got != 2 {
		t.Fatalf("frame = %d, want 2", got)
	}
}

func TestRequestRejectsUnknownAndBadMip(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25, 10}, StartMip: 3})
	mustBeginFrame(t, p, 1)
	if err := p.Request(impl.StreamRequest{TextureID: "missing", Mip: 0}); !errors.Is(err, impl.ErrUnknownTexture) {
		t.Fatalf("unknown texture error = %v, want ErrUnknownTexture", err)
	}
	if err := p.Request(impl.StreamRequest{TextureID: "a", Mip: 4}); !errors.Is(err, impl.ErrInvalidMip) {
		t.Fatalf("bad mip error = %v, want ErrInvalidMip", err)
	}
}

func TestFinestRequestWins(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25, 10}, StartMip: 3})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 2})
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 0})
	plan := mustResolve(t, p)
	if len(plan.Uploads) != 1 {
		t.Fatalf("uploads = %+v, want one merged upload", plan.Uploads)
	}
	upload := plan.Uploads[0]
	if upload.TextureID != "a" || upload.FromMip != 3 || upload.ToMip != 0 || upload.Levels != 3 || upload.Bytes != 175 {
		t.Fatalf("merged upload = %+v, want a 3->0 levels 3 bytes 175", upload)
	}
	if got, ok := p.ResidentMip("a"); !ok || got != 0 {
		t.Fatalf("resident mip = %d, %v; want 0 true", got, ok)
	}
}

func TestPromotionUploadsLevels(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25, 10}, StartMip: 3})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 1})
	plan := mustResolve(t, p)
	if len(plan.Uploads) != 1 {
		t.Fatalf("uploads = %+v, want one upload", plan.Uploads)
	}
	upload := plan.Uploads[0]
	if upload.FromMip != 3 || upload.ToMip != 1 || upload.Levels != 2 || upload.Bytes != 75 {
		t.Fatalf("upload = %+v, want 3->1 levels 2 bytes 75", upload)
	}
	if plan.ResidentBytes != 50 {
		t.Fatalf("resident bytes = %d, want 50", plan.ResidentBytes)
	}
}

func TestUploadCountBudgetDefers(t *testing.T) {
	cfg := plannerConfig()
	cfg.MaxUploadsPerFrame = 1
	p := newPlanner(t, cfg)
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25, 10}, StartMip: 3})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 0})
	plan := mustResolve(t, p)
	if len(plan.Uploads) != 0 {
		t.Fatalf("uploads = %+v, want none under count budget", plan.Uploads)
	}
	if len(plan.Deferred) != 1 || plan.Deferred[0].TextureID != "a" || plan.Deferred[0].Mip != 0 {
		t.Fatalf("deferred = %+v, want a->0", plan.Deferred)
	}
	if got, _ := p.ResidentMip("a"); got != 3 {
		t.Fatalf("resident mip = %d, want 3", got)
	}
}

func TestUploadByteBudgetDefers(t *testing.T) {
	cfg := plannerConfig()
	cfg.MaxUploadBytesPerFrame = 60
	p := newPlanner(t, cfg)
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25, 10}, StartMip: 3})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 1})
	plan := mustResolve(t, p)
	if len(plan.Uploads) != 0 || len(plan.Deferred) != 1 {
		t.Fatalf("plan = %+v, want deferred without upload", plan)
	}
}

func TestPriorityOrderSelectsUploads(t *testing.T) {
	cfg := plannerConfig()
	cfg.MaxUploadsPerFrame = 1
	p := newPlanner(t, cfg)
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50}, StartMip: 1, Priority: 1})
	mustRegister(t, p, impl.TextureDesc{ID: "b", MipSizes: []int{100, 50}, StartMip: 1, Priority: 10})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 0})
	mustRequest(t, p, impl.StreamRequest{TextureID: "b", Mip: 0})
	plan := mustResolve(t, p)
	if len(plan.Uploads) != 1 || plan.Uploads[0].TextureID != "b" {
		t.Fatalf("uploads = %+v, want only b", plan.Uploads)
	}
	if len(plan.Deferred) != 1 || plan.Deferred[0].TextureID != "a" {
		t.Fatalf("deferred = %+v, want a", plan.Deferred)
	}
}

func TestHysteresisDelaysDowngrade(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25}, StartMip: 0})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 1})
	first := mustResolve(t, p)
	if len(first.Evictions) != 0 {
		t.Fatalf("first frame evictions = %+v, want none", first.Evictions)
	}
	if got, _ := p.ResidentMip("a"); got != 0 {
		t.Fatalf("resident mip after first frame = %d, want 0", got)
	}
	mustBeginFrame(t, p, 2)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 1})
	second := mustResolve(t, p)
	if len(second.Evictions) != 1 {
		t.Fatalf("second frame evictions = %+v, want one", second.Evictions)
	}
	eviction := second.Evictions[0]
	if eviction.TextureID != "a" || eviction.FromMip != 0 || eviction.ToMip != 1 || eviction.Bytes != 75 {
		t.Fatalf("eviction = %+v, want a 0->1 bytes 75", eviction)
	}
	if got, _ := p.ResidentMip("a"); got != 1 {
		t.Fatalf("resident mip after hysteresis = %d, want 1", got)
	}
}

func TestEvictionUsesLowestPriority(t *testing.T) {
	cfg := plannerConfig()
	cfg.MaxResidentBytes = 115
	p := newPlanner(t, cfg)
	mustRegister(t, p, impl.TextureDesc{ID: "b", MipSizes: []int{100, 10}, StartMip: 0, Priority: 1})
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 10}, StartMip: 1, Priority: 5})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 0})
	plan := mustResolve(t, p)
	if len(plan.Uploads) != 1 || plan.Uploads[0].TextureID != "a" {
		t.Fatalf("uploads = %+v, want a", plan.Uploads)
	}
	if len(plan.Evictions) != 1 {
		t.Fatalf("evictions = %+v, want one", plan.Evictions)
	}
	eviction := plan.Evictions[0]
	if eviction.TextureID != "b" || eviction.FromMip != 0 || eviction.ToMip != 1 || eviction.Bytes != 90 {
		t.Fatalf("eviction = %+v, want b 0->1 bytes 90", eviction)
	}
	if plan.ResidentBytes != 110 {
		t.Fatalf("resident bytes = %d, want 110", plan.ResidentBytes)
	}
}

func TestResolveIsIdempotentWithinFrame(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25}, StartMip: 2})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 1})
	first := mustResolve(t, p)
	before := p.ResidentBytes()
	second := mustResolve(t, p)
	if len(first.Uploads) != len(second.Uploads) || first.ResidentBytes != second.ResidentBytes {
		t.Fatalf("second plan = %+v, want same as %+v", second, first)
	}
	if p.ResidentBytes() != before {
		t.Fatalf("resident bytes changed on repeated Resolve: %d -> %d", before, p.ResidentBytes())
	}
}

func TestDeferredRequestCarriesToNextFrame(t *testing.T) {
	cfg := plannerConfig()
	cfg.MaxUploadsPerFrame = 1
	p := newPlanner(t, cfg)
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50}, StartMip: 1, Priority: 10})
	mustRegister(t, p, impl.TextureDesc{ID: "b", MipSizes: []int{100, 50}, StartMip: 1, Priority: 1})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 0})
	mustRequest(t, p, impl.StreamRequest{TextureID: "b", Mip: 0})
	first := mustResolve(t, p)
	if len(first.Deferred) != 1 || first.Deferred[0].TextureID != "b" {
		t.Fatalf("first plan deferred = %+v, want b", first.Deferred)
	}
	mustBeginFrame(t, p, 2)
	second := mustResolve(t, p)
	if len(second.Uploads) != 1 || second.Uploads[0].TextureID != "b" {
		t.Fatalf("second plan uploads = %+v, want carried b", second.Uploads)
	}
}

func TestConcurrentRequestsMergeToFinest(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25, 10}, StartMip: 3})
	mustBeginFrame(t, p, 1)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			errs <- p.Request(impl.StreamRequest{TextureID: "a", Mip: n % 4})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Request error = %v, want nil", err)
		}
	}
	plan := mustResolve(t, p)
	if len(plan.Uploads) != 1 || plan.Uploads[0].ToMip != 0 || plan.Uploads[0].Levels != 3 {
		t.Fatalf("merged plan = %+v, want one upload to mip 0", plan.Uploads)
	}
}

func TestSnapshotRestorePreservesResidency(t *testing.T) {
	p := newPlanner(t, plannerConfig())
	mustRegister(t, p, impl.TextureDesc{ID: "a", MipSizes: []int{100, 50, 25}, StartMip: 2})
	mustBeginFrame(t, p, 1)
	mustRequest(t, p, impl.StreamRequest{TextureID: "a", Mip: 0})
	plan := mustResolve(t, p)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPlanner(t, plannerConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, ok := restored.ResidentMip("a"); !ok || got != 0 {
		t.Fatalf("restored resident mip = %d, %v; want 0 true", got, ok)
	}
	if restored.ResidentBytes() != plan.ResidentBytes {
		t.Fatalf("restored resident bytes = %d, want %d", restored.ResidentBytes(), plan.ResidentBytes)
	}
	if restored.Frame() != 1 {
		t.Fatalf("restored frame = %d, want 1", restored.Frame())
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}
