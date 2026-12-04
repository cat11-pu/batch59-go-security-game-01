package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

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

const snapshotFormat = "gsb/batch59-go-safety-vuln-01/xml-signature-wrap-guard/snapshot-v1"

var supportedTransforms = map[string]struct{}{
	"c14n":                {},
	"exc-c14n":            {},
	"enveloped-signature": {},
}

// XmlSignatureWrapGuard owns registered document trees and assertion bindings.
type XmlSignatureWrapGuard struct {
	cfg      XmlGuardConfig
	now      time.Time
	mu       sync.Mutex
	docs     map[string]XmlDocument
	bindings map[string]AssertionBinding
	nextBind int64
	stats    XmlGuardStats
}

// NewXmlSignatureWrapGuard builds an empty guard with the given bounds.
func NewXmlSignatureWrapGuard(cfg XmlGuardConfig) *XmlSignatureWrapGuard {
	return &XmlSignatureWrapGuard{
		cfg:      cfg,
		docs:     make(map[string]XmlDocument),
		bindings: make(map[string]AssertionBinding),
	}
}

// Config returns the limits the guard was built with.
func (g *XmlSignatureWrapGuard) Config() XmlGuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for binding expiry decisions.
func (g *XmlSignatureWrapGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

func (g *XmlSignatureWrapGuard) clockLocked() time.Time {
	if g.now.IsZero() {
		return time.Now()
	}
	return g.now
}

// validateDocument checks the ordered tree rules and returns the unique root
// index.
func validateDocument(doc XmlDocument) (int, error) {
	if len(doc.Elements) == 0 {
		return -1, ErrInvalidRequest
	}
	rootIndex := -1
	seenIDs := make(map[string]struct{}, len(doc.Elements))
	for index, element := range doc.Elements {
		if strings.TrimSpace(element.ID) == "" ||
			strings.TrimSpace(element.Tag) == "" ||
			strings.TrimSpace(element.Digest) == "" {
			return -1, ErrMalformedDocument
		}
		if element.Parent == -1 {
			if rootIndex != -1 {
				return -1, ErrMalformedDocument
			}
			rootIndex = index
		} else if element.Parent < 0 || element.Parent >= index {
			return -1, ErrMalformedDocument
		}
		if _, exists := seenIDs[element.ID]; exists {
			return -1, ErrDuplicateID
		}
		seenIDs[element.ID] = struct{}{}
	}
	if rootIndex == -1 {
		return -1, ErrMalformedDocument
	}
	return rootIndex, nil
}

func cloneDocument(doc XmlDocument) XmlDocument {
	elements := make([]XmlElement, len(doc.Elements))
	copy(elements, doc.Elements)
	return XmlDocument{Elements: elements}
}

// documentFingerprint derives a stable identity from the ordered element
// sequence alone.
func documentFingerprint(elements []XmlElement) string {
	hash := sha256.New()
	_, _ = io.WriteString(hash, "xml-signature-wrap-guard/document-fingerprint/v1\n")
	var encoded [8]byte
	writeField := func(value string) {
		binary.BigEndian.PutUint64(encoded[:], uint64(len(value)))
		_, _ = hash.Write(encoded[:])
		_, _ = io.WriteString(hash, value)
	}
	for _, element := range elements {
		writeField(element.ID)
		binary.BigEndian.PutUint64(encoded[:], uint64(int64(element.Parent)))
		_, _ = hash.Write(encoded[:])
		writeField(element.Tag)
		writeField(element.Digest)
	}
	return "doc-" + hex.EncodeToString(hash.Sum(nil))
}

func validateTransforms(transforms []string, maxTransforms int) error {
	if maxTransforms > 0 && len(transforms) > maxTransforms {
		return ErrUnsupportedTransform
	}
	seen := make(map[string]struct{}, len(transforms))
	for _, transform := range transforms {
		if _, ok := supportedTransforms[transform]; !ok {
			return ErrUnsupportedTransform
		}
		if _, duplicated := seen[transform]; duplicated {
			return ErrUnsupportedTransform
		}
		seen[transform] = struct{}{}
	}
	return nil
}

// RegisterDocument validates one element tree and returns its stable
// fingerprint.
func (g *XmlSignatureWrapGuard) RegisterDocument(doc XmlDocument) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfg.MaxElements > 0 && len(doc.Elements) > g.cfg.MaxElements {
		return "", ErrElementBudget
	}
	if _, err := validateDocument(doc); err != nil {
		return "", err
	}
	fingerprint := documentFingerprint(doc.Elements)
	if _, exists := g.docs[fingerprint]; exists {
		return fingerprint, nil
	}
	g.docs[fingerprint] = cloneDocument(doc)
	g.stats.Documents++
	return fingerprint, nil
}

// DocumentInfo returns a copy of one registered document.
func (g *XmlSignatureWrapGuard) DocumentInfo(documentID string) (XmlDocument, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	document, ok := g.docs[documentID]
	if !ok {
		return XmlDocument{}, false
	}
	return cloneDocument(document), true
}

func (g *XmlSignatureWrapGuard) nextBindingIDLocked() string {
	for {
		g.nextBind++
		bindingID := fmt.Sprintf("binding-%d", g.nextBind)
		if _, exists := g.bindings[bindingID]; !exists {
			return bindingID
		}
	}
}

// Verify checks one signature reference and issues an assertion binding.
func (g *XmlSignatureWrapGuard) Verify(documentID string, ref XmlSignatureRef) (AssertionBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	document, ok := g.docs[documentID]
	if !ok {
		g.stats.Rejected++
		return AssertionBinding{}, ErrDocumentNotFound
	}

	rootIndex := -1
	indexByID := make(map[string]int, len(document.Elements))
	for index, element := range document.Elements {
		indexByID[element.ID] = index
		if element.Parent == -1 {
			rootIndex = index
		}
	}

	targetIndex := -1
	switch {
	case ref.ReferenceURI == "":
		targetIndex = rootIndex
	case strings.HasPrefix(ref.ReferenceURI, "#"):
		fragment := ref.ReferenceURI[1:]
		if fragment == "" {
			g.stats.Rejected++
			return AssertionBinding{}, ErrUnsupportedReference
		}
		resolved, found := indexByID[fragment]
		if !found {
			g.stats.Rejected++
			return AssertionBinding{}, ErrUnknownReference
		}
		targetIndex = resolved
	default:
		g.stats.Rejected++
		return AssertionBinding{}, ErrUnsupportedReference
	}

	target := document.Elements[targetIndex]
	if target.Tag == "Signature" {
		g.stats.Rejected++
		return AssertionBinding{}, ErrSignatureReference
	}
	if ref.Digest != target.Digest {
		g.stats.Rejected++
		return AssertionBinding{}, ErrDigestMismatch
	}
	if err := validateTransforms(ref.Transforms, g.cfg.MaxTransforms); err != nil {
		g.stats.Rejected++
		return AssertionBinding{}, err
	}
	if target.Tag != "Assertion" && target.Tag != "Response" {
		g.stats.Rejected++
		return AssertionBinding{}, ErrNotSignedRoot
	}
	if targetIndex != rootIndex && target.Parent != rootIndex {
		g.stats.Rejected++
		return AssertionBinding{}, ErrNotSignedRoot
	}

	binding := AssertionBinding{
		BindingID:    g.nextBindingIDLocked(),
		DocumentID:   documentID,
		ElementIndex: targetIndex,
		ElementID:    target.ID,
		Tag:          target.Tag,
		ParentIndex:  target.Parent,
		ExpiresAt:    g.clockLocked().Add(g.cfg.BindingTTL),
	}
	g.bindings[binding.BindingID] = binding
	g.stats.Bindings++
	return binding, nil
}

// Consume marks one binding as used by one concrete element instance.
func (g *XmlSignatureWrapGuard) Consume(bindingID string, elementIndex int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	binding, ok := g.bindings[bindingID]
	if !ok {
		return ErrBindingNotFound
	}
	if binding.Consumed {
		return ErrBindingUsed
	}
	if !g.clockLocked().Before(binding.ExpiresAt) {
		return ErrBindingExpired
	}
	if elementIndex != binding.ElementIndex {
		return ErrWrapDetected
	}

	binding.Consumed = true
	g.bindings[bindingID] = binding
	g.stats.Consumed++
	return nil
}

// BindingInfo returns a copy of one assertion binding.
func (g *XmlSignatureWrapGuard) BindingInfo(bindingID string) (AssertionBinding, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	binding, ok := g.bindings[bindingID]
	return binding, ok
}

// SweepExpired marks unconsumed bindings whose lifetime has passed.
func (g *XmlSignatureWrapGuard) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.clockLocked()
	marked := 0
	for bindingID, binding := range g.bindings {
		if binding.Consumed || binding.Expired {
			continue
		}
		if !now.Before(binding.ExpiresAt) {
			binding.Expired = true
			g.bindings[bindingID] = binding
			marked++
		}
	}
	return marked
}

// Stats reports documents, bindings, consumptions and rejections.
func (g *XmlSignatureWrapGuard) Stats() XmlGuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

type xmlGuardSnapshot struct {
	Format    string                      `json:"format"`
	Version   int                         `json:"version"`
	NextBind  int64                       `json:"next_bind"`
	Stats     XmlGuardStats               `json:"stats"`
	Documents map[string]XmlDocument      `json:"documents"`
	Bindings  map[string]AssertionBinding `json:"bindings"`
}

// Snapshot exports documents, bindings and the binding sequence.
func (g *XmlSignatureWrapGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := xmlGuardSnapshot{
		Format:    snapshotFormat,
		Version:   1,
		NextBind:  g.nextBind,
		Stats:     g.stats,
		Documents: make(map[string]XmlDocument, len(g.docs)),
		Bindings:  make(map[string]AssertionBinding, len(g.bindings)),
	}
	for documentID, document := range g.docs {
		snapshot.Documents[documentID] = cloneDocument(document)
	}
	for bindingID, binding := range g.bindings {
		snapshot.Bindings[bindingID] = binding
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode xml guard snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *XmlSignatureWrapGuard) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snapshot xmlGuardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != 1 {
		return ErrBadSnapshot
	}

	documents := make(map[string]XmlDocument, len(snapshot.Documents))
	for documentID, document := range snapshot.Documents {
		if _, err := validateDocument(document); err != nil {
			return ErrBadSnapshot
		}
		if documentFingerprint(document.Elements) != documentID {
			return ErrBadSnapshot
		}
		documents[documentID] = cloneDocument(document)
	}

	bindings := make(map[string]AssertionBinding, len(snapshot.Bindings))
	for bindingID, binding := range snapshot.Bindings {
		if binding.BindingID != bindingID {
			return ErrBadSnapshot
		}
		if _, ok := documents[binding.DocumentID]; !ok {
			return ErrBadSnapshot
		}
		bindings[bindingID] = binding
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.docs = documents
	g.bindings = bindings
	g.stats = snapshot.Stats
	g.nextBind = snapshot.NextBind
	return nil
}
