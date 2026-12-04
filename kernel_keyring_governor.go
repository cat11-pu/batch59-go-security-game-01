package task

import (
	"errors"
	"time"
)

var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrInvalidRequest  = errors.New("invalid request")
	ErrBadConfig       = errors.New("bad config")
	ErrKeyringExists   = errors.New("keyring exists")
	ErrKeyringNotFound = errors.New("keyring not found")
	ErrKeyringBudget   = errors.New("keyring budget exceeded")
	ErrUnknownOwner    = errors.New("unknown owner")
	ErrKeyExists       = errors.New("key exists")
	ErrUnknownKey      = errors.New("unknown key")
	ErrKeyType         = errors.New("key type not allowed")
	ErrKeyOwner        = errors.New("key owner mismatch")
	ErrQuotaExceeded   = errors.New("quota exceeded")
	ErrKeyringFull     = errors.New("keyring full")
	ErrNotLinked       = errors.New("key not linked")
	ErrKeyRevoked      = errors.New("key revoked")
	ErrKeyInvalidated  = errors.New("key invalidated")
	ErrKeyExpired      = errors.New("key expired")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

type KeyringConfig struct {
	MaxKeysPerOwner     int
	MaxBytesPerOwner    int
	MaxKeyringsPerOwner int
	MaxLinksPerKeyring  int
	AllowedTypes        []string
}

type KeyringInfo struct {
	OwnerID  string
	Name     string
	Sequence uint64
	Links    int
}

type KeyInfo struct {
	KeyID        string
	OwnerID      string
	KeyType      string
	Description  string
	State        string
	PayloadBytes int
	ExpiresAt    time.Time
	Sequence     uint64
	Linked       int
}

type KeyQuota struct {
	Keys        int
	Bytes       int
	MaxKeys     int
	MaxBytes    int
	Keyrings    int
	MaxKeyrings int
}

type KeyringStats struct {
	Owners   int
	Keyrings int
	Keys     int
	Bytes    int
	Reaped   int
}

type KernelKeyringGovernor struct {
	cfg KeyringConfig
}

func NewKernelKeyringGovernor(cfg KeyringConfig) (*KernelKeyringGovernor, error) {
	return &KernelKeyringGovernor{cfg: cfg}, nil
}

func (g *KernelKeyringGovernor) Config() KeyringConfig {
	return g.cfg
}

func (g *KernelKeyringGovernor) SetNow(now time.Time) {
}

func (g *KernelKeyringGovernor) CreateKeyring(ownerID, name string) (KeyringInfo, error) {
	return KeyringInfo{}, ErrNotImplemented
}

func (g *KernelKeyringGovernor) AddKey(ownerID, keyType, description string, payload []byte, expiresAt time.Time) (KeyInfo, error) {
	return KeyInfo{}, ErrNotImplemented
}

func (g *KernelKeyringGovernor) LinkKey(ownerID, keyringName, keyID string) error {
	return ErrNotImplemented
}

func (g *KernelKeyringGovernor) UnlinkKey(ownerID, keyringName, keyID string) error {
	return ErrNotImplemented
}

func (g *KernelKeyringGovernor) RevokeKey(keyID string) error {
	return ErrNotImplemented
}

func (g *KernelKeyringGovernor) InvalidateKey(keyID string) error {
	return ErrNotImplemented
}

func (g *KernelKeyringGovernor) KeyInfo(keyID string) (KeyInfo, bool) {
	return KeyInfo{}, false
}

func (g *KernelKeyringGovernor) ListKeyring(ownerID, keyringName string) ([]KeyInfo, error) {
	return nil, ErrNotImplemented
}

func (g *KernelKeyringGovernor) Reap() int {
	return 0
}

func (g *KernelKeyringGovernor) Quota(ownerID string) (KeyQuota, error) {
	return KeyQuota{}, ErrNotImplemented
}

func (g *KernelKeyringGovernor) Stats() KeyringStats {
	return KeyringStats{}
}

func (g *KernelKeyringGovernor) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

func (g *KernelKeyringGovernor) Restore(data []byte) error {
	return ErrNotImplemented
}
