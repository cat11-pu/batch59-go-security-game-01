package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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

const (
	snapshotMagic  = "gsb-save-slot-snapshot"
	snapshotFormat = 1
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

type saveRecord struct {
	Version int               `json:"version"`
	Fields  map[string]string `json:"fields"`
	Digest  string            `json:"digest"`
}

type snapshotState struct {
	Migrations []MigrationSpec       `json:"migrations"`
	Slots      map[string]saveRecord `json:"slots"`
	Backups    map[string]saveRecord `json:"backups"`
	Migrated   int                   `json:"migrated"`
}

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Format   int             `json:"format"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// SaveSlotMigrator owns save slots, rollback copies and the migration table.
type SaveSlotMigrator struct {
	mu         sync.RWMutex
	cfg        MigratorConfig
	migrations map[int]MigrationSpec
	slots      map[string]saveRecord
	backups    map[string]saveRecord
	migrated   int
}

// NewSaveSlotMigrator builds an empty migrator with the given limits.
func NewSaveSlotMigrator(cfg MigratorConfig) (*SaveSlotMigrator, error) {
	if cfg.MaxSlots <= 0 || cfg.MaxFields <= 0 || cfg.MaxMigrations <= 0 || cfg.MaxOps <= 0 {
		return nil, ErrInvalidConfig
	}
	return &SaveSlotMigrator{
		cfg:        cfg,
		migrations: make(map[int]MigrationSpec),
		slots:      make(map[string]saveRecord),
		backups:    make(map[string]saveRecord),
	}, nil
}

// Config returns the limits the migrator was built with.
func (m *SaveSlotMigrator) Config() MigratorConfig {
	return m.cfg
}

// RegisterMigration registers one forward single-step migration.
func (m *SaveSlotMigrator) RegisterMigration(spec MigrationSpec) error {
	if err := validateMigrationSpec(spec, m.cfg.MaxOps); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.migrations[spec.FromVersion]; exists {
		return ErrMigrationExists
	}
	if len(m.migrations) >= m.cfg.MaxMigrations {
		return ErrMigrationBudget
	}
	m.migrations[spec.FromVersion] = cloneMigrationSpec(spec)
	return nil
}

// Store writes a new save slot at the given version.
func (m *SaveSlotMigrator) Store(slotID string, version int, fields map[string]string) (SaveView, error) {
	if slotID == "" || version < 1 || len(fields) > m.cfg.MaxFields {
		return SaveView{}, ErrInvalidSlot
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.slots[slotID]; exists {
		return SaveView{}, ErrSlotExists
	}
	if len(m.slots) >= m.cfg.MaxSlots {
		return SaveView{}, ErrSlotBudget
	}

	rec := newSaveRecord(version, fields)
	m.slots[slotID] = rec
	return saveView(slotID, rec), nil
}

// Migrate walks the registered chain from the slot version to target.
func (m *SaveSlotMigrator) Migrate(slotID string, target int, keepBackup bool) (SaveView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, exists := m.slots[slotID]
	if !exists {
		return SaveView{}, ErrUnknownSlot
	}
	if target < rec.Version {
		return SaveView{}, ErrDowngrade
	}
	if target == rec.Version {
		return saveView(slotID, rec), nil
	}

	chain := make([]MigrationSpec, 0)
	for version := rec.Version; version < target; version++ {
		spec, ok := m.migrations[version]
		if !ok {
			return SaveView{}, ErrNoMigration
		}
		chain = append(chain, spec)
	}

	fields := cloneFields(rec.Fields)
	version := rec.Version
	for _, spec := range chain {
		if !applyMigrationStep(fields, spec.Ops) || len(fields) > m.cfg.MaxFields {
			return SaveView{}, ErrMigrationFailed
		}
		version = spec.ToVersion
	}

	migrated := saveRecord{
		Version: version,
		Fields:  fields,
		Digest:  fieldDigest(fields),
	}
	m.slots[slotID] = migrated
	if keepBackup {
		m.backups[slotID] = cloneSaveRecord(rec)
	}
	m.migrated++

	return saveView(slotID, migrated), nil
}

// Inspect reads one save slot without changing it.
func (m *SaveSlotMigrator) Inspect(slotID string) (SaveView, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	rec, exists := m.slots[slotID]
	if !exists {
		return SaveView{}, ErrUnknownSlot
	}
	return saveView(slotID, rec), nil
}

// Backup writes a rollback copy for one slot.
func (m *SaveSlotMigrator) Backup(slotID string) (SaveView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, exists := m.slots[slotID]
	if !exists {
		return SaveView{}, ErrUnknownSlot
	}
	backup := cloneSaveRecord(rec)
	m.backups[slotID] = backup
	return saveView(slotID, backup), nil
}

// Rollback restores one slot from its rollback copy and consumes the copy.
func (m *SaveSlotMigrator) Rollback(slotID string) (SaveView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.slots[slotID]; !exists {
		return SaveView{}, ErrUnknownSlot
	}
	backup, exists := m.backups[slotID]
	if !exists {
		return SaveView{}, ErrNoBackup
	}

	restored := cloneSaveRecord(backup)
	m.slots[slotID] = restored
	delete(m.backups, slotID)
	return saveView(slotID, restored), nil
}

// Delete removes one slot together with its rollback copy.
func (m *SaveSlotMigrator) Delete(slotID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.slots[slotID]; !exists {
		return ErrUnknownSlot
	}
	delete(m.slots, slotID)
	delete(m.backups, slotID)
	return nil
}

// List returns every primary slot in slot order.
func (m *SaveSlotMigrator) List() []SaveView {
	m.mu.RLock()
	defer m.mu.RUnlock()

	ids := make([]string, 0, len(m.slots))
	for slotID := range m.slots {
		ids = append(ids, slotID)
	}
	sort.Strings(ids)

	views := make([]SaveView, 0, len(ids))
	for _, slotID := range ids {
		views = append(views, saveView(slotID, m.slots[slotID]))
	}
	return views
}

// Stats reports slot, backup and migration counters.
func (m *SaveSlotMigrator) Stats() MigratorStats {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return MigratorStats{
		Slots:      len(m.slots),
		Backups:    len(m.backups),
		Migrations: len(m.migrations),
		Migrated:   m.migrated,
	}
}

// Snapshot exports the migration table, primary slots and rollback copies.
func (m *SaveSlotMigrator) Snapshot() ([]byte, error) {
	m.mu.RLock()
	state := snapshotState{
		Migrations: make([]MigrationSpec, 0, len(m.migrations)),
		Slots:      make(map[string]saveRecord, len(m.slots)),
		Backups:    make(map[string]saveRecord, len(m.backups)),
		Migrated:   m.migrated,
	}
	for _, spec := range m.migrations {
		state.Migrations = append(state.Migrations, cloneMigrationSpec(spec))
	}
	for slotID, rec := range m.slots {
		state.Slots[slotID] = cloneSaveRecord(rec)
	}
	for slotID, rec := range m.backups {
		state.Backups[slotID] = cloneSaveRecord(rec)
	}
	m.mu.RUnlock()

	sort.Slice(state.Migrations, func(i, j int) bool {
		return state.Migrations[i].FromVersion < state.Migrations[j].FromVersion
	})

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Format:   snapshotFormat,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole migrator state from a snapshot.
func (m *SaveSlotMigrator) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.migrations = state.migrations
	m.slots = state.slots
	m.backups = state.backups
	m.migrated = state.migrated
	return nil
}

type restoredState struct {
	migrations map[int]MigrationSpec
	slots      map[string]saveRecord
	backups    map[string]saveRecord
	migrated   int
}

func decodeSnapshot(data []byte) (restoredState, error) {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return restoredState{}, err
	}
	if envelope.Magic != snapshotMagic || envelope.Format != snapshotFormat || len(envelope.Payload) == 0 {
		return restoredState{}, ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return restoredState{}, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(envelope.Payload))
	decoder.DisallowUnknownFields()
	var raw snapshotState
	if err := decoder.Decode(&raw); err != nil {
		return restoredState{}, err
	}
	if err := ensureJSONEnd(decoder); err != nil {
		return restoredState{}, err
	}
	if raw.Migrations == nil || raw.Slots == nil || raw.Backups == nil || raw.Migrated < 0 {
		return restoredState{}, ErrBadSnapshot
	}

	migrations := make(map[int]MigrationSpec, len(raw.Migrations))
	for _, spec := range raw.Migrations {
		if err := validateMigrationSpec(spec, len(spec.Ops)); err != nil {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := migrations[spec.FromVersion]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		migrations[spec.FromVersion] = cloneMigrationSpec(spec)
	}

	slots := make(map[string]saveRecord, len(raw.Slots))
	for slotID, rec := range raw.Slots {
		if slotID == "" || rec.Version < 1 || rec.Digest != fieldDigest(rec.Fields) {
			return restoredState{}, ErrBadSnapshot
		}
		slots[slotID] = newSaveRecord(rec.Version, rec.Fields)
	}

	backups := make(map[string]saveRecord, len(raw.Backups))
	for slotID, rec := range raw.Backups {
		if _, exists := slots[slotID]; !exists {
			return restoredState{}, ErrBadSnapshot
		}
		if rec.Version < 1 || rec.Digest != fieldDigest(rec.Fields) {
			return restoredState{}, ErrBadSnapshot
		}
		backups[slotID] = newSaveRecord(rec.Version, rec.Fields)
	}

	return restoredState{
		migrations: migrations,
		slots:      slots,
		backups:    backups,
		migrated:   raw.Migrated,
	}, nil
}

func ensureJSONEnd(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return ErrBadSnapshot
		}
		return err
	}
	return nil
}

func validateMigrationSpec(spec MigrationSpec, maxOps int) error {
	const maxInt = int(^uint(0) >> 1)
	if spec.FromVersion < 1 || spec.FromVersion == maxInt || spec.ToVersion != spec.FromVersion+1 {
		return ErrInvalidMigration
	}
	if len(spec.Ops) == 0 || len(spec.Ops) > maxOps {
		return ErrInvalidMigration
	}
	for _, op := range spec.Ops {
		switch op.Op {
		case "set", "default":
			if op.From == "" || op.Value == "" {
				return ErrInvalidMigration
			}
		case "drop":
			if op.From == "" {
				return ErrInvalidMigration
			}
		case "rename":
			if op.From == "" || op.To == "" || op.From == op.To {
				return ErrInvalidMigration
			}
		default:
			return ErrInvalidMigration
		}
	}
	return nil
}

func applyMigrationStep(fields map[string]string, ops []FieldOp) bool {
	for _, op := range ops {
		switch op.Op {
		case "set":
			fields[op.From] = op.Value
		case "drop":
			if _, exists := fields[op.From]; !exists {
				return false
			}
			delete(fields, op.From)
		case "rename":
			value, exists := fields[op.From]
			if !exists {
				return false
			}
			if _, exists := fields[op.To]; exists {
				return false
			}
			fields[op.To] = value
			delete(fields, op.From)
		case "default":
			if _, exists := fields[op.From]; !exists {
				fields[op.From] = op.Value
			}
		default:
			return false
		}
	}
	return true
}

func newSaveRecord(version int, fields map[string]string) saveRecord {
	copied := cloneFields(fields)
	return saveRecord{
		Version: version,
		Fields:  copied,
		Digest:  fieldDigest(copied),
	}
}

func cloneSaveRecord(rec saveRecord) saveRecord {
	return saveRecord{
		Version: rec.Version,
		Fields:  cloneFields(rec.Fields),
		Digest:  rec.Digest,
	}
}

func cloneMigrationSpec(spec MigrationSpec) MigrationSpec {
	return MigrationSpec{
		FromVersion: spec.FromVersion,
		ToVersion:   spec.ToVersion,
		Ops:         append([]FieldOp(nil), spec.Ops...),
	}
}

func cloneFields(fields map[string]string) map[string]string {
	copied := make(map[string]string, len(fields))
	for name, value := range fields {
		copied[name] = value
	}
	return copied
}

func saveView(slotID string, rec saveRecord) SaveView {
	return SaveView{
		SlotID:  slotID,
		Version: rec.Version,
		Fields:  cloneFields(rec.Fields),
		Digest:  rec.Digest,
	}
}

type digestField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func fieldDigest(fields map[string]string) string {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)

	entries := make([]digestField, 0, len(names))
	for _, name := range names {
		entries = append(entries, digestField{Name: name, Value: fields[name]})
	}
	payload, _ := json.Marshal(entries)
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
