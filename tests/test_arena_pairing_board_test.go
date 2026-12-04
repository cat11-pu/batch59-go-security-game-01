package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-13"
)

func newPairingBoard() *impl.ArenaPairingBoard {
	return impl.NewArenaPairingBoard(impl.PairingConfig{
		RosterSize:       3,
		InitialWindow:    50,
		WindowStep:       20,
		MaxWindow:        200,
		MaxWaitTicks:     5,
		ReservationTicks: 4,
		MaxPoolSize:      6,
	})
}

func mustJoin(t *testing.T, b *impl.ArenaPairingBoard, party string, mmr int) impl.PartyTicket {
	t.Helper()
	ticket, err := b.Join(party, mmr, 3)
	if err != nil {
		t.Fatalf("Join(%q, %d) failed: %v", party, mmr, err)
	}
	return ticket
}

func TestJoinValidates(t *testing.T) {
	b := newPairingBoard()
	if _, err := b.Join("", 100, 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty party error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Join("p1", -1, 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative mmr error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Join("p1", 100, 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("wrong roster error = %v, want ErrInvalidRequest", err)
	}
	ticket := mustJoin(t, b, "p1", 100)
	if ticket.Sequence != 1 || ticket.Window != 50 || ticket.Reserved {
		t.Fatalf("ticket = %+v, want sequence 1 window 50 waiting", ticket)
	}
	if _, err := b.Join("p1", 120, 3); !errors.Is(err, impl.ErrAlreadyQueued) {
		t.Fatalf("duplicate party error = %v, want ErrAlreadyQueued", err)
	}
	broken := impl.NewArenaPairingBoard(impl.PairingConfig{})
	if _, err := broken.Join("p1", 100, 3); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
}

func TestWindowExpandsWithWaitAndCaps(t *testing.T) {
	b := impl.NewArenaPairingBoard(impl.PairingConfig{
		RosterSize:       3,
		InitialWindow:    50,
		WindowStep:       20,
		MaxWindow:        200,
		MaxWaitTicks:     20,
		ReservationTicks: 4,
		MaxPoolSize:      6,
	})
	mustJoin(t, b, "p1", 100)
	ticket, _ := b.Ticket("p1")
	if ticket.Window != 50 {
		t.Fatalf("initial window = %d, want 50", ticket.Window)
	}
	b.AdvanceTick()
	ticket, _ = b.Ticket("p1")
	if ticket.Window != 70 {
		t.Fatalf("window after one tick = %d, want 70", ticket.Window)
	}
	b.AdvanceTick()
	b.AdvanceTick()
	ticket, _ = b.Ticket("p1")
	if ticket.Window != 110 {
		t.Fatalf("window after three ticks = %d, want 110", ticket.Window)
	}
	for i := 0; i < 10; i++ {
		b.AdvanceTick()
	}
	ticket, _ = b.Ticket("p1")
	if ticket.Window != 200 {
		t.Fatalf("capped window = %d, want 200", ticket.Window)
	}
}

func TestPairingProducesReservedOffer(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	result := b.AdvanceTick()
	if len(result.Offers) != 1 {
		t.Fatalf("offers = %+v, want one", result.Offers)
	}
	offer := result.Offers[0]
	if offer.PartyA != "p1" || offer.PartyB != "p2" || offer.State != "reserved" {
		t.Fatalf("offer = %+v, want p1 vs p2 reserved", offer)
	}
	if offer.CreatedTick != 1 || offer.ExpiresAtTick != 5 {
		t.Fatalf("offer ticks = %d/%d, want created 1 expires 5", offer.CreatedTick, offer.ExpiresAtTick)
	}
	for _, party := range []string{"p1", "p2"} {
		ticket, ok := b.Ticket(party)
		if !ok || !ticket.Reserved {
			t.Fatalf("ticket %s = %+v, %v; want reserved", party, ticket, ok)
		}
	}
	stats := b.PoolStats()
	if stats.Queued != 0 || stats.Reserved != 2 || stats.ActiveOffers != 1 {
		t.Fatalf("stats = %+v, want no queued two reserved one offer", stats)
	}
}

func TestNoPairOutsideWindowThenExpands(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 200)
	for tick := 1; tick <= 2; tick++ {
		result := b.AdvanceTick()
		if len(result.Offers) != 0 {
			t.Fatalf("tick %d offers = %+v, want none outside window", tick, result.Offers)
		}
	}
	result := b.AdvanceTick()
	if len(result.Offers) != 1 || result.Offers[0].PartyB != "p2" {
		t.Fatalf("tick 3 result = %+v, want pairing after window growth", result)
	}
}

func TestDeterministicOlderFirstPairing(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "early", 100)
	mustJoin(t, b, "far", 500)
	mustJoin(t, b, "close", 140)
	result := b.AdvanceTick()
	if len(result.Offers) != 1 {
		t.Fatalf("offers = %+v, want one", result.Offers)
	}
	offer := result.Offers[0]
	if offer.PartyA != "early" || offer.PartyB != "close" {
		t.Fatalf("offer = %+v, want early paired with close", offer)
	}
	if _, ok := b.Ticket("far"); !ok {
		t.Fatal("far party missing after pairing others, want still queued")
	}
}

func TestWaitBudgetRemovesParty(t *testing.T) {
	b := impl.NewArenaPairingBoard(impl.PairingConfig{
		RosterSize:       3,
		InitialWindow:    10,
		WindowStep:       0,
		MaxWindow:        10,
		MaxWaitTicks:     2,
		ReservationTicks: 4,
		MaxPoolSize:      6,
	})
	mustJoin(t, b, "p1", 100)
	b.AdvanceTick()
	if _, ok := b.Ticket("p1"); !ok {
		t.Fatal("party removed before wait budget, want still waiting")
	}
	result := b.AdvanceTick()
	if len(result.Expired) != 1 || result.Expired[0] != "p1" {
		t.Fatalf("expired = %+v, want p1", result.Expired)
	}
	if _, ok := b.Ticket("p1"); ok {
		t.Fatal("party still waiting after wait budget, want gone")
	}
	if stats := b.PoolStats(); stats.TotalExpired != 1 {
		t.Fatalf("stats = %+v, want one expired party", stats)
	}
}

func TestBothConfirmSettlesMatch(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	result := b.AdvanceTick()
	matchID := result.Offers[0].MatchID
	first, err := b.Confirm(matchID, "p1")
	if err != nil {
		t.Fatalf("first confirm failed: %v", err)
	}
	if first.State != "reserved" || first.Confirmed != 1 {
		t.Fatalf("first confirm offer = %+v, want reserved with one confirmation", first)
	}
	second, err := b.Confirm(matchID, "p2")
	if err != nil {
		t.Fatalf("second confirm failed: %v", err)
	}
	if second.State != "confirmed" || second.Confirmed != 2 {
		t.Fatalf("settled offer = %+v, want confirmed by both", second)
	}
	for _, party := range []string{"p1", "p2"} {
		if _, ok := b.Ticket(party); ok {
			t.Fatalf("ticket %s found after settle, want removed", party)
		}
	}
	ticket := mustJoin(t, b, "p1", 120)
	if ticket.Sequence != 3 {
		t.Fatalf("rejoin sequence = %d, want 3", ticket.Sequence)
	}
	if stats := b.PoolStats(); stats.TotalMatches != 1 || stats.Reserved != 0 {
		t.Fatalf("stats = %+v, want one settled match no reservations", stats)
	}
}

func TestConfirmIdempotentAndMembership(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	matchID := b.AdvanceTick().Offers[0].MatchID
	if _, err := b.Confirm(matchID, "p1"); err != nil {
		t.Fatalf("first confirm failed: %v", err)
	}
	again, err := b.Confirm(matchID, "p1")
	if err != nil {
		t.Fatalf("repeat confirm failed: %v", err)
	}
	if again.Confirmed != 1 {
		t.Fatalf("repeat confirm count = %d, want still 1", again.Confirmed)
	}
	mustJoin(t, b, "p3", 300)
	if _, err := b.Confirm(matchID, "p3"); !errors.Is(err, impl.ErrNotInMatch) {
		t.Fatalf("outsider confirm error = %v, want ErrNotInMatch", err)
	}
	if _, err := b.Confirm("missing", "p1"); !errors.Is(err, impl.ErrUnknownMatch) {
		t.Fatalf("unknown match error = %v, want ErrUnknownMatch", err)
	}
}

func TestReservationExpiryReleasesBoth(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	result := b.AdvanceTick()
	matchID := result.Offers[0].MatchID
	if _, err := b.Confirm(matchID, "p1"); err != nil {
		t.Fatalf("confirm failed: %v", err)
	}
	for tick := 2; tick <= 4; tick++ {
		step := b.AdvanceTick()
		if len(step.Expired) != 0 {
			t.Fatalf("tick %d expired = %+v, want none before deadline", tick, step.Expired)
		}
	}
	step := b.AdvanceTick()
	if len(step.Expired) != 2 {
		t.Fatalf("expiry tick expired = %+v, want both parties", step.Expired)
	}
	offer, ok := b.Offer(matchID)
	if !ok || offer.State != "expired" {
		t.Fatalf("offer after expiry = %+v, %v; want expired", offer, ok)
	}
	if _, err := b.Confirm(matchID, "p2"); !errors.Is(err, impl.ErrMatchExpired) {
		t.Fatalf("confirm after expiry error = %v, want ErrMatchExpired", err)
	}
}

func TestConfirmAtExpiryBoundary(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	matchID := b.AdvanceTick().Offers[0].MatchID
	for i := 0; i < 3; i++ {
		b.AdvanceTick()
	}
	b.SetTick(5)
	if _, err := b.Confirm(matchID, "p1"); !errors.Is(err, impl.ErrMatchExpired) {
		t.Fatalf("confirm at expiry tick error = %v, want ErrMatchExpired", err)
	}
}

func TestLeaveRules(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	mustJoin(t, b, "p3", 400)
	b.AdvanceTick()
	if err := b.Leave("p1"); !errors.Is(err, impl.ErrReserved) {
		t.Fatalf("leave reserved error = %v, want ErrReserved", err)
	}
	if err := b.Leave("p3"); err != nil {
		t.Fatalf("leave queued failed: %v", err)
	}
	if _, ok := b.Ticket("p3"); ok {
		t.Fatal("ticket p3 found after leave, want gone")
	}
	if err := b.Leave("ghost"); !errors.Is(err, impl.ErrUnknownParty) {
		t.Fatalf("leave unknown error = %v, want ErrUnknownParty", err)
	}
}

func TestPoolFullAndSettlementFreesSlot(t *testing.T) {
	b := impl.NewArenaPairingBoard(impl.PairingConfig{
		RosterSize:       3,
		InitialWindow:    50,
		WindowStep:       20,
		MaxWindow:        200,
		MaxWaitTicks:     10,
		ReservationTicks: 4,
		MaxPoolSize:      3,
	})
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	mustJoin(t, b, "p3", 400)
	if _, err := b.Join("p4", 120, 3); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("full pool error = %v, want ErrPoolFull", err)
	}
	result := b.AdvanceTick()
	if len(result.Offers) != 1 {
		t.Fatalf("offers = %+v, want one", result.Offers)
	}
	matchID := result.Offers[0].MatchID
	if _, err := b.Join("p4", 120, 3); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("full pool after reserve error = %v, want ErrPoolFull", err)
	}
	if _, err := b.Confirm(matchID, "p1"); err != nil {
		t.Fatalf("confirm p1 failed: %v", err)
	}
	if _, err := b.Confirm(matchID, "p2"); err != nil {
		t.Fatalf("confirm p2 failed: %v", err)
	}
	if _, err := b.Join("p4", 120, 3); err != nil {
		t.Fatalf("join after settlement failed: %v", err)
	}
}

func TestConcurrentJoinRespectsPoolLimit(t *testing.T) {
	b := impl.NewArenaPairingBoard(impl.PairingConfig{
		RosterSize:       3,
		InitialWindow:    50,
		WindowStep:       20,
		MaxWindow:        200,
		MaxWaitTicks:     10,
		ReservationTicks: 4,
		MaxPoolSize:      8,
	})
	const workers = 20
	type joinResult struct {
		ticket impl.PartyTicket
		err    error
	}
	results := make(chan joinResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ticket, err := b.Join(fmt.Sprintf("party-%d", i), 100, 3)
			results <- joinResult{ticket: ticket, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	sequences := make(map[uint64]bool)
	for result := range results {
		switch {
		case result.err == nil:
			accepted++
			if sequences[result.ticket.Sequence] {
				t.Fatalf("duplicate sequence %d", result.ticket.Sequence)
			}
			sequences[result.ticket.Sequence] = true
		case errors.Is(result.err, impl.ErrPoolFull):
		default:
			t.Fatalf("concurrent join error = %v, want nil or ErrPoolFull", result.err)
		}
	}
	if accepted != 8 {
		t.Fatalf("accepted joins = %d, want exactly 8", accepted)
	}
	if stats := b.PoolStats(); stats.Queued != 8 {
		t.Fatalf("queued after race = %d, want 8", stats.Queued)
	}
}

func TestSnapshotRestorePreservesPoolAndMatches(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	mustJoin(t, b, "p2", 140)
	mustJoin(t, b, "p3", 400)
	mustJoin(t, b, "p4", 440)
	result := b.AdvanceTick()
	if len(result.Offers) != 2 {
		t.Fatalf("offers = %+v, want two", result.Offers)
	}
	matchID := result.Offers[0].MatchID
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPairingBoard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	offer, ok := restored.Offer(matchID)
	if !ok || offer.State != "reserved" {
		t.Fatalf("restored offer = %+v, %v; want reserved", offer, ok)
	}
	ticket, ok := restored.Ticket("p1")
	if !ok || !ticket.Reserved {
		t.Fatalf("restored ticket = %+v, %v; want reserved", ticket, ok)
	}
	next := mustJoin(t, restored, "p5", 160)
	if next.Sequence <= 4 {
		t.Fatalf("new sequence = %d, want greater than previous 4", next.Sequence)
	}
	restored.AdvanceTick()
	if _, err := restored.Confirm(matchID, "p1"); err != nil {
		t.Fatalf("confirm after restore failed: %v", err)
	}
	if _, err := restored.Confirm(matchID, "p2"); err != nil {
		t.Fatalf("second confirm after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newPairingBoard()
	mustJoin(t, b, "p1", 100)
	if _, err := b.Snapshot(); err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := b.Ticket("p1"); !ok {
		t.Fatal("ticket p1 missing after bad restore, want unchanged")
	}
}
