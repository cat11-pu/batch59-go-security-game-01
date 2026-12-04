package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-safety-other-03"
)

func newVault(maxObjects, maxRewrap int) *impl.CryptoShredVault {
	return impl.NewCryptoShredVault(impl.VaultConfig{
		MaxObjectsPerSubject: maxObjects,
		MaxRewrapPerCall:     maxRewrap,
	})
}

func mustSubject(t *testing.T, v *impl.CryptoShredVault, subjectID, masterKeyID string) {
	t.Helper()
	if err := v.RegisterSubject(subjectID, masterKeyID); err != nil {
		t.Fatalf("RegisterSubject(%q) failed: %v", subjectID, err)
	}
}

func mustObject(t *testing.T, v *impl.CryptoShredVault, objectID, subjectID, dekID string) {
	t.Helper()
	if err := v.RegisterObject(objectID, subjectID, dekID); err != nil {
		t.Fatalf("RegisterObject(%q) failed: %v", objectID, err)
	}
}

func TestRegisterSubjectAndObject(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	sub, ok := v.LookupSubject("alice")
	if !ok || sub.State != impl.SubjectActive || sub.MasterKeyID != "master-1" || sub.Generation != 1 || sub.Objects != 0 {
		t.Fatalf("subject = %+v ok=%v", sub, ok)
	}

	mustObject(t, v, "obj-1", "alice", "dek-1")
	obj, ok := v.LookupObject("obj-1")
	if !ok || !obj.Readable || obj.SubjectID != "alice" || obj.DEKID != "dek-1" || obj.MasterKeyID != "master-1" || obj.Generation != 1 {
		t.Fatalf("object = %+v ok=%v", obj, ok)
	}
	view, err := v.ReadObject("obj-1")
	if err != nil {
		t.Fatalf("ReadObject failed: %v", err)
	}
	if view.ObjectID != "obj-1" || view.DEKID != "dek-1" || view.MasterKeyID != "master-1" || view.Generation != 1 {
		t.Fatalf("view = %+v", view)
	}
	stats := v.Stats()
	if stats.Subjects != 1 || stats.ActiveSubjects != 1 || stats.Objects != 1 || stats.ReadableObjects != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestRegisterRejectsDuplicatesAndMissing(t *testing.T) {
	v := newVault(4, 4)
	if err := v.RegisterSubject("", "master-1"); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSubject", err)
	}
	if err := v.RegisterSubject("alice", ""); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank master error = %v, want ErrInvalidSubject", err)
	}
	mustSubject(t, v, "alice", "master-1")
	if err := v.RegisterSubject("alice", "master-2"); !errors.Is(err, impl.ErrSubjectExists) {
		t.Fatalf("duplicate subject error = %v, want ErrSubjectExists", err)
	}
	if err := v.RegisterObject("obj-x", "missing", "dek-x"); !errors.Is(err, impl.ErrSubjectNotFound) {
		t.Fatalf("missing subject error = %v, want ErrSubjectNotFound", err)
	}
	if err := v.RegisterObject("", "alice", "dek-1"); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("blank object error = %v, want ErrInvalidObject", err)
	}
	if err := v.RegisterObject("obj-1", "alice", ""); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("blank dek error = %v, want ErrInvalidObject", err)
	}
	mustObject(t, v, "obj-1", "alice", "dek-1")
	if err := v.RegisterObject("obj-1", "alice", "dek-2"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate object error = %v, want ErrObjectExists", err)
	}
}

func TestObjectLimitPerSubject(t *testing.T) {
	v := newVault(2, 4)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	mustObject(t, v, "obj-2", "alice", "dek-2")
	if err := v.RegisterObject("obj-3", "alice", "dek-3"); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("object limit error = %v, want ErrObjectLimit", err)
	}
	mustSubject(t, v, "bob", "master-2")
	mustObject(t, v, "obj-b", "bob", "dek-b")
	if _, ok := v.LookupObject("obj-b"); !ok {
		t.Fatal("object for second subject missing")
	}
}

func TestReadObjectUnknown(t *testing.T) {
	v := newVault(4, 4)
	if _, err := v.ReadObject("missing"); !errors.Is(err, impl.ErrObjectNotFound) {
		t.Fatalf("unknown read error = %v, want ErrObjectNotFound", err)
	}
	mustSubject(t, v, "alice", "master-1")
	if _, err := v.ReadObject("missing"); !errors.Is(err, impl.ErrObjectNotFound) {
		t.Fatalf("unknown read error after subject = %v, want ErrObjectNotFound", err)
	}
}

func TestShredMakesObjectsUnreadable(t *testing.T) {
	v := newVault(4, 8)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	mustObject(t, v, "obj-2", "alice", "dek-2")
	mustObject(t, v, "obj-3", "alice", "dek-3")

	report, err := v.ShredSubject("alice")
	if err != nil {
		t.Fatalf("ShredSubject failed: %v", err)
	}
	if report.SubjectID != "alice" || report.ShreddedObjects != 3 || report.AlreadyShredded || report.Generation != 2 {
		t.Fatalf("shred report = %+v", report)
	}
	for _, id := range []string{"obj-1", "obj-2", "obj-3"} {
		if _, err := v.ReadObject(id); !errors.Is(err, impl.ErrObjectUnreadable) {
			t.Fatalf("ReadObject(%q) error = %v, want ErrObjectUnreadable", id, err)
		}
	}
	verify, err := v.Verify("alice")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verify.Shredded || !verify.OK || len(verify.ReadableObjects) != 0 {
		t.Fatalf("verify = %+v, want clean shredded report", verify)
	}
	sub, _ := v.LookupSubject("alice")
	if sub.State != impl.SubjectShredded {
		t.Fatalf("subject state = %q, want shredded", sub.State)
	}
	if stats := v.Stats(); stats.Shreds != 1 || stats.ReadableObjects != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestShredIsIdempotent(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	first, err := v.ShredSubject("alice")
	if err != nil {
		t.Fatalf("first shred failed: %v", err)
	}
	second, err := v.ShredSubject("alice")
	if err != nil {
		t.Fatalf("second shred failed: %v", err)
	}
	if !second.AlreadyShredded || second.ShreddedObjects != 0 || second.Generation != first.Generation {
		t.Fatalf("second shred = %+v, want idempotent result", second)
	}
	if stats := v.Stats(); stats.Shreds != 1 {
		t.Fatalf("shreds = %d, want 1", stats.Shreds)
	}
}

func TestRegisterAfterShredRejected(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	if _, err := v.ShredSubject("alice"); err != nil {
		t.Fatalf("shred failed: %v", err)
	}
	if err := v.RegisterObject("obj-1", "alice", "dek-1"); !errors.Is(err, impl.ErrSubjectShredded) {
		t.Fatalf("register after shred error = %v, want ErrSubjectShredded", err)
	}
}

func TestRotateMasterKeyRewrapsObjects(t *testing.T) {
	v := newVault(4, 8)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	mustObject(t, v, "obj-2", "alice", "dek-2")
	mustObject(t, v, "obj-3", "alice", "dek-3")

	count, err := v.RotateMasterKey("alice", "master-2")
	if err != nil {
		t.Fatalf("RotateMasterKey failed: %v", err)
	}
	if count != 3 {
		t.Fatalf("rewrapped = %d, want 3", count)
	}
	sub, _ := v.LookupSubject("alice")
	if sub.MasterKeyID != "master-2" || sub.Generation != 2 {
		t.Fatalf("subject after rotate = %+v", sub)
	}
	for _, id := range []string{"obj-1", "obj-2", "obj-3"} {
		obj, ok := v.LookupObject(id)
		if !ok || obj.MasterKeyID != "master-2" || obj.Generation != 2 || !obj.Readable {
			t.Fatalf("object %s after rotate = %+v ok=%v", id, obj, ok)
		}
	}
	view, err := v.ReadObject("obj-1")
	if err != nil || view.MasterKeyID != "master-2" || view.Generation != 2 {
		t.Fatalf("view after rotate = %+v err=%v", view, err)
	}
	if stats := v.Stats(); stats.Rewraps != 3 {
		t.Fatalf("rewraps = %d, want 3", stats.Rewraps)
	}
}

func TestRotateAfterShredRejected(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	if _, err := v.ShredSubject("alice"); err != nil {
		t.Fatalf("shred failed: %v", err)
	}
	if _, err := v.RotateMasterKey("alice", "master-2"); !errors.Is(err, impl.ErrSubjectShredded) {
		t.Fatalf("rotate after shred error = %v, want ErrSubjectShredded", err)
	}
	if _, err := v.RotateMasterKey("missing", "master-2"); !errors.Is(err, impl.ErrSubjectNotFound) {
		t.Fatalf("rotate missing error = %v, want ErrSubjectNotFound", err)
	}
}

func TestRotateBudgetAtomic(t *testing.T) {
	v := newVault(4, 2)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	mustObject(t, v, "obj-2", "alice", "dek-2")
	mustObject(t, v, "obj-3", "alice", "dek-3")

	if _, err := v.RotateMasterKey("alice", "master-2"); !errors.Is(err, impl.ErrRewrapBudget) {
		t.Fatalf("rewrap budget error = %v, want ErrRewrapBudget", err)
	}
	sub, _ := v.LookupSubject("alice")
	if sub.MasterKeyID != "master-1" || sub.Generation != 1 {
		t.Fatalf("subject changed after budget error: %+v", sub)
	}
	obj, _ := v.LookupObject("obj-1")
	if obj.MasterKeyID != "master-1" || obj.Generation != 1 || !obj.Readable {
		t.Fatalf("object changed after budget error: %+v", obj)
	}
	if stats := v.Stats(); stats.Rewraps != 0 {
		t.Fatalf("rewraps after budget error = %d, want 0", stats.Rewraps)
	}

	roomy := newVault(4, 3)
	mustSubject(t, roomy, "alice", "master-1")
	mustObject(t, roomy, "obj-1", "alice", "dek-1")
	mustObject(t, roomy, "obj-2", "alice", "dek-2")
	mustObject(t, roomy, "obj-3", "alice", "dek-3")
	if count, err := roomy.RotateMasterKey("alice", "master-2"); err != nil || count != 3 {
		t.Fatalf("roomy rotate = %d, %v; want 3", count, err)
	}
}

func TestMultipleSubjectsIsolation(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	mustSubject(t, v, "bob", "master-2")
	mustObject(t, v, "obj-a", "alice", "dek-a")
	mustObject(t, v, "obj-b", "bob", "dek-b")

	if _, err := v.ShredSubject("alice"); err != nil {
		t.Fatalf("shred alice failed: %v", err)
	}
	if _, err := v.ReadObject("obj-a"); !errors.Is(err, impl.ErrObjectUnreadable) {
		t.Fatalf("alice object error = %v, want ErrObjectUnreadable", err)
	}
	view, err := v.ReadObject("obj-b")
	if err != nil || view.SubjectID != "bob" || view.MasterKeyID != "master-2" {
		t.Fatalf("bob object = %+v err=%v", view, err)
	}
	stats := v.Stats()
	if stats.ShreddedSubjects != 1 || stats.ActiveSubjects != 1 || stats.ReadableObjects != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestSnapshotRestoreReadability(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	activeSnap, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot active failed: %v", err)
	}
	if _, err := v.ShredSubject("alice"); err != nil {
		t.Fatalf("shred failed: %v", err)
	}
	if _, err := v.ReadObject("obj-1"); !errors.Is(err, impl.ErrObjectUnreadable) {
		t.Fatalf("read after shred error = %v, want ErrObjectUnreadable", err)
	}
	shreddedSnap, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot shredded failed: %v", err)
	}

	if err := v.Restore(activeSnap); err != nil {
		t.Fatalf("Restore active failed: %v", err)
	}
	if view, err := v.ReadObject("obj-1"); err != nil || view.ObjectID != "obj-1" {
		t.Fatalf("read after active restore = %+v err=%v", view, err)
	}
	sub, _ := v.LookupSubject("alice")
	if sub.State != impl.SubjectActive {
		t.Fatalf("subject after active restore = %+v", sub)
	}

	if err := v.Restore(shreddedSnap); err != nil {
		t.Fatalf("Restore shredded failed: %v", err)
	}
	if _, err := v.ReadObject("obj-1"); !errors.Is(err, impl.ErrObjectUnreadable) {
		t.Fatalf("read after shredded restore error = %v, want ErrObjectUnreadable", err)
	}
}

func TestBadSnapshotPreservesState(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if view, err := v.ReadObject("obj-1"); err != nil || view.DEKID != "dek-1" {
		t.Fatalf("state changed after bad restore: %+v err=%v", view, err)
	}
	sub, ok := v.LookupSubject("alice")
	if !ok || sub.State != impl.SubjectActive || sub.Generation != 1 {
		t.Fatalf("subject after bad restore = %+v ok=%v", sub, ok)
	}
}

func TestConcurrentShredAndRotate(t *testing.T) {
	v := newVault(8, 8)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	mustObject(t, v, "obj-2", "alice", "dek-2")
	mustObject(t, v, "obj-3", "alice", "dek-3")

	var wg sync.WaitGroup
	var shredErr, rotateErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, shredErr = v.ShredSubject("alice")
	}()
	go func() {
		defer wg.Done()
		_, rotateErr = v.RotateMasterKey("alice", "master-2")
	}()
	wg.Wait()
	if shredErr != nil {
		t.Fatalf("shred failed: %v", shredErr)
	}
	if rotateErr != nil && !errors.Is(rotateErr, impl.ErrSubjectShredded) {
		t.Fatalf("rotate error = %v, want nil or ErrSubjectShredded", rotateErr)
	}
	for _, id := range []string{"obj-1", "obj-2", "obj-3"} {
		if _, err := v.ReadObject(id); !errors.Is(err, impl.ErrObjectUnreadable) {
			t.Fatalf("ReadObject(%q) error = %v, want ErrObjectUnreadable", id, err)
		}
	}
	verify, err := v.Verify("alice")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verify.OK || len(verify.ReadableObjects) != 0 {
		t.Fatalf("verify after race = %+v", verify)
	}
}

func TestQueriesReturnCopiesAndStats(t *testing.T) {
	v := newVault(4, 4)
	mustSubject(t, v, "alice", "master-1")
	mustObject(t, v, "obj-1", "alice", "dek-1")
	obj, _ := v.LookupObject("obj-1")
	obj.Readable = false
	obj.DEKID = "tampered"
	again, ok := v.LookupObject("obj-1")
	if !ok || !again.Readable || again.DEKID != "dek-1" {
		t.Fatalf("object mutation leaked: %+v ok=%v", again, ok)
	}
	sub, _ := v.LookupSubject("alice")
	sub.State = "tampered"
	againSub, _ := v.LookupSubject("alice")
	if againSub.State != impl.SubjectActive {
		t.Fatalf("subject mutation leaked: %+v", againSub)
	}
	stats := v.Stats()
	if stats.Subjects != 1 || stats.Objects != 1 || stats.ReadableObjects != 1 || stats.Shreds != 0 || stats.Rewraps != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}
