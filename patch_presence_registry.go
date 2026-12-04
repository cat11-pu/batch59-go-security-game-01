package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch59-go-safety-vuln-09/patch-presence-registry"
	snapshotVersion = 1

	minFingerprintLength = 8
	maxFingerprintLength = 64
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

type patchRecord struct {
	ID                   string   `json:"patch_id"`
	FixedFingerprints    []string `json:"fixed_fingerprints"`
	AffectedFingerprints []string `json:"affected_fingerprints"`
	FixVersion           string   `json:"fix_version,omitempty"`
	Revoked              bool     `json:"revoked"`
	Sequence             int      `json:"sequence"`
}

type artifactRecord struct {
	HostID       string `json:"host_id"`
	Name         string `json:"name"`
	Digest       string `json:"digest"`
	VersionLabel string `json:"version_label"`
}

type snapshotHost struct {
	HostID    string            `json:"host_id"`
	Artifacts []*artifactRecord `json:"artifacts"`
}

type snapshotFile struct {
	Magic    string         `json:"magic"`
	Version  int            `json:"version"`
	Revision int            `json:"revision"`
	Config   PresenceConfig `json:"config"`
	Patches  []*patchRecord `json:"patches"`
	Hosts    []snapshotHost `json:"hosts"`
	Stats    PresenceStats  `json:"stats"`
}

type evaluationCacheKey struct {
	hostID string
	name   string
}

type cachedEvaluation struct {
	verdict  Verdict
	revision int
	digest   string
}

// PatchPresenceRegistry owns the patch catalog and host artifacts.
type PatchPresenceRegistry struct {
	cfg        PresenceConfig
	mu         sync.Mutex
	revision   int
	patches    map[string]*patchRecord
	patchOrder []string
	hosts      map[string]map[string]*artifactRecord
	cache      map[evaluationCacheKey]cachedEvaluation
	stats      PresenceStats
}

// NewPatchPresenceRegistry builds an empty registry with the given budgets.
func NewPatchPresenceRegistry(cfg PresenceConfig) *PatchPresenceRegistry {
	return &PatchPresenceRegistry{
		cfg:     cfg,
		patches: make(map[string]*patchRecord),
		hosts:   make(map[string]map[string]*artifactRecord),
		cache:   make(map[evaluationCacheKey]cachedEvaluation),
	}
}

// Config returns the budgets the registry was built with.
func (r *PatchPresenceRegistry) Config() PresenceConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Revision returns the current catalog revision.
func (r *PatchPresenceRegistry) Revision() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.revision
}

// Stats returns cumulative counters.
func (r *PatchPresenceRegistry) Stats() PresenceStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

func presenceConfigValid(cfg PresenceConfig) bool {
	return cfg.MaxPatches > 0 && cfg.MaxArtifactsPerHost > 0
}

func normalizeFingerprint(value string) (string, bool) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if len(normalized) < minFingerprintLength || len(normalized) > maxFingerprintLength {
		return "", false
	}
	for index := 0; index < len(normalized); index++ {
		character := normalized[index]
		isDigit := character >= '0' && character <= '9'
		isLowerHex := character >= 'a' && character <= 'f'
		if !isDigit && !isLowerHex {
			return "", false
		}
	}
	return normalized, true
}

func normalizePatchEntry(entry PatchEntry) (*patchRecord, error) {
	patchID := strings.TrimSpace(entry.PatchID)
	if patchID == "" {
		return nil, ErrBadPatch
	}

	fixed := make([]string, 0, len(entry.FixedFingerprints))
	for _, fingerprint := range entry.FixedFingerprints {
		normalized, valid := normalizeFingerprint(fingerprint)
		if !valid {
			return nil, ErrBadPatch
		}
		fixed = append(fixed, normalized)
	}

	affected := make([]string, 0, len(entry.AffectedFingerprints))
	for _, fingerprint := range entry.AffectedFingerprints {
		normalized, valid := normalizeFingerprint(fingerprint)
		if !valid {
			return nil, ErrBadPatch
		}
		affected = append(affected, normalized)
	}

	if len(fixed) == 0 && len(affected) == 0 {
		return nil, ErrBadPatch
	}

	fixedSet := make(map[string]struct{}, len(fixed))
	for _, fingerprint := range fixed {
		fixedSet[fingerprint] = struct{}{}
	}
	for _, fingerprint := range affected {
		if _, conflict := fixedSet[fingerprint]; conflict {
			return nil, ErrBadPatch
		}
	}

	return &patchRecord{
		ID:                   patchID,
		FixedFingerprints:    fixed,
		AffectedFingerprints: affected,
		FixVersion:           entry.FixVersion,
	}, nil
}

func normalizeArtifactInput(hostID string, artifact Artifact) (string, string, string, error) {
	canonicalHost := strings.TrimSpace(hostID)
	canonicalName := strings.TrimSpace(artifact.Name)
	canonicalDigest, valid := normalizeFingerprint(artifact.Digest)
	if canonicalHost == "" || canonicalName == "" || !valid {
		return "", "", "", ErrBadArtifact
	}
	return canonicalHost, canonicalName, canonicalDigest, nil
}

func cloneStringSlice(values []string) []string {
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func patchInfoFromRecord(record *patchRecord) PatchInfo {
	return PatchInfo{
		PatchID:              record.ID,
		FixedFingerprints:    cloneStringSlice(record.FixedFingerprints),
		AffectedFingerprints: cloneStringSlice(record.AffectedFingerprints),
		FixVersion:           record.FixVersion,
		Revoked:              record.Revoked,
		Sequence:             record.Sequence,
	}
}

func artifactInfoFromRecord(record *artifactRecord) ArtifactInfo {
	return ArtifactInfo{
		HostID:       record.HostID,
		Name:         record.Name,
		Digest:       record.Digest,
		VersionLabel: record.VersionLabel,
	}
}

func fingerprintListContains(fingerprints []string, target string) bool {
	for _, fingerprint := range fingerprints {
		if fingerprint == target {
			return true
		}
	}
	return false
}

func newerPatch(candidate *patchRecord, current *patchRecord) bool {
	if candidate.Sequence != current.Sequence {
		return candidate.Sequence > current.Sequence
	}
	return candidate.ID > current.ID
}

func resolveVerdict(artifact *artifactRecord, revision int, patches map[string]*patchRecord) Verdict {
	verdict := Verdict{
		HostID:          artifact.HostID,
		Name:            artifact.Name,
		Digest:          artifact.Digest,
		CatalogRevision: revision,
	}

	var fixedWinner *patchRecord
	for _, patch := range patches {
		if patch.Revoked || !fingerprintListContains(patch.FixedFingerprints, artifact.Digest) {
			continue
		}
		if fixedWinner == nil || newerPatch(patch, fixedWinner) {
			fixedWinner = patch
		}
	}
	if fixedWinner != nil {
		verdict.State = StateFixed
		verdict.Reason = ReasonFixedByPatch
		verdict.PatchID = fixedWinner.ID
		return verdict
	}

	var revokedFixWinner *patchRecord
	for _, patch := range patches {
		if !patch.Revoked || !fingerprintListContains(patch.FixedFingerprints, artifact.Digest) {
			continue
		}
		if revokedFixWinner == nil || newerPatch(patch, revokedFixWinner) {
			revokedFixWinner = patch
		}
	}
	if revokedFixWinner != nil {
		verdict.State = StateVulnerable
		verdict.Reason = ReasonRevokedFix
		verdict.PatchID = revokedFixWinner.ID
		return verdict
	}

	var affectedWinner *patchRecord
	for _, patch := range patches {
		if !fingerprintListContains(patch.AffectedFingerprints, artifact.Digest) {
			continue
		}
		if affectedWinner == nil || newerPatch(patch, affectedWinner) {
			affectedWinner = patch
		}
	}
	if affectedWinner != nil {
		verdict.State = StateVulnerable
		verdict.Reason = ReasonKnownVulnerable
		verdict.PatchID = affectedWinner.ID
		return verdict
	}

	verdict.State = StateUnknown
	verdict.Reason = ReasonNoMatch
	return verdict
}

func (r *PatchPresenceRegistry) accountVerdictLocked(verdict Verdict) {
	r.stats.Evaluations++
	switch verdict.State {
	case StateFixed:
		r.stats.Fixed++
	case StateVulnerable:
		r.stats.Vulnerable++
	case StateUnknown:
		r.stats.Unknown++
	}
}

// Publish adds one patch entry when the expected revision still matches.
func (r *PatchPresenceRegistry) Publish(patch PatchEntry, expectedRevision int) (PatchInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !presenceConfigValid(r.cfg) {
		r.stats.Rejections++
		return PatchInfo{}, ErrBadConfig
	}

	record, err := normalizePatchEntry(patch)
	if err != nil {
		r.stats.Rejections++
		return PatchInfo{}, err
	}

	if expectedRevision != r.revision {
		r.stats.Rejections++
		return PatchInfo{}, ErrRevisionStale
	}
	if _, exists := r.patches[record.ID]; exists {
		r.stats.Rejections++
		return PatchInfo{}, ErrPatchExists
	}
	if len(r.patches) >= r.cfg.MaxPatches {
		r.stats.Rejections++
		return PatchInfo{}, ErrPatchBudget
	}

	r.revision++
	record.Sequence = r.revision
	r.patches[record.ID] = record
	r.patchOrder = append(r.patchOrder, record.ID)
	r.cache = make(map[evaluationCacheKey]cachedEvaluation)
	r.stats.Publishes++

	return patchInfoFromRecord(record), nil
}

// Revoke marks one patch entry revoked at a new catalog revision.
func (r *PatchPresenceRegistry) Revoke(patchID string, expectedRevision int) (PatchInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !presenceConfigValid(r.cfg) {
		r.stats.Rejections++
		return PatchInfo{}, ErrBadConfig
	}

	canonicalID := strings.TrimSpace(patchID)
	record, exists := r.patches[canonicalID]
	if !exists {
		r.stats.Rejections++
		return PatchInfo{}, ErrPatchNotFound
	}
	if expectedRevision != r.revision {
		r.stats.Rejections++
		return PatchInfo{}, ErrRevisionStale
	}
	if record.Revoked {
		r.stats.Rejections++
		return PatchInfo{}, ErrPatchRevoked
	}

	r.revision++
	record.Revoked = true
	record.Sequence = r.revision
	r.cache = make(map[evaluationCacheKey]cachedEvaluation)
	r.stats.Revocations++

	return patchInfoFromRecord(record), nil
}

// PatchInfo returns one patch entry by id.
func (r *PatchPresenceRegistry) PatchInfo(patchID string) (PatchInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, exists := r.patches[strings.TrimSpace(patchID)]
	if !exists {
		return PatchInfo{}, false
	}
	return patchInfoFromRecord(record), true
}

// RegisterArtifact stores or replaces one artifact observed on a host.
func (r *PatchPresenceRegistry) RegisterArtifact(hostID string, art Artifact) (ArtifactInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !presenceConfigValid(r.cfg) {
		r.stats.Rejections++
		return ArtifactInfo{}, ErrBadConfig
	}

	canonicalHost, canonicalName, digest, err := normalizeArtifactInput(hostID, art)
	if err != nil {
		r.stats.Rejections++
		return ArtifactInfo{}, err
	}

	artifacts, hostExists := r.hosts[canonicalHost]
	if !hostExists {
		artifacts = make(map[string]*artifactRecord)
		r.hosts[canonicalHost] = artifacts
	}

	_, replacing := artifacts[canonicalName]
	if !replacing && len(artifacts) >= r.cfg.MaxArtifactsPerHost {
		r.stats.Rejections++
		return ArtifactInfo{}, ErrArtifactBudget
	}

	record := &artifactRecord{
		HostID:       canonicalHost,
		Name:         canonicalName,
		Digest:       digest,
		VersionLabel: art.VersionLabel,
	}
	artifacts[canonicalName] = record
	delete(r.cache, evaluationCacheKey{hostID: canonicalHost, name: canonicalName})

	return artifactInfoFromRecord(record), nil
}

// RemoveArtifact drops one host artifact by name.
func (r *PatchPresenceRegistry) RemoveArtifact(hostID, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !presenceConfigValid(r.cfg) {
		r.stats.Rejections++
		return ErrBadConfig
	}

	canonicalHost := strings.TrimSpace(hostID)
	canonicalName := strings.TrimSpace(name)
	artifacts, hostExists := r.hosts[canonicalHost]
	if !hostExists {
		r.stats.Rejections++
		return ErrArtifactNotFound
	}
	if _, exists := artifacts[canonicalName]; !exists {
		r.stats.Rejections++
		return ErrArtifactNotFound
	}

	delete(artifacts, canonicalName)
	delete(r.cache, evaluationCacheKey{hostID: canonicalHost, name: canonicalName})
	return nil
}

// HostArtifacts returns every artifact of one host in name order.
func (r *PatchPresenceRegistry) HostArtifacts(hostID string) ([]ArtifactInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	artifacts, exists := r.hosts[strings.TrimSpace(hostID)]
	if !exists {
		return nil, false
	}

	names := make([]string, 0, len(artifacts))
	for name := range artifacts {
		names = append(names, name)
	}
	sort.Strings(names)

	result := make([]ArtifactInfo, 0, len(names))
	for _, name := range names {
		result = append(result, artifactInfoFromRecord(artifacts[name]))
	}
	return result, true
}

// Evaluate resolves the presence conclusion of one host artifact.
func (r *PatchPresenceRegistry) Evaluate(hostID, name string) (Verdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	canonicalHost := strings.TrimSpace(hostID)
	canonicalName := strings.TrimSpace(name)
	artifacts, hostExists := r.hosts[canonicalHost]
	if !hostExists {
		r.stats.Rejections++
		return Verdict{}, ErrUnknownHost
	}
	artifact, exists := artifacts[canonicalName]
	if !exists {
		r.stats.Rejections++
		return Verdict{}, ErrArtifactNotFound
	}

	cacheKey := evaluationCacheKey{hostID: canonicalHost, name: canonicalName}
	if cached, found := r.cache[cacheKey]; found &&
		cached.revision == r.revision && cached.digest == artifact.Digest {
		r.accountVerdictLocked(cached.verdict)
		r.stats.CacheHits++
		result := cached.verdict
		result.Cached = true
		return result, nil
	}

	verdict := resolveVerdict(artifact, r.revision, r.patches)
	r.accountVerdictLocked(verdict)
	r.cache[cacheKey] = cachedEvaluation{
		verdict:  verdict,
		revision: r.revision,
		digest:   artifact.Digest,
	}
	return verdict, nil
}

// Snapshot exports the catalog revision, patches and host artifacts.
func (r *PatchPresenceRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotFile{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Revision: r.revision,
		Config:   r.cfg,
		Patches:  make([]*patchRecord, 0, len(r.patchOrder)),
		Hosts:    make([]snapshotHost, 0, len(r.hosts)),
		Stats:    r.stats,
	}

	for _, patchID := range r.patchOrder {
		snapshot.Patches = append(snapshot.Patches, r.patches[patchID])
	}

	hostIDs := make([]string, 0, len(r.hosts))
	for hostID := range r.hosts {
		hostIDs = append(hostIDs, hostID)
	}
	sort.Strings(hostIDs)

	for _, hostID := range hostIDs {
		artifacts := r.hosts[hostID]
		names := make([]string, 0, len(artifacts))
		for name := range artifacts {
			names = append(names, name)
		}
		sort.Strings(names)

		host := snapshotHost{
			HostID:    hostID,
			Artifacts: make([]*artifactRecord, 0, len(names)),
		}
		for _, name := range names {
			host.Artifacts = append(host.Artifacts, artifacts[name])
		}
		snapshot.Hosts = append(snapshot.Hosts, host)
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole registry from a snapshot.
func (r *PatchPresenceRegistry) Restore(data []byte) error {
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	stats := snapshot.Stats
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion ||
		snapshot.Revision < 0 || !presenceConfigValid(snapshot.Config) ||
		stats.Publishes < 0 || stats.Revocations < 0 || stats.Evaluations < 0 ||
		stats.CacheHits < 0 || stats.Fixed < 0 || stats.Vulnerable < 0 ||
		stats.Unknown < 0 || stats.Rejections < 0 {
		return ErrBadSnapshot
	}

	patches := make(map[string]*patchRecord, len(snapshot.Patches))
	patchOrder := make([]string, 0, len(snapshot.Patches))
	for _, storedPatch := range snapshot.Patches {
		if storedPatch == nil {
			return ErrBadSnapshot
		}
		record, err := normalizePatchEntry(PatchEntry{
			PatchID:              storedPatch.ID,
			FixedFingerprints:    storedPatch.FixedFingerprints,
			AffectedFingerprints: storedPatch.AffectedFingerprints,
			FixVersion:           storedPatch.FixVersion,
		})
		if err != nil || storedPatch.Sequence <= 0 || storedPatch.Sequence > snapshot.Revision {
			return ErrBadSnapshot
		}
		record.Sequence = storedPatch.Sequence
		record.Revoked = storedPatch.Revoked
		if _, exists := patches[record.ID]; exists {
			return ErrBadSnapshot
		}
		patches[record.ID] = record
		patchOrder = append(patchOrder, record.ID)
	}
	if len(patches) > snapshot.Config.MaxPatches {
		return ErrBadSnapshot
	}

	hosts := make(map[string]map[string]*artifactRecord, len(snapshot.Hosts))
	for _, storedHost := range snapshot.Hosts {
		hostKey := strings.TrimSpace(storedHost.HostID)
		if hostKey == "" {
			return ErrBadSnapshot
		}
		if _, exists := hosts[hostKey]; exists {
			return ErrBadSnapshot
		}

		artifacts := make(map[string]*artifactRecord, len(storedHost.Artifacts))
		for _, storedArtifact := range storedHost.Artifacts {
			if storedArtifact == nil {
				return ErrBadSnapshot
			}
			canonicalHost, canonicalName, digest, err := normalizeArtifactInput(
				storedHost.HostID,
				Artifact{
					Name:         storedArtifact.Name,
					Digest:       storedArtifact.Digest,
					VersionLabel: storedArtifact.VersionLabel,
				},
			)
			if err != nil || canonicalHost != hostKey {
				return ErrBadSnapshot
			}
			if _, exists := artifacts[canonicalName]; exists {
				return ErrBadSnapshot
			}
			artifacts[canonicalName] = &artifactRecord{
				HostID:       canonicalHost,
				Name:         canonicalName,
				Digest:       digest,
				VersionLabel: storedArtifact.VersionLabel,
			}
		}
		if len(artifacts) > snapshot.Config.MaxArtifactsPerHost {
			return ErrBadSnapshot
		}
		hosts[hostKey] = artifacts
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.cfg = snapshot.Config
	r.revision = snapshot.Revision
	r.patches = patches
	r.patchOrder = patchOrder
	r.hosts = hosts
	r.cache = make(map[evaluationCacheKey]cachedEvaluation)
	r.stats = snapshot.Stats
	return nil
}
