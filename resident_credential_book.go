package task

import "errors"

var (
	ErrNotImplemented      = errors.New("not implemented")
	ErrInvalidCredential   = errors.New("invalid credential")
	ErrCredentialExists    = errors.New("credential exists")
	ErrCredentialNotFound  = errors.New("credential not found")
	ErrCredentialRetired   = errors.New("credential retired")
	ErrNoEvictionCandidate = errors.New("no eviction candidate")
	ErrSlotLimit           = errors.New("slot limit")
	ErrRequestConflict     = errors.New("request conflict")
	ErrTickOrder           = errors.New("tick order")
	ErrSnapshotVersion     = errors.New("snapshot version")
)

const (
	CredentialActive  = "active"
	CredentialEvicted = "evicted"
)

type RegisterRequest struct {
	CredentialID string
	UserID       string
	RequestID    string
	Tick         int64
}

type RegisterResult struct {
	CredentialID string
	UserID       string
	State        string
	EvictedID    string
	Replayed     bool
}

type CredentialView struct {
	CredentialID string
	UserID       string
	State        string
	Protected    bool
	LastUsedTick int64
	Uses         int
}

type Snapshot struct {
	Version     int
	SlotLimit   int
	Credentials []CredentialView
	Requests    []string
	Evicted     []string
	Stats       Stats
}

type Stats struct {
	Active          int
	Protected       int
	Evicted         int
	Registrations   int
	Evictions       int
	Authentications int
}

type credentialState struct {
	view          CredentialView
	requestForAdd string
}

type ResidentCredentialBook struct {
	slotLimit int
	creds     map[string]*credentialState
	requests  map[string]string
	evicted   map[string]string
	stats     Stats
}

func NewResidentCredentialBook(slotLimit int) *ResidentCredentialBook {
	return &ResidentCredentialBook{
		slotLimit: slotLimit,
		creds:     make(map[string]*credentialState),
		requests:  make(map[string]string),
		evicted:   make(map[string]string),
	}
}

func (b *ResidentCredentialBook) Register(req RegisterRequest) (RegisterResult, error) {
	return RegisterResult{}, ErrNotImplemented
}

func (b *ResidentCredentialBook) Authenticate(credentialID string, tick int64) error {
	return ErrNotImplemented
}

func (b *ResidentCredentialBook) Protect(credentialID string) error {
	return ErrNotImplemented
}

func (b *ResidentCredentialBook) Unprotect(credentialID string) error {
	return ErrNotImplemented
}

func (b *ResidentCredentialBook) Evict(credentialID, requestID string) error {
	return ErrNotImplemented
}

func (b *ResidentCredentialBook) Credential(credentialID string) (CredentialView, error) {
	return CredentialView{}, ErrNotImplemented
}

func (b *ResidentCredentialBook) List() []CredentialView {
	return nil
}

func (b *ResidentCredentialBook) SetSlotLimit(limit int) error {
	return ErrNotImplemented
}

func (b *ResidentCredentialBook) Snapshot() Snapshot {
	return Snapshot{}
}

func (b *ResidentCredentialBook) Restore(s Snapshot) error {
	return ErrNotImplemented
}

func (b *ResidentCredentialBook) Stats() Stats {
	return Stats{}
}
