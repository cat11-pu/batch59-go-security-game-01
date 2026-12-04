package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering documents and while verifying and
// consuming signed elements.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrMalformedDocument    = errors.New("malformed document tree")
	ErrDuplicateID          = errors.New("duplicate element identifier")
	ErrElementBudget        = errors.New("element budget exhausted")
	ErrDocumentNotFound     = errors.New("document not found")
	ErrUnknownReference     = errors.New("unknown signature reference")
	ErrUnsupportedReference = errors.New("unsupported signature reference")
	ErrSignatureReference   = errors.New("signature element cannot be the signed element")
	ErrUnsupportedTransform = errors.New("unsupported signature transform")
	ErrDigestMismatch       = errors.New("signature digest mismatch")
	ErrNotSignedRoot        = errors.New("signed element is not a root assertion")
	ErrBindingNotFound      = errors.New("assertion binding not found")
	ErrBindingExpired       = errors.New("assertion binding expired")
	ErrBindingUsed          = errors.New("assertion binding already consumed")
	ErrWrapDetected         = errors.New("binding consumed with a different element")
	ErrBadSnapshot          = errors.New("malformed xml guard snapshot")
)

// XmlGuardConfig carries the element and transform bounds and the binding
// lifetime. Non-positive bounds mean no bound.
type XmlGuardConfig struct {
	MaxElements   int
	MaxTransforms int
	BindingTTL    time.Duration
}

// XmlElement is one node of a registered document tree. Parent is -1 for the
// root and otherwise an earlier slice index.
type XmlElement struct {
	ID     string
	Parent int
	Tag    string
	Digest string
}

// XmlDocument is one complete ordered element tree.
type XmlDocument struct {
	Elements []XmlElement
}

// XmlSignatureRef is one signature reference over a registered document.
type XmlSignatureRef struct {
	ReferenceURI string
	Transforms   []string
	Digest       string
}

// AssertionBinding ties a verified element instance to one consumption.
type AssertionBinding struct {
	BindingID    string
	DocumentID   string
	ElementIndex int
	ElementID    string
	Tag          string
	ParentIndex  int
	ExpiresAt    time.Time
	Consumed     bool
	Expired      bool
}

// XmlGuardStats reports registered documents, issued bindings, consumed
// bindings and rejected verifications.
type XmlGuardStats struct {
	Documents int
	Bindings  int
	Consumed  int
	Rejected  int
}

// XmlSignatureWrapGuard owns registered document trees and assertion bindings.
type XmlSignatureWrapGuard struct {
	cfg XmlGuardConfig
	now time.Time
	mu  sync.Mutex
}

// NewXmlSignatureWrapGuard builds an empty guard with the given bounds.
func NewXmlSignatureWrapGuard(cfg XmlGuardConfig) *XmlSignatureWrapGuard {
	return &XmlSignatureWrapGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *XmlSignatureWrapGuard) Config() XmlGuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for binding expiry decisions.
func (g *XmlSignatureWrapGuard) SetNow(now time.Time) {
	g.now = now
}

// RegisterDocument validates one element tree and returns its stable
// fingerprint.
func (g *XmlSignatureWrapGuard) RegisterDocument(doc XmlDocument) (string, error) {
	return "", errNotImplemented
}

// DocumentInfo returns a copy of one registered document.
func (g *XmlSignatureWrapGuard) DocumentInfo(documentID string) (XmlDocument, bool) {
	return XmlDocument{}, false
}

// Verify checks one signature reference and issues an assertion binding.
func (g *XmlSignatureWrapGuard) Verify(documentID string, ref XmlSignatureRef) (AssertionBinding, error) {
	return AssertionBinding{}, errNotImplemented
}

// Consume marks one binding as used by one concrete element instance.
func (g *XmlSignatureWrapGuard) Consume(bindingID string, elementIndex int) error {
	return errNotImplemented
}

// BindingInfo returns a copy of one assertion binding.
func (g *XmlSignatureWrapGuard) BindingInfo(bindingID string) (AssertionBinding, bool) {
	return AssertionBinding{}, false
}

// SweepExpired marks unconsumed bindings whose lifetime has passed.
func (g *XmlSignatureWrapGuard) SweepExpired() int {
	return 0
}

// Stats reports documents, bindings, consumptions and rejections.
func (g *XmlSignatureWrapGuard) Stats() XmlGuardStats {
	return XmlGuardStats{}
}

// Snapshot exports documents, bindings and the binding sequence.
func (g *XmlSignatureWrapGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *XmlSignatureWrapGuard) Restore(data []byte) error {
	return errNotImplemented
}
