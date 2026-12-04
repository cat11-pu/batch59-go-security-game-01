package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the crypto shred vault.
var (
	ErrInvalidSubject   = errors.New("invalid subject")
	ErrInvalidObject    = errors.New("invalid object")
	ErrSubjectExists    = errors.New("subject already registered")
	ErrObjectExists     = errors.New("object already registered")
	ErrSubjectNotFound  = errors.New("subject not found")
	ErrObjectNotFound   = errors.New("object not found")
	ErrSubjectShredded  = errors.New("subject key already shredded")
	ErrObjectUnreadable = errors.New("object key unreadable")
	ErrObjectLimit      = errors.New("subject object limit reached")
	ErrRewrapBudget     = errors.New("rewrap budget exceeded")
	ErrBadSnapshot      = errors.New("malformed vault snapshot")
)

// Subject states kept by the vault.
const (
	SubjectActive   = "active"
	SubjectShredded = "shredded"
)

// VaultConfig carries the hard limits for one vault.
type VaultConfig struct {
	MaxObjectsPerSubject int
	MaxRewrapPerCall     int
}

// SubjectRecord is the stored view of one subject key.
type SubjectRecord struct {
	ID          string
	MasterKeyID string
	Generation  uint64
	State       string
	Objects     int
}

// ObjectRecord is the stored view of one wrapped object key.
type ObjectRecord struct {
	ID          string
	SubjectID   string
	DEKID       string
	MasterKeyID string
	Generation  uint64
	Readable    bool
}

// ObjectView is the readable projection of one object.
type ObjectView struct {
	ObjectID    string
	SubjectID   string
	DEKID       string
	MasterKeyID string
	Generation  uint64
}

// ShredReport is the outcome of one subject key destruction.
type ShredReport struct {
	SubjectID       string
	ShreddedObjects int
	Generation      uint64
	AlreadyShredded bool
}

// VerifyReport lists residual readable objects of one subject.
type VerifyReport struct {
	SubjectID       string
	ReadableObjects []string
	Shredded        bool
	OK              bool
}

// VaultStats summarises the vault counters.
type VaultStats struct {
	Subjects         int
	ActiveSubjects   int
	ShreddedSubjects int
	Objects          int
	ReadableObjects  int
	Shreds           uint64
	Rewraps          uint64
}

// CryptoShredVault owns subject keys and the wrapped object keys of one data
// plane.
type CryptoShredVault struct {
	cfg VaultConfig
	mu  sync.Mutex
}

// NewCryptoShredVault builds an empty vault with the given limits.
func NewCryptoShredVault(cfg VaultConfig) *CryptoShredVault {
	return &CryptoShredVault{cfg: cfg}
}

// Config returns the limits the vault was built with.
func (v *CryptoShredVault) Config() VaultConfig {
	return v.cfg
}

// RegisterSubject creates one active subject key under a master key.
func (v *CryptoShredVault) RegisterSubject(subjectID, masterKeyID string) error {
	return errNotImplemented
}

// RegisterObject wraps one object key under an active subject key.
func (v *CryptoShredVault) RegisterObject(objectID, subjectID, dekID string) error {
	return errNotImplemented
}

// RotateMasterKey rewraps every readable object of one subject.
func (v *CryptoShredVault) RotateMasterKey(subjectID, newMasterKeyID string) (int, error) {
	return 0, errNotImplemented
}

// ShredSubject destroys one subject key and every wrapped object key below it.
func (v *CryptoShredVault) ShredSubject(subjectID string) (ShredReport, error) {
	return ShredReport{}, errNotImplemented
}

// ReadObject returns the readable projection of one object.
func (v *CryptoShredVault) ReadObject(objectID string) (ObjectView, error) {
	return ObjectView{}, errNotImplemented
}

// Verify reports residual readable objects of one subject.
func (v *CryptoShredVault) Verify(subjectID string) (VerifyReport, error) {
	return VerifyReport{}, errNotImplemented
}

// LookupSubject returns one subject record by identifier.
func (v *CryptoShredVault) LookupSubject(subjectID string) (SubjectRecord, bool) {
	return SubjectRecord{}, false
}

// LookupObject returns one object record by identifier.
func (v *CryptoShredVault) LookupObject(objectID string) (ObjectRecord, bool) {
	return ObjectRecord{}, false
}

// Snapshot exports subjects, objects, generations and counters.
func (v *CryptoShredVault) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole vault state from a snapshot.
func (v *CryptoShredVault) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current vault counters.
func (v *CryptoShredVault) Stats() VaultStats {
	return VaultStats{}
}
