package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg SriConfig
	mu  sync.Mutex
}

// NewSubresourceIntegrityGate validates cfg and returns an empty gate.
func NewSubresourceIntegrityGate(cfg SriConfig) (*SubresourceIntegrityGate, error) {
	return nil, errNotImplemented
}

// Config returns the limits the gate was built with.
func (g *SubresourceIntegrityGate) Config() SriConfig {
	return SriConfig{}
}

// StartDocument opens one document session.
func (g *SubresourceIntegrityGate) StartDocument(id string) error {
	return errNotImplemented
}

// CloseDocument removes one document session and its verdicts.
func (g *SubresourceIntegrityGate) CloseDocument(id string) error {
	return errNotImplemented
}

// Load verifies one subresource request.
func (g *SubresourceIntegrityGate) Load(req ResourceLoad) (ResourceVerdict, error) {
	return ResourceVerdict{}, errNotImplemented
}

// Verdict returns the last verdict for one document resource.
func (g *SubresourceIntegrityGate) Verdict(documentID, url string) (ResourceVerdict, bool) {
	return ResourceVerdict{}, false
}

// ResourceCount returns the number of loads recorded for one document.
func (g *SubresourceIntegrityGate) ResourceCount(documentID string) (int, error) {
	return 0, errNotImplemented
}

// Snapshot exports the complete gate state.
func (g *SubresourceIntegrityGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the complete gate state from a snapshot.
func (g *SubresourceIntegrityGate) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports gate counters.
func (g *SubresourceIntegrityGate) Stats() SriStats {
	return SriStats{}
}
