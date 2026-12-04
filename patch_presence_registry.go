package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the patch presence registry.
var (
	ErrBadConfig        = errors.New("invalid presence config")
	ErrBadPatch         = errors.New("invalid patch entry")
	ErrPatchExists      = errors.New("patch already published")
	ErrPatchNotFound    = errors.New("patch not found")
	ErrPatchRevoked     = errors.New("patch is already revoked")
	ErrPatchBudget      = errors.New("patch budget exceeded")
	ErrRevisionStale    = errors.New("catalog revision is stale")
	ErrBadArtifact      = errors.New("invalid artifact")
	ErrArtifactNotFound = errors.New("artifact not found")
	ErrArtifactBudget   = errors.New("artifact budget exceeded")
	ErrUnknownHost      = errors.New("host not found")
	ErrBadSnapshot      = errors.New("malformed presence snapshot")
)

// PresenceConfig carries the catalog and host budgets.
type PresenceConfig struct {
	MaxPatches          int
	MaxArtifactsPerHost int
}

// PatchEntry is one published patch with its build fingerprints.
type PatchEntry struct {
	PatchID              string
	FixedFingerprints    []string
	AffectedFingerprints []string
	FixVersion           string
}

// PatchInfo is the stored view of one patch entry.
type PatchInfo struct {
	PatchID              string
	FixedFingerprints    []string
	AffectedFingerprints []string
	FixVersion           string
	Revoked              bool
	Sequence             int
}

// Artifact is one build artifact observed on a host.
type Artifact struct {
	Name         string
	Digest       string
	VersionLabel string
}

// ArtifactInfo is the stored view of one host artifact.
type ArtifactInfo struct {
	HostID       string
	Name         string
	Digest       string
	VersionLabel string
}

// PatchState is the presence conclusion for one artifact.
type PatchState string

// Presence conclusions.
const (
	StateFixed      PatchState = "fixed"
	StateVulnerable PatchState = "vulnerable"
	StateUnknown    PatchState = "unknown"
)

// VerdictReason explains one presence conclusion.
type VerdictReason string

// Presence reasons.
const (
	ReasonFixedByPatch    VerdictReason = "fixed-by-patch"
	ReasonRevokedFix      VerdictReason = "revoked-fix"
	ReasonKnownVulnerable VerdictReason = "known-vulnerable"
	ReasonNoMatch         VerdictReason = "no-match"
)

// Verdict is the presence conclusion of one artifact.
type Verdict struct {
	HostID          string
	Name            string
	Digest          string
	State           PatchState
	PatchID         string
	Reason          VerdictReason
	CatalogRevision int
	Cached          bool
}

// PresenceStats reports cumulative counters.
type PresenceStats struct {
	Publishes   int
	Revocations int
	Evaluations int
	CacheHits   int
	Fixed       int
	Vulnerable  int
	Unknown     int
	Rejections  int
}

// PatchPresenceRegistry owns the patch catalog and host artifacts.
type PatchPresenceRegistry struct {
	cfg PresenceConfig
	mu  sync.Mutex
}

// NewPatchPresenceRegistry builds an empty registry with the given budgets.
func NewPatchPresenceRegistry(cfg PresenceConfig) *PatchPresenceRegistry {
	return &PatchPresenceRegistry{cfg: cfg}
}

// Config returns the budgets the registry was built with.
func (r *PatchPresenceRegistry) Config() PresenceConfig {
	return r.cfg
}

// Revision returns the current catalog revision.
func (r *PatchPresenceRegistry) Revision() int {
	return 0
}

// Publish adds one patch entry when the expected revision still matches.
func (r *PatchPresenceRegistry) Publish(patch PatchEntry, expectedRevision int) (PatchInfo, error) {
	return PatchInfo{}, errNotImplemented
}

// Revoke marks one patch entry revoked at a new catalog revision.
func (r *PatchPresenceRegistry) Revoke(patchID string, expectedRevision int) (PatchInfo, error) {
	return PatchInfo{}, errNotImplemented
}

// PatchInfo returns one patch entry by id.
func (r *PatchPresenceRegistry) PatchInfo(patchID string) (PatchInfo, bool) {
	return PatchInfo{}, false
}

// RegisterArtifact stores or replaces one artifact observed on a host.
func (r *PatchPresenceRegistry) RegisterArtifact(hostID string, art Artifact) (ArtifactInfo, error) {
	return ArtifactInfo{}, errNotImplemented
}

// RemoveArtifact drops one host artifact by name.
func (r *PatchPresenceRegistry) RemoveArtifact(hostID, name string) error {
	return errNotImplemented
}

// HostArtifacts returns every artifact of one host in name order.
func (r *PatchPresenceRegistry) HostArtifacts(hostID string) ([]ArtifactInfo, bool) {
	return nil, false
}

// Evaluate resolves the presence conclusion of one host artifact.
func (r *PatchPresenceRegistry) Evaluate(hostID, name string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Stats returns cumulative counters.
func (r *PatchPresenceRegistry) Stats() PresenceStats {
	return PresenceStats{}
}

// Snapshot exports the catalog revision, patches and host artifacts.
func (r *PatchPresenceRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (r *PatchPresenceRegistry) Restore(data []byte) error {
	return errNotImplemented
}
