package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors reported while managing tenants, key versions and envelopes.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrTenantExists      = errors.New("tenant already registered")
	ErrTenantNotFound    = errors.New("tenant not found")
	ErrVersionNotFound   = errors.New("key version not found")
	ErrVersionBudget     = errors.New("key version budget exhausted")
	ErrVersionActive     = errors.New("active key version cannot be destroyed")
	ErrVersionDestroyed  = errors.New("key version destroyed")
	ErrEnvelopeNotFound  = errors.New("envelope not found")
	ErrEnvelopeBudget    = errors.New("envelope budget exhausted")
	ErrEnvelopeDestroyed = errors.New("envelope destroyed")
	ErrRequestConflict   = errors.New("request id reused with another data key")
	ErrBadSnapshot       = errors.New("malformed escrow snapshot")
)

// KekState is the state of one key-encryption-key version.
type KekState string

// Key-encryption-key version states.
const (
	KekActive      KekState = "active"
	KekDecryptOnly KekState = "decrypt-only"
	KekDestroyed   KekState = "destroyed"
)

// EscrowConfig carries the version and live envelope bounds. Non-positive
// values mean no bound.
type EscrowConfig struct {
	MaxVersions  int
	MaxEnvelopes int
}

// KekVersion is one key-encryption-key version of a tenant.
type KekVersion struct {
	Version     int
	State       KekState
	CreatedAt   time.Time
	DestroyedAt time.Time
}

// Envelope is one data key wrapped under one key-encryption-key version.
type Envelope struct {
	EnvelopeID  string
	TenantID    string
	DekDigest   string
	KekVersion  int
	WrappedBlob string
	CreatedAt   time.Time
	RewrapCount int
	Destroyed   bool
}

// EnvelopeRequest asks for one envelope and carries the idempotency key.
type EnvelopeRequest struct {
	TenantID  string
	RequestID string
	DekDigest string
}

// EnvelopeSecret is the material returned by an allowed unwrap.
type EnvelopeSecret struct {
	EnvelopeID  string
	TenantID    string
	DekDigest   string
	KekVersion  int
	WrappedBlob string
}

// EscrowStats reports tenant, version and envelope occupancy.
type EscrowStats struct {
	Tenants            int
	Versions           int
	ActiveVersions     int
	Envelopes          int
	LiveEnvelopes      int
	DestroyedEnvelopes int
	Rewraps            int
}

const (
	snapshotMagic    = "gsb/batch59-go-safety-other-01:envelope-key-escrow"
	snapshotFormatV1 = 1
	envelopeIDPrefix = "env-"
)

// idempotencyRecord binds a tenant-scoped request id to the envelope it
// created and the data-key digest it was submitted with.
type idempotencyRecord struct {
	DekDigest  string `json:"dekDigest"`
	EnvelopeID string `json:"envelopeID"`
}

// tenantRecord is the mutable state of one registered tenant.
type tenantRecord struct {
	ID           string                       `json:"id"`
	NextVersion  int                          `json:"nextVersion"`
	ActiveVer    int                          `json:"activeVersion"`
	Versions     map[int]*KekVersion          `json:"versions"`
	VersionOrder []int                        `json:"versionOrder"`
	Requests     map[string]idempotencyRecord `json:"requests"`
}

// tenantSnapshot is the serializable shape of one tenant.
type tenantSnapshot struct {
	ID          string                       `json:"id"`
	NextVersion int                          `json:"nextVersion"`
	ActiveVer   int                          `json:"activeVersion"`
	Versions    []KekVersion                 `json:"versions"`
	Requests    map[string]idempotencyRecord `json:"requests"`
}

// snapshotDTO is the versioned snapshot payload.
type snapshotDTO struct {
	Magic       string            `json:"magic"`
	Format      int               `json:"format"`
	EnvelopeSeq int64             `json:"envelopeSeq"`
	Rewraps     int               `json:"rewraps"`
	Tenants     []*tenantSnapshot `json:"tenants"`
	Envelopes   []*Envelope       `json:"envelopes"`
}

// EnvelopeKeyEscrow owns tenants, key versions, envelopes and request
// idempotency records. All mutable state is guarded by mu so that every
// public operation is an atomic read-modify-write step.
type EnvelopeKeyEscrow struct {
	cfg EscrowConfig
	now time.Time
	mu  sync.Mutex

	tenants     map[string]*tenantRecord
	envelopes   map[string]*Envelope
	envelopeSeq int64
	rewrapTotal int
	wrapNonce   uint64
}

// NewEnvelopeKeyEscrow builds an empty escrow with the given bounds.
func NewEnvelopeKeyEscrow(cfg EscrowConfig) *EnvelopeKeyEscrow {
	return &EnvelopeKeyEscrow{
		cfg:       cfg,
		tenants:   make(map[string]*tenantRecord),
		envelopes: make(map[string]*Envelope),
	}
}

// Config returns the limits the escrow was built with.
func (e *EnvelopeKeyEscrow) Config() EscrowConfig {
	return e.cfg
}

// SetNow moves the module clock used for creation records.
func (e *EnvelopeKeyEscrow) SetNow(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

func (e *EnvelopeKeyEscrow) ensureInitializedLocked() {
	if e.tenants == nil {
		e.tenants = make(map[string]*tenantRecord)
	}
	if e.envelopes == nil {
		e.envelopes = make(map[string]*Envelope)
	}
}

func (e *EnvelopeKeyEscrow) currentTimeLocked() time.Time {
	if e.now.IsZero() {
		return time.Now().UTC()
	}
	return e.now
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

// newEnvelopeID allocates the next monotonic, process-unique envelope id.
func (e *EnvelopeKeyEscrow) newEnvelopeIDLocked() string {
	e.envelopeSeq++
	return envelopeIDPrefix + fmt.Sprintf("%06d", e.envelopeSeq)
}

// sealBlobLocked derives fresh opaque wrapping material. The monotonic
// nonce makes every seal (and every rewrap refresh) distinct even when the
// injected clock is frozen.
func (e *EnvelopeKeyEscrow) sealBlobLocked(tenantID, envelopeID string, kekVersion, rewrapCount int) string {
	e.wrapNonce++
	material := fmt.Sprintf("%s|%s|%d|%d|%d|%d",
		tenantID, envelopeID, kekVersion, rewrapCount, e.wrapNonce, e.currentTimeLocked().UnixNano())
	sum := sha256.Sum256([]byte(material))
	return fmt.Sprintf("kek-v%d:%s", kekVersion, hex.EncodeToString(sum[:]))
}

func (e *EnvelopeKeyEscrow) liveEnvelopeCountLocked() int {
	live := 0
	for _, envelope := range e.envelopes {
		if !envelope.Destroyed {
			live++
		}
	}
	return live
}

// RegisterTenant registers one tenant and creates its first active key
// version.
func (e *EnvelopeKeyEscrow) RegisterTenant(tenantID string) error {
	if !nonBlank(tenantID) {
		return ErrInvalidRequest
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureInitializedLocked()
	if _, exists := e.tenants[tenantID]; exists {
		return ErrTenantExists
	}
	createdAt := e.currentTimeLocked()
	e.tenants[tenantID] = &tenantRecord{
		ID:          tenantID,
		NextVersion: 2,
		ActiveVer:   1,
		Versions: map[int]*KekVersion{
			1: {Version: 1, State: KekActive, CreatedAt: createdAt},
		},
		VersionOrder: []int{1},
		Requests:     make(map[string]idempotencyRecord),
	}
	return nil
}

// Rotate promotes a fresh key version to active and demotes the previous one
// to decrypt-only. The demotion and promotion happen in one critical section,
// so concurrent envelope creation can only observe the old or the new active
// version.
func (e *EnvelopeKeyEscrow) Rotate(tenantID string) (KekVersion, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureInitializedLocked()
	tenant, exists := e.tenants[tenantID]
	if !exists {
		return KekVersion{}, ErrTenantNotFound
	}
	if e.cfg.MaxVersions > 0 && len(tenant.Versions) >= e.cfg.MaxVersions {
		return KekVersion{}, ErrVersionBudget
	}

	previous := tenant.Versions[tenant.ActiveVer]
	previous.State = KekDecryptOnly

	nextVersion := tenant.NextVersion
	tenant.NextVersion++
	version := &KekVersion{
		Version:   nextVersion,
		State:     KekActive,
		CreatedAt: e.currentTimeLocked(),
	}
	tenant.Versions[nextVersion] = version
	tenant.VersionOrder = append(tenant.VersionOrder, nextVersion)
	tenant.ActiveVer = nextVersion
	return *version, nil
}

// Versions returns every key version of one tenant in ascending order as a
// copy that callers may freely mutate.
func (e *EnvelopeKeyEscrow) Versions(tenantID string) ([]KekVersion, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tenant, exists := e.tenants[tenantID]
	if !exists {
		return nil, ErrTenantNotFound
	}
	versions := make([]KekVersion, 0, len(tenant.VersionOrder))
	for _, number := range tenant.VersionOrder {
		versions = append(versions, *tenant.Versions[number])
	}
	return versions, nil
}

// CreateEnvelope wraps one data key under the current active version. A
// tenant-scoped request id is idempotent: the same request and digest replay
// the original envelope without consuming budget or sequence numbers.
func (e *EnvelopeKeyEscrow) CreateEnvelope(req EnvelopeRequest) (Envelope, error) {
	if !nonBlank(req.TenantID) || !nonBlank(req.RequestID) || !nonBlank(req.DekDigest) {
		return Envelope{}, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureInitializedLocked()
	tenant, exists := e.tenants[req.TenantID]
	if !exists {
		return Envelope{}, ErrTenantNotFound
	}

	if record, seen := tenant.Requests[req.RequestID]; seen {
		if record.DekDigest != req.DekDigest {
			return Envelope{}, ErrRequestConflict
		}
		original := e.envelopes[record.EnvelopeID]
		return *original, nil
	}

	if e.cfg.MaxEnvelopes > 0 && e.liveEnvelopeCountLocked() >= e.cfg.MaxEnvelopes {
		return Envelope{}, ErrEnvelopeBudget
	}

	envelopeID := e.newEnvelopeIDLocked()
	envelope := &Envelope{
		EnvelopeID: envelopeID,
		TenantID:   req.TenantID,
		DekDigest:  req.DekDigest,
		KekVersion: tenant.ActiveVer,
		CreatedAt:  e.currentTimeLocked(),
	}
	envelope.WrappedBlob = e.sealBlobLocked(envelope.TenantID, envelopeID, envelope.KekVersion, 0)

	e.envelopes[envelopeID] = envelope
	tenant.Requests[req.RequestID] = idempotencyRecord{
		DekDigest:  req.DekDigest,
		EnvelopeID: envelopeID,
	}
	return *envelope, nil
}

// Rewrap moves one envelope to the current active version and refreshes its
// wrapping material. An envelope already on the active version is returned
// unchanged and does not count a migration.
func (e *EnvelopeKeyEscrow) Rewrap(envelopeID string) (Envelope, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	envelope, exists := e.envelopes[envelopeID]
	if !exists {
		return Envelope{}, ErrEnvelopeNotFound
	}
	if envelope.Destroyed {
		return Envelope{}, ErrEnvelopeDestroyed
	}
	tenant, exists := e.tenants[envelope.TenantID]
	if !exists {
		return Envelope{}, ErrEnvelopeNotFound
	}
	if envelope.KekVersion == tenant.ActiveVer {
		return *envelope, nil
	}
	referenced, ok := tenant.Versions[envelope.KekVersion]
	if !ok || referenced.State == KekDestroyed {
		return Envelope{}, ErrEnvelopeDestroyed
	}

	envelope.KekVersion = tenant.ActiveVer
	envelope.RewrapCount++
	e.rewrapTotal++
	envelope.WrappedBlob = e.sealBlobLocked(envelope.TenantID, envelope.EnvelopeID, envelope.KekVersion, envelope.RewrapCount)
	return *envelope, nil
}

// Unwrap returns the wrapped material of one live envelope. Versions in the
// active or decrypt-only state still allow unwrap; a destroyed envelope does
// not.
func (e *EnvelopeKeyEscrow) Unwrap(envelopeID string) (EnvelopeSecret, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	envelope, exists := e.envelopes[envelopeID]
	if !exists {
		return EnvelopeSecret{}, ErrEnvelopeNotFound
	}
	if envelope.Destroyed {
		return EnvelopeSecret{}, ErrEnvelopeDestroyed
	}
	if tenant, ok := e.tenants[envelope.TenantID]; ok {
		if version, ok := tenant.Versions[envelope.KekVersion]; ok && version.State == KekDestroyed {
			return EnvelopeSecret{}, ErrEnvelopeDestroyed
		}
	}
	return EnvelopeSecret{
		EnvelopeID:  envelope.EnvelopeID,
		TenantID:    envelope.TenantID,
		DekDigest:   envelope.DekDigest,
		KekVersion:  envelope.KekVersion,
		WrappedBlob: envelope.WrappedBlob,
	}, nil
}

// DestroyVersion permanently destroys one non-active key version and, in the
// same atomic step, marks every live envelope still referencing it as
// destroyed. The returned count is the number of envelopes newly destroyed by
// this operation.
func (e *EnvelopeKeyEscrow) DestroyVersion(tenantID string, version int) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tenant, exists := e.tenants[tenantID]
	if !exists {
		return 0, ErrTenantNotFound
	}
	target, exists := tenant.Versions[version]
	if !exists {
		return 0, ErrVersionNotFound
	}
	switch target.State {
	case KekActive:
		return 0, ErrVersionActive
	case KekDestroyed:
		return 0, ErrVersionDestroyed
	}

	target.State = KekDestroyed
	target.DestroyedAt = e.currentTimeLocked()

	affected := 0
	for _, envelope := range e.envelopes {
		if envelope.TenantID == tenantID && envelope.KekVersion == version && !envelope.Destroyed {
			envelope.Destroyed = true
			affected++
		}
	}
	return affected, nil
}

// EnvelopeInfo returns a copy of one envelope.
func (e *EnvelopeKeyEscrow) EnvelopeInfo(envelopeID string) (Envelope, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	envelope, exists := e.envelopes[envelopeID]
	if !exists {
		return Envelope{}, false
	}
	return *envelope, true
}

// Stats reports tenants, versions and envelope occupancy.
func (e *EnvelopeKeyEscrow) Stats() EscrowStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	stats := EscrowStats{Rewraps: e.rewrapTotal}
	stats.Tenants = len(e.tenants)
	for _, tenant := range e.tenants {
		stats.Versions += len(tenant.Versions)
		for _, version := range tenant.Versions {
			if version.State == KekActive {
				stats.ActiveVersions++
			}
		}
	}
	for _, envelope := range e.envelopes {
		stats.Envelopes++
		if envelope.Destroyed {
			stats.DestroyedEnvelopes++
		} else {
			stats.LiveEnvelopes++
		}
	}
	return stats
}

// Snapshot exports tenants, version states, envelopes, idempotency records
// and the envelope sequence as a self-describing JSON payload.
func (e *EnvelopeKeyEscrow) Snapshot() ([]byte, error) {
	e.mu.Lock()
	dto := snapshotDTO{
		Magic:       snapshotMagic,
		Format:      snapshotFormatV1,
		EnvelopeSeq: e.envelopeSeq,
		Rewraps:     e.rewrapTotal,
		Tenants:     make([]*tenantSnapshot, 0, len(e.tenants)),
		Envelopes:   make([]*Envelope, 0, len(e.envelopes)),
	}
	for _, tenant := range e.tenants {
		shard := &tenantSnapshot{
			ID:          tenant.ID,
			NextVersion: tenant.NextVersion,
			ActiveVer:   tenant.ActiveVer,
			Versions:    make([]KekVersion, 0, len(tenant.VersionOrder)),
			Requests:    make(map[string]idempotencyRecord, len(tenant.Requests)),
		}
		for _, number := range tenant.VersionOrder {
			shard.Versions = append(shard.Versions, *tenant.Versions[number])
		}
		for requestID, record := range tenant.Requests {
			shard.Requests[requestID] = record
		}
		dto.Tenants = append(dto.Tenants, shard)
	}
	for _, envelope := range e.envelopes {
		copy := *envelope
		dto.Envelopes = append(dto.Envelopes, &copy)
	}
	e.mu.Unlock()

	return json.MarshalIndent(dto, "", "  ")
}

// Restore replaces the whole escrow state from a snapshot. The payload is
// fully decoded and validated before any live state is touched, so a bad
// snapshot leaves the escrow unchanged.
func (e *EnvelopeKeyEscrow) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var dto snapshotDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return ErrBadSnapshot
	}
	if dto.Magic != snapshotMagic || dto.Format != snapshotFormatV1 {
		return ErrBadSnapshot
	}

	restoredTenants := make(map[string]*tenantRecord, len(dto.Tenants))
	for _, shard := range dto.Tenants {
		if !nonBlank(shard.ID) {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredTenants[shard.ID]; duplicate {
			return ErrBadSnapshot
		}
		tenant := &tenantRecord{
			ID:       shard.ID,
			Versions: make(map[int]*KekVersion, len(shard.Versions)),
			Requests: make(map[string]idempotencyRecord, len(shard.Requests)),
		}
		activeCount := 0
		maxVersion := 0
		for index := range shard.Versions {
			version := shard.Versions[index]
			if version.Version <= 0 {
				return ErrBadSnapshot
			}
			if _, duplicate := tenant.Versions[version.Version]; duplicate {
				return ErrBadSnapshot
			}
			switch version.State {
			case KekActive:
				activeCount++
				tenant.ActiveVer = version.Version
			case KekDecryptOnly, KekDestroyed:
			default:
				return ErrBadSnapshot
			}
			if version.Version > maxVersion {
				maxVersion = version.Version
			}
			copy := version
			tenant.Versions[version.Version] = &copy
			tenant.VersionOrder = append(tenant.VersionOrder, version.Version)
		}
		if len(tenant.Versions) == 0 || activeCount != 1 {
			return ErrBadSnapshot
		}
		sortInts(tenant.VersionOrder)
		// Always allocate past the highest known number, including destroyed
		// ones, so version numbers are never reused after restore.
		tenant.NextVersion = maxVersion + 1
		if shard.ActiveVer != tenant.ActiveVer {
			return ErrBadSnapshot
		}
		for requestID, record := range shard.Requests {
			if requestID == "" || record.EnvelopeID == "" || !nonBlank(record.DekDigest) {
				return ErrBadSnapshot
			}
			tenant.Requests[requestID] = record
		}
		restoredTenants[shard.ID] = tenant
	}

	restoredEnvelopes := make(map[string]*Envelope, len(dto.Envelopes))
	restoredSeq := dto.EnvelopeSeq
	for index := range dto.Envelopes {
		envelope := dto.Envelopes[index]
		if envelope == nil || envelope.EnvelopeID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredEnvelopes[envelope.EnvelopeID]; duplicate {
			return ErrBadSnapshot
		}
		tenant, exists := restoredTenants[envelope.TenantID]
		if !exists {
			return ErrBadSnapshot
		}
		if _, exists := tenant.Versions[envelope.KekVersion]; !exists {
			return ErrBadSnapshot
		}
		copy := *envelope
		restoredEnvelopes[envelope.EnvelopeID] = &copy
		if sequence, ok := parseEnvelopeSequence(envelope.EnvelopeID); ok && sequence > restoredSeq {
			restoredSeq = sequence
		}
	}

	for _, tenant := range restoredTenants {
		for _, record := range tenant.Requests {
			envelope, exists := restoredEnvelopes[record.EnvelopeID]
			if !exists || envelope.TenantID != tenant.ID {
				return ErrBadSnapshot
			}
		}
	}

	e.mu.Lock()
	e.ensureInitializedLocked()
	e.tenants = restoredTenants
	e.envelopes = restoredEnvelopes
	e.envelopeSeq = restoredSeq
	e.rewrapTotal = dto.Rewraps
	e.mu.Unlock()
	return nil
}

func sortInts(values []int) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j-1] > values[j]; j-- {
			values[j-1], values[j] = values[j], values[j-1]
		}
	}
}

func parseEnvelopeSequence(envelopeID string) (int64, bool) {
	if !strings.HasPrefix(envelopeID, envelopeIDPrefix) {
		return 0, false
	}
	number, err := strconv.ParseInt(strings.TrimPrefix(envelopeID, envelopeIDPrefix), 10, 64)
	if err != nil || number <= 0 {
		return 0, false
	}
	return number, true
}
