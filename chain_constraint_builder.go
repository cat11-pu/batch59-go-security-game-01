package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	mu  sync.Mutex
	cfg Config
}

// NewChainConstraintBuilder creates an empty builder.
func NewChainConstraintBuilder(cfg Config) *ChainConstraintBuilder {
	return &ChainConstraintBuilder{cfg: cfg}
}

// Config returns the configured limits.
func (b *ChainConstraintBuilder) Config() Config {
	return b.cfg
}

// AddCertificate stores one certificate record.
func (b *ChainConstraintBuilder) AddCertificate(cert Certificate) error {
	return errNotImplemented
}

// AddAnchor marks one stored CA certificate as a trust anchor.
func (b *ChainConstraintBuilder) AddAnchor(certID string) error {
	return errNotImplemented
}

// Certificate returns one stored certificate.
func (b *ChainConstraintBuilder) Certificate(id string) (Certificate, bool) {
	return Certificate{}, false
}

// Certificates returns every certificate in id order.
func (b *ChainConstraintBuilder) Certificates() []Certificate {
	return nil
}

// Anchors returns every trust anchor id in order.
func (b *ChainConstraintBuilder) Anchors() []string {
	return nil
}

// Build finds and validates one path from the leaf to a trust anchor.
func (b *ChainConstraintBuilder) Build(leafID string, requiredEKUs []string, at int64) (ChainResult, error) {
	return ChainResult{}, errNotImplemented
}

// LastChain returns the last successful path.
func (b *ChainConstraintBuilder) LastChain() (ChainResult, bool) {
	return ChainResult{}, false
}

// Stats returns builder counters.
func (b *ChainConstraintBuilder) Stats() BuilderStats {
	return BuilderStats{}
}

// Snapshot serializes the whole builder.
func (b *ChainConstraintBuilder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole builder from a snapshot.
func (b *ChainConstraintBuilder) Restore(data []byte) error {
	return errNotImplemented
}
