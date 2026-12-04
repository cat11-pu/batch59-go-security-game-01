package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while sealing and opening record epochs.
var (
	ErrInvalidConfig  = errors.New("invalid epoch config")
	ErrInvalidKey     = errors.New("invalid key id")
	ErrRecordTooLarge = errors.New("record too large")
	ErrRecordBudget   = errors.New("record budget exhausted")
	ErrEpochOrder     = errors.New("epoch order violation")
	ErrKeyReuse       = errors.New("key id already used")
	ErrReplay         = errors.New("replayed record sequence")
	ErrSequenceGap    = errors.New("record sequence gap")
	ErrOldEpoch       = errors.New("record epoch no longer accepted")
	ErrBadSnapshot    = errors.New("malformed epoch snapshot")
)

// EpochConfig carries the record size, sequence budget and overlap allowance.
type EpochConfig struct {
	MaxRecordBytes   int
	MaxRecordsPerKey int
	OverlapRecords   int
}

// KeyState is the observable state of one direction and epoch.
type KeyState struct {
	Epoch        int
	KeyID        string
	NextSequence uint64
	Records      uint64
	Allowance    int
}

// RecordSeal identifies one sealed or observed record.
type RecordSeal struct {
	Epoch    int
	Sequence uint64
	Length   int
}

// TlsRecordEpochGuard owns both directions, the retained receive epoch and keys.
type TlsRecordEpochGuard struct {
	cfg EpochConfig
	mu  sync.Mutex
}

// NewTlsRecordEpochGuard validates the limits and initial key identifiers.
func NewTlsRecordEpochGuard(cfg EpochConfig, sendKey, recvKey string) (*TlsRecordEpochGuard, error) {
	return nil, errNotImplemented
}

// Config returns the limits the guard was built with.
func (g *TlsRecordEpochGuard) Config() EpochConfig {
	return g.cfg
}

// SendKey returns the current send direction state.
func (g *TlsRecordEpochGuard) SendKey() KeyState {
	return KeyState{}
}

// RecvKey returns the current receive direction state.
func (g *TlsRecordEpochGuard) RecvKey() KeyState {
	return KeyState{}
}

// Seal assigns the next send sequence to one record.
func (g *TlsRecordEpochGuard) Seal(length int) (RecordSeal, error) {
	return RecordSeal{}, errNotImplemented
}

// Open validates and accepts one received record.
func (g *TlsRecordEpochGuard) Open(rec RecordSeal) error {
	return errNotImplemented
}

// UpdateSendKey installs the next send epoch and resets its sequence.
func (g *TlsRecordEpochGuard) UpdateSendKey(epoch int, keyID string) error {
	return errNotImplemented
}

// UpdateRecvKey installs the next receive epoch and retains the previous one.
func (g *TlsRecordEpochGuard) UpdateRecvKey(epoch int, keyID string) error {
	return errNotImplemented
}

// PreviousRecv returns the retained receive epoch and whether one exists.
func (g *TlsRecordEpochGuard) PreviousRecv() (KeyState, bool) {
	return KeyState{}, false
}

// RecordCount returns the number of sealed and accepted records.
func (g *TlsRecordEpochGuard) RecordCount() int {
	return 0
}

// Snapshot exports both directions, the retained epoch and used key ids.
func (g *TlsRecordEpochGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state from a snapshot.
func (g *TlsRecordEpochGuard) Restore(data []byte) error {
	return errNotImplemented
}
