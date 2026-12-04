package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch59-go-safety-sys-01"
)

var keyringNow = time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)

func newKeyTree(maxKeys, maxLinks, maxDepth int) *impl.KeyringGrantTree {
	tree := impl.NewKeyringGrantTree(impl.KeyringConfig{
		MaxKeys:            maxKeys,
		MaxLinksPerKeyring: maxLinks,
		MaxDepth:           maxDepth,
	})
	tree.SetNow(keyringNow)
	return tree
}

func mustKeyring(t *testing.T, tree *impl.KeyringGrantTree, description string) impl.KeyInfo {
	t.Helper()
	info, err := tree.CreateKeyring(description)
	if err != nil {
		t.Fatalf("CreateKeyring(%q) failed: %v", description, err)
	}
	return info
}

func mustKey(t *testing.T, tree *impl.KeyringGrantTree, kind, description, payload string) impl.KeyInfo {
	t.Helper()
	info, err := tree.AddKey(kind, description, payload)
	if err != nil {
		t.Fatalf("AddKey(%q, %q) failed: %v", kind, description, err)
	}
	return info
}

func TestCreateKeyringAndAddKeyValidate(t *testing.T) {
	tree := newKeyTree(2, 0, 0)
	if _, err := tree.CreateKeyring(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank keyring description error = %v, want ErrInvalidRequest", err)
	}
	ring := mustKeyring(t, tree, "ring")
	if !ring.Keyring || ring.Kind != "keyring" || ring.Permissions != impl.PermAll {
		t.Fatalf("keyring info = %+v, want a keyring with the full mask", ring)
	}
	if !ring.CreatedAt.Equal(keyringNow) {
		t.Fatalf("keyring created at = %v, want %v", ring.CreatedAt, keyringNow)
	}
	if _, err := tree.AddKey("", "key-one", "payload"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank kind error = %v, want ErrInvalidRequest", err)
	}
	if _, err := tree.AddKey("secret", " ", "payload"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank description error = %v, want ErrInvalidRequest", err)
	}
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if key.Keyring || key.Kind != "secret" || key.Permissions != impl.PermAll {
		t.Fatalf("key info = %+v, want a plain key with the full mask", key)
	}
	if _, err := tree.AddKey("secret", "key-two", "other"); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("key budget error = %v, want ErrKeyBudget", err)
	}
	if _, ok := tree.Describe("key-missing"); ok {
		t.Fatal("Describe found an unknown key")
	}
	described, ok := tree.Describe(key.KeyID)
	if !ok || described.Description != "key-one" || described.Permissions != impl.PermAll {
		t.Fatalf("Describe = %+v/%v, want key-one", described, ok)
	}
	if stats := tree.Stats(); stats.Keys != 2 || stats.Keyrings != 1 || stats.Links != 0 {
		t.Fatalf("stats = %+v, want two keys and one keyring", stats)
	}
}

func TestSetPermissionsControlsRead(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	mustKeyring(t, tree, "ring")
	key := mustKey(t, tree, "secret", "key-one", "hunter2")
	if err := tree.SetPermissions(key.KeyID, impl.PermView); err != nil {
		t.Fatalf("SetPermissions failed: %v", err)
	}
	if _, err := tree.Read(key.KeyID); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("read without the read bit error = %v, want ErrPermissionDenied", err)
	}
	if err := tree.SetPermissions(key.KeyID, impl.PermAll); err != nil {
		t.Fatalf("SetPermissions restore failed: %v", err)
	}
	payload, err := tree.Read(key.KeyID)
	if err != nil || payload != "hunter2" {
		t.Fatalf("Read = %q/%v, want hunter2", payload, err)
	}
	if err := tree.SetPermissions("key-missing", impl.PermAll); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key error = %v, want ErrKeyNotFound", err)
	}
	if err := tree.Revoke(key.KeyID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := tree.SetPermissions(key.KeyID, impl.PermAll); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("permissions on a revoked key error = %v, want ErrKeyRevoked", err)
	}
}

func TestLinkAndUnlinkMembership(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	ring := mustKeyring(t, tree, "ring")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if err := tree.Link(ring.KeyID, key.KeyID); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	found, err := tree.Resolve(ring.KeyID, "key-one")
	if err != nil || found.KeyID != key.KeyID {
		t.Fatalf("Resolve = %+v/%v, want %q", found, err, key.KeyID)
	}
	if err := tree.Link(ring.KeyID, key.KeyID); err != nil {
		t.Fatalf("duplicate Link failed: %v", err)
	}
	if stats := tree.Stats(); stats.Links != 1 {
		t.Fatalf("links after duplicate link = %d, want 1", stats.Links)
	}
	if err := tree.Unlink(ring.KeyID, key.KeyID); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if _, err := tree.Resolve(ring.KeyID, "key-one"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("resolve after unlink error = %v, want ErrKeyNotFound", err)
	}
	if err := tree.Unlink(ring.KeyID, key.KeyID); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("second unlink error = %v, want ErrLinkNotFound", err)
	}
	if err := tree.Link("key-missing", key.KeyID); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown keyring error = %v, want ErrKeyNotFound", err)
	}
	if err := tree.Link(ring.KeyID, "key-missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown child error = %v, want ErrKeyNotFound", err)
	}
	if err := tree.Link(key.KeyID, ring.KeyID); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("plain key as parent error = %v, want ErrInvalidRequest", err)
	}
}

func TestLinkRequiresPermissions(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	ring := mustKeyring(t, tree, "ring")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if err := tree.SetPermissions(ring.KeyID, impl.PermRead|impl.PermWrite); err != nil {
		t.Fatalf("SetPermissions failed: %v", err)
	}
	if err := tree.Link(ring.KeyID, key.KeyID); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("link without the link bit error = %v, want ErrPermissionDenied", err)
	}
	if err := tree.SetPermissions(ring.KeyID, impl.PermLink); err != nil {
		t.Fatalf("SetPermissions failed: %v", err)
	}
	if err := tree.Link(ring.KeyID, key.KeyID); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("link without the write bit error = %v, want ErrPermissionDenied", err)
	}
	if err := tree.SetPermissions(ring.KeyID, impl.PermAll); err != nil {
		t.Fatalf("SetPermissions restore failed: %v", err)
	}
	if err := tree.Link(ring.KeyID, key.KeyID); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if err := tree.Revoke(key.KeyID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := tree.Link(ring.KeyID, key.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("link of a revoked child error = %v, want ErrKeyRevoked", err)
	}
}

func TestLinkRejectsCycles(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	a := mustKeyring(t, tree, "ring-a")
	b := mustKeyring(t, tree, "ring-b")
	c := mustKeyring(t, tree, "ring-c")
	if err := tree.Link(a.KeyID, b.KeyID); err != nil {
		t.Fatalf("Link a->b failed: %v", err)
	}
	if err := tree.Link(b.KeyID, a.KeyID); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("Link b->a error = %v, want ErrCycle", err)
	}
	if err := tree.Link(a.KeyID, a.KeyID); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("self link error = %v, want ErrCycle", err)
	}
	if err := tree.Link(a.KeyID, c.KeyID); err != nil {
		t.Fatalf("Link a->c failed: %v", err)
	}
	if err := tree.Link(c.KeyID, a.KeyID); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("Link c->a error = %v, want ErrCycle", err)
	}
	if err := tree.Link(b.KeyID, c.KeyID); err != nil {
		t.Fatalf("Link b->c failed: %v", err)
	}
	if stats := tree.Stats(); stats.Links != 3 {
		t.Fatalf("links = %d, want 3 after the accepted links", stats.Links)
	}
}

func TestLinkEnforcesDepthBudget(t *testing.T) {
	tree := newKeyTree(0, 0, 2)
	a := mustKeyring(t, tree, "ring-a")
	b := mustKeyring(t, tree, "ring-b")
	c := mustKeyring(t, tree, "ring-c")
	d := mustKeyring(t, tree, "ring-d")
	if err := tree.Link(a.KeyID, b.KeyID); err != nil {
		t.Fatalf("Link a->b failed: %v", err)
	}
	if err := tree.Link(b.KeyID, c.KeyID); err != nil {
		t.Fatalf("Link b->c failed: %v", err)
	}
	if err := tree.Link(c.KeyID, d.KeyID); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("over-deep link error = %v, want ErrDepthBudget", err)
	}
	if stats := tree.Stats(); stats.Links != 2 {
		t.Fatalf("links after rejected deep link = %d, want 2", stats.Links)
	}
	if err := tree.Link(a.KeyID, c.KeyID); err != nil {
		t.Fatalf("Link a->c failed: %v", err)
	}
	if err := tree.Link(c.KeyID, d.KeyID); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("merged path still too deep error = %v, want ErrDepthBudget", err)
	}
}

func TestLinkBudgetPerKeyring(t *testing.T) {
	tree := newKeyTree(0, 1, 0)
	ring := mustKeyring(t, tree, "ring")
	first := mustKey(t, tree, "secret", "key-one", "one")
	second := mustKey(t, tree, "secret", "key-two", "two")
	if err := tree.Link(ring.KeyID, first.KeyID); err != nil {
		t.Fatalf("first Link failed: %v", err)
	}
	if err := tree.Link(ring.KeyID, second.KeyID); !errors.Is(err, impl.ErrLinkBudget) {
		t.Fatalf("second Link error = %v, want ErrLinkBudget", err)
	}
	if stats := tree.Stats(); stats.Links != 1 {
		t.Fatalf("links = %d, want 1", stats.Links)
	}
	if err := tree.Unlink(ring.KeyID, first.KeyID); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if err := tree.Link(ring.KeyID, second.KeyID); err != nil {
		t.Fatalf("Link after freeing a slot failed: %v", err)
	}
}

func TestRevokeCascadesToDescendants(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	root := mustKeyring(t, tree, "root")
	sub := mustKeyring(t, tree, "sub")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if err := tree.Link(root.KeyID, sub.KeyID); err != nil {
		t.Fatalf("Link root->sub failed: %v", err)
	}
	if err := tree.Link(sub.KeyID, key.KeyID); err != nil {
		t.Fatalf("Link sub->key failed: %v", err)
	}
	if err := tree.Revoke(root.KeyID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	for _, id := range []string{root.KeyID, sub.KeyID, key.KeyID} {
		info, ok := tree.Describe(id)
		if !ok || !info.Revoked {
			t.Fatalf("key %q after cascade = %+v/%v, want revoked", id, info, ok)
		}
	}
	if _, err := tree.Read(key.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("read of cascaded key error = %v, want ErrKeyRevoked", err)
	}
	if err := tree.Revoke(root.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("second revoke error = %v, want ErrKeyRevoked", err)
	}
	if stats := tree.Stats(); stats.Revoked != 3 {
		t.Fatalf("revoked count = %d, want 3", stats.Revoked)
	}
}

func TestRevokeBlocksReadLinkResolve(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	ring := mustKeyring(t, tree, "ring")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if err := tree.Link(ring.KeyID, key.KeyID); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if err := tree.Revoke(key.KeyID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := tree.Read(key.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("revoked read error = %v, want ErrKeyRevoked", err)
	}
	if err := tree.Link(ring.KeyID, key.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("revoked link error = %v, want ErrKeyRevoked", err)
	}
	if _, err := tree.Resolve(ring.KeyID, "key-one"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("resolve of revoked child error = %v, want ErrKeyNotFound", err)
	}
	info, ok := tree.Describe(key.KeyID)
	if !ok || !info.Revoked || info.Description != "key-one" {
		t.Fatalf("Describe = %+v/%v, want revoked key-one", info, ok)
	}
}

func TestInvalidateUnlinksButKeepsChildren(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	ring := mustKeyring(t, tree, "ring")
	sub := mustKeyring(t, tree, "sub")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if err := tree.Link(ring.KeyID, sub.KeyID); err != nil {
		t.Fatalf("Link ring->sub failed: %v", err)
	}
	if err := tree.Link(sub.KeyID, key.KeyID); err != nil {
		t.Fatalf("Link sub->key failed: %v", err)
	}
	if err := tree.Invalidate(sub.KeyID); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	if _, err := tree.Resolve(ring.KeyID, "sub"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("resolve of invalidated keyring error = %v, want ErrKeyNotFound", err)
	}
	if _, err := tree.Resolve(sub.KeyID, "key-one"); !errors.Is(err, impl.ErrKeyInvalidated) {
		t.Fatalf("resolve through invalidated keyring error = %v, want ErrKeyInvalidated", err)
	}
	payload, err := tree.Read(key.KeyID)
	if err != nil || payload != "payload" {
		t.Fatalf("child after invalidation = %q/%v, want payload", payload, err)
	}
	if err := tree.Invalidate(sub.KeyID); !errors.Is(err, impl.ErrKeyInvalidated) {
		t.Fatalf("second invalidate error = %v, want ErrKeyInvalidated", err)
	}
	if stats := tree.Stats(); stats.Links != 0 || stats.Invalidated != 1 {
		t.Fatalf("stats after invalidating a keyring = %+v, want no links and one invalidated key", stats)
	}

	other := mustKeyring(t, tree, "other")
	child := mustKey(t, tree, "secret", "key-two", "payload-two")
	if err := tree.Link(other.KeyID, child.KeyID); err != nil {
		t.Fatalf("Link other->child failed: %v", err)
	}
	if err := tree.Invalidate(child.KeyID); err != nil {
		t.Fatalf("Invalidate child failed: %v", err)
	}
	if _, err := tree.Resolve(other.KeyID, "key-two"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("resolve of invalidated child error = %v, want ErrKeyNotFound", err)
	}
	if _, err := tree.Read(child.KeyID); !errors.Is(err, impl.ErrKeyInvalidated) {
		t.Fatalf("read of invalidated child error = %v, want ErrKeyInvalidated", err)
	}
	if err := tree.Revoke(child.KeyID); !errors.Is(err, impl.ErrKeyInvalidated) {
		t.Fatalf("revoke of invalidated key error = %v, want ErrKeyInvalidated", err)
	}
}

func TestResolveDeterministicAndRequiresSearch(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	ring := mustKeyring(t, tree, "ring")
	first := mustKey(t, tree, "secret", "same", "first")
	second := mustKey(t, tree, "secret", "same", "second")
	if err := tree.Link(ring.KeyID, first.KeyID); err != nil {
		t.Fatalf("Link first failed: %v", err)
	}
	if err := tree.Link(ring.KeyID, second.KeyID); err != nil {
		t.Fatalf("Link second failed: %v", err)
	}
	found, err := tree.Resolve(ring.KeyID, "same")
	if err != nil || found.KeyID != first.KeyID {
		t.Fatalf("Resolve = %+v/%v, want the earliest created key %q", found, err, first.KeyID)
	}
	if err := tree.SetPermissions(ring.KeyID, impl.PermRead); err != nil {
		t.Fatalf("SetPermissions failed: %v", err)
	}
	if _, err := tree.Resolve(ring.KeyID, "same"); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("resolve without the search bit error = %v, want ErrPermissionDenied", err)
	}
	if err := tree.SetPermissions(ring.KeyID, impl.PermAll); err != nil {
		t.Fatalf("SetPermissions restore failed: %v", err)
	}
	if _, err := tree.Resolve(ring.KeyID, "missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown description error = %v, want ErrKeyNotFound", err)
	}
	if _, err := tree.Resolve(ring.KeyID, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank description error = %v, want ErrInvalidRequest", err)
	}
	if _, err := tree.Resolve(first.KeyID, "same"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("resolve on a plain key error = %v, want ErrInvalidRequest", err)
	}
	if _, err := tree.Resolve("ring-missing", "same"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("resolve on an unknown keyring error = %v, want ErrKeyNotFound", err)
	}
}

func TestExpiryAndSweep(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	ring := mustKeyring(t, tree, "ring")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if err := tree.Link(ring.KeyID, key.KeyID); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if err := tree.SetExpiry(key.KeyID, keyringNow.Add(time.Minute)); err != nil {
		t.Fatalf("SetExpiry failed: %v", err)
	}
	if payload, err := tree.Read(key.KeyID); err != nil || payload != "payload" {
		t.Fatalf("read before expiry = %q/%v, want payload", payload, err)
	}
	tree.SetNow(keyringNow.Add(time.Minute))
	if _, err := tree.Read(key.KeyID); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("read at expiry error = %v, want ErrKeyExpired", err)
	}
	if err := tree.Link(ring.KeyID, key.KeyID); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("link at expiry error = %v, want ErrKeyExpired", err)
	}
	if _, err := tree.Resolve(ring.KeyID, "key-one"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("resolve of expired key error = %v, want ErrKeyNotFound", err)
	}
	if got := tree.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := tree.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	if stats := tree.Stats(); stats.Expired != 1 {
		t.Fatalf("expired count = %d, want 1", stats.Expired)
	}
	if err := tree.SetExpiry(ring.KeyID, keyringNow.Add(time.Hour)); !errors.Is(err, impl.ErrNotPlainKey) {
		t.Fatalf("expiry on a keyring error = %v, want ErrNotPlainKey", err)
	}
	if err := tree.SetExpiry("key-missing", keyringNow.Add(time.Hour)); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("expiry on an unknown key error = %v, want ErrKeyNotFound", err)
	}
}

func TestSnapshotRestorePreservesGraphAndStates(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	root := mustKeyring(t, tree, "root")
	sub := mustKeyring(t, tree, "sub")
	first := mustKey(t, tree, "secret", "key-one", "one")
	second := mustKey(t, tree, "secret", "key-two", "two")
	if err := tree.Link(root.KeyID, sub.KeyID); err != nil {
		t.Fatalf("Link root->sub failed: %v", err)
	}
	if err := tree.Link(sub.KeyID, first.KeyID); err != nil {
		t.Fatalf("Link sub->first failed: %v", err)
	}
	if err := tree.Link(root.KeyID, second.KeyID); err != nil {
		t.Fatalf("Link root->second failed: %v", err)
	}
	if err := tree.SetPermissions(first.KeyID, impl.PermView); err != nil {
		t.Fatalf("SetPermissions failed: %v", err)
	}
	if err := tree.SetExpiry(second.KeyID, keyringNow.Add(2*time.Hour)); err != nil {
		t.Fatalf("SetExpiry failed: %v", err)
	}
	if err := tree.Revoke(first.KeyID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := tree.Invalidate(second.KeyID); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	data, err := tree.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newKeyTree(0, 0, 0)
	restored.SetNow(keyringNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != tree.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), tree.Stats())
	}
	info, ok := restored.Describe(first.KeyID)
	if !ok || !info.Revoked || info.Permissions != impl.PermView {
		t.Fatalf("restored first key = %+v/%v, want revoked with the view-only mask", info, ok)
	}
	if _, err := restored.Read(first.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("restored revoked read error = %v, want ErrKeyRevoked", err)
	}
	if _, err := restored.Read(second.KeyID); !errors.Is(err, impl.ErrKeyInvalidated) {
		t.Fatalf("restored invalidated read error = %v, want ErrKeyInvalidated", err)
	}
	if _, err := restored.Resolve(root.KeyID, "sub"); err != nil {
		t.Fatalf("restored keyring membership lost: %v", err)
	}
	if _, err := restored.Resolve(sub.KeyID, "key-one"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("restored revoked child resolve error = %v, want ErrKeyNotFound", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != tree.Stats() {
		t.Fatalf("stats after bad restore = %+v, want %+v", restored.Stats(), tree.Stats())
	}
}

func TestConcurrentRevokeSingleWinner(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	ring := mustKeyring(t, tree, "ring")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	if err := tree.Link(ring.KeyID, key.KeyID); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- tree.Revoke(key.KeyID)
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrKeyRevoked):
		default:
			t.Fatalf("concurrent revoke error = %v, want nil or ErrKeyRevoked", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted revokes = %d, want exactly 1", accepted)
	}
	if stats := tree.Stats(); stats.Revoked != 1 {
		t.Fatalf("revoked count = %d, want 1", stats.Revoked)
	}
}

func TestConcurrentReadAndRevoke(t *testing.T) {
	tree := newKeyTree(0, 0, 0)
	mustKeyring(t, tree, "ring")
	key := mustKey(t, tree, "secret", "key-one", "payload")
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := tree.Revoke(key.KeyID); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := tree.Read(key.KeyID)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, impl.ErrKeyRevoked) {
			t.Fatalf("concurrent read error = %v, want nil or ErrKeyRevoked", err)
		}
	}
	if _, err := tree.Read(key.KeyID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("read after concurrent revoke = %v, want ErrKeyRevoked", err)
	}
}
