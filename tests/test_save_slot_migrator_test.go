package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-17"
)

func newMigrator(t *testing.T, slots, fields, migrations, ops int) *impl.SaveSlotMigrator {
	t.Helper()
	m, err := impl.NewSaveSlotMigrator(impl.MigratorConfig{MaxSlots: slots, MaxFields: fields, MaxMigrations: migrations, MaxOps: ops})
	if err != nil {
		t.Fatalf("NewSaveSlotMigrator failed: %v", err)
	}
	return m
}

func mustStore(t *testing.T, m *impl.SaveSlotMigrator, slot string, version int, fields map[string]string) impl.SaveView {
	t.Helper()
	view, err := m.Store(slot, version, fields)
	if err != nil {
		t.Fatalf("Store(%q) failed: %v", slot, err)
	}
	return view
}

func mustRegister(t *testing.T, m *impl.SaveSlotMigrator, spec impl.MigrationSpec) {
	t.Helper()
	if err := m.RegisterMigration(spec); err != nil {
		t.Fatalf("RegisterMigration(%d->%d) failed: %v", spec.FromVersion, spec.ToVersion, err)
	}
}

func TestNewMigratorRejectsInvalidConfig(t *testing.T) {
	cases := []impl.MigratorConfig{
		{MaxSlots: 0, MaxFields: 1, MaxMigrations: 1, MaxOps: 1},
		{MaxSlots: 1, MaxFields: 0, MaxMigrations: 1, MaxOps: 1},
		{MaxSlots: 1, MaxFields: 1, MaxMigrations: 0, MaxOps: 1},
		{MaxSlots: 1, MaxFields: 1, MaxMigrations: 1, MaxOps: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewSaveSlotMigrator(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestRegisterMigrationRejectsInvalidSpecs(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 2)
	set := impl.FieldOp{Op: "set", From: "hp", Value: "10"}
	cases := []impl.MigrationSpec{
		{FromVersion: 0, ToVersion: 1, Ops: []impl.FieldOp{set}},
		{FromVersion: 1, ToVersion: 3, Ops: []impl.FieldOp{set}},
		{FromVersion: 1, ToVersion: 2, Ops: nil},
		{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{set, {Op: "drop", From: "a"}, {Op: "drop", From: "b"}}},
		{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "merge", From: "a", Value: "1"}}},
		{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "set", From: "a"}}},
		{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "drop"}}},
		{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "rename", From: "a", To: "a"}}},
		{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "default", From: "a"}}},
	}
	for i, spec := range cases {
		if err := m.RegisterMigration(spec); !errors.Is(err, impl.ErrInvalidMigration) {
			t.Fatalf("invalid migration %d error = %v, want ErrInvalidMigration", i, err)
		}
	}
	if got := m.Stats().Migrations; got != 0 {
		t.Fatalf("migrations after invalid registrations = %d, want 0", got)
	}
}

func TestRegisterMigrationDuplicateAndBudget(t *testing.T) {
	m := newMigrator(t, 4, 4, 1, 2)
	set := []impl.FieldOp{{Op: "set", From: "hp", Value: "10"}}
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 1, ToVersion: 2, Ops: set})
	if err := m.RegisterMigration(impl.MigrationSpec{FromVersion: 1, ToVersion: 2, Ops: set}); !errors.Is(err, impl.ErrMigrationExists) {
		t.Fatalf("duplicate migration error = %v, want ErrMigrationExists", err)
	}
	if err := m.RegisterMigration(impl.MigrationSpec{FromVersion: 2, ToVersion: 3, Ops: set}); !errors.Is(err, impl.ErrMigrationBudget) {
		t.Fatalf("migration budget error = %v, want ErrMigrationBudget", err)
	}
}

func TestStoreValidationAndDuplicate(t *testing.T) {
	m := newMigrator(t, 4, 2, 4, 2)
	if _, err := m.Store("", 1, nil); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("blank slot error = %v, want ErrInvalidSlot", err)
	}
	if _, err := m.Store("s1", 0, nil); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("zero version error = %v, want ErrInvalidSlot", err)
	}
	if _, err := m.Store("s1", 1, map[string]string{"a": "1", "b": "2", "c": "3"}); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("too many fields error = %v, want ErrInvalidSlot", err)
	}
	mustStore(t, m, "s1", 1, map[string]string{"hp": "10"})
	if _, err := m.Store("s1", 1, map[string]string{"hp": "20"}); !errors.Is(err, impl.ErrSlotExists) {
		t.Fatalf("duplicate slot error = %v, want ErrSlotExists", err)
	}
	if _, err := m.Inspect("ghost"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("unknown slot error = %v, want ErrUnknownSlot", err)
	}
}

func TestStoreDigestIsStableAndViewsAreCopies(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 2)
	first := mustStore(t, m, "s1", 1, map[string]string{"a": "1", "b": "2"})
	second := mustStore(t, m, "s2", 1, map[string]string{"b": "2", "a": "1"})
	if first.Digest == "" || first.Digest != second.Digest {
		t.Fatalf("digests = %q/%q, want a stable non-empty digest", first.Digest, second.Digest)
	}
	first.Fields["a"] = "tampered"
	view, err := m.Inspect("s1")
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.Fields["a"] != "1" {
		t.Fatalf("stored field = %q, want 1 after mutating the returned view", view.Fields["a"])
	}
}

func TestConcurrentStoreHonorsSlotBudget(t *testing.T) {
	m := newMigrator(t, 2, 4, 4, 2)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := m.Store(fmt.Sprintf("slot-%02d", index), 1, map[string]string{"hp": "10"})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success := 0
	budget := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrSlotBudget):
			budget++
		default:
			t.Fatalf("unexpected store error = %v", err)
		}
	}
	if success != 2 || budget != workers-2 {
		t.Fatalf("concurrent outcomes = %d success / %d budget, want 2 / %d", success, budget, workers-2)
	}
	if list := m.List(); len(list) != 2 {
		t.Fatalf("slots = %+v, want two", list)
	}
}

func TestMigrateSameVersionAndDowngrade(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 2)
	mustStore(t, m, "s1", 2, map[string]string{"hp": "10"})
	view, err := m.Migrate("s1", 2, true)
	if err != nil {
		t.Fatalf("same version migrate failed: %v", err)
	}
	if view.Version != 2 || view.Fields["hp"] != "10" {
		t.Fatalf("view = %+v, want unchanged version 2", view)
	}
	if got := m.Stats().Backups; got != 0 {
		t.Fatalf("backups = %d, want 0 for a no-op migration", got)
	}
	if _, err := m.Migrate("s1", 1, false); !errors.Is(err, impl.ErrDowngrade) {
		t.Fatalf("downgrade error = %v, want ErrDowngrade", err)
	}
}

func TestMigrateRequiresCompleteChain(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 2)
	mustStore(t, m, "s1", 1, map[string]string{"hp": "10"})
	if _, err := m.Migrate("s1", 2, false); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("missing chain error = %v, want ErrNoMigration", err)
	}
}

func TestMigrateAppliesFieldOpsInOrder(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 4)
	mustRegister(t, m, impl.MigrationSpec{
		FromVersion: 1,
		ToVersion:   2,
		Ops: []impl.FieldOp{
			{Op: "set", From: "hp", Value: "10"},
			{Op: "rename", From: "hp", To: "health"},
			{Op: "drop", From: "mana"},
		},
	})
	mustStore(t, m, "s1", 1, map[string]string{"mana": "5"})
	view, err := m.Migrate("s1", 2, false)
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if view.Version != 2 {
		t.Fatalf("version = %d, want 2", view.Version)
	}
	if view.Fields["health"] != "10" {
		t.Fatalf("health = %q, want 10 from the set-then-rename order", view.Fields["health"])
	}
	if _, ok := view.Fields["hp"]; ok {
		t.Fatalf("fields = %+v, want hp renamed away", view.Fields)
	}
	if _, ok := view.Fields["mana"]; ok {
		t.Fatalf("fields = %+v, want mana dropped", view.Fields)
	}
}

func TestMigrateWalksMultipleSteps(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 4)
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "set", From: "a", Value: "1"}}})
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 2, ToVersion: 3, Ops: []impl.FieldOp{
		{Op: "rename", From: "a", To: "b"},
		{Op: "default", From: "c", Value: "d"},
	}})
	mustStore(t, m, "s1", 1, map[string]string{})
	view, err := m.Migrate("s1", 3, false)
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if view.Version != 3 || view.Fields["b"] != "1" || view.Fields["c"] != "d" {
		t.Fatalf("view = %+v, want version 3 with b=1 and c=d", view)
	}
}

func TestMigrateFailureLeavesSlotIntact(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 4)
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "rename", From: "missing", To: "x"}}})
	mustStore(t, m, "s1", 1, map[string]string{"keep": "v"})
	if _, err := m.Migrate("s1", 2, true); !errors.Is(err, impl.ErrMigrationFailed) {
		t.Fatalf("failed migration error = %v, want ErrMigrationFailed", err)
	}
	view, err := m.Inspect("s1")
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if view.Version != 1 || view.Fields["keep"] != "v" {
		t.Fatalf("view = %+v, want the original version 1 content", view)
	}
	if got := m.Stats().Migrated; got != 0 {
		t.Fatalf("migrated count = %d, want 0", got)
	}
}

func TestMigrateKeepsRollbackCopyOnlyWhenAsked(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 4)
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "set", From: "hp", Value: "20"}}})
	mustStore(t, m, "no-backup", 1, map[string]string{"hp": "10"})
	if _, err := m.Migrate("no-backup", 2, false); err != nil {
		t.Fatalf("Migrate without backup failed: %v", err)
	}
	if got := m.Stats().Backups; got != 0 {
		t.Fatalf("backups = %d, want 0", got)
	}
	mustStore(t, m, "with-backup", 1, map[string]string{"hp": "10"})
	view, err := m.Migrate("with-backup", 2, true)
	if err != nil {
		t.Fatalf("Migrate with backup failed: %v", err)
	}
	if view.Version != 2 || view.Fields["hp"] != "20" {
		t.Fatalf("view = %+v, want version 2 with hp=20", view)
	}
	if got := m.Stats().Backups; got != 1 {
		t.Fatalf("backups = %d, want 1", got)
	}
}

func TestRollbackRestoresAndConsumesCopy(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 4)
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "set", From: "hp", Value: "20"}}})
	mustStore(t, m, "s1", 1, map[string]string{"hp": "10"})
	if _, err := m.Migrate("s1", 2, true); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	view, err := m.Rollback("s1")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if view.Version != 1 || view.Fields["hp"] != "10" {
		t.Fatalf("rolled back view = %+v, want version 1 with hp=10", view)
	}
	if _, err := m.Rollback("s1"); !errors.Is(err, impl.ErrNoBackup) {
		t.Fatalf("second rollback error = %v, want ErrNoBackup", err)
	}
	mustStore(t, m, "s2", 1, map[string]string{"hp": "30"})
	if _, err := m.Backup("s2"); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}
	if view, err := m.Rollback("s2"); err != nil || view.Fields["hp"] != "30" {
		t.Fatalf("explicit backup rollback = %+v, %v; want hp=30", view, err)
	}
}

func TestDeleteRemovesSlotAndCopyAndListOrder(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 4)
	mustStore(t, m, "b", 1, map[string]string{"hp": "1"})
	mustStore(t, m, "a", 1, map[string]string{"hp": "2"})
	list := m.List()
	if len(list) != 2 || list[0].SlotID != "a" || list[1].SlotID != "b" {
		t.Fatalf("list = %+v, want a then b", list)
	}
	if _, err := m.Backup("b"); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}
	if err := m.Delete("a"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if err := m.Delete("a"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("second delete error = %v, want ErrUnknownSlot", err)
	}
	if err := m.Delete("b"); err != nil {
		t.Fatalf("Delete b failed: %v", err)
	}
	if got := m.Stats().Backups; got != 0 {
		t.Fatalf("backups after delete = %d, want 0", got)
	}
	if list := m.List(); len(list) != 0 {
		t.Fatalf("list after deletes = %+v, want empty", list)
	}
}

func TestSnapshotRestoreKeepsMigrationsAndCopies(t *testing.T) {
	m := newMigrator(t, 4, 4, 4, 4)
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 1, ToVersion: 2, Ops: []impl.FieldOp{{Op: "set", From: "x", Value: "2"}}})
	mustRegister(t, m, impl.MigrationSpec{FromVersion: 2, ToVersion: 3, Ops: []impl.FieldOp{{Op: "drop", From: "y"}}})
	mustStore(t, m, "s1", 1, map[string]string{"y": "1"})
	if _, err := m.Migrate("s1", 3, true); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	mustStore(t, m, "s2", 2, map[string]string{"y": "9"})
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMigrator(t, 4, 4, 4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.Inspect("s1")
	if err != nil {
		t.Fatalf("Inspect after restore failed: %v", err)
	}
	if view.Version != 3 || view.Fields["x"] != "2" {
		t.Fatalf("restored view = %+v, want version 3 with x=2", view)
	}
	rolled, err := restored.Rollback("s1")
	if err != nil {
		t.Fatalf("Rollback after restore failed: %v", err)
	}
	if rolled.Version != 1 || rolled.Fields["y"] != "1" {
		t.Fatalf("rolled back view = %+v, want version 1 with y=1", rolled)
	}
	migrated, err := restored.Migrate("s2", 3, false)
	if err != nil {
		t.Fatalf("Migrate after restore failed: %v", err)
	}
	if migrated.Version != 3 || len(migrated.Fields) != 0 {
		t.Fatalf("migrated view = %+v, want version 3 with no fields", migrated)
	}
	if err := restored.Restore([]byte("broken-save-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if view, err := restored.Inspect("s1"); err != nil || view.Version != 1 {
		t.Fatalf("state after bad restore = %+v, %v; want version 1 preserved", view, err)
	}
}
