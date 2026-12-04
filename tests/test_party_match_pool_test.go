package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-07"
)

func newMatchPool() *impl.PartyMatchPool {
	return impl.NewPartyMatchPool(impl.PoolConfig{
		MaxEntries:      8,
		MaxPartySize:    3,
		BaseWindow:      100,
		WindowStep:      25,
		MaxWindow:       400,
		MatchLockFrames: 2,
	})
}

func solo(id, player string, rating int) impl.Party {
	return impl.Party{ID: id, Players: []string{player}, Rating: rating}
}

func TestRegisterReturnsIncreasingEntry(t *testing.T) {
	p := newMatchPool()
	e1, err := p.Register(solo("a", "p1", 1000), 0)
	if err != nil {
		t.Fatalf("register a: %v", err)
	}
	e2, err := p.Register(solo("b", "p2", 1000), 0)
	if err != nil {
		t.Fatalf("register b: %v", err)
	}
	if e1 != 1 || e2 != 2 {
		t.Fatalf("entries = %d,%d, want 1,2", e1, e2)
	}
	if got := len(p.Pending()); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}
}

func TestRegisterRejectsDuplicatePlayerInParty(t *testing.T) {
	p := newMatchPool()
	_, err := p.Register(impl.Party{ID: "a", Players: []string{"p1", "p1"}, Rating: 1000}, 0)
	if !errors.Is(err, impl.ErrDuplicatePlayer) {
		t.Fatalf("err = %v, want ErrDuplicatePlayer", err)
	}
}

func TestRegisterRejectsPlayerAlreadyPending(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if _, err := p.Register(solo("b", "p1", 1000), 0); !errors.Is(err, impl.ErrPlayerBusy) {
		t.Fatalf("err = %v, want ErrPlayerBusy", err)
	}
}

func TestRegisterRejectsOversizeParty(t *testing.T) {
	p := newMatchPool()
	_, err := p.Register(impl.Party{ID: "a", Players: []string{"p1", "p2", "p3", "p4"}, Rating: 1000}, 0)
	if !errors.Is(err, impl.ErrPartyTooLarge) {
		t.Fatalf("err = %v, want ErrPartyTooLarge", err)
	}
}

func TestCancelRemovesPendingEntry(t *testing.T) {
	p := newMatchPool()
	e, err := p.Register(solo("a", "p1", 1000), 0)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := p.Cancel(e); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := len(p.Pending()); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}
	if err := p.Cancel(e); !errors.Is(err, impl.ErrUnknownEntry) {
		t.Fatalf("second cancel err = %v, want ErrUnknownEntry", err)
	}
}

func TestAdvanceRejectsNonIncreasingFrame(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := p.Advance(3); err != nil {
		t.Fatalf("advance 3: %v", err)
	}
	if _, err := p.Advance(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeat advance err = %v, want ErrFrameOrder", err)
	}
}

func TestPairsWithinBaseWindow(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if _, err := p.Register(solo("b", "p2", 1050), 0); err != nil {
		t.Fatalf("register b: %v", err)
	}
	matches, err := p.Advance(1)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches = %d, want 1", len(matches))
	}
	if matches[0].Entries != [2]int{1, 2} {
		t.Fatalf("entries = %v, want [1 2]", matches[0].Entries)
	}
}

func TestDoesNotPairOutsideWindow(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if _, err := p.Register(solo("b", "p2", 1300), 0); err != nil {
		t.Fatalf("register b: %v", err)
	}
	matches, err := p.Advance(1)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("matches = %d, want 0", len(matches))
	}
}

func TestWindowExpandsWithWait(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if _, err := p.Register(solo("b", "p2", 1150), 0); err != nil {
		t.Fatalf("register b: %v", err)
	}
	matches, err := p.Advance(1)
	if err != nil {
		t.Fatalf("advance 1: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("early matches = %d, want 0", len(matches))
	}
	matches, err = p.Advance(2)
	if err != nil {
		t.Fatalf("advance 2: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("expanded matches = %d, want 1", len(matches))
	}
}

func TestPairsByFirstFitDeterministicOrder(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if _, err := p.Register(solo("b", "p2", 1050), 0); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if _, err := p.Register(solo("c", "p3", 1080), 0); err != nil {
		t.Fatalf("register c: %v", err)
	}
	matches, err := p.Advance(1)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("matches = %d, want 1", len(matches))
	}
	if matches[0].Entries != [2]int{1, 2} {
		t.Fatalf("entries = %v, want first fit [1 2]", matches[0].Entries)
	}
	pending := p.Pending()
	if len(pending) != 1 || pending[0].Entry != 3 {
		t.Fatalf("pending = %+v, want entry 3 only", pending)
	}
}

func TestSeparatesPartySizes(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register solo: %v", err)
	}
	if _, err := p.Register(impl.Party{ID: "b", Players: []string{"p2", "p3"}, Rating: 1000}, 0); err != nil {
		t.Fatalf("register duo: %v", err)
	}
	matches, err := p.Advance(1)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("cross-size matches = %d, want 0", len(matches))
	}
}

func TestMatchRemovesBothAndListsPlayers(t *testing.T) {
	p := newMatchPool()
	if _, err := p.Register(solo("a", "p1", 1000), 0); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if _, err := p.Register(solo("b", "p2", 1020), 0); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if _, err := p.Advance(1); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if got := len(p.Pending()); got != 0 {
		t.Fatalf("pending after match = %d, want 0", got)
	}
	history := p.MatchHistory()
	if len(history) != 1 {
		t.Fatalf("history = %d, want 1", len(history))
	}
	players := make(map[string]bool)
	for _, name := range history[0].Players {
		players[name] = true
	}
	if !players["p1"] || !players["p2"] {
		t.Fatalf("match players = %v, want p1 and p2", history[0].Players)
	}
}

func TestPoolCapRejectsNewEntry(t *testing.T) {
	p := impl.NewPartyMatchPool(impl.PoolConfig{
		MaxEntries:      2,
		MaxPartySize:    2,
		BaseWindow:      100,
		WindowStep:      25,
		MaxWindow:       400,
		MatchLockFrames: 1,
	})
	for i, player := range []string{"p1", "p2"} {
		if _, err := p.Register(solo(player, player, 1000), 0); err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
	}
	if _, err := p.Register(solo("c", "p3", 1000), 0); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("err = %v, want ErrPoolFull", err)
	}
}

func TestConcurrentRegisterSamePlayerSingleWinner(t *testing.T) {
	p := newMatchPool()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, busy := 0, 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := p.Register(solo(id, "same", 1000), 0)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, impl.ErrPlayerBusy):
				busy++
			}
		}(string(rune('a' + i)))
	}
	wg.Wait()
	if ok != 1 || busy != 1 {
		t.Fatalf("ok=%d busy=%d, want 1 and 1", ok, busy)
	}
}

func TestSnapshotRestorePreservesWindows(t *testing.T) {
	p := newMatchPool()
	e, err := p.Register(solo("a", "p1", 1000), 0)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	want, err := p.WindowFor(e, 3)
	if err != nil {
		t.Fatalf("window: %v", err)
	}
	blob, err := p.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	q := newMatchPool()
	if err := q.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := q.WindowFor(e, 3)
	if err != nil {
		t.Fatalf("restored window: %v", err)
	}
	if got != want {
		t.Fatalf("restored window = %d, want %d", got, want)
	}
	if len(q.Pending()) != 1 {
		t.Fatalf("restored pending = %d, want 1", len(q.Pending()))
	}
}
