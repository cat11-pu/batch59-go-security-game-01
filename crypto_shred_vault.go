package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

type subjectState struct {
	id          string
	masterKeyID string
	generation  uint64
	state       string
	objects     int
}

type objectState struct {
	id          string
	subjectID   string
	dekID       string
	masterKeyID string
	generation  uint64
	readable    bool
}

// CryptoShredVault owns subject keys and the wrapped object keys of one data
// plane.
type CryptoShredVault struct {
	cfg      VaultConfig
	mu       sync.Mutex
	subjects map[string]*subjectState
	objects  map[string]*objectState
	shreds   uint64
	rewraps  uint64
}

// NewCryptoShredVault builds an empty vault with the given limits.
func NewCryptoShredVault(cfg VaultConfig) *CryptoShredVault {
	return &CryptoShredVault{
		cfg:      cfg,
		subjects: make(map[string]*subjectState),
		objects:  make(map[string]*objectState),
	}
}

// Config returns the limits the vault was built with.
func (v *CryptoShredVault) Config() VaultConfig {
	return v.cfg
}

// RegisterSubject creates one active subject key under a master key.
func (v *CryptoShredVault) RegisterSubject(subjectID, masterKeyID string) error {
	if subjectID == "" || masterKeyID == "" {
		return ErrInvalidSubject
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.subjects[subjectID]; ok {
		return ErrSubjectExists
	}
	v.subjects[subjectID] = &subjectState{
		id:          subjectID,
		masterKeyID: masterKeyID,
		generation:  1,
		state:       SubjectActive,
	}
	return nil
}

// RegisterObject wraps one object key under an active subject key.
func (v *CryptoShredVault) RegisterObject(objectID, subjectID, dekID string) error {
	if objectID == "" || subjectID == "" || dekID == "" {
		return ErrInvalidObject
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	sub, ok := v.subjects[subjectID]
	if !ok {
		return ErrSubjectNotFound
	}
	if sub.state != SubjectActive {
		return ErrSubjectShredded
	}
	if _, ok := v.objects[objectID]; ok {
		return ErrObjectExists
	}
	if sub.objects >= v.cfg.MaxObjectsPerSubject {
		return ErrObjectLimit
	}
	v.objects[objectID] = &objectState{
		id:          objectID,
		subjectID:   subjectID,
		dekID:       dekID,
		masterKeyID: sub.masterKeyID,
		generation:  1,
		readable:    true,
	}
	sub.objects++
	return nil
}

// RotateMasterKey rewraps every readable object of one subject.
func (v *CryptoShredVault) RotateMasterKey(subjectID, newMasterKeyID string) (int, error) {
	if newMasterKeyID == "" {
		return 0, ErrInvalidSubject
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	sub, ok := v.subjects[subjectID]
	if !ok {
		return 0, ErrSubjectNotFound
	}
	if sub.state != SubjectActive {
		return 0, ErrSubjectShredded
	}
	if newMasterKeyID == sub.masterKeyID {
		return 0, ErrInvalidSubject
	}
	readable := make([]*objectState, 0, sub.objects)
	for _, obj := range v.objects {
		if obj.subjectID == subjectID && obj.readable {
			readable = append(readable, obj)
		}
	}
	if len(readable) > v.cfg.MaxRewrapPerCall {
		return 0, ErrRewrapBudget
	}
	sub.generation++
	sub.masterKeyID = newMasterKeyID
	for _, obj := range readable {
		obj.masterKeyID = newMasterKeyID
		obj.generation++
	}
	v.rewraps += uint64(len(readable))
	return len(readable), nil
}

// ShredSubject destroys one subject key and every wrapped object key below it.
func (v *CryptoShredVault) ShredSubject(subjectID string) (ShredReport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	sub, ok := v.subjects[subjectID]
	if !ok {
		return ShredReport{}, ErrSubjectNotFound
	}
	if sub.state == SubjectShredded {
		return ShredReport{
			SubjectID:       subjectID,
			ShreddedObjects: 0,
			Generation:      sub.generation,
			AlreadyShredded: true,
		}, nil
	}
	sub.generation++
	sub.state = SubjectShredded
	shredded := 0
	for _, obj := range v.objects {
		if obj.subjectID != subjectID {
			continue
		}
		if obj.readable {
			shredded++
		}
		obj.readable = false
		obj.dekID = ""
		obj.masterKeyID = ""
	}
	v.shreds++
	return ShredReport{
		SubjectID:       subjectID,
		ShreddedObjects: shredded,
		Generation:      sub.generation,
		AlreadyShredded: false,
	}, nil
}

// ReadObject returns the readable projection of one object.
func (v *CryptoShredVault) ReadObject(objectID string) (ObjectView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	obj, ok := v.objects[objectID]
	if !ok {
		return ObjectView{}, ErrObjectNotFound
	}
	if !obj.readable {
		return ObjectView{}, ErrObjectUnreadable
	}
	return ObjectView{
		ObjectID:    obj.id,
		SubjectID:   obj.subjectID,
		DEKID:       obj.dekID,
		MasterKeyID: obj.masterKeyID,
		Generation:  obj.generation,
	}, nil
}

// Verify reports residual readable objects of one subject.
func (v *CryptoShredVault) Verify(subjectID string) (VerifyReport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	sub, ok := v.subjects[subjectID]
	if !ok {
		return VerifyReport{}, ErrSubjectNotFound
	}
	readable := make([]string, 0)
	for _, obj := range v.objects {
		if obj.subjectID == subjectID && obj.readable {
			readable = append(readable, obj.id)
		}
	}
	sort.Strings(readable)
	return VerifyReport{
		SubjectID:       subjectID,
		ReadableObjects: readable,
		Shredded:        sub.state == SubjectShredded,
		OK:              len(readable) == 0,
	}, nil
}

// LookupSubject returns one subject record by identifier.
func (v *CryptoShredVault) LookupSubject(subjectID string) (SubjectRecord, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	sub, ok := v.subjects[subjectID]
	if !ok {
		return SubjectRecord{}, false
	}
	return SubjectRecord{
		ID:          sub.id,
		MasterKeyID: sub.masterKeyID,
		Generation:  sub.generation,
		State:       sub.state,
		Objects:     sub.objects,
	}, true
}

// LookupObject returns one object record by identifier.
func (v *CryptoShredVault) LookupObject(objectID string) (ObjectRecord, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	obj, ok := v.objects[objectID]
	if !ok {
		return ObjectRecord{}, false
	}
	return ObjectRecord{
		ID:          obj.id,
		SubjectID:   obj.subjectID,
		DEKID:       obj.dekID,
		MasterKeyID: obj.masterKeyID,
		Generation:  obj.generation,
		Readable:    obj.readable,
	}, true
}

type snapshotSubject struct {
	ID          string `json:"id"`
	MasterKeyID string `json:"master_key_id"`
	Generation  uint64 `json:"generation"`
	State       string `json:"state"`
	Objects     int    `json:"objects"`
}

type snapshotObject struct {
	ID          string `json:"id"`
	SubjectID   string `json:"subject_id"`
	DEKID       string `json:"dek_id"`
	MasterKeyID string `json:"master_key_id"`
	Generation  uint64 `json:"generation"`
	Readable    bool   `json:"readable"`
}

type snapshot struct {
	Subjects []snapshotSubject `json:"subjects"`
	Objects  []snapshotObject  `json:"objects"`
	Shreds   uint64            `json:"shreds"`
	Rewraps  uint64            `json:"rewraps"`
}

// Snapshot exports subjects, objects, generations and counters.
func (v *CryptoShredVault) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	snap := snapshot{
		Subjects: make([]snapshotSubject, 0, len(v.subjects)),
		Objects:  make([]snapshotObject, 0, len(v.objects)),
		Shreds:   v.shreds,
		Rewraps:  v.rewraps,
	}
	for _, sub := range v.subjects {
		snap.Subjects = append(snap.Subjects, snapshotSubject{
			ID:          sub.id,
			MasterKeyID: sub.masterKeyID,
			Generation:  sub.generation,
			State:       sub.state,
			Objects:     sub.objects,
		})
	}
	for _, obj := range v.objects {
		snap.Objects = append(snap.Objects, snapshotObject{
			ID:          obj.id,
			SubjectID:   obj.subjectID,
			DEKID:       obj.dekID,
			MasterKeyID: obj.masterKeyID,
			Generation:  obj.generation,
			Readable:    obj.readable,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole vault state from a snapshot.
func (v *CryptoShredVault) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	subjects := make(map[string]*subjectState, len(snap.Subjects))
	for _, s := range snap.Subjects {
		if s.ID == "" || s.Generation == 0 ||
			(s.State != SubjectActive && s.State != SubjectShredded) {
			return ErrBadSnapshot
		}
		if _, dup := subjects[s.ID]; dup {
			return ErrBadSnapshot
		}
		subjects[s.ID] = &subjectState{
			id:          s.ID,
			masterKeyID: s.MasterKeyID,
			generation:  s.Generation,
			state:       s.State,
			objects:     s.Objects,
		}
	}
	objects := make(map[string]*objectState, len(snap.Objects))
	for _, o := range snap.Objects {
		if o.ID == "" || o.Generation == 0 {
			return ErrBadSnapshot
		}
		if _, ok := subjects[o.SubjectID]; !ok {
			return ErrBadSnapshot
		}
		if _, dup := objects[o.ID]; dup {
			return ErrBadSnapshot
		}
		objects[o.ID] = &objectState{
			id:          o.ID,
			subjectID:   o.SubjectID,
			dekID:       o.DEKID,
			masterKeyID: o.MasterKeyID,
			generation:  o.Generation,
			readable:    o.Readable,
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.subjects = subjects
	v.objects = objects
	v.shreds = snap.Shreds
	v.rewraps = snap.Rewraps
	return nil
}

// Stats returns the current vault counters.
func (v *CryptoShredVault) Stats() VaultStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	stats := VaultStats{
		Subjects: len(v.subjects),
		Objects:  len(v.objects),
		Shreds:   v.shreds,
		Rewraps:  v.rewraps,
	}
	for _, sub := range v.subjects {
		if sub.state == SubjectShredded {
			stats.ShreddedSubjects++
		} else {
			stats.ActiveSubjects++
		}
	}
	for _, obj := range v.objects {
		if obj.readable {
			stats.ReadableObjects++
		}
	}
	return stats
}
