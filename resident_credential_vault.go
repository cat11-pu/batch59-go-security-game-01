package task

import (
	"errors"
	"time"
)

var (
	ErrNotImplemented    = errors.New("not implemented")
	ErrInvalidRequest    = errors.New("invalid request")
	ErrBadConfig         = errors.New("bad config")
	ErrCredentialExists  = errors.New("credential exists")
	ErrSlotsFull         = errors.New("slots full")
	ErrUnknownCredential = errors.New("unknown credential")
	ErrBadSnapshot       = errors.New("bad snapshot")
)

type VaultConfig struct {
	PerRPSlots      int
	GlobalSlots     int
	RetentionWindow time.Duration
}

type CredentialRequest struct {
	RPID           string
	UserHandle     string
	UserName       string
	BackupEligible bool
}

type Credential struct {
	ID             string
	RPID           string
	UserHandle     string
	UserName       string
	BackupEligible bool
	CreatedAt      time.Time
	LastUsedAt     time.Time
	UseCount       int
	Sequence       uint64
}

type VaultStats struct {
	Credentials int
	RPs         int
	Evictions   int
	Protected   int
}

type ResidentCredentialVault struct {
	cfg VaultConfig
}

func NewResidentCredentialVault(cfg VaultConfig) (*ResidentCredentialVault, error) {
	return &ResidentCredentialVault{cfg: cfg}, nil
}

func (v *ResidentCredentialVault) Config() VaultConfig {
	return v.cfg
}

func (v *ResidentCredentialVault) SetNow(now time.Time) {
}

func (v *ResidentCredentialVault) Register(req CredentialRequest) (Credential, error) {
	return Credential{}, ErrNotImplemented
}

func (v *ResidentCredentialVault) Lookup(rpID, userHandle string) (Credential, bool) {
	return Credential{}, false
}

func (v *ResidentCredentialVault) CredentialInfo(credentialID string) (Credential, bool) {
	return Credential{}, false
}

func (v *ResidentCredentialVault) List(rpID string) []Credential {
	return nil
}

func (v *ResidentCredentialVault) Touch(credentialID string) error {
	return ErrNotImplemented
}

func (v *ResidentCredentialVault) Remove(credentialID string) error {
	return ErrNotImplemented
}

func (v *ResidentCredentialVault) SetLimits(perRP, global int) error {
	return ErrNotImplemented
}

func (v *ResidentCredentialVault) Stats() VaultStats {
	return VaultStats{}
}

func (v *ResidentCredentialVault) SweepUnused(before time.Time) int {
	return 0
}

func (v *ResidentCredentialVault) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

func (v *ResidentCredentialVault) Restore(data []byte) error {
	return ErrNotImplemented
}
