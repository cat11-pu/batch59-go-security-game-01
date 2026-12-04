package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the save slot migrator.
var (
	ErrInvalidConfig    = errors.New("invalid migrator config")
	ErrInvalidMigration = errors.New("invalid migration")
	ErrMigrationExists  = errors.New("migration already registered")
	ErrMigrationBudget  = errors.New("migration budget exhausted")
	ErrInvalidSlot      = errors.New("invalid save slot")
	ErrSlotExists       = errors.New("save slot already exists")
	ErrSlotBudget       = errors.New("save slot budget exhausted")
	ErrUnknownSlot      = errors.New("unknown save slot")
	ErrDowngrade        = errors.New("target version is older")
	ErrNoMigration      = errors.New("migration chain missing")
	ErrMigrationFailed  = errors.New("migration operation failed")
	ErrNoBackup         = errors.New("no rollback copy")
	ErrBadSnapshot      = errors.New("malformed save snapshot")
)

// MigratorConfig carries slot, field, migration and operation limits.
type MigratorConfig struct {
	MaxSlots      int
	MaxFields     int
	MaxMigrations int
	MaxOps        int
}

// FieldOp is one field operation inside a single-step migration.
type FieldOp struct {
	Op    string
	From  string
	To    string
	Value string
}

// MigrationSpec is one forward single-step migration.
type MigrationSpec struct {
	FromVersion int
	ToVersion   int
	Ops         []FieldOp
}

// SaveView is the immutable view of one save record.
type SaveView struct {
	SlotID  string
	Version int
	Fields  map[string]string
	Digest  string
}

// MigratorStats aggregates slot, backup and migration counters.
type MigratorStats struct {
	Slots      int
	Backups    int
	Migrations int
	Migrated   int
}

// SaveSlotMigrator owns save slots, rollback copies and the migration table.
type SaveSlotMigrator struct {
	cfg MigratorConfig
}

// NewSaveSlotMigrator builds an empty migrator with the given limits.
func NewSaveSlotMigrator(cfg MigratorConfig) (*SaveSlotMigrator, error) {
	return &SaveSlotMigrator{cfg: cfg}, nil
}

// Config returns the limits the migrator was built with.
func (m *SaveSlotMigrator) Config() MigratorConfig {
	return m.cfg
}

// RegisterMigration registers one forward single-step migration.
func (m *SaveSlotMigrator) RegisterMigration(spec MigrationSpec) error {
	return errNotImplemented
}

// Store writes a new save slot at the given version.
func (m *SaveSlotMigrator) Store(slotID string, version int, fields map[string]string) (SaveView, error) {
	return SaveView{}, errNotImplemented
}

// Migrate walks the registered chain from the slot version to target.
func (m *SaveSlotMigrator) Migrate(slotID string, target int, keepBackup bool) (SaveView, error) {
	return SaveView{}, errNotImplemented
}

// Inspect reads one save slot without changing it.
func (m *SaveSlotMigrator) Inspect(slotID string) (SaveView, error) {
	return SaveView{}, errNotImplemented
}

// Backup writes a rollback copy for one slot.
func (m *SaveSlotMigrator) Backup(slotID string) (SaveView, error) {
	return SaveView{}, errNotImplemented
}

// Rollback restores one slot from its rollback copy and consumes the copy.
func (m *SaveSlotMigrator) Rollback(slotID string) (SaveView, error) {
	return SaveView{}, errNotImplemented
}

// Delete removes one slot together with its rollback copy.
func (m *SaveSlotMigrator) Delete(slotID string) error {
	return errNotImplemented
}

// List returns every primary slot in slot order.
func (m *SaveSlotMigrator) List() []SaveView {
	return nil
}

// Stats reports slot, backup and migration counters.
func (m *SaveSlotMigrator) Stats() MigratorStats {
	return MigratorStats{}
}

// Snapshot exports the migration table, primary slots and rollback copies.
func (m *SaveSlotMigrator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole migrator state from a snapshot.
func (m *SaveSlotMigrator) Restore(data []byte) error {
	return errNotImplemented
}
