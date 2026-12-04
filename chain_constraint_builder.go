package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the chain constraint builder.
var (
	ErrInvalidConfig      = errors.New("invalid builder config")
	ErrInvalidCertificate = errors.New("invalid certificate")
	ErrCertExists         = errors.New("certificate already exists")
	ErrCertLimit          = errors.New("certificate limit reached")
	ErrCertNotFound       = errors.New("certificate not found")
	ErrNotCA              = errors.New("certificate is not a ca")
	ErrCertInUse          = errors.New("certificate is used as trust anchor")
	ErrNoPath             = errors.New("no certification path")
	ErrDepthExceeded      = errors.New("path depth exceeded")
	ErrExpired            = errors.New("certificate outside validity window")
	ErrPathLen            = errors.New("path length constraint violated")
	ErrNameConstraint     = errors.New("name constraint violated")
	ErrEKU                = errors.New("extended key usage constraint violated")
	ErrSigAlg             = errors.New("signature algorithm not allowed")
	ErrBadSnapshot        = errors.New("malformed builder snapshot")
)

// Config carries the hard limits of one builder.
type Config struct {
	MaxDepth        int
	MaxCertificates int
}

// NameConstraints is the DNS constraint set of one CA.
type NameConstraints struct {
	PermittedDNS []string
	ExcludedDNS  []string
}

// Certificate is one supplied certificate record.
type Certificate struct {
	ID             string
	Subject        string
	Issuer         string
	IsCA           bool
	PathLen        int
	NotBefore      int64
	NotAfter       int64
	DNSNames       []string
	EKUs           []string
	SigAlg         string
	AllowedSigAlgs []string
	Constraints    NameConstraints
}

// ChainResult is one validated certification path.
type ChainResult struct {
	LeafID    string
	Path      []string
	Depth     int
	AnchorID  string
	CheckedAt int64
}

// BuilderStats summarizes stored records and builds.
type BuilderStats struct {
	Certificates int
	Anchors      int
	Builds       int
	Failures     int
	Rejected     int
}

// ChainConstraintBuilder builds and validates certification paths.
type ChainConstraintBuilder struct {
	mu       sync.RWMutex
	cfg      Config
	certs    map[string]Certificate
	anchors  map[string]struct{}
	last     ChainResult
	hasLast  bool
	builds   int
	failures int
	rejected int
}

const snapshotVersion = 1

type builderSnapshot struct {
	Version      int           `json:"version"`
	Config       Config        `json:"config"`
	Certificates []Certificate `json:"certificates"`
	Anchors      []string      `json:"anchors"`
	LastChain    *ChainResult  `json:"last_chain,omitempty"`
	Stats        BuilderStats  `json:"stats"`
}

// NewChainConstraintBuilder creates an empty builder.
func NewChainConstraintBuilder(cfg Config) *ChainConstraintBuilder {
	return &ChainConstraintBuilder{
		cfg:     cfg,
		certs:   make(map[string]Certificate),
		anchors: make(map[string]struct{}),
	}
}

// Config returns the configured limits.
func (b *ChainConstraintBuilder) Config() Config {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cfg
}

// AddCertificate stores one certificate record.
func (b *ChainConstraintBuilder) AddCertificate(cert Certificate) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validConfig(b.cfg) {
		return ErrInvalidConfig
	}
	if !validCertificate(cert) {
		b.rejected++
		return ErrInvalidCertificate
	}
	if _, ok := b.certs[cert.ID]; ok {
		b.rejected++
		return ErrCertExists
	}
	if len(b.certs) >= b.cfg.MaxCertificates {
		b.rejected++
		return ErrCertLimit
	}
	b.certs[cert.ID] = cloneCertificate(cert)
	return nil
}

// AddAnchor marks one stored CA certificate as a trust anchor.
func (b *ChainConstraintBuilder) AddAnchor(certID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validConfig(b.cfg) {
		return ErrInvalidConfig
	}
	cert, ok := b.certs[certID]
	if !ok {
		return ErrCertNotFound
	}
	if !cert.IsCA {
		return ErrNotCA
	}
	b.anchors[certID] = struct{}{}
	return nil
}

// Certificate returns one stored certificate.
func (b *ChainConstraintBuilder) Certificate(id string) (Certificate, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cert, ok := b.certs[id]
	if !ok {
		return Certificate{}, false
	}
	return cloneCertificate(cert), true
}

// Certificates returns every certificate in id order.
func (b *ChainConstraintBuilder) Certificates() []Certificate {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ids := sortedCertificateIDs(b.certs)
	out := make([]Certificate, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneCertificate(b.certs[id]))
	}
	return out
}

// Anchors returns every trust anchor id in order.
func (b *ChainConstraintBuilder) Anchors() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ids := make([]string, 0, len(b.anchors))
	for id := range b.anchors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Build finds and validates one path from the leaf to a trust anchor.
func (b *ChainConstraintBuilder) Build(leafID string, requiredEKUs []string, at int64) (ChainResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validConfig(b.cfg) {
		return ChainResult{}, ErrInvalidConfig
	}
	if _, ok := b.certs[leafID]; !ok {
		b.failures++
		return ChainResult{}, ErrCertNotFound
	}
	if len(b.certs) > b.cfg.MaxCertificates {
		b.failures++
		return ChainResult{}, ErrCertLimit
	}

	path, err := b.findFirstCompletePath(leafID)
	if err != nil {
		b.failures++
		return ChainResult{}, err
	}
	if err := b.validatePath(path, requiredEKUs, at); err != nil {
		b.failures++
		return ChainResult{}, err
	}

	result := ChainResult{
		LeafID:    leafID,
		Path:      cloneStrings(path),
		Depth:     len(path),
		AnchorID:  path[len(path)-1],
		CheckedAt: at,
	}
	b.last = cloneChain(result)
	b.hasLast = true
	b.builds++
	return result, nil
}

// LastChain returns the last successful path.
func (b *ChainConstraintBuilder) LastChain() (ChainResult, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if !b.hasLast {
		return ChainResult{}, false
	}
	return cloneChain(b.last), true
}

// Stats returns builder counters.
func (b *ChainConstraintBuilder) Stats() BuilderStats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.statsLocked()
}

// Snapshot serializes the whole builder.
func (b *ChainConstraintBuilder) Snapshot() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	certs := make([]Certificate, 0, len(b.certs))
	for _, id := range sortedCertificateIDs(b.certs) {
		certs = append(certs, cloneCertificate(b.certs[id]))
	}
	anchors := make([]string, 0, len(b.anchors))
	for id := range b.anchors {
		anchors = append(anchors, id)
	}
	sort.Strings(anchors)

	snap := builderSnapshot{
		Version:      snapshotVersion,
		Config:       b.cfg,
		Certificates: certs,
		Anchors:      anchors,
		Stats:        b.statsLocked(),
	}
	if b.hasLast {
		last := cloneChain(b.last)
		snap.LastChain = &last
	}
	return json.Marshal(snap)
}

// Restore replaces the whole builder from a snapshot.
func (b *ChainConstraintBuilder) Restore(data []byte) error {
	cfg, certs, anchors, last, hasLast, builds, failures, rejected, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = cfg
	b.certs = certs
	b.anchors = anchors
	b.last = last
	b.hasLast = hasLast
	b.builds = builds
	b.failures = failures
	b.rejected = rejected
	return nil
}

func (b *ChainConstraintBuilder) statsLocked() BuilderStats {
	return BuilderStats{
		Certificates: len(b.certs),
		Anchors:      len(b.anchors),
		Builds:       b.builds,
		Failures:     b.failures,
		Rejected:     b.rejected,
	}
}

func (b *ChainConstraintBuilder) findFirstCompletePath(leafID string) ([]string, error) {
	queue := [][]string{{leafID}}
	sawCycle := false
	sawDepth := false
	sawSigAlgOnly := false

	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		current := b.certs[path[len(path)-1]]

		if _, ok := b.anchors[current.ID]; ok {
			return path, nil
		}

		candidates := b.nextHopCandidates(current)
		if len(candidates) == 0 {
			continue
		}
		allowedCAs := 0
		for _, candidate := range candidates {
			if sigAlgAllowed(candidate.AllowedSigAlgs, current.SigAlg) {
				allowedCAs++
			}
		}
		if allowedCAs == 0 {
			sawSigAlgOnly = true
		}

		for _, candidate := range candidates {
			if pathContains(path, candidate.ID) {
				sawCycle = true
				continue
			}
			if len(path)+1 > b.cfg.MaxDepth {
				sawDepth = true
				continue
			}
			next := make([]string, len(path)+1)
			copy(next, path)
			next[len(path)] = candidate.ID
			queue = append(queue, next)
		}
	}

	if sawDepth || sawCycle {
		return nil, ErrDepthExceeded
	}
	if sawSigAlgOnly {
		return nil, ErrSigAlg
	}
	return nil, ErrNoPath
}

func (b *ChainConstraintBuilder) nextHopCandidates(current Certificate) []Certificate {
	ids := make([]string, 0)
	for id, cert := range b.certs {
		if cert.IsCA && cert.Subject == current.Issuer {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]Certificate, 0, len(ids))
	for _, id := range ids {
		out = append(out, b.certs[id])
	}
	return out
}

func (b *ChainConstraintBuilder) validatePath(path []string, requiredEKUs []string, at int64) error {
	if len(path) > b.cfg.MaxDepth {
		return ErrDepthExceeded
	}
	seen := make(map[string]struct{}, len(path))
	for _, id := range path {
		if _, ok := seen[id]; ok {
			return ErrDepthExceeded
		}
		seen[id] = struct{}{}
	}

	certificates := make([]Certificate, len(path))
	for i, id := range path {
		cert, ok := b.certs[id]
		if !ok {
			return ErrCertNotFound
		}
		certificates[i] = cert
		if at < cert.NotBefore || at > cert.NotAfter {
			return ErrExpired
		}
	}

	for i, cert := range certificates {
		if !cert.IsCA || cert.PathLen < 0 {
			continue
		}
		caBelow := 0
		for j := 1; j < i; j++ {
			if certificates[j].IsCA {
				caBelow++
			}
		}
		if caBelow > cert.PathLen {
			return ErrPathLen
		}
	}

	for i, ca := range certificates {
		if !ca.IsCA {
			continue
		}
		permitted := normalizedDNSSuffixes(ca.Constraints.PermittedDNS)
		excluded := normalizedDNSSuffixes(ca.Constraints.ExcludedDNS)
		if len(permitted) == 0 && len(excluded) == 0 {
			continue
		}
		for j := 0; j < i; j++ {
			for _, dnsName := range certificates[j].DNSNames {
				for _, suffix := range excluded {
					if dnsNameMatchesSuffix(dnsName, suffix) {
						return ErrNameConstraint
					}
				}
				if len(permitted) > 0 && !dnsNameMatchesAnySuffix(dnsName, permitted) {
					return ErrNameConstraint
				}
			}
		}
	}

	if !containsAll(certificates[0].EKUs, requiredEKUs) {
		return ErrEKU
	}
	for _, cert := range certificates {
		if cert.IsCA && len(cert.EKUs) > 0 && !containsAll(cert.EKUs, requiredEKUs) {
			return ErrEKU
		}
	}

	for i := 0; i+1 < len(certificates); i++ {
		issuer := certificates[i+1]
		if len(issuer.AllowedSigAlgs) > 0 && !containsString(issuer.AllowedSigAlgs, certificates[i].SigAlg) {
			return ErrSigAlg
		}
	}

	if _, ok := b.anchors[path[len(path)-1]]; !ok {
		return ErrNoPath
	}
	return nil
}

func validConfig(cfg Config) bool {
	return cfg.MaxDepth > 0 && cfg.MaxCertificates > 0
}

func validCertificate(cert Certificate) bool {
	if cert.ID == "" || cert.Subject == "" || cert.Issuer == "" || cert.SigAlg == "" {
		return false
	}
	if cert.NotBefore > cert.NotAfter {
		return false
	}
	if cert.PathLen < -1 {
		return false
	}
	if !cert.IsCA {
		if cert.PathLen != -1 {
			return false
		}
		if len(cert.Constraints.PermittedDNS) > 0 || len(cert.Constraints.ExcludedDNS) > 0 {
			return false
		}
	}
	return true
}

func cloneCertificate(cert Certificate) Certificate {
	cert.DNSNames = cloneStrings(cert.DNSNames)
	cert.EKUs = cloneStrings(cert.EKUs)
	cert.AllowedSigAlgs = cloneStrings(cert.AllowedSigAlgs)
	cert.Constraints.PermittedDNS = cloneStrings(cert.Constraints.PermittedDNS)
	cert.Constraints.ExcludedDNS = cloneStrings(cert.Constraints.ExcludedDNS)
	return cert
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneChain(chain ChainResult) ChainResult {
	chain.Path = cloneStrings(chain.Path)
	return chain
}

func sortedCertificateIDs(certs map[string]Certificate) []string {
	ids := make([]string, 0, len(certs))
	for id := range certs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func pathContains(path []string, id string) bool {
	for _, existing := range path {
		if existing == id {
			return true
		}
	}
	return false
}

func sigAlgAllowed(allowed []string, sigAlg string) bool {
	if len(allowed) == 0 {
		return true
	}
	return containsString(allowed, sigAlg)
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func containsAll(values, required []string) bool {
	for _, wanted := range required {
		if !containsString(values, wanted) {
			return false
		}
	}
	return true
}

func normalizedDNSSuffixes(suffixes []string) []string {
	out := make([]string, 0, len(suffixes))
	for _, suffix := range suffixes {
		suffix = strings.ToLower(strings.TrimSpace(suffix))
		suffix = strings.TrimSuffix(suffix, ".")
		suffix = strings.TrimPrefix(suffix, ".")
		if suffix != "" {
			out = append(out, suffix)
		}
	}
	return out
}

func dnsNameMatchesAnySuffix(name string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if dnsNameMatchesSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func dnsNameMatchesSuffix(name, suffix string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimSuffix(name, ".")
	suffix = strings.ToLower(strings.TrimSpace(suffix))
	suffix = strings.TrimSuffix(suffix, ".")
	suffix = strings.TrimPrefix(suffix, ".")
	if name == "" || suffix == "" {
		return false
	}
	return name == suffix || strings.HasSuffix(name, "."+suffix)
}

func decodeSnapshot(data []byte) (Config, map[string]Certificate, map[string]struct{}, ChainResult, bool, int, int, int, error) {
	var snap builderSnapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
	}
	if snap.Stats.Certificates < 0 || snap.Stats.Anchors < 0 || snap.Stats.Builds < 0 || snap.Stats.Failures < 0 || snap.Stats.Rejected < 0 {
		return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
	}
	if snap.Stats.Certificates != len(snap.Certificates) || snap.Stats.Anchors != len(snap.Anchors) {
		return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
	}

	certs := make(map[string]Certificate, len(snap.Certificates))
	for _, cert := range snap.Certificates {
		if !validCertificate(cert) {
			return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
		}
		if _, ok := certs[cert.ID]; ok {
			return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
		}
		certs[cert.ID] = cloneCertificate(cert)
	}

	anchors := make(map[string]struct{}, len(snap.Anchors))
	for _, id := range snap.Anchors {
		if _, ok := anchors[id]; ok {
			return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
		}
		cert, ok := certs[id]
		if !ok || !cert.IsCA {
			return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
		}
		anchors[id] = struct{}{}
	}

	if validConfig(snap.Config) {
		if len(certs) > snap.Config.MaxCertificates {
			return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
		}
	} else if len(certs) > 0 || len(anchors) > 0 || snap.LastChain != nil {
		return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
	}

	last := ChainResult{}
	hasLast := snap.LastChain != nil
	if hasLast {
		last = cloneChain(*snap.LastChain)
		if !validStoredChain(last, certs, anchors, snap.Config) {
			return Config{}, nil, nil, ChainResult{}, false, 0, 0, 0, ErrBadSnapshot
		}
	}

	return snap.Config, certs, anchors, last, hasLast, snap.Stats.Builds, snap.Stats.Failures, snap.Stats.Rejected, nil
}

func validStoredChain(chain ChainResult, certs map[string]Certificate, anchors map[string]struct{}, cfg Config) bool {
	if chain.LeafID == "" || chain.AnchorID == "" || len(chain.Path) == 0 || chain.Depth != len(chain.Path) {
		return false
	}
	if chain.Path[0] != chain.LeafID || chain.Path[len(chain.Path)-1] != chain.AnchorID {
		return false
	}
	if len(chain.Path) > cfg.MaxDepth {
		return false
	}
	seen := make(map[string]struct{}, len(chain.Path))
	for _, id := range chain.Path {
		if _, ok := certs[id]; !ok {
			return false
		}
		if _, ok := seen[id]; ok {
			return false
		}
		seen[id] = struct{}{}
	}
	_, ok := anchors[chain.AnchorID]
	return ok
}
