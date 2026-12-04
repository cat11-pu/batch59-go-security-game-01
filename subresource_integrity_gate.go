package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the subresource integrity gate.
var (
	ErrInvalidConfig    = errors.New("invalid integrity configuration")
	ErrInvalidDocument  = errors.New("invalid document session")
	ErrDocumentExists   = errors.New("document session already started")
	ErrUnknownDocument  = errors.New("document session not found")
	ErrDocumentLimit    = errors.New("document session budget reached")
	ErrInvalidRequest   = errors.New("invalid resource load request")
	ErrInvalidIntegrity = errors.New("invalid integrity metadata")
	ErrHashLimit        = errors.New("integrity hash budget reached")
	ErrResourceLimit    = errors.New("document resource budget reached")
	ErrBadSnapshot      = errors.New("malformed integrity snapshot")
)

// IntegrityHash is one algorithm and digest pair supplied by the document.
type IntegrityHash struct {
	Algorithm string
	Digest    []byte
}

// ResourceLoad is one subresource load to verify.
type ResourceLoad struct {
	DocumentID  string
	URL         string
	Kind        string
	Content     []byte
	Hashes      []IntegrityHash
	CrossOrigin bool
	CORSAllowed bool
}

// ResourceVerdict is the deterministic result of one resource load.
type ResourceVerdict struct {
	State     string
	Reason    string
	Algorithm string
}

// SriConfig carries the hard limits of one gate.
type SriConfig struct {
	MaxHashes               int
	MaxResourcesPerDocument int
	MaxDocuments            int
	RequireScripts          bool
	RequireStyles           bool
}

// SriStats reports gate counters.
type SriStats struct {
	Documents int
	Loads     int
	Allowed   int
	Blocked   int
	Unchecked int
}

// SubresourceIntegrityGate owns per-document sessions and their resource
// verdicts.
type SubresourceIntegrityGate struct {
	cfg       SriConfig
	mu        sync.Mutex
	documents map[string]*documentSession
	stats     SriStats
}

type documentSession struct {
	resourceCount int
	verdicts      map[string]ResourceVerdict
}

const (
	stateAllowed   = "allowed"
	stateBlocked   = "blocked"
	stateUnchecked = "unchecked"
)

const snapshotVersion = 1

// NewSubresourceIntegrityGate validates cfg and returns an empty gate.
func NewSubresourceIntegrityGate(cfg SriConfig) (*SubresourceIntegrityGate, error) {
	if cfg.MaxHashes < 1 || cfg.MaxResourcesPerDocument < 1 || cfg.MaxDocuments < 1 {
		return nil, ErrInvalidConfig
	}
	return &SubresourceIntegrityGate{
		cfg:       cfg,
		documents: make(map[string]*documentSession),
	}, nil
}

// Config returns the limits the gate was built with.
func (g *SubresourceIntegrityGate) Config() SriConfig {
	if g == nil {
		return SriConfig{}
	}
	return g.cfg
}

// StartDocument opens one document session.
func (g *SubresourceIntegrityGate) StartDocument(id string) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalidDocument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.documents[id]; ok {
		return ErrDocumentExists
	}
	if len(g.documents) >= g.cfg.MaxDocuments {
		return ErrDocumentLimit
	}
	g.documents[id] = &documentSession{verdicts: make(map[string]ResourceVerdict)}
	g.stats.Documents = len(g.documents)
	return nil
}

// CloseDocument removes one document session and its verdicts.
func (g *SubresourceIntegrityGate) CloseDocument(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.documents[id]; !ok {
		return ErrUnknownDocument
	}
	delete(g.documents, id)
	g.stats.Documents = len(g.documents)
	return nil
}

// Load verifies one subresource request.
func (g *SubresourceIntegrityGate) Load(req ResourceLoad) (ResourceVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.documents[req.DocumentID]
	if !ok {
		return ResourceVerdict{}, ErrUnknownDocument
	}
	if strings.TrimSpace(req.URL) == "" {
		return ResourceVerdict{}, ErrInvalidRequest
	}
	switch req.Kind {
	case "script", "style", "other":
	default:
		return ResourceVerdict{}, ErrInvalidRequest
	}
	if !kindMatchesAddress(req.Kind, req.URL) {
		return ResourceVerdict{}, ErrInvalidRequest
	}
	if len(req.Hashes) > g.cfg.MaxHashes {
		return ResourceVerdict{}, ErrHashLimit
	}

	strongest := ""
	strongestDigests := make([]IntegrityHash, 0, len(req.Hashes))
	for _, hash := range req.Hashes {
		rank, size, ok := algorithmInfo(hash.Algorithm)
		if !ok || len(hash.Digest) != size {
			return ResourceVerdict{
				State:  stateBlocked,
				Reason: "invalid integrity metadata",
			}, ErrInvalidIntegrity
		}
		if rank > strongestRank(strongest) {
			strongest = hash.Algorithm
			strongestDigests = strongestDigests[:0]
		}
		if hash.Algorithm == strongest {
			strongestDigests = append(strongestDigests, hash)
		}
	}

	if doc.resourceCount >= g.cfg.MaxResourcesPerDocument {
		return ResourceVerdict{}, ErrResourceLimit
	}

	verdict := g.decide(req, strongest, strongestDigests)
	doc.resourceCount++
	doc.verdicts[req.URL] = verdict
	g.stats.Loads++
	switch verdict.State {
	case stateAllowed:
		g.stats.Allowed++
	case stateBlocked:
		g.stats.Blocked++
	case stateUnchecked:
		g.stats.Unchecked++
	}
	return verdict, nil
}

// Verdict returns the last verdict for one document resource.
func (g *SubresourceIntegrityGate) Verdict(documentID, url string) (ResourceVerdict, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.documents[documentID]
	if !ok {
		return ResourceVerdict{}, false
	}
	verdict, ok := doc.verdicts[url]
	return verdict, ok
}

// ResourceCount returns the number of loads recorded for one document.
func (g *SubresourceIntegrityGate) ResourceCount(documentID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.documents[documentID]
	if !ok {
		return 0, ErrUnknownDocument
	}
	return doc.resourceCount, nil
}

// Snapshot exports the complete gate state.
func (g *SubresourceIntegrityGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Documents: make([]snapshotDocument, 0, len(g.documents)),
		Stats:     g.stats,
	}
	for id, doc := range g.documents {
		sd := snapshotDocument{
			ID:            id,
			ResourceCount: doc.resourceCount,
			Verdicts:      make([]snapshotVerdict, 0, len(doc.verdicts)),
		}
		for url, verdict := range doc.verdicts {
			sd.Verdicts = append(sd.Verdicts, snapshotVerdict{URL: url, Verdict: verdict})
		}
		sort.Slice(sd.Verdicts, func(i, j int) bool {
			return sd.Verdicts[i].URL < sd.Verdicts[j].URL
		})
		payload.Documents = append(payload.Documents, sd)
	}
	sort.Slice(payload.Documents, func(i, j int) bool {
		return payload.Documents[i].ID < payload.Documents[j].ID
	})

	encodedPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encodedPayload)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  encodedPayload,
	}
	return json.Marshal(envelope)
}

// Restore replaces the complete gate state from a snapshot.
func (g *SubresourceIntegrityGate) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	documents, stats, err := g.validateSnapshot(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.documents = documents
	g.stats = stats
	return nil
}

// Stats reports gate counters.
func (g *SubresourceIntegrityGate) Stats() SriStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.Documents = len(g.documents)
	return stats
}

func (g *SubresourceIntegrityGate) decide(req ResourceLoad, strongest string, strongestDigests []IntegrityHash) ResourceVerdict {
	if req.CrossOrigin && !req.CORSAllowed {
		return ResourceVerdict{
			State:     stateBlocked,
			Reason:    "cross-origin permission not granted",
			Algorithm: strongest,
		}
	}

	if len(strongestDigests) == 0 {
		required := (req.Kind == "script" && g.cfg.RequireScripts) ||
			(req.Kind == "style" && g.cfg.RequireStyles)
		if required {
			return ResourceVerdict{
				State:  stateBlocked,
				Reason: "integrity metadata required",
			}
		}
		return ResourceVerdict{
			State:  stateUnchecked,
			Reason: "integrity metadata not supplied",
		}
	}

	actual := digest(strongest, req.Content)
	for _, hash := range strongestDigests {
		if bytes.Equal(actual, hash.Digest) {
			return ResourceVerdict{
				State:     stateAllowed,
				Reason:    "strongest integrity metadata matched",
				Algorithm: strongest,
			}
		}
	}
	return ResourceVerdict{
		State:     stateBlocked,
		Reason:    "strongest integrity metadata did not match",
		Algorithm: strongest,
	}
}

func algorithmInfo(algorithm string) (rank int, digestSize int, ok bool) {
	switch algorithm {
	case "sha256":
		return 1, sha256.Size, true
	case "sha384":
		return 2, sha512.Size384, true
	case "sha512":
		return 3, sha512.Size, true
	default:
		return 0, 0, false
	}
}

func strongestRank(algorithm string) int {
	rank, _, _ := algorithmInfo(algorithm)
	return rank
}

func kindMatchesAddress(kind, address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return true
	}
	extension := strings.ToLower(path.Ext(parsed.Path))
	switch kind {
	case "script":
		return extension != ".css"
	case "style":
		return extension != ".js" && extension != ".mjs"
	default:
		return true
	}
}

func digest(algorithm string, content []byte) []byte {
	switch algorithm {
	case "sha256":
		sum := sha256.Sum256(content)
		return sum[:]
	case "sha384":
		sum := sha512.Sum384(content)
		return sum[:]
	case "sha512":
		sum := sha512.Sum512(content)
		return sum[:]
	default:
		return nil
	}
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotPayload struct {
	Documents []snapshotDocument `json:"documents"`
	Stats     SriStats           `json:"stats"`
}

type snapshotDocument struct {
	ID            string            `json:"id"`
	ResourceCount int               `json:"resource_count"`
	Verdicts      []snapshotVerdict `json:"verdicts"`
}

type snapshotVerdict struct {
	URL     string          `json:"url"`
	Verdict ResourceVerdict `json:"verdict"`
}

func decodeSnapshot(data []byte) (snapshotPayload, error) {
	var payload snapshotPayload
	if len(data) == 0 {
		return payload, ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return payload, ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return payload, ErrBadSnapshot
	}
	trimmedPayload := bytes.TrimSpace(envelope.Payload)
	if len(trimmedPayload) == 0 || trimmedPayload[0] != '{' {
		return payload, ErrBadSnapshot
	}
	decodedChecksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(decodedChecksum) != sha256.Size {
		return payload, ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if !bytes.Equal(sum[:], decodedChecksum) {
		return payload, ErrBadSnapshot
	}
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return payload, ErrBadSnapshot
	}
	return payload, nil
}

func (g *SubresourceIntegrityGate) validateSnapshot(payload snapshotPayload) (map[string]*documentSession, SriStats, error) {
	stats := payload.Stats
	if stats.Documents != len(payload.Documents) ||
		stats.Documents < 0 ||
		stats.Loads < 0 ||
		stats.Allowed < 0 ||
		stats.Blocked < 0 ||
		stats.Unchecked < 0 ||
		stats.Loads != stats.Allowed+stats.Blocked+stats.Unchecked {
		return nil, SriStats{}, ErrBadSnapshot
	}
	if len(payload.Documents) > g.cfg.MaxDocuments {
		return nil, SriStats{}, ErrBadSnapshot
	}

	documents := make(map[string]*documentSession, len(payload.Documents))
	remainingLoads := stats.Loads
	for _, sd := range payload.Documents {
		if strings.TrimSpace(sd.ID) == "" {
			return nil, SriStats{}, ErrBadSnapshot
		}
		if _, ok := documents[sd.ID]; ok {
			return nil, SriStats{}, ErrBadSnapshot
		}
		if sd.ResourceCount < 0 || sd.ResourceCount > g.cfg.MaxResourcesPerDocument {
			return nil, SriStats{}, ErrBadSnapshot
		}
		if len(sd.Verdicts) > sd.ResourceCount {
			return nil, SriStats{}, ErrBadSnapshot
		}

		doc := &documentSession{
			resourceCount: sd.ResourceCount,
			verdicts:      make(map[string]ResourceVerdict, len(sd.Verdicts)),
		}
		for _, sv := range sd.Verdicts {
			if strings.TrimSpace(sv.URL) == "" {
				return nil, SriStats{}, ErrBadSnapshot
			}
			if _, ok := doc.verdicts[sv.URL]; ok {
				return nil, SriStats{}, ErrBadSnapshot
			}
			if !validVerdict(sv.Verdict) {
				return nil, SriStats{}, ErrBadSnapshot
			}
			doc.verdicts[sv.URL] = sv.Verdict
		}
		if sd.ResourceCount > remainingLoads {
			return nil, SriStats{}, ErrBadSnapshot
		}
		remainingLoads -= sd.ResourceCount
		documents[sd.ID] = doc
	}
	return documents, stats, nil
}

func validVerdict(verdict ResourceVerdict) bool {
	if verdict.Reason == "" {
		return false
	}
	switch verdict.State {
	case stateAllowed:
		_, _, ok := algorithmInfo(verdict.Algorithm)
		return ok
	case stateBlocked:
		if verdict.Algorithm == "" {
			return true
		}
		_, _, ok := algorithmInfo(verdict.Algorithm)
		return ok
	case stateUnchecked:
		return verdict.Algorithm == ""
	default:
		return false
	}
}
