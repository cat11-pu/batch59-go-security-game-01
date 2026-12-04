package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-net-04"
)

var ikeNow = time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)

func newIkeArbiter() *impl.IkeChildSaArbiter {
	a := impl.NewIkeChildSaArbiter(impl.IkeConfig{
		MaxChildrenPerSA:  4,
		MaxProposals:      4,
		SPIRangeMin:       100,
		SPIRangeMax:       110,
		ChildLifetime:     10 * time.Minute,
		DrainWindow:       2 * time.Minute,
		AllowedEncryption: []string{"aes-256", "aes-128"},
		AllowedIntegrity:  []string{"sha-256"},
	})
	a.SetNow(ikeNow)
	return a
}

func registerPeer(t *testing.T, a *impl.IkeChildSaArbiter, peerID string, spi uint64) {
	t.Helper()
	if err := a.RegisterIkeSa(peerID, spi); err != nil {
		t.Fatalf("RegisterIkeSa(%q) failed: %v", peerID, err)
	}
}

func childRequest(childID string, messageID, inboundSPI uint64) impl.ChildRequest {
	return impl.ChildRequest{
		ChildID:   childID,
		PeerID:    "peer-a",
		MessageID: messageID,
		Proposals: []impl.Proposal{
			{Encryption: "aes-256", Integrity: "sha-256", Lifetime: 5 * time.Minute},
		},
		LocalTS:    []string{"10.0.0.0/24"},
		RemoteTS:   []string{"10.1.0.0/24"},
		InboundSPI: inboundSPI,
	}
}

func mustCreateChild(t *testing.T, a *impl.IkeChildSaArbiter, req impl.ChildRequest) impl.ChildResult {
	t.Helper()
	res, err := a.CreateChild(req)
	if err != nil {
		t.Fatalf("CreateChild(%q) failed: %v", req.ChildID, err)
	}
	return res
}

func TestRegisterIkeSaValidatesIdentityAndSPI(t *testing.T) {
	a := newIkeArbiter()
	if err := a.RegisterIkeSa("", 500); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterIkeSa("peer-a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero SPI error = %v, want ErrInvalidRequest", err)
	}
	registerPeer(t, a, "peer-a", 500)
	if err := a.RegisterIkeSa("peer-a", 501); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	if err := a.RegisterIkeSa("peer-b", 500); !errors.Is(err, impl.ErrSpiInUse) {
		t.Fatalf("duplicate SPI error = %v, want ErrSpiInUse", err)
	}
}

func TestCreateChildSelectsFirstSupportedProposal(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	req := childRequest("child-1", 1, 0)
	req.Proposals = []impl.Proposal{
		{Encryption: "aes-512", Integrity: "sha-256", Lifetime: 5 * time.Minute},
		{Encryption: "aes-128", Integrity: "sha-256", Lifetime: 20 * time.Minute},
	}
	res := mustCreateChild(t, a, req)
	if res.Child.Proposal.Encryption != "aes-128" || res.Child.Proposal.Integrity != "sha-256" {
		t.Fatalf("selected proposal = %+v, want aes-128 with sha-256", res.Child.Proposal)
	}
	if res.Child.Proposal.Lifetime != 10*time.Minute {
		t.Fatalf("effective lifetime = %v, want the 10 minute cap", res.Child.Proposal.Lifetime)
	}
	if !res.Child.ExpiresAt.Equal(ikeNow.Add(10 * time.Minute)) {
		t.Fatalf("expiry = %v, want %v", res.Child.ExpiresAt, ikeNow.Add(10*time.Minute))
	}
	if res.Child.State != "active" || res.Replayed {
		t.Fatalf("child = %+v, want a fresh active child", res.Child)
	}
}

func TestCreateChildRejectsUnsupportedAndExcessProposals(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	req := childRequest("child-1", 1, 0)
	req.Proposals = []impl.Proposal{{Encryption: "aes-512", Integrity: "sha-256", Lifetime: time.Minute}}
	if _, err := a.CreateChild(req); !errors.Is(err, impl.ErrNoProposal) {
		t.Fatalf("unsupported proposal error = %v, want ErrNoProposal", err)
	}
	req.Proposals = []impl.Proposal{{Encryption: "aes-256", Integrity: "sha-256", Lifetime: 0}}
	if _, err := a.CreateChild(req); !errors.Is(err, impl.ErrNoProposal) {
		t.Fatalf("zero lifetime proposal error = %v, want ErrNoProposal", err)
	}
	small := impl.NewIkeChildSaArbiter(impl.IkeConfig{
		MaxChildrenPerSA: 2, MaxProposals: 1, SPIRangeMin: 100, SPIRangeMax: 110,
		ChildLifetime: 10 * time.Minute, DrainWindow: time.Minute,
		AllowedEncryption: []string{"aes-256"}, AllowedIntegrity: []string{"sha-256"},
	})
	small.SetNow(ikeNow)
	registerPeer(t, small, "peer-a", 500)
	req = childRequest("child-1", 1, 0)
	req.Proposals = append(req.Proposals, impl.Proposal{Encryption: "aes-128", Integrity: "sha-256", Lifetime: time.Minute})
	if _, err := small.CreateChild(req); !errors.Is(err, impl.ErrProposalBudget) {
		t.Fatalf("proposal budget error = %v, want ErrProposalBudget", err)
	}
}

func TestCreateChildRejectsInvalidSelectors(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	req := childRequest("child-1", 1, 0)
	req.LocalTS = nil
	if _, err := a.CreateChild(req); !errors.Is(err, impl.ErrSelectorInvalid) {
		t.Fatalf("empty selector error = %v, want ErrSelectorInvalid", err)
	}
	req = childRequest("child-1", 1, 0)
	req.RemoteTS = []string{"10.1.0.0/33"}
	if _, err := a.CreateChild(req); !errors.Is(err, impl.ErrSelectorInvalid) {
		t.Fatalf("bad prefix error = %v, want ErrSelectorInvalid", err)
	}
	req = childRequest("child-1", 1, 0)
	req.LocalTS = []string{" "}
	if _, err := a.CreateChild(req); !errors.Is(err, impl.ErrSelectorInvalid) {
		t.Fatalf("blank selector error = %v, want ErrSelectorInvalid", err)
	}
}

func TestCreateChildAllocatesLowestFreeSPIs(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	first := mustCreateChild(t, a, childRequest("child-1", 1, 0))
	if first.Child.InboundSPI != 100 || first.Child.OutboundSPI != 101 {
		t.Fatalf("first SPIs = %d/%d, want 100/101", first.Child.InboundSPI, first.Child.OutboundSPI)
	}
	second := mustCreateChild(t, a, childRequest("child-2", 2, 0))
	if second.Child.InboundSPI != 102 || second.Child.OutboundSPI != 103 {
		t.Fatalf("second SPIs = %d/%d, want 102/103", second.Child.InboundSPI, second.Child.OutboundSPI)
	}
	if _, err := a.CreateChild(childRequest("child-3", 3, 100)); !errors.Is(err, impl.ErrSpiInUse) {
		t.Fatalf("used SPI error = %v, want ErrSpiInUse", err)
	}
	if _, err := a.CreateChild(childRequest("child-4", 4, 99)); !errors.Is(err, impl.ErrSPIOutOfRange) {
		t.Fatalf("out of range SPI error = %v, want ErrSPIOutOfRange", err)
	}
}

func TestMessageIdentifierMustIncrease(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	mustCreateChild(t, a, childRequest("child-2", 2, 0))
	if _, err := a.CreateChild(childRequest("child-1", 1, 0)); !errors.Is(err, impl.ErrMessageStale) {
		t.Fatalf("stale message error = %v, want ErrMessageStale", err)
	}
	if stats := a.Stats(); stats.StaleMessages != 1 {
		t.Fatalf("stale messages = %d, want 1", stats.StaleMessages)
	}
}

func TestRepeatedMessageReturnsEarlierOutcome(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	req := childRequest("child-1", 2, 0)
	first := mustCreateChild(t, a, req)
	replay := mustCreateChild(t, a, req)
	if !replay.Replayed || replay.Child.ChildID != first.Child.ChildID || replay.Child.InboundSPI != first.Child.InboundSPI {
		t.Fatalf("replay = %+v, want earlier child %q", replay, first.Child.ChildID)
	}
	other := childRequest("child-other", 2, 0)
	if _, err := a.CreateChild(other); !errors.Is(err, impl.ErrMessageConflict) {
		t.Fatalf("conflicting message error = %v, want ErrMessageConflict", err)
	}
	if len(a.PeerChildren("peer-a")) != 1 {
		t.Fatalf("peer children = %d, want 1", len(a.PeerChildren("peer-a")))
	}
}

func TestChildBudgetLimitsPeerChildren(t *testing.T) {
	a := impl.NewIkeChildSaArbiter(impl.IkeConfig{
		MaxChildrenPerSA: 1, MaxProposals: 2, SPIRangeMin: 100, SPIRangeMax: 110,
		ChildLifetime: 10 * time.Minute, DrainWindow: time.Minute,
		AllowedEncryption: []string{"aes-256"}, AllowedIntegrity: []string{"sha-256"},
	})
	a.SetNow(ikeNow)
	registerPeer(t, a, "peer-a", 500)
	mustCreateChild(t, a, childRequest("child-1", 1, 0))
	if _, err := a.CreateChild(childRequest("child-2", 2, 0)); !errors.Is(err, impl.ErrChildBudget) {
		t.Fatalf("second child error = %v, want ErrChildBudget", err)
	}
}

func TestRekeyNarrowsSelectorsAndDrainsOldChild(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	mustCreateChild(t, a, childRequest("child-1", 1, 0))
	rekey := childRequest("child-2", 2, 0)
	rekey.LocalTS = []string{"10.0.0.0/25"}
	res, err := a.RekeyChild("child-1", rekey)
	if err != nil {
		t.Fatalf("RekeyChild failed: %v", err)
	}
	if res.Child.State != "active" || res.Child.LocalTS[0] != "10.0.0.0/25" {
		t.Fatalf("rekeyed child = %+v, want active narrower child", res.Child)
	}
	old, ok := a.Child("child-1")
	if !ok || old.State != "draining" || !old.DrainUntil.Equal(ikeNow.Add(2*time.Minute)) {
		t.Fatalf("old child = %+v/%v, want draining until %v", old, ok, ikeNow.Add(2*time.Minute))
	}
	widen := childRequest("child-3", 3, 0)
	widen.LocalTS = []string{"10.0.0.0/16"}
	if _, err := a.RekeyChild("child-2", widen); !errors.Is(err, impl.ErrSelectorWiden) {
		t.Fatalf("widened rekey error = %v, want ErrSelectorWiden", err)
	}
}

func TestRekeyRejectsDrainingAndUnknownChildren(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	mustCreateChild(t, a, childRequest("child-1", 1, 0))
	if _, err := a.RekeyChild("child-1", childRequest("child-2", 2, 0)); err != nil {
		t.Fatalf("first rekey failed: %v", err)
	}
	if _, err := a.RekeyChild("child-1", childRequest("child-3", 3, 0)); !errors.Is(err, impl.ErrRekeyInFlight) {
		t.Fatalf("second rekey error = %v, want ErrRekeyInFlight", err)
	}
	if _, err := a.RekeyChild("missing", childRequest("child-4", 4, 0)); !errors.Is(err, impl.ErrChildNotFound) {
		t.Fatalf("unknown rekey error = %v, want ErrChildNotFound", err)
	}
}

func TestDeleteChildFreesSPIs(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	first := mustCreateChild(t, a, childRequest("child-1", 1, 0))
	if err := a.DeleteChild("child-1", 2); err != nil {
		t.Fatalf("DeleteChild failed: %v", err)
	}
	if _, ok := a.Child("child-1"); ok {
		t.Fatal("deleted child is still queryable")
	}
	second := mustCreateChild(t, a, childRequest("child-2", 3, 0))
	if second.Child.InboundSPI != first.Child.InboundSPI || second.Child.OutboundSPI != first.Child.OutboundSPI {
		t.Fatalf("reused SPIs = %d/%d, want %d/%d", second.Child.InboundSPI, second.Child.OutboundSPI, first.Child.InboundSPI, first.Child.OutboundSPI)
	}
	if err := a.DeleteChild("missing", 4); !errors.Is(err, impl.ErrChildNotFound) {
		t.Fatalf("unknown delete error = %v, want ErrChildNotFound", err)
	}
}

func TestExpireDueMovesThroughDraining(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	mustCreateChild(t, a, childRequest("child-1", 1, 0))
	a.SetNow(ikeNow.Add(5 * time.Minute))
	if n := a.ExpireDue(); n != 1 {
		t.Fatalf("first expiry count = %d, want 1", n)
	}
	if child, ok := a.Child("child-1"); !ok || child.State != "draining" {
		t.Fatalf("expired child = %+v/%v, want draining", child, ok)
	}
	a.SetNow(ikeNow.Add(7 * time.Minute))
	if n := a.ExpireDue(); n != 1 {
		t.Fatalf("second expiry count = %d, want 1", n)
	}
	if _, ok := a.Child("child-1"); ok {
		t.Fatal("drained child is still queryable")
	}
	if n := a.ExpireDue(); n != 0 {
		t.Fatalf("third expiry count = %d, want 0", n)
	}
	if stats := a.Stats(); stats.Expired != 2 {
		t.Fatalf("expired count = %d, want 2 transitions", stats.Expired)
	}
}

func TestConcurrentCreateWithSameMessageHasSingleEffect(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	req := childRequest("child-1", 1, 0)
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan impl.ChildResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := a.CreateChild(req)
			results <- res
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent create error = %v, want nil", err)
		}
	}
	fresh := 0
	for res := range results {
		if !res.Replayed {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("non-replayed results = %d, want exactly 1", fresh)
	}
	if children := a.PeerChildren("peer-a"); len(children) != 1 {
		t.Fatalf("children = %d, want 1", len(children))
	}
}

func TestConcurrentLastChildSlotHasSingleWinner(t *testing.T) {
	a := impl.NewIkeChildSaArbiter(impl.IkeConfig{
		MaxChildrenPerSA: 1, MaxProposals: 2, SPIRangeMin: 100, SPIRangeMax: 110,
		ChildLifetime: 10 * time.Minute, DrainWindow: time.Minute,
		AllowedEncryption: []string{"aes-256"}, AllowedIntegrity: []string{"sha-256"},
	})
	a.SetNow(ikeNow)
	registerPeer(t, a, "peer-a", 500)
	reqs := []impl.ChildRequest{
		childRequest("child-a", 1, 0),
		childRequest("child-b", 2, 0),
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(reqs))
	for _, req := range reqs {
		req := req
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.CreateChild(req)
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
		case errors.Is(err, impl.ErrChildBudget), errors.Is(err, impl.ErrMessageStale):
		default:
			t.Fatalf("concurrent slot error = %v, want nil, ErrChildBudget or ErrMessageStale", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted creates = %d, want exactly 1", accepted)
	}
	if children := a.PeerChildren("peer-a"); len(children) != 1 {
		t.Fatalf("children = %d, want 1", len(children))
	}
}

func TestSnapshotRestorePreservesWatermarkAndDrainingChild(t *testing.T) {
	a := newIkeArbiter()
	registerPeer(t, a, "peer-a", 500)
	mustCreateChild(t, a, childRequest("child-1", 1, 0))
	rekey := childRequest("child-2", 2, 0)
	rekey.LocalTS = []string{"10.0.0.0/25"}
	if _, err := a.RekeyChild("child-1", rekey); err != nil {
		t.Fatalf("RekeyChild failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newIkeArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if old, ok := restored.Child("child-1"); !ok || old.State != "draining" {
		t.Fatalf("restored old child = %+v/%v, want draining", old, ok)
	}
	if _, err := restored.CreateChild(childRequest("child-3", 2, 0)); !errors.Is(err, impl.ErrMessageConflict) {
		t.Fatalf("watermark after restore error = %v, want ErrMessageConflict", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if child, ok := restored.Child("child-2"); !ok || child.State != "active" {
		t.Fatalf("child after rejected restore = %+v/%v, want active", child, ok)
	}
}
