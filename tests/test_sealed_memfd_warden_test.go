package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-sys-13"
)

func newMemfdWarden() *impl.SealedMemfdWarden {
	return impl.NewSealedMemfdWarden(impl.MemfdConfig{
		MaxBytesPerOwner:    1000,
		MaxSegmentsPerOwner: 3,
		MaxSegmentBytes:     800,
	})
}

func mustCreate(t *testing.T, w *impl.SealedMemfdWarden, owner string, size int64) impl.Segment {
	t.Helper()
	segment, err := w.Create(owner, size, impl.SealSet{})
	if err != nil {
		t.Fatalf("Create(%q, %d) failed: %v", owner, size, err)
	}
	return segment
}

func TestCreateValidatesAndCharges(t *testing.T) {
	w := newMemfdWarden()
	if _, err := w.Create("", 100, impl.SealSet{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty owner error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.Create("t1", 0, impl.SealSet{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero size error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.Create("t1", 801, impl.SealSet{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversize segment error = %v, want ErrInvalidRequest", err)
	}
	segment := mustCreate(t, w, "t1", 200)
	if segment.ID == "" || segment.Owner != "t1" || segment.Size != 200 {
		t.Fatalf("segment = %+v, want populated 200 byte segment", segment)
	}
	usage := w.Usage("t1")
	if usage.Bytes != 200 || usage.Segments != 1 {
		t.Fatalf("usage = %+v, want 200 bytes one segment", usage)
	}
	if other := w.Usage("ghost"); other.Bytes != 0 || other.Segments != 0 {
		t.Fatalf("unknown usage = %+v, want zero", other)
	}
	broken := impl.NewSealedMemfdWarden(impl.MemfdConfig{})
	if _, err := broken.Create("t1", 100, impl.SealSet{}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
}

func TestOwnerBudgets(t *testing.T) {
	w := newMemfdWarden()
	first := mustCreate(t, w, "t1", 400)
	mustCreate(t, w, "t1", 400)
	if _, err := w.Create("t1", 300, impl.SealSet{}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("over byte budget error = %v, want ErrBudgetExceeded", err)
	}
	mustCreate(t, w, "t1", 200)
	if _, err := w.Create("t1", 1, impl.SealSet{}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("over full budget error = %v, want ErrBudgetExceeded", err)
	}
	if err := w.Release(first.ID); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	if usage := w.Usage("t1"); usage.Bytes != 600 || usage.Segments != 2 {
		t.Fatalf("usage after release = %+v, want 600 bytes two segments", usage)
	}
	mustCreate(t, w, "t1", 400)
	if usage := w.Usage("t1"); usage.Bytes != 1000 || usage.Segments != 3 {
		t.Fatalf("usage after refill = %+v, want full budget", usage)
	}
}

func TestAddSealIsMonotonicAndIdempotent(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	updated, err := w.AddSeal(segment.ID, impl.SealSet{Write: true})
	if err != nil {
		t.Fatalf("AddSeal(Write) failed: %v", err)
	}
	if !updated.Seals.Write {
		t.Fatalf("seals = %+v, want write seal", updated.Seals)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{Write: true}); err != nil {
		t.Fatalf("idempotent AddSeal failed: %v", err)
	}
	updated, err = w.AddSeal(segment.ID, impl.SealSet{Write: true, Grow: true})
	if err != nil {
		t.Fatalf("AddSeal(Write+Grow) failed: %v", err)
	}
	if !updated.Seals.Write || !updated.Seals.Grow || updated.Seals.Shrink {
		t.Fatalf("seals = %+v, want write and grow only", updated.Seals)
	}
	if _, err := w.AddSeal("missing", impl.SealSet{Write: true}); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("unknown add seal error = %v, want ErrUnknownSegment", err)
	}
}

func TestWriteSealRejectedWhileMapped(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	mapping, err := w.MapWritable(segment.ID)
	if err != nil {
		t.Fatalf("MapWritable failed: %v", err)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{Write: true}); !errors.Is(err, impl.ErrWritableMappings) {
		t.Fatalf("write seal with mapping error = %v, want ErrWritableMappings", err)
	}
	info, _ := w.SegmentInfo(segment.ID)
	if info.Seals.Write {
		t.Fatal("write seal set despite rejection")
	}
	if err := w.UnmapWritable(segment.ID, mapping.ID); err != nil {
		t.Fatalf("UnmapWritable failed: %v", err)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{Write: true}); err != nil {
		t.Fatalf("write seal after unmap failed: %v", err)
	}
}

func TestFutureWriteBlocksNewMappings(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	mapping, err := w.MapWritable(segment.ID)
	if err != nil {
		t.Fatalf("first mapping failed: %v", err)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{FutureWrite: true}); err != nil {
		t.Fatalf("future write seal failed: %v", err)
	}
	if _, err := w.MapWritable(segment.ID); !errors.Is(err, impl.ErrSealedWrite) {
		t.Fatalf("new mapping after future write error = %v, want ErrSealedWrite", err)
	}
	if err := w.Write(segment.ID, 0, 10); !errors.Is(err, impl.ErrSealedWrite) {
		t.Fatalf("direct write after future write error = %v, want ErrSealedWrite", err)
	}
	info, _ := w.SegmentInfo(segment.ID)
	if info.WritableMappings != 1 {
		t.Fatalf("writable mappings = %d, want existing one kept", info.WritableMappings)
	}
	if err := w.UnmapWritable(segment.ID, mapping.ID); err != nil {
		t.Fatalf("unmap failed: %v", err)
	}
}

func TestWriteBoundsAndSeals(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	if err := w.Write(segment.ID, 0, 50); err != nil {
		t.Fatalf("in range write failed: %v", err)
	}
	if err := w.Write(segment.ID, 60, 50); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("past end write error = %v, want ErrOutOfRange", err)
	}
	if err := w.Write(segment.ID, -1, 10); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("negative offset error = %v, want ErrOutOfRange", err)
	}
	if err := w.Write("missing", 0, 1); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("unknown segment write error = %v, want ErrUnknownSegment", err)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{Write: true}); err != nil {
		t.Fatalf("write seal failed: %v", err)
	}
	if err := w.Write(segment.ID, 0, 10); !errors.Is(err, impl.ErrSealedWrite) {
		t.Fatalf("sealed write error = %v, want ErrSealedWrite", err)
	}
}

func TestTruncateRespectsSeals(t *testing.T) {
	w := newMemfdWarden()
	grow := mustCreate(t, w, "t1", 100)
	if _, err := w.AddSeal(grow.ID, impl.SealSet{Grow: true}); err != nil {
		t.Fatalf("grow seal failed: %v", err)
	}
	if err := w.Truncate(grow.ID, 150); !errors.Is(err, impl.ErrSealedGrow) {
		t.Fatalf("sealed grow error = %v, want ErrSealedGrow", err)
	}
	if err := w.Truncate(grow.ID, 50); err != nil {
		t.Fatalf("shrink under grow seal failed: %v", err)
	}
	if err := w.Truncate(grow.ID, 40); err != nil {
		t.Fatalf("second shrink failed: %v", err)
	}
	shrink := mustCreate(t, w, "t1", 100)
	if _, err := w.AddSeal(shrink.ID, impl.SealSet{Shrink: true}); err != nil {
		t.Fatalf("shrink seal failed: %v", err)
	}
	if err := w.Truncate(shrink.ID, 150); err != nil {
		t.Fatalf("grow under shrink seal failed: %v", err)
	}
	if err := w.Truncate(shrink.ID, 120); !errors.Is(err, impl.ErrSealedShrink) {
		t.Fatalf("sealed shrink error = %v, want ErrSealedShrink", err)
	}
	info, _ := w.SegmentInfo(shrink.ID)
	if info.Size != 150 {
		t.Fatalf("size after rejected shrink = %d, want 150", info.Size)
	}
}

func TestTruncateChargesBudget(t *testing.T) {
	w := newMemfdWarden()
	first := mustCreate(t, w, "t1", 400)
	second := mustCreate(t, w, "t1", 400)
	if err := w.Truncate(first.ID, 600); err != nil {
		t.Fatalf("grow to full budget failed: %v", err)
	}
	if usage := w.Usage("t1"); usage.Bytes != 1000 {
		t.Fatalf("usage after grow = %d, want 1000", usage.Bytes)
	}
	if err := w.Truncate(second.ID, 500); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("grow past budget error = %v, want ErrBudgetExceeded", err)
	}
	info, _ := w.SegmentInfo(second.ID)
	if info.Size != 400 {
		t.Fatalf("size after rejected grow = %d, want 400", info.Size)
	}
	if err := w.Truncate(first.ID, 300); err != nil {
		t.Fatalf("shrink failed: %v", err)
	}
	if usage := w.Usage("t1"); usage.Bytes != 700 {
		t.Fatalf("usage after shrink = %d, want 700", usage.Bytes)
	}
	if err := w.Truncate(second.ID, 500); err != nil {
		t.Fatalf("grow after budget release failed: %v", err)
	}
	if usage := w.Usage("t1"); usage.Bytes != 800 {
		t.Fatalf("usage after regrow = %d, want 800", usage.Bytes)
	}
}

func TestMapAndUnmap(t *testing.T) {
	w := newMemfdWarden()
	first := mustCreate(t, w, "t1", 100)
	second := mustCreate(t, w, "t1", 100)
	one, err := w.MapWritable(first.ID)
	if err != nil {
		t.Fatalf("first map failed: %v", err)
	}
	two, err := w.MapWritable(first.ID)
	if err != nil {
		t.Fatalf("second map failed: %v", err)
	}
	info, _ := w.SegmentInfo(first.ID)
	if info.WritableMappings != 2 {
		t.Fatalf("mapping count = %d, want 2", info.WritableMappings)
	}
	if err := w.UnmapWritable(second.ID, one.ID); !errors.Is(err, impl.ErrUnknownMapping) {
		t.Fatalf("wrong segment unmap error = %v, want ErrUnknownMapping", err)
	}
	if err := w.UnmapWritable(first.ID, "bogus"); !errors.Is(err, impl.ErrUnknownMapping) {
		t.Fatalf("bogus mapping error = %v, want ErrUnknownMapping", err)
	}
	if err := w.UnmapWritable(first.ID, one.ID); err != nil {
		t.Fatalf("unmap one failed: %v", err)
	}
	info, _ = w.SegmentInfo(first.ID)
	if info.WritableMappings != 1 {
		t.Fatalf("mapping count after unmap = %d, want 1", info.WritableMappings)
	}
	if err := w.UnmapWritable(first.ID, one.ID); !errors.Is(err, impl.ErrUnknownMapping) {
		t.Fatalf("second unmap error = %v, want ErrUnknownMapping", err)
	}
	if err := w.UnmapWritable(first.ID, two.ID); err != nil {
		t.Fatalf("unmap two failed: %v", err)
	}
}

func TestReleaseRequiresUnmapped(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	mapping, err := w.MapWritable(segment.ID)
	if err != nil {
		t.Fatalf("map failed: %v", err)
	}
	if err := w.Release(segment.ID); !errors.Is(err, impl.ErrMapped) {
		t.Fatalf("mapped release error = %v, want ErrMapped", err)
	}
	if _, ok := w.SegmentInfo(segment.ID); !ok {
		t.Fatal("segment missing after rejected release")
	}
	if err := w.UnmapWritable(segment.ID, mapping.ID); err != nil {
		t.Fatalf("unmap failed: %v", err)
	}
	if err := w.Release(segment.ID); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	if _, ok := w.SegmentInfo(segment.ID); ok {
		t.Fatal("segment found after release, want missing")
	}
	if usage := w.Usage("t1"); usage.Bytes != 0 || usage.Segments != 0 {
		t.Fatalf("usage after release = %+v, want zero", usage)
	}
	if err := w.Release(segment.ID); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("second release error = %v, want ErrUnknownSegment", err)
	}
	next := mustCreate(t, w, "t1", 100)
	if next.ID == segment.ID {
		t.Fatalf("segment id %q reused after release", next.ID)
	}
}

func TestSegmentInfoAndStats(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	if _, ok := w.SegmentInfo("missing"); ok {
		t.Fatal("SegmentInfo(missing) = found, want missing")
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{Write: true}); err != nil {
		t.Fatalf("first seal failed: %v", err)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{Write: true, Grow: true}); err != nil {
		t.Fatalf("second seal failed: %v", err)
	}
	one, err := w.MapWritable(segment.ID)
	if err != nil {
		t.Fatalf("map one failed: %v", err)
	}
	two, err := w.MapWritable(segment.ID)
	if err != nil {
		t.Fatalf("map two failed: %v", err)
	}
	stats := w.Stats()
	if stats.Segments != 1 || stats.Bytes != 100 || stats.WritableMappings != 2 || stats.SealAdds != 2 {
		t.Fatalf("stats = %+v, want 1 segment 100 bytes 2 maps 2 seal adds", stats)
	}
	if err := w.UnmapWritable(segment.ID, one.ID); err != nil {
		t.Fatalf("unmap one failed: %v", err)
	}
	if err := w.UnmapWritable(segment.ID, two.ID); err != nil {
		t.Fatalf("unmap two failed: %v", err)
	}
	if err := w.Release(segment.ID); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	stats = w.Stats()
	if stats.Segments != 0 || stats.Bytes != 0 || stats.WritableMappings != 0 || stats.Released != 1 {
		t.Fatalf("stats after release = %+v, want zero live and one released", stats)
	}
}

func TestConcurrentMapAndWriteSealInvariant(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	const workers = 40
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				_, err := w.MapWritable(segment.ID)
				errs <- err
				return
			}
			_, err := w.AddSeal(segment.ID, impl.SealSet{Write: true})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		switch {
		case err == nil:
		case errors.Is(err, impl.ErrSealedWrite):
		case errors.Is(err, impl.ErrWritableMappings):
		default:
			t.Fatalf("concurrent seal/map error = %v", err)
		}
	}
	info, ok := w.SegmentInfo(segment.ID)
	if !ok {
		t.Fatal("segment missing after race")
	}
	if info.Seals.Write && info.WritableMappings > 0 {
		t.Fatalf("invalid state after race: seals=%+v mappings=%d", info.Seals, info.WritableMappings)
	}
}

func TestConcurrentCreateBudgetSingleWinner(t *testing.T) {
	w := newMemfdWarden()
	first := mustCreate(t, w, "t1", 600)
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.Create("t1", 400, impl.SealSet{})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrBudgetExceeded):
		default:
			t.Fatalf("concurrent create error = %v, want nil or ErrBudgetExceeded", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted creates = %d, want exactly 1", accepted)
	}
	usage := w.Usage("t1")
	if usage.Bytes != 1000 || usage.Segments != 2 {
		t.Fatalf("usage after race = %+v, want full budget with two segments", usage)
	}
	info, _ := w.SegmentInfo(first.ID)
	if info.Size != 600 {
		t.Fatalf("first segment size = %d, want 600", info.Size)
	}
}

func TestSnapshotRestorePreservesSealsAndMappings(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 200)
	mapping, err := w.MapWritable(segment.ID)
	if err != nil {
		t.Fatalf("map failed: %v", err)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{Grow: true}); err != nil {
		t.Fatalf("grow seal failed: %v", err)
	}
	if _, err := w.AddSeal(segment.ID, impl.SealSet{FutureWrite: true}); err != nil {
		t.Fatalf("future write seal failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMemfdWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.SegmentInfo(segment.ID)
	if !ok || info.Size != 200 || !info.Seals.Grow || !info.Seals.FutureWrite || info.WritableMappings != 1 {
		t.Fatalf("restored segment = %+v, %v; want seals and one mapping", info, ok)
	}
	if usage := restored.Usage("t1"); usage.Bytes != 200 || usage.Segments != 1 {
		t.Fatalf("restored usage = %+v, want 200 bytes one segment", usage)
	}
	if err := restored.UnmapWritable(segment.ID, mapping.ID); err != nil {
		t.Fatalf("unmap after restore failed: %v", err)
	}
	next := mustCreate(t, restored, "t1", 300)
	if next.ID == segment.ID {
		t.Fatalf("new segment reused id %q after restore", next.ID)
	}
	if stats := restored.Stats(); stats.SealAdds != 2 {
		t.Fatalf("restored seal adds = %d, want 2", stats.SealAdds)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newMemfdWarden()
	segment := mustCreate(t, w, "t1", 100)
	if _, err := w.Snapshot(); err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := w.SegmentInfo(segment.ID)
	if !ok || info.Size != 100 {
		t.Fatalf("segment after bad restore = %+v, %v; want unchanged", info, ok)
	}
}
