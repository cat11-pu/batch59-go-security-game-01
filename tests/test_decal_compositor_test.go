package task

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-render-08"
)

func newDecalCompositor() *impl.DecalCompositor {
	return impl.NewDecalCompositor(impl.DecalConfig{
		MaxDecalsPerReceiver: 4,
		MaxDecalsTotal:       12,
		DefaultLifeFrames:    30,
	})
}

func decalSpec(id, receiver string, priority, life int) impl.DecalSpec {
	return impl.DecalSpec{
		DecalID:    id,
		ReceiverID: receiver,
		Priority:   priority,
		Projection: [4]float64{0.1, 0.2, 0.5, 0.6},
		LifeFrames: life,
	}
}

func TestRegisterValidatesConfigAndDecal(t *testing.T) {
	bad := impl.NewDecalCompositor(impl.DecalConfig{MaxDecalsPerReceiver: 0, MaxDecalsTotal: 8, DefaultLifeFrames: 4})
	if _, err := bad.Register(decalSpec("d1", "wall", 1, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero receiver budget error = %v, want ErrBadConfig", err)
	}
	c := newDecalCompositor()
	if _, err := c.Register(decalSpec("", "wall", 1, 4)); !errors.Is(err, impl.ErrBadDecal) {
		t.Fatalf("empty decal id error = %v, want ErrBadDecal", err)
	}
	if _, err := c.Register(decalSpec("d1", "", 1, 4)); !errors.Is(err, impl.ErrBadDecal) {
		t.Fatalf("empty receiver id error = %v, want ErrBadDecal", err)
	}
	if _, err := c.Register(decalSpec("d1", "wall", 1, -1)); !errors.Is(err, impl.ErrBadDecal) {
		t.Fatalf("negative life error = %v, want ErrBadDecal", err)
	}
	zeroWidth := decalSpec("d1", "wall", 1, 4)
	zeroWidth.Projection[2] = 0
	if _, err := c.Register(zeroWidth); !errors.Is(err, impl.ErrBadDecal) {
		t.Fatalf("zero width error = %v, want ErrBadDecal", err)
	}
	outside := decalSpec("d1", "wall", 1, 4)
	outside.Projection[0] = 0.7
	if _, err := c.Register(outside); !errors.Is(err, impl.ErrBadDecal) {
		t.Fatalf("projection outside receiver error = %v, want ErrBadDecal", err)
	}
	nan := decalSpec("d1", "wall", 1, 4)
	nan.Projection[3] = math.NaN()
	if _, err := c.Register(nan); !errors.Is(err, impl.ErrBadDecal) {
		t.Fatalf("NaN height error = %v, want ErrBadDecal", err)
	}
	if _, err := c.Register(decalSpec("d1", "wall", 1, 4)); err != nil {
		t.Fatalf("valid decal after rejections failed: %v", err)
	}
}

func TestRegisterStoresDecal(t *testing.T) {
	c := newDecalCompositor()
	info, err := c.Register(decalSpec("soot", "wall", 7, 0))
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if info.DecalID != "soot" || info.ReceiverID != "wall" || info.Priority != 7 {
		t.Fatalf("stored decal = %+v, want soot/wall/7", info)
	}
	if info.Sequence != 1 {
		t.Fatalf("first sequence = %d, want 1", info.Sequence)
	}
	if info.RemainingFrames != 30 || info.ExpiresAtFrame != 30 {
		t.Fatalf("default life = remaining %d expires %d, want 30/30", info.RemainingFrames, info.ExpiresAtFrame)
	}
	if info.Projection != [4]float64{0.1, 0.2, 0.5, 0.6} {
		t.Fatalf("projection = %v, want the submitted rectangle", info.Projection)
	}
	if got := c.DecalCount(); got != 1 {
		t.Fatalf("decal count = %d, want 1", got)
	}
}

func TestDuplicateDecalRejected(t *testing.T) {
	c := newDecalCompositor()
	if _, err := c.Register(decalSpec("scorch", "floor", 2, 5)); err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	if _, err := c.Register(decalSpec("scorch", "floor", 9, 5)); !errors.Is(err, impl.ErrDecalExists) {
		t.Fatalf("duplicate decal error = %v, want ErrDecalExists", err)
	}
	if got := c.DecalCount(); got != 1 {
		t.Fatalf("decal count after duplicate = %d, want 1", got)
	}
	if got := c.Stats().Rejections; got != 1 {
		t.Fatalf("rejections = %d, want 1", got)
	}
}

func TestReceiverLayersOrderByPriorityThenSequence(t *testing.T) {
	c := newDecalCompositor()
	for _, spec := range []impl.DecalSpec{
		decalSpec("low-a", "wall", 1, 10),
		decalSpec("high", "wall", 5, 10),
		decalSpec("low-b", "wall", 1, 10),
	} {
		if _, err := c.Register(spec); err != nil {
			t.Fatalf("Register(%s) failed: %v", spec.DecalID, err)
		}
	}
	layers, ok := c.ReceiverLayers("wall")
	if !ok {
		t.Fatal("ReceiverLayers(wall) not found")
	}
	want := []string{"high", "low-a", "low-b"}
	if len(layers.Decals) != len(want) {
		t.Fatalf("layer count = %d, want %d", len(layers.Decals), len(want))
	}
	for i, id := range want {
		if layers.Decals[i].DecalID != id {
			t.Fatalf("layer %d = %s, want %s", i, layers.Decals[i].DecalID, id)
		}
	}
	if _, ok := c.ReceiverLayers("ceiling"); ok {
		t.Fatal("ReceiverLayers(ceiling) reported an unknown receiver")
	}
}

func TestPerReceiverBudgetEvictsWeakest(t *testing.T) {
	c := impl.NewDecalCompositor(impl.DecalConfig{MaxDecalsPerReceiver: 2, MaxDecalsTotal: 10, DefaultLifeFrames: 8})
	for _, spec := range []impl.DecalSpec{
		decalSpec("weak", "wall", 1, 8),
		decalSpec("middle", "wall", 3, 8),
	} {
		if _, err := c.Register(spec); err != nil {
			t.Fatalf("Register(%s) failed: %v", spec.DecalID, err)
		}
	}
	info, err := c.Register(decalSpec("strong", "wall", 5, 8))
	if err != nil {
		t.Fatalf("Register(strong) failed: %v", err)
	}
	if info.Sequence != 3 {
		t.Fatalf("strong sequence = %d, want 3", info.Sequence)
	}
	layers, ok := c.ReceiverLayers("wall")
	if !ok || len(layers.Decals) != 2 {
		t.Fatalf("layers = %+v, %v; want two decals", layers, ok)
	}
	if layers.Decals[0].DecalID != "strong" || layers.Decals[1].DecalID != "middle" {
		t.Fatalf("layers after eviction = %s,%s; want strong,middle", layers.Decals[0].DecalID, layers.Decals[1].DecalID)
	}
	if _, ok := c.DecalInfo("weak"); ok {
		t.Fatal("evicted decal is still registered")
	}
	if got := c.Stats().Evictions; got != 1 {
		t.Fatalf("evictions = %d, want 1", got)
	}
}

func TestPerReceiverBudgetRejectsWeakestIncoming(t *testing.T) {
	c := impl.NewDecalCompositor(impl.DecalConfig{MaxDecalsPerReceiver: 2, MaxDecalsTotal: 10, DefaultLifeFrames: 8})
	if _, err := c.Register(decalSpec("first", "wall", 5, 8)); err != nil {
		t.Fatalf("Register(first) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("second", "wall", 4, 8)); err != nil {
		t.Fatalf("Register(second) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("weaker", "wall", 3, 8)); !errors.Is(err, impl.ErrReceiverFull) {
		t.Fatalf("weak incoming error = %v, want ErrReceiverFull", err)
	}
	layers, ok := c.ReceiverLayers("wall")
	if !ok || len(layers.Decals) != 2 {
		t.Fatalf("layers after rejection = %+v, %v; want two decals", layers, ok)
	}
	if layers.Decals[0].DecalID != "first" || layers.Decals[1].DecalID != "second" {
		t.Fatalf("receiver stack changed after rejection: %+v", layers.Decals)
	}
	stats := c.Stats()
	if stats.Rejections != 1 || stats.Evictions != 0 {
		t.Fatalf("stats after rejection = %+v, want one rejection and no eviction", stats)
	}
}

func TestTotalBudgetRejectsNewReceiverDecal(t *testing.T) {
	c := impl.NewDecalCompositor(impl.DecalConfig{MaxDecalsPerReceiver: 3, MaxDecalsTotal: 2, DefaultLifeFrames: 6})
	if _, err := c.Register(decalSpec("a", "north", 1, 6)); err != nil {
		t.Fatalf("Register(a) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("b", "south", 1, 6)); err != nil {
		t.Fatalf("Register(b) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("c", "east", 1, 6)); !errors.Is(err, impl.ErrTotalBudget) {
		t.Fatalf("over total budget error = %v, want ErrTotalBudget", err)
	}
	if got := c.DecalCount(); got != 2 {
		t.Fatalf("decal count after budget rejection = %d, want 2", got)
	}
	if err := c.Remove("a"); err != nil {
		t.Fatalf("Remove(a) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("c", "east", 1, 6)); err != nil {
		t.Fatalf("Register(c) after freeing budget failed: %v", err)
	}
	if got := c.DecalCount(); got != 2 {
		t.Fatalf("decal count after refill = %d, want 2", got)
	}
}

func TestAdvanceValidatesFrameOrder(t *testing.T) {
	c := newDecalCompositor()
	if _, err := c.Register(decalSpec("mark", "wall", 1, 10)); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := c.Advance(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("Advance(0) error = %v, want ErrFrameOrder", err)
	}
	res, err := c.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if res.Frame != 5 || res.Frames != 5 {
		t.Fatalf("Advance(5) = %+v, want frame 5 with delta 5", res)
	}
	if _, err := c.Advance(5); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := c.Advance(4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backwards frame error = %v, want ErrFrameOrder", err)
	}
	res, err = c.Advance(6)
	if err != nil {
		t.Fatalf("Advance(6) failed: %v", err)
	}
	if res.Frames != 1 {
		t.Fatalf("Advance(6) delta = %d, want 1", res.Frames)
	}
}

func TestAdvanceExpiresByFrameDelta(t *testing.T) {
	c := newDecalCompositor()
	if _, err := c.Register(decalSpec("fade", "wall", 2, 5)); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	res, err := c.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if res.Expired != 0 || res.Active != 1 {
		t.Fatalf("Advance(2) = %+v, want no expiry and one active decal", res)
	}
	info, ok := c.DecalInfo("fade")
	if !ok {
		t.Fatal("DecalInfo(fade) not found after first advance")
	}
	if info.RemainingFrames != 3 || info.ExpiresAtFrame != 5 {
		t.Fatalf("info after Advance(2) = %+v, want remaining 3 and expiry 5", info)
	}
	res, err = c.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if res.Frames != 3 || res.Expired != 1 || res.Active != 0 {
		t.Fatalf("Advance(5) = %+v, want delta 3 with one expiry and no active decals", res)
	}
	if _, ok := c.DecalInfo("fade"); ok {
		t.Fatal("expired decal is still registered")
	}
	if got := c.Stats().Expirations; got != 1 {
		t.Fatalf("expirations = %d, want 1", got)
	}
}

func TestAdvanceIsAtomicOnInvalidFrame(t *testing.T) {
	c := newDecalCompositor()
	if _, err := c.Register(decalSpec("mark", "wall", 1, 5)); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := c.Advance(3); err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
	if _, err := c.Advance(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("Advance(2) error = %v, want ErrFrameOrder", err)
	}
	info, ok := c.DecalInfo("mark")
	if !ok || info.RemainingFrames != 2 {
		t.Fatalf("info after rejected advance = %+v, %v; want remaining 2", info, ok)
	}
	if _, err := c.Advance(4); err != nil {
		t.Fatalf("Advance(4) failed: %v", err)
	}
	info, ok = c.DecalInfo("mark")
	if !ok || info.RemainingFrames != 1 {
		t.Fatalf("info after Advance(4) = %+v, %v; want remaining 1", info, ok)
	}
}

func TestRemoveFreesBudget(t *testing.T) {
	c := impl.NewDecalCompositor(impl.DecalConfig{MaxDecalsPerReceiver: 2, MaxDecalsTotal: 1, DefaultLifeFrames: 6})
	if _, err := c.Register(decalSpec("first", "wall", 1, 6)); err != nil {
		t.Fatalf("Register(first) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("second", "floor", 1, 6)); !errors.Is(err, impl.ErrTotalBudget) {
		t.Fatalf("second decal error = %v, want ErrTotalBudget", err)
	}
	if err := c.Remove("first"); err != nil {
		t.Fatalf("Remove(first) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("second", "floor", 1, 6)); err != nil {
		t.Fatalf("Register(second) after removal failed: %v", err)
	}
	if got := c.DecalCount(); got != 1 {
		t.Fatalf("decal count = %d, want 1", got)
	}
	if err := c.Remove("first"); !errors.Is(err, impl.ErrDecalNotFound) {
		t.Fatalf("Remove(first) again error = %v, want ErrDecalNotFound", err)
	}
	if got := c.Stats().Removals; got != 1 {
		t.Fatalf("removals = %d, want 1", got)
	}
}

func TestDecalInfoAndCounts(t *testing.T) {
	c := newDecalCompositor()
	if _, err := c.Register(decalSpec("a", "wall", 1, 4)); err != nil {
		t.Fatalf("Register(a) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("b", "wall", 2, 4)); err != nil {
		t.Fatalf("Register(b) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("c", "floor", 3, 4)); err != nil {
		t.Fatalf("Register(c) failed: %v", err)
	}
	if got := c.DecalCount(); got != 3 {
		t.Fatalf("decal count = %d, want 3", got)
	}
	if got := c.ReceiverCount(); got != 2 {
		t.Fatalf("receiver count = %d, want 2", got)
	}
	info, ok := c.DecalInfo("b")
	if !ok {
		t.Fatal("DecalInfo(b) not found")
	}
	if info.Sequence != 2 || info.RemainingFrames != 4 {
		t.Fatalf("DecalInfo(b) = %+v, want sequence 2 and remaining 4", info)
	}
	if _, ok := c.DecalInfo("missing"); ok {
		t.Fatal("DecalInfo(missing) reported a decal")
	}
}

func TestSnapshotRestorePreservesFrameAndStacks(t *testing.T) {
	c := impl.NewDecalCompositor(impl.DecalConfig{MaxDecalsPerReceiver: 3, MaxDecalsTotal: 9, DefaultLifeFrames: 10})
	if _, err := c.Register(decalSpec("near", "wall", 4, 6)); err != nil {
		t.Fatalf("Register(near) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("far", "wall", 2, 9)); err != nil {
		t.Fatalf("Register(far) failed: %v", err)
	}
	if _, err := c.Register(decalSpec("floor-mark", "floor", 1, 8)); err != nil {
		t.Fatalf("Register(floor-mark) failed: %v", err)
	}
	if _, err := c.Advance(4); err != nil {
		t.Fatalf("Advance(4) failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDecalCompositor(impl.DecalConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != (impl.DecalConfig{MaxDecalsPerReceiver: 3, MaxDecalsTotal: 9, DefaultLifeFrames: 10}) {
		t.Fatalf("restored config = %+v, want original config", got)
	}
	if got := restored.DecalCount(); got != 3 {
		t.Fatalf("restored decal count = %d, want 3", got)
	}
	layers, ok := restored.ReceiverLayers("wall")
	if !ok || len(layers.Decals) != 2 {
		t.Fatalf("restored wall layers = %+v, %v; want two decals", layers, ok)
	}
	if layers.Decals[0].DecalID != "near" || layers.Decals[0].RemainingFrames != 2 || layers.Decals[0].ExpiresAtFrame != 6 {
		t.Fatalf("restored near decal = %+v, want remaining 2 and expiry 6", layers.Decals[0])
	}
	if layers.Decals[1].DecalID != "far" || layers.Decals[1].RemainingFrames != 5 {
		t.Fatalf("restored far decal = %+v, want remaining 5", layers.Decals[1])
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.DecalInfo("near"); !ok {
		t.Fatal("failed restore cleared the previous state")
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
}

func TestResetClearsState(t *testing.T) {
	c := newDecalCompositor()
	if _, err := c.Register(decalSpec("mark", "wall", 1, 4)); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := c.Advance(2); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	c.Reset()
	if got := c.DecalCount(); got != 0 {
		t.Fatalf("decal count after reset = %d, want 0", got)
	}
	if got := c.ReceiverCount(); got != 0 {
		t.Fatalf("receiver count after reset = %d, want 0", got)
	}
	if got := c.Stats(); got != (impl.DecalStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", got)
	}
	if got := c.Config(); got != (impl.DecalConfig{MaxDecalsPerReceiver: 4, MaxDecalsTotal: 12, DefaultLifeFrames: 30}) {
		t.Fatalf("config after reset = %+v, want original config", got)
	}
	if _, err := c.Register(decalSpec("mark", "wall", 1, 4)); err != nil {
		t.Fatalf("Register after reset failed: %v", err)
	}
}

func TestConcurrentRegisterRespectsTotalBudget(t *testing.T) {
	c := impl.NewDecalCompositor(impl.DecalConfig{MaxDecalsPerReceiver: 8, MaxDecalsTotal: 8, DefaultLifeFrames: 20})
	const workers = 32
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	rejected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(seq int) {
			defer wg.Done()
			_, err := c.Register(decalSpec("decal-"+strconv.Itoa(seq), "wall", 0, 20))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				accepted++
				return
			}
			if errors.Is(err, impl.ErrReceiverFull) || errors.Is(err, impl.ErrTotalBudget) {
				rejected++
			}
		}(i + 1)
	}
	wg.Wait()
	if accepted != 8 {
		t.Fatalf("accepted decals = %d, want 8", accepted)
	}
	if rejected != workers-8 {
		t.Fatalf("rejected decals = %d, want %d", rejected, workers-8)
	}
	if got := c.DecalCount(); got != 8 {
		t.Fatalf("decal count = %d, want 8", got)
	}
}
