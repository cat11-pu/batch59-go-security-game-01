package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-net-02"
)

var keyNow = time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)

func newKeychain() *impl.TcpAoKeychainGuard {
	g := impl.NewTcpAoKeychainGuard(impl.KeychainConfig{
		MaxPeers:        4,
		MaxKeysPerPeer:  4,
		RotationOverlap: 10 * time.Second,
		ReplayWindow:    4,
		MinKeyMaterial:  4,
	})
	g.SetNow(keyNow)
	return g
}

func addPeer(t *testing.T, g *impl.TcpAoKeychainGuard, peerID string) {
	t.Helper()
	if err := g.AddPeer(peerID); err != nil {
		t.Fatalf("AddPeer(%q) failed: %v", peerID, err)
	}
}

func addKey(t *testing.T, g *impl.TcpAoKeychainGuard, peerID string, keyID uint32, material string) impl.KeyState {
	t.Helper()
	st, err := g.AddKey(peerID, impl.KeySpec{KeyID: keyID, Material: material, Algorithm: "hmac-sha256"})
	if err != nil {
		t.Fatalf("AddKey(%q,%d) failed: %v", peerID, keyID, err)
	}
	return st
}

func activate(t *testing.T, g *impl.TcpAoKeychainGuard, peerID string, keyID uint32) impl.KeyState {
	t.Helper()
	st, err := g.ActivateSendKey(peerID, keyID)
	if err != nil {
		t.Fatalf("ActivateSendKey(%q,%d) failed: %v", peerID, keyID, err)
	}
	return st
}

func TestAddPeerAndKeyRegisterPending(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	st := addKey(t, g, "peer-a", 7, "material-seven")
	if st.Status != impl.KeyPending {
		t.Fatalf("status = %q, want pending", st.Status)
	}
	if st.KeyID != 7 || st.Algorithm != "hmac-sha256" {
		t.Fatalf("key state = %+v, want key 7 hmac-sha256", st)
	}
	if st.Fingerprint == "" || st.Fingerprint == "material-seven" {
		t.Fatalf("fingerprint = %q, want opaque digest", st.Fingerprint)
	}
	if st.SendAllowed || st.ReceiveAllowed {
		t.Fatalf("pending key permits traffic: %+v", st)
	}
	if got := g.PeerCount(); got != 1 {
		t.Fatalf("peer count = %d, want 1", got)
	}
	if got := g.KeyCount("peer-a"); got != 1 {
		t.Fatalf("key count = %d, want 1", got)
	}
}

func TestAddPeerAndKeyValidation(t *testing.T) {
	g := newKeychain()
	if err := g.AddPeer(" "); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank peer error = %v, want ErrInvalidPeer", err)
	}
	addPeer(t, g, "peer-a")
	if err := g.AddPeer("peer-a"); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	if _, err := g.AddKey("peer-missing", impl.KeySpec{KeyID: 1, Material: "material-one"}); !errors.Is(err, impl.ErrPeerNotFound) {
		t.Fatalf("missing peer error = %v, want ErrPeerNotFound", err)
	}
	if _, err := g.AddKey("peer-a", impl.KeySpec{KeyID: 0, Material: "material-zero"}); !errors.Is(err, impl.ErrInvalidKeyID) {
		t.Fatalf("zero key id error = %v, want ErrInvalidKeyID", err)
	}
	if _, err := g.AddKey("peer-a", impl.KeySpec{KeyID: 1, Material: "abc"}); !errors.Is(err, impl.ErrWeakKey) {
		t.Fatalf("weak key error = %v, want ErrWeakKey", err)
	}
	if _, err := g.AddKey("peer-a", impl.KeySpec{KeyID: 1, Material: "material-one", Algorithm: "md5"}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("bad algorithm error = %v, want ErrInvalidKey", err)
	}
	addKey(t, g, "peer-a", 1, "material-one")
	if _, err := g.AddKey("peer-a", impl.KeySpec{KeyID: 1, Material: "material-other"}); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if _, err := g.AddKey("peer-a", impl.KeySpec{KeyID: 2, Material: "material-one"}); !errors.Is(err, impl.ErrDuplicateMaterial) {
		t.Fatalf("duplicate material error = %v, want ErrDuplicateMaterial", err)
	}
}

func TestActivateRotatesPrimaryToSecondary(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	addKey(t, g, "peer-a", 2, "material-two")
	st := activate(t, g, "peer-a", 1)
	if st.Status != impl.KeyPrimary || !st.SendAllowed || !st.ReceiveAllowed {
		t.Fatalf("first activation = %+v, want primary send/receive", st)
	}
	st = activate(t, g, "peer-a", 2)
	if st.Status != impl.KeyPrimary || !st.SendAllowed {
		t.Fatalf("second activation = %+v, want primary send", st)
	}
	p, ok := g.Peer("peer-a")
	if !ok || p.PrimaryKeyID != 2 {
		t.Fatalf("peer state = %+v ok=%v, want primary 2", p, ok)
	}
	for _, k := range p.Keys {
		if k.KeyID != 1 {
			continue
		}
		if k.Status != impl.KeySecondary || k.SendAllowed || !k.ReceiveAllowed {
			t.Fatalf("old key state = %+v, want receive-only secondary", k)
		}
		wantExpiry := keyNow.Add(10 * time.Second)
		if !k.ExpiresAt.Equal(wantExpiry) {
			t.Fatalf("secondary expiry = %v, want %v", k.ExpiresAt, wantExpiry)
		}
	}
}

func TestActivateIsIdempotentAndRejectsExpired(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	addKey(t, g, "peer-a", 2, "material-two")
	activate(t, g, "peer-a", 1)
	again := activate(t, g, "peer-a", 1)
	if again.Status != impl.KeyPrimary || !again.SendAllowed {
		t.Fatalf("idempotent activation = %+v, want primary", again)
	}
	if got := g.KeyCount("peer-a"); got != 2 {
		t.Fatalf("key count after idempotent activation = %d, want 2", got)
	}
	activate(t, g, "peer-a", 2)
	g.SetNow(keyNow.Add(10 * time.Second))
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("expired sweep = %d, want 1", got)
	}
	if _, err := g.ActivateSendKey("peer-a", 1); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("activate expired error = %v, want ErrKeyRetired", err)
	}
	if _, err := g.ActivateSendKey("peer-a", 99); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("activate missing error = %v, want ErrKeyNotFound", err)
	}
}

func TestSignSegmentRules(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	if _, err := g.SignSegment("peer-a", 1, 1, []byte("payload")); !errors.Is(err, impl.ErrNoSendKey) {
		t.Fatalf("sign without primary error = %v, want ErrNoSendKey", err)
	}
	activate(t, g, "peer-a", 1)
	if _, err := g.SignSegment("peer-a", 1, 0, []byte("payload")); !errors.Is(err, impl.ErrInvalidSequence) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidSequence", err)
	}
	if _, err := g.SignSegment("peer-a", 1, 1, nil); !errors.Is(err, impl.ErrInvalidPayload) {
		t.Fatalf("empty payload error = %v, want ErrInvalidPayload", err)
	}
	auth, err := g.SignSegment("peer-a", 1, 5, []byte("payload"))
	if err != nil {
		t.Fatalf("SignSegment failed: %v", err)
	}
	if auth.PeerID != "peer-a" || auth.KeyID != 1 || auth.Seq != 5 || auth.MAC == "" {
		t.Fatalf("auth = %+v, want peer-a key 1 seq 5 with mac", auth)
	}
	if _, err := g.SignSegment("peer-a", 1, 5, []byte("payload")); !errors.Is(err, impl.ErrInvalidSequence) {
		t.Fatalf("reused sequence error = %v, want ErrInvalidSequence", err)
	}
}

func TestVerifyAcceptsPrimaryAndSecondary(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	addKey(t, g, "peer-a", 2, "material-two")
	activate(t, g, "peer-a", 1)
	first, err := g.SignSegment("peer-a", 1, 5, []byte("one"))
	if err != nil {
		t.Fatalf("sign with first key failed: %v", err)
	}
	activate(t, g, "peer-a", 2)
	res, err := g.VerifySegment("peer-a", first, []byte("one"))
	if err != nil {
		t.Fatalf("verify secondary failed: %v", err)
	}
	if res.KeyID != 1 || res.Seq != 5 || res.Status != impl.KeySecondary {
		t.Fatalf("secondary verify = %+v, want key 1 seq 5 secondary", res)
	}
	second, err := g.SignSegment("peer-a", 2, 3, []byte("two"))
	if err != nil {
		t.Fatalf("sign with second key failed: %v", err)
	}
	res, err = g.VerifySegment("peer-a", second, []byte("two"))
	if err != nil {
		t.Fatalf("verify primary failed: %v", err)
	}
	if res.KeyID != 2 || res.Status != impl.KeyPrimary {
		t.Fatalf("primary verify = %+v, want key 2 primary", res)
	}
}

func TestVerifyMACMismatchDoesNotAdvanceWindow(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	activate(t, g, "peer-a", 1)
	auth, err := g.SignSegment("peer-a", 1, 5, []byte("payload"))
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	tampered := auth
	tampered.MAC = "deadbeef"
	if _, err := g.VerifySegment("peer-a", tampered, []byte("payload")); !errors.Is(err, impl.ErrMACMismatch) {
		t.Fatalf("tampered mac error = %v, want ErrMACMismatch", err)
	}
	if _, err := g.VerifySegment("peer-a", auth, []byte("payload")); err != nil {
		t.Fatalf("original verify after mismatch failed: %v", err)
	}
	if _, err := g.VerifySegment("peer-a", auth, []byte("payload")); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("duplicate verify error = %v, want ErrReplay", err)
	}
}

func TestVerifyReplayWindow(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	activate(t, g, "peer-a", 1)
	seqs := []uint64{5, 6, 10}
	auths := make([]impl.SegmentAuth, 0, len(seqs))
	for _, seq := range seqs {
		auth, err := g.SignSegment("peer-a", 1, seq, []byte("payload"))
		if err != nil {
			t.Fatalf("sign seq %d failed: %v", seq, err)
		}
		auths = append(auths, auth)
	}
	for _, auth := range auths {
		if _, err := g.VerifySegment("peer-a", auth, []byte("payload")); err != nil {
			t.Fatalf("verify seq %d failed: %v", auth.Seq, err)
		}
	}
	if _, err := g.VerifySegment("peer-a", auths[0], []byte("payload")); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("old seq error = %v, want ErrReplay", err)
	}
	if _, err := g.VerifySegment("peer-a", auths[1], []byte("payload")); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("windowed seq error = %v, want ErrReplay", err)
	}
}

func TestRetireAndRemoveKeys(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	addKey(t, g, "peer-a", 2, "material-two")
	addKey(t, g, "peer-a", 3, "material-three")
	activate(t, g, "peer-a", 1)
	if _, err := g.RetireKey("peer-a", 1); !errors.Is(err, impl.ErrPrimaryKey) {
		t.Fatalf("retire primary error = %v, want ErrPrimaryKey", err)
	}
	st, err := g.RetireKey("peer-a", 2)
	if err != nil || st.Status != impl.KeyRetired || st.ReceiveAllowed {
		t.Fatalf("retire pending = %+v, %v; want retired and receive-denied", st, err)
	}
	removed, err := g.RemoveKey("peer-a", 3)
	if err != nil || !removed {
		t.Fatalf("remove pending = %v, %v; want true, nil", removed, err)
	}
	if got := g.KeyCount("peer-a"); got != 1 {
		t.Fatalf("key count after remove = %d, want 1", got)
	}
	if removed, err := g.RemoveKey("peer-a", 3); err != nil || removed {
		t.Fatalf("repeat remove = %v, %v; want false, nil", removed, err)
	}
}

func TestSweepExpiredAtBoundary(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	addKey(t, g, "peer-a", 2, "material-two")
	activate(t, g, "peer-a", 1)
	old, err := g.SignSegment("peer-a", 1, 1, []byte("payload"))
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	activate(t, g, "peer-a", 2)
	g.SetNow(keyNow.Add(10 * time.Second))
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("sweep at boundary = %d, want 1", got)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("second sweep = %d, want 0", got)
	}
	if _, err := g.VerifySegment("peer-a", old, []byte("payload")); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("verify expired error = %v, want ErrKeyRetired", err)
	}
	p, _ := g.Peer("peer-a")
	for _, k := range p.Keys {
		if k.KeyID == 1 && k.Status != impl.KeyExpired {
			t.Fatalf("old key status = %q, want expired", k.Status)
		}
	}
}

func TestSecondRotationRetiresOlderKey(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	for id := uint32(1); id <= 3; id++ {
		addKey(t, g, "peer-a", id, "material-"+string(rune('a'+id)))
	}
	activate(t, g, "peer-a", 1)
	activate(t, g, "peer-a", 2)
	activate(t, g, "peer-a", 3)
	p, ok := g.Peer("peer-a")
	if !ok || p.PrimaryKeyID != 3 {
		t.Fatalf("peer = %+v ok=%v, want primary 3", p, ok)
	}
	statuses := map[uint32]string{}
	for _, k := range p.Keys {
		statuses[k.KeyID] = k.Status
	}
	if statuses[1] != impl.KeyRetired || statuses[2] != impl.KeySecondary || statuses[3] != impl.KeyPrimary {
		t.Fatalf("statuses = %v, want retired/secondary/primary", statuses)
	}
}

func TestSnapshotRestorePreservesKeychain(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addPeer(t, g, "peer-b")
	addKey(t, g, "peer-a", 1, "material-one")
	addKey(t, g, "peer-a", 2, "material-two")
	activate(t, g, "peer-a", 1)
	activate(t, g, "peer-a", 2)
	if _, err := g.SignSegment("peer-a", 2, 4, []byte("payload")); err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newKeychain()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.PeerCount(); got != 2 {
		t.Fatalf("restored peer count = %d, want 2", got)
	}
	p, ok := restored.Peer("peer-a")
	if !ok || p.PrimaryKeyID != 2 {
		t.Fatalf("restored peer = %+v ok=%v, want primary 2", p, ok)
	}
	for _, k := range p.Keys {
		switch k.KeyID {
		case 1:
			if k.Status != impl.KeySecondary || k.SendAllowed {
				t.Fatalf("restored old key = %+v, want receive-only secondary", k)
			}
		case 2:
			if k.Status != impl.KeyPrimary || k.HighestSeq != 4 {
				t.Fatalf("restored primary = %+v, want primary with seq 4", k)
			}
		}
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "keep")
	addKey(t, g, "keep", 1, "material-keep")
	activate(t, g, "keep", 1)
	if err := g.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := g.PeerCount(); got != 1 {
		t.Fatalf("peer count after bad restore = %d, want 1", got)
	}
	p, ok := g.Peer("keep")
	if !ok || p.PrimaryKeyID != 1 {
		t.Fatalf("state after bad restore = %+v ok=%v, want primary 1", p, ok)
	}
}

func TestConcurrentVerifySingleWinner(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	addKey(t, g, "peer-a", 1, "material-one")
	activate(t, g, "peer-a", 1)
	auth, err := g.SignSegment("peer-a", 1, 9, []byte("payload"))
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.VerifySegment("peer-a", auth, []byte("payload"))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrReplay):
		default:
			t.Fatalf("concurrent verify error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("verify winners = %d, want 1", wins)
	}
}

func TestConcurrentAddKeySingleWinner(t *testing.T) {
	g := newKeychain()
	addPeer(t, g, "peer-a")
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := g.AddKey("peer-a", impl.KeySpec{KeyID: 7, Material: "material-" + string(rune('a'+n))})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrKeyExists):
		default:
			t.Fatalf("concurrent add error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("add winners = %d, want 1", wins)
	}
	if got := g.KeyCount("peer-a"); got != 1 {
		t.Fatalf("key count = %d, want 1", got)
	}
}
