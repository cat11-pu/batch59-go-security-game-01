package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-sys-07"
)

func newSealGuard() *impl.MemfdSealGuard {
	return impl.NewMemfdSealGuard(impl.SealConfig{
		MaxFiles:         8,
		MaxSize:          1024,
		MaxWriteMappings: 4,
	})
}

func TestCreateAssignsSequentialHandles(t *testing.T) {
	g := newSealGuard()
	h1, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create alpha: %v", err)
	}
	h2, err := g.Create("beta", 64)
	if err != nil {
		t.Fatalf("create beta: %v", err)
	}
	if h1 != 1 || h2 != 2 {
		t.Fatalf("handles = %d,%d, want 1,2", h1, h2)
	}
	seals, err := g.Seals(h1)
	if err != nil {
		t.Fatalf("seals alpha: %v", err)
	}
	if seals != 0 {
		t.Fatalf("fresh seals = %d, want 0", seals)
	}
}

func TestCreateRejectsDuplicateName(t *testing.T) {
	g := newSealGuard()
	if _, err := g.Create("alpha", 32); err != nil {
		t.Fatalf("create alpha: %v", err)
	}
	if _, err := g.Create("alpha", 32); !errors.Is(err, impl.ErrDuplicateName) {
		t.Fatalf("duplicate create err = %v, want ErrDuplicateName", err)
	}
}

func TestCreateRejectsOversize(t *testing.T) {
	g := newSealGuard()
	if _, err := g.Create("big", 2048); !errors.Is(err, impl.ErrSizeLimit) {
		t.Fatalf("oversize create err = %v, want ErrSizeLimit", err)
	}
}

func TestAddSealsThenQuery(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.AddSeals(h, impl.SealShrink|impl.SealGrow); err != nil {
		t.Fatalf("add seals: %v", err)
	}
	seals, err := g.Seals(h)
	if err != nil {
		t.Fatalf("seals: %v", err)
	}
	if seals != impl.SealShrink|impl.SealGrow {
		t.Fatalf("seals = %d, want %d", seals, impl.SealShrink|impl.SealGrow)
	}
}

func TestAddSealsRejectsUnknownBit(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.AddSeals(h, impl.SealSet(1<<20)); !errors.Is(err, impl.ErrInvalidSeal) {
		t.Fatalf("unknown seal err = %v, want ErrInvalidSeal", err)
	}
	seals, err := g.Seals(h)
	if err != nil {
		t.Fatalf("seals: %v", err)
	}
	if seals != 0 {
		t.Fatalf("seals changed to %d after rejected add", seals)
	}
}

func TestAddWriteSealWithMappingRejected(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.AddWriteMapping(h); err != nil {
		t.Fatalf("add mapping: %v", err)
	}
	if err := g.AddSeals(h, impl.SealWrite); !errors.Is(err, impl.ErrWriteMapping) {
		t.Fatalf("write seal err = %v, want ErrWriteMapping", err)
	}
	seals, err := g.Seals(h)
	if err != nil {
		t.Fatalf("seals: %v", err)
	}
	if seals != 0 {
		t.Fatalf("seals = %d, want unchanged 0", seals)
	}
}

func TestCheckWriteDeniedAfterWriteSeal(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.AddSeals(h, impl.SealWrite); err != nil {
		t.Fatalf("add write seal: %v", err)
	}
	if err := g.CheckWrite(h, 0, 16); !errors.Is(err, impl.ErrWriteDenied) {
		t.Fatalf("check write err = %v, want ErrWriteDenied", err)
	}
}

func TestCheckResizeHonorsShrinkAndGrow(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 100)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.AddSeals(h, impl.SealShrink); err != nil {
		t.Fatalf("add shrink seal: %v", err)
	}
	if err := g.CheckResize(h, 50); !errors.Is(err, impl.ErrResizeDenied) {
		t.Fatalf("shrink err = %v, want ErrResizeDenied", err)
	}
	if err := g.CheckResize(h, 150); err != nil {
		t.Fatalf("grow before grow seal: %v", err)
	}
	if err := g.AddSeals(h, impl.SealGrow); err != nil {
		t.Fatalf("add grow seal: %v", err)
	}
	if err := g.CheckResize(h, 200); !errors.Is(err, impl.ErrResizeDenied) {
		t.Fatalf("grow err = %v, want ErrResizeDenied", err)
	}
}

func TestCheckExecDeniedByExecSeal(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.CheckExec(h); err != nil {
		t.Fatalf("exec before seal: %v", err)
	}
	if err := g.AddSeals(h, impl.SealExec); err != nil {
		t.Fatalf("add exec seal: %v", err)
	}
	if err := g.CheckExec(h); !errors.Is(err, impl.ErrExecDenied) {
		t.Fatalf("exec err = %v, want ErrExecDenied", err)
	}
}

func TestWriteMappingAfterWriteSealDenied(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.AddSeals(h, impl.SealWrite); err != nil {
		t.Fatalf("add write seal: %v", err)
	}
	if err := g.AddWriteMapping(h); !errors.Is(err, impl.ErrWriteDenied) {
		t.Fatalf("mapping err = %v, want ErrWriteDenied", err)
	}
}

func TestCloseRetiresHandle(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.Close(h); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := g.Close(h); !errors.Is(err, impl.ErrHandleClosed) {
		t.Fatalf("second close err = %v, want ErrHandleClosed", err)
	}
	if _, err := g.Seals(h); !errors.Is(err, impl.ErrHandleClosed) {
		t.Fatalf("seals after close err = %v, want ErrHandleClosed", err)
	}
}

func TestCheckWriteRangeBounds(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 32)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.CheckWrite(h, 16, 16); err != nil {
		t.Fatalf("in range write: %v", err)
	}
	if err := g.CheckWrite(h, 16, 17); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("overrun err = %v, want ErrOutOfRange", err)
	}
	if err := g.CheckWrite(h, -1, 4); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("negative offset err = %v, want ErrOutOfRange", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newSealGuard()
	h1, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create alpha: %v", err)
	}
	h2, err := g.Create("beta", 64)
	if err != nil {
		t.Fatalf("create beta: %v", err)
	}
	if err := g.AddSeals(h1, impl.SealWrite|impl.SealExec); err != nil {
		t.Fatalf("add seals: %v", err)
	}
	if err := g.AddWriteMapping(h2); err != nil {
		t.Fatalf("add mapping: %v", err)
	}
	blob, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newSealGuard()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := restored.Seals(h1)
	if err != nil {
		t.Fatalf("restored seals: %v", err)
	}
	if got != impl.SealWrite|impl.SealExec {
		t.Fatalf("restored seals = %d, want %d", got, impl.SealWrite|impl.SealExec)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
}

func TestConcurrentWriteMappingsRespectLimit(t *testing.T) {
	g := impl.NewMemfdSealGuard(impl.SealConfig{MaxFiles: 4, MaxSize: 1024, MaxWriteMappings: 3})
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := g.AddWriteMapping(h)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, impl.ErrMappingLimit):
				limited++
			}
		}()
	}
	wg.Wait()
	if ok != 3 || limited != 7 {
		t.Fatalf("ok=%d limited=%d, want 3 and 7", ok, limited)
	}
}

func TestStatsCountDeniedWrites(t *testing.T) {
	g := newSealGuard()
	h, err := g.Create("alpha", 128)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := g.AddSeals(h, impl.SealWrite); err != nil {
		t.Fatalf("add write seal: %v", err)
	}
	_ = g.CheckWrite(h, 0, 8)
	_ = g.CheckWrite(h, 0, 8)
	stats := g.Stats()
	if stats.Files != 1 {
		t.Fatalf("stats.Files = %d, want 1", stats.Files)
	}
	if stats.DeniedWrites != 2 {
		t.Fatalf("stats.DeniedWrites = %d, want 2", stats.DeniedWrites)
	}
}
