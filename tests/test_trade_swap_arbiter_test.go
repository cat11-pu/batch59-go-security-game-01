package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-dev-04"
)

func tradeMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func tradeArbiter(t *testing.T) *impl.TradeSwapArbiter {
	t.Helper()
	a := impl.NewTradeSwapArbiter(impl.Config{MaxOfferSlots: 4, MaxOpenTrades: 8, MaxCurrency: 1000})
	tradeMust(t, a.RegisterPlayer("p1", 2, 10))
	tradeMust(t, a.RegisterPlayer("p2", 3, 10))
	tradeMust(t, a.RegisterPlayer("p3", 0, 10))
	tradeMust(t, a.RegisterPlayer("p4", 0, 10))
	return a
}

func tradeItem(id string, weight int64) impl.ItemStack {
	return impl.ItemStack{ItemID: id, SlotKind: "backpack", Slots: 1, Weight: weight}
}

func TestTradeCommitSwap(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 2)))
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	revA, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	revB, err := a.Confirm("t1", "p2")
	tradeMust(t, err)
	if revA != revB {
		t.Fatalf("confirm revisions differ: %d and %d", revA, revB)
	}
	result, err := a.Commit("t1", 10)
	tradeMust(t, err)
	if result.Revision != revA {
		t.Fatalf("result revision = %d, want %d", result.Revision, revA)
	}
	p1, _ := a.Player("p1")
	p2, _ := a.Player("p2")
	if p1.Load != 3 || p2.Load != 2 {
		t.Fatalf("loads = %d and %d, want 3 and 2", p1.Load, p2.Load)
	}
	if len(result.Delivered["p1"]) != 1 || result.Delivered["p1"][0].ItemID != "b" {
		t.Fatalf("p1 delivery = %#v", result.Delivered["p1"])
	}
}

func TestTradeStageDuplicateSameSide(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 1)))
	err := a.Stage("t1", "p1", tradeItem("a", 1))
	if !errors.Is(err, impl.ErrDuplicate) {
		t.Fatalf("err = %v, want duplicate", err)
	}
}

func TestTradeRevisionResetsConfirmation(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 2)))
	rev, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	if rev != 1 {
		t.Fatalf("revision = %d, want 1", rev)
	}
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	_, err = a.Commit("t1", 10)
	if !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("err = %v, want not ready", err)
	}
}

func TestTradeCommitRequiresBothConfirm(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 2)))
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	_, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	_, err = a.Commit("t1", 10)
	if !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("err = %v, want not ready", err)
	}
}

func TestTradeCommitIdempotent(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 2)))
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	_, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	_, err = a.Confirm("t1", "p2")
	tradeMust(t, err)
	first, err := a.Commit("t1", 10)
	tradeMust(t, err)
	second, err := a.Commit("t1", 20)
	tradeMust(t, err)
	if first.Revision != second.Revision || second.TradeID != "t1" {
		t.Fatalf("results differ: %#v vs %#v", first, second)
	}
	p1, _ := a.Player("p1")
	p2, _ := a.Player("p2")
	if p1.Load != 3 || p2.Load != 2 {
		t.Fatalf("loads changed on repeated commit: %d and %d", p1.Load, p2.Load)
	}
}

func TestTradeCapacityReject(t *testing.T) {
	a := impl.NewTradeSwapArbiter(impl.Config{MaxOfferSlots: 4, MaxOpenTrades: 8, MaxCurrency: 1000})
	tradeMust(t, a.RegisterPlayer("p1", 9, 10))
	tradeMust(t, a.RegisterPlayer("p2", 3, 10))
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 1)))
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	_, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	_, err = a.Confirm("t1", "p2")
	tradeMust(t, err)
	_, err = a.Commit("t1", 10)
	if !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("err = %v, want capacity", err)
	}
}

func TestTradeCurrencyValidation(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	err := a.SetCurrency("t1", "p1", -1)
	if !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("negative currency err = %v, want invalid", err)
	}
	err = a.SetCurrency("t1", "p1", 1001)
	if !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("oversized currency err = %v, want limit", err)
	}
}

func TestTradeDuplicateOpen(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	err := a.OpenTrade("t1", "p3", "p4", 50)
	if !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestTradeOneActivePerPlayer(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	err := a.OpenTrade("t2", "p1", "p3", 50)
	if !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestTradeUnknownPlayer(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	err := a.Stage("t1", "ghost", tradeItem("a", 1))
	if !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("err = %v, want not found", err)
	}
}

func TestTradeExpiredCommit(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 10))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 2)))
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	_, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	_, err = a.Confirm("t1", "p2")
	tradeMust(t, err)
	_, err = a.Commit("t1", 10)
	if !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("err = %v, want expired", err)
	}
}

func TestTradeCancelThenCommit(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Cancel("t1"))
	_, err := a.Commit("t1", 10)
	if !errors.Is(err, impl.ErrCommitted) {
		t.Fatalf("err = %v, want closed", err)
	}
}

func TestTradeSweepReleasesPlayer(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 5))
	tradeMust(t, a.OpenTrade("t2", "p3", "p4", 20))
	if got := a.Sweep(10); got != 1 {
		t.Fatalf("swept = %d, want 1", got)
	}
	tradeMust(t, a.OpenTrade("t3", "p1", "p2", 50))
}

func TestTradeSnapshotRestore(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 2)))
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	_, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	state, err := a.Snapshot()
	tradeMust(t, err)

	restored := impl.NewTradeSwapArbiter(impl.Config{MaxOfferSlots: 4, MaxOpenTrades: 8, MaxCurrency: 1000})
	tradeMust(t, restored.Restore(state))
	view, err := restored.Trade("t1")
	tradeMust(t, err)
	if view.Revision != 2 || view.Confirmed["p1"] != 2 {
		t.Fatalf("view after restore = %#v", view)
	}
	_, err = restored.Confirm("t1", "p2")
	tradeMust(t, err)
	_, err = restored.Commit("t1", 10)
	tradeMust(t, err)
}

func TestTradeStats(t *testing.T) {
	a := tradeArbiter(t)
	tradeMust(t, a.OpenTrade("t1", "p1", "p2", 50))
	tradeMust(t, a.Stage("t1", "p1", tradeItem("a", 2)))
	tradeMust(t, a.Stage("t1", "p2", tradeItem("b", 3)))
	_, err := a.Confirm("t1", "p1")
	tradeMust(t, err)
	_, err = a.Confirm("t1", "p2")
	tradeMust(t, err)
	_, err = a.Commit("t1", 10)
	tradeMust(t, err)
	tradeMust(t, a.OpenTrade("t2", "p3", "p4", 50))
	tradeMust(t, a.Cancel("t2"))

	stats := a.Stats()
	if stats.Open != 0 || stats.Committed != 1 || stats.Cancelled != 1 {
		t.Fatalf("stats = %#v", stats)
	}
}
