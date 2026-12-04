package task

import (
	"errors"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-net-11"
)

func epochConfig(maxBytes, maxRecords, overlap int) impl.EpochConfig {
	return impl.EpochConfig{MaxRecordBytes: maxBytes, MaxRecordsPerKey: maxRecords, OverlapRecords: overlap}
}

func newGuard(t *testing.T, cfg impl.EpochConfig, sendKey, recvKey string) *impl.TlsRecordEpochGuard {
	t.Helper()
	g, err := impl.NewTlsRecordEpochGuard(cfg, sendKey, recvKey)
	if err != nil {
		t.Fatalf("NewTlsRecordEpochGuard failed: %v", err)
	}
	return g
}

func mustSeal(t *testing.T, g *impl.TlsRecordEpochGuard, length int) impl.RecordSeal {
	t.Helper()
	rec, err := g.Seal(length)
	if err != nil {
		t.Fatalf("Seal(%d) failed: %v", length, err)
	}
	return rec
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	if _, err := impl.NewTlsRecordEpochGuard(epochConfig(0, 10, 2), "k1", "k2"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero record bytes error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.NewTlsRecordEpochGuard(epochConfig(100, 0, 2), "k1", "k2"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero record budget error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.NewTlsRecordEpochGuard(epochConfig(100, 10, -1), "k1", "k2"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative overlap error = %v, want ErrInvalidConfig", err)
	}
}

func TestNewRejectsInvalidKeys(t *testing.T) {
	if _, err := impl.NewTlsRecordEpochGuard(epochConfig(100, 10, 2), "", "k2"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty send key error = %v, want ErrInvalidKey", err)
	}
	if _, err := impl.NewTlsRecordEpochGuard(epochConfig(100, 10, 2), "k1", "k1"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("duplicate initial key error = %v, want ErrInvalidKey", err)
	}
}

func TestInitialKeyState(t *testing.T) {
	g := newGuard(t, epochConfig(100, 10, 2), "send-0", "recv-0")
	send := g.SendKey()
	if send.Epoch != 0 || send.KeyID != "send-0" || send.NextSequence != 0 || send.Records != 0 {
		t.Fatalf("initial send state = %+v, want epoch 0 send-0 sequence 0", send)
	}
	recv := g.RecvKey()
	if recv.Epoch != 0 || recv.KeyID != "recv-0" || recv.NextSequence != 0 {
		t.Fatalf("initial recv state = %+v, want epoch 0 recv-0 sequence 0", recv)
	}
	if got := g.RecordCount(); got != 0 {
		t.Fatalf("initial record count = %d, want 0", got)
	}
}

func TestSealRejectsBadLength(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	for _, length := range []int{0, -1, 65} {
		if _, err := g.Seal(length); !errors.Is(err, impl.ErrRecordTooLarge) {
			t.Fatalf("Seal(%d) error = %v, want ErrRecordTooLarge", length, err)
		}
	}
	if got := g.SendKey().NextSequence; got != 0 {
		t.Fatalf("send sequence after rejected seals = %d, want 0", got)
	}
}

func TestSealIncrementsSequence(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	first := mustSeal(t, g, 10)
	second := mustSeal(t, g, 20)
	if first.Epoch != 0 || first.Sequence != 0 || first.Length != 10 {
		t.Fatalf("first seal = %+v, want epoch 0 sequence 0 length 10", first)
	}
	if second.Sequence != 1 || second.Length != 20 {
		t.Fatalf("second seal = %+v, want sequence 1 length 20", second)
	}
	state := g.SendKey()
	if state.NextSequence != 2 || state.Records != 2 {
		t.Fatalf("send state = %+v, want next 2 records 2", state)
	}
	if got := g.RecordCount(); got != 2 {
		t.Fatalf("record count = %d, want 2", got)
	}
}

func TestSealRecordBudget(t *testing.T) {
	g := newGuard(t, epochConfig(64, 2, 2), "send-0", "recv-0")
	mustSeal(t, g, 1)
	mustSeal(t, g, 1)
	if _, err := g.Seal(1); !errors.Is(err, impl.ErrRecordBudget) {
		t.Fatalf("third seal error = %v, want ErrRecordBudget", err)
	}
	if got := g.SendKey().NextSequence; got != 2 {
		t.Fatalf("send sequence at budget = %d, want 2", got)
	}
	if got := g.RecordCount(); got != 2 {
		t.Fatalf("record count at budget = %d, want 2", got)
	}
}

func TestUpdateSendKeyAdvancesEpoch(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	mustSeal(t, g, 1)
	if err := g.UpdateSendKey(1, "send-1"); err != nil {
		t.Fatalf("UpdateSendKey failed: %v", err)
	}
	state := g.SendKey()
	if state.Epoch != 1 || state.KeyID != "send-1" || state.NextSequence != 0 {
		t.Fatalf("send state after update = %+v, want epoch 1 send-1 sequence 0", state)
	}
	if err := g.UpdateSendKey(3, "send-3"); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("skipped epoch error = %v, want ErrEpochOrder", err)
	}
	if got := g.RecvKey().Epoch; got != 0 {
		t.Fatalf("recv epoch after send update = %d, want 0", got)
	}
}

func TestUpdateSendKeyRejectsWrongEpochAndReusedKey(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	if err := g.UpdateSendKey(2, "send-2"); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("wrong epoch error = %v, want ErrEpochOrder", err)
	}
	if err := g.UpdateSendKey(1, "recv-0"); !errors.Is(err, impl.ErrKeyReuse) {
		t.Fatalf("reused key error = %v, want ErrKeyReuse", err)
	}
	if got := g.SendKey().Epoch; got != 0 {
		t.Fatalf("send epoch after rejected updates = %d, want 0", got)
	}
}

func TestOpenRequiresExactSequence(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 0, Length: 1}); err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 0, Length: 1}); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replayed Open error = %v, want ErrReplay", err)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 2, Length: 1}); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("gap Open error = %v, want ErrSequenceGap", err)
	}
	if got := g.RecvKey().NextSequence; got != 1 {
		t.Fatalf("recv sequence = %d, want 1", got)
	}
	if got := g.RecordCount(); got != 1 {
		t.Fatalf("record count = %d, want 1", got)
	}
}

func TestUpdateRecvKeyRetainsPrevious(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 0, Length: 1}); err != nil {
		t.Fatalf("Open before update failed: %v", err)
	}
	if err := g.UpdateRecvKey(1, "recv-1"); err != nil {
		t.Fatalf("UpdateRecvKey failed: %v", err)
	}
	previous, ok := g.PreviousRecv()
	if !ok || previous.Epoch != 0 || previous.KeyID != "recv-0" || previous.NextSequence != 1 || previous.Allowance != 2 {
		t.Fatalf("previous recv = %+v, %v; want epoch 0 next 1 allowance 2", previous, ok)
	}
	current := g.RecvKey()
	if current.Epoch != 1 || current.KeyID != "recv-1" || current.NextSequence != 0 {
		t.Fatalf("current recv = %+v, want epoch 1 recv-1 sequence 0", current)
	}
}

func TestPreviousEpochAllowanceAndExhaustion(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 0, Length: 1}); err != nil {
		t.Fatalf("Open before update failed: %v", err)
	}
	if err := g.UpdateRecvKey(1, "recv-1"); err != nil {
		t.Fatalf("UpdateRecvKey failed: %v", err)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 1, Length: 1}); err != nil {
		t.Fatalf("first old Open failed: %v", err)
	}
	if previous, _ := g.PreviousRecv(); previous.Allowance != 1 {
		t.Fatalf("allowance after first old record = %d, want 1", previous.Allowance)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 2, Length: 1}); err != nil {
		t.Fatalf("second old Open failed: %v", err)
	}
	if previous, _ := g.PreviousRecv(); previous.Allowance != 0 {
		t.Fatalf("allowance after second old record = %d, want 0", previous.Allowance)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 3, Length: 1}); !errors.Is(err, impl.ErrOldEpoch) {
		t.Fatalf("exhausted old epoch error = %v, want ErrOldEpoch", err)
	}
	if got := g.RecordCount(); got != 3 {
		t.Fatalf("record count = %d, want 3", got)
	}
}

func TestRejectedOldRecordKeepsAllowance(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	if err := g.UpdateRecvKey(1, "recv-1"); err != nil {
		t.Fatalf("UpdateRecvKey failed: %v", err)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 5, Length: 1}); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("gap on old epoch error = %v, want ErrSequenceGap", err)
	}
	if previous, _ := g.PreviousRecv(); previous.Allowance != 2 {
		t.Fatalf("allowance after rejected old record = %d, want 2", previous.Allowance)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 0, Length: 1}); err != nil {
		t.Fatalf("accepted old record failed: %v", err)
	}
	if previous, _ := g.PreviousRecv(); previous.Allowance != 1 {
		t.Fatalf("allowance after accepted old record = %d, want 1", previous.Allowance)
	}
}

func TestConcurrentSealUniqueSequences(t *testing.T) {
	g := newGuard(t, epochConfig(64, 1000, 2), "send-0", "recv-0")
	const workers = 100
	var wg sync.WaitGroup
	seals := make(chan uint64, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, err := g.Seal(1)
			if err == nil {
				seals <- rec.Sequence
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(seals)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Seal error = %v, want nil", err)
		}
	}
	sequences := make([]int, 0, workers)
	for seq := range seals {
		sequences = append(sequences, int(seq))
	}
	sort.Ints(sequences)
	if len(sequences) != workers {
		t.Fatalf("sealed records = %d, want %d", len(sequences), workers)
	}
	for i, seq := range sequences {
		if seq != i {
			t.Fatalf("sequence[%d] = %d, want %d (all %v)", i, seq, i, sequences)
		}
	}
	if got := g.SendKey().NextSequence; got != workers {
		t.Fatalf("send next sequence = %d, want %d", got, workers)
	}
	if got := g.RecordCount(); got != workers {
		t.Fatalf("record count = %d, want %d", got, workers)
	}
}

func TestConcurrentSameUpdateOneWinner(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	const workers = 2
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.UpdateSendKey(1, "send-1")
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrEpochOrder), errors.Is(err, impl.ErrKeyReuse):
			rejected++
		default:
			t.Fatalf("concurrent update error = %v, want nil, ErrEpochOrder or ErrKeyReuse", err)
		}
	}
	if accepted != 1 || rejected != 1 {
		t.Fatalf("accepted/rejected = %d/%d, want 1/1", accepted, rejected)
	}
	if got := g.SendKey().Epoch; got != 1 {
		t.Fatalf("send epoch after race = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesAllowance(t *testing.T) {
	g := newGuard(t, epochConfig(64, 10, 2), "send-0", "recv-0")
	mustSeal(t, g, 1)
	mustSeal(t, g, 2)
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 0, Length: 1}); err != nil {
		t.Fatalf("Open before update failed: %v", err)
	}
	if err := g.UpdateRecvKey(1, "recv-1"); err != nil {
		t.Fatalf("UpdateRecvKey failed: %v", err)
	}
	if err := g.Open(impl.RecordSeal{Epoch: 0, Sequence: 1, Length: 1}); err != nil {
		t.Fatalf("old Open failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard(t, epochConfig(64, 10, 2), "tmp-send", "tmp-recv")
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.SendKey().NextSequence; got != 2 {
		t.Fatalf("restored send sequence = %d, want 2", got)
	}
	if got := restored.RecvKey().Epoch; got != 1 {
		t.Fatalf("restored recv epoch = %d, want 1", got)
	}
	previous, ok := restored.PreviousRecv()
	if !ok || previous.Epoch != 0 || previous.NextSequence != 2 || previous.Allowance != 1 {
		t.Fatalf("restored previous = %+v, %v; want epoch 0 next 2 allowance 1", previous, ok)
	}
	if err := restored.Open(impl.RecordSeal{Epoch: 0, Sequence: 2, Length: 1}); err != nil {
		t.Fatalf("restored old Open failed: %v", err)
	}
	if previous, _ := restored.PreviousRecv(); previous.Allowance != 0 {
		t.Fatalf("restored allowance after open = %d, want 0", previous.Allowance)
	}
	if err := restored.Open(impl.RecordSeal{Epoch: 0, Sequence: 3, Length: 1}); !errors.Is(err, impl.ErrOldEpoch) {
		t.Fatalf("restored exhausted error = %v, want ErrOldEpoch", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}
