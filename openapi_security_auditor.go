package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sentinel errors reported by the OpenAPI security auditor.
var (
	ErrInvalidConfig    = errors.New("invalid openapi config")
	ErrInvalidSpec      = errors.New("invalid security spec")
	ErrDocumentLimit    = errors.New("document limit reached")
	ErrOperationLimit   = errors.New("operation limit reached")
	ErrSchemeLimit      = errors.New("scheme limit reached")
	ErrDocumentNotFound = errors.New("document not found")
	ErrRevisionOrder    = errors.New("revision order violated")
	ErrNoDraft          = errors.New("no draft revision")
	ErrRevisionMismatch = errors.New("draft revision mismatch")
	ErrSchemeExists     = errors.New("security scheme already declared")
	ErrOperationExists  = errors.New("operation already declared")
	ErrBadSnapshot      = errors.New("malformed openapi snapshot")
)

// Finding kinds and their fixed severities.
const (
	kindUndefinedScheme      = "undefined-scheme"
	kindUnauthenticatedWrite = "unauthenticated-write"
	kindOAuth2EmptyScope     = "oauth2-empty-scope"
	kindAPIKeyInQuery        = "apikey-in-query"

	severityUndefinedScheme      = 5
	severityUnauthenticatedWrite = 4
	severityOAuth2EmptyScope     = 3
	severityAPIKeyInQuery        = 2
)

const (
	snapshotFormat  = "gsb-batch59-go-safety-vuln-05-openapi-auditor"
	snapshotVersion = 1
)

// OpenApiConfig carries the document and per-document limits.
type OpenApiConfig struct {
	MaxDocuments        int
	MaxOperationsPerDoc int
	MaxSchemesPerDoc    int
}

// SecurityScheme is one declared security scheme.
type SecurityScheme struct {
	Name       string
	Type       string
	In         string
	HTTPScheme string
}

// SecurityRequirement references one scheme and optional scopes.
type SecurityRequirement struct {
	Scheme string
	Scopes []string
}

// OperationSpec is one operation in a draft revision.
type OperationSpec struct {
	Method       string
	Path         string
	Requirements []SecurityRequirement
	SecuritySet  bool
}

// SecurityFinding is one auditable security model weakness.
type SecurityFinding struct {
	Fingerprint string
	Document    string
	Operation   string
	Scheme      string
	Kind        string
	Severity    int
}

// OpenApiStats counts documents, revisions and registrations.
type OpenApiStats struct {
	Documents   int
	Revisions   int
	Operations  int
	Schemes     int
	Activations int
}

type openApiDoc struct {
	id            string
	activeRev     uint64
	draftRev      uint64
	activeOps     map[string]OperationSpec
	draftOps      map[string]OperationSpec
	activeSchemes map[string]SecurityScheme
	draftSchemes  map[string]SecurityScheme
	activeGlobal  []SecurityRequirement
	draftGlobal   []SecurityRequirement
}

// snapshotData is the serialized form of the whole auditor state.
type snapshotData struct {
	Format      string        `json:"format"`
	Version     int           `json:"version"`
	Revisions   int           `json:"revisions"`
	Activations int           `json:"activations"`
	Docs        []snapshotDoc `json:"docs"`
}

type snapshotDoc struct {
	ID            string                    `json:"id"`
	ActiveRev     uint64                    `json:"active_rev"`
	DraftRev      uint64                    `json:"draft_rev"`
	ActiveOps     map[string]OperationSpec  `json:"active_ops"`
	DraftOps      map[string]OperationSpec  `json:"draft_ops"`
	ActiveSchemes map[string]SecurityScheme `json:"active_schemes"`
	DraftSchemes  map[string]SecurityScheme `json:"draft_schemes"`
	ActiveGlobal  []SecurityRequirement     `json:"active_global"`
	DraftGlobal   []SecurityRequirement     `json:"draft_global"`
}

var allowedMethods = map[string]struct{}{
	"GET": {}, "POST": {}, "PUT": {}, "PATCH": {},
	"DELETE": {}, "HEAD": {}, "OPTIONS": {},
}

var writeMethods = map[string]struct{}{
	"POST": {}, "PUT": {}, "PATCH": {}, "DELETE": {},
}

// OpenApiSecurityAuditor owns revisioned security models and findings.
type OpenApiSecurityAuditor struct {
	cfg         OpenApiConfig
	docs        map[string]*openApiDoc
	revisions   int
	activations int
	mu          sync.Mutex
}

// NewOpenApiSecurityAuditor validates the config and builds an empty auditor.
func NewOpenApiSecurityAuditor(cfg OpenApiConfig) (*OpenApiSecurityAuditor, error) {
	if cfg.MaxDocuments <= 0 || cfg.MaxOperationsPerDoc <= 0 || cfg.MaxSchemesPerDoc <= 0 {
		return nil, ErrInvalidConfig
	}
	return &OpenApiSecurityAuditor{
		cfg:  cfg,
		docs: make(map[string]*openApiDoc),
	}, nil
}

// Config returns the limits the auditor was created with.
func (a *OpenApiSecurityAuditor) Config() OpenApiConfig {
	return a.cfg
}

// BeginRevision creates a document or opens the next draft revision.
func (a *OpenApiSecurityAuditor) BeginRevision(docID string, revision uint64) error {
	if docID == "" {
		return ErrInvalidSpec
	}
	if revision == 0 {
		return ErrInvalidSpec
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	doc, exists := a.docs[docID]
	if !exists {
		if len(a.docs) >= a.cfg.MaxDocuments {
			return ErrDocumentLimit
		}
		doc = &openApiDoc{id: docID}
		a.docs[docID] = doc
	}

	if revision <= doc.activeRev || revision <= doc.draftRev {
		return ErrRevisionOrder
	}

	// Opening a new draft discards the previous unactivated draft, while the
	// active revision keeps serving the online audit conclusions.
	doc.draftRev = revision
	doc.draftOps = make(map[string]OperationSpec)
	doc.draftSchemes = make(map[string]SecurityScheme)
	doc.draftGlobal = nil
	a.revisions++
	return nil
}

// SetGlobalSecurity sets the inherited security of the current draft.
func (a *OpenApiSecurityAuditor) SetGlobalSecurity(docID string, requirements []SecurityRequirement) error {
	if err := validateRequirements(requirements); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	doc := a.docs[docID]
	if doc == nil || doc.draftRev == 0 {
		return ErrNoDraft
	}
	doc.draftGlobal = cloneRequirements(requirements)
	return nil
}

// RegisterScheme declares one security scheme in the current draft.
func (a *OpenApiSecurityAuditor) RegisterScheme(docID string, scheme SecurityScheme) error {
	if err := validateScheme(scheme); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	doc := a.docs[docID]
	if doc == nil || doc.draftRev == 0 {
		return ErrNoDraft
	}
	if _, exists := doc.draftSchemes[scheme.Name]; exists {
		return ErrSchemeExists
	}
	if len(doc.draftSchemes) >= a.cfg.MaxSchemesPerDoc {
		return ErrSchemeLimit
	}
	doc.draftSchemes[scheme.Name] = scheme
	return nil
}

// RegisterOperation declares one operation in the current draft.
func (a *OpenApiSecurityAuditor) RegisterOperation(docID string, operation OperationSpec) error {
	if !validMethod(operation.Method) {
		return ErrInvalidSpec
	}
	if !strings.HasPrefix(operation.Path, "/") {
		return ErrInvalidSpec
	}
	if err := validateRequirements(operation.Requirements); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	doc := a.docs[docID]
	if doc == nil || doc.draftRev == 0 {
		return ErrNoDraft
	}
	key := operationKey(operation.Method, operation.Path)
	if _, exists := doc.draftOps[key]; exists {
		return ErrOperationExists
	}
	if len(doc.draftOps) >= a.cfg.MaxOperationsPerDoc {
		return ErrOperationLimit
	}
	operation.Requirements = cloneRequirements(operation.Requirements)
	doc.draftOps[key] = operation
	return nil
}

// RemoveOperation deletes one operation from the current draft.
func (a *OpenApiSecurityAuditor) RemoveOperation(docID, method, path string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc := a.docs[docID]
	if doc == nil || doc.draftRev == 0 {
		return false
	}
	key := operationKey(method, path)
	if _, exists := doc.draftOps[key]; !exists {
		return false
	}
	delete(doc.draftOps, key)
	return true
}

// Activate makes the current draft the audited revision.
func (a *OpenApiSecurityAuditor) Activate(docID string, revision uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc, exists := a.docs[docID]
	if !exists {
		return ErrDocumentNotFound
	}
	if doc.draftRev == 0 || revision != doc.draftRev {
		return ErrRevisionMismatch
	}

	// Whole-state switch: active operations, schemes and global requirements
	// become the draft contents; the draft is cleared.
	doc.activeRev = revision
	doc.activeOps = doc.draftOps
	doc.activeSchemes = doc.draftSchemes
	doc.activeGlobal = doc.draftGlobal

	doc.draftRev = 0
	doc.draftOps = nil
	doc.draftSchemes = nil
	doc.draftGlobal = nil

	a.activations++
	return nil
}

// Revision returns the active revision of one document.
func (a *OpenApiSecurityAuditor) Revision(docID string) (uint64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc := a.docs[docID]
	if doc == nil || doc.activeRev == 0 {
		return 0, false
	}
	return doc.activeRev, true
}

// Operations returns the active operations of one document in stable order.
func (a *OpenApiSecurityAuditor) Operations(docID string) []OperationSpec {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc := a.docs[docID]
	if doc == nil || doc.activeRev == 0 {
		return nil
	}
	return sortedOperations(doc.activeOps)
}

// Audit returns every finding of the active revision in stable order.
func (a *OpenApiSecurityAuditor) Audit(docID string) []SecurityFinding {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.auditLocked(docID)
}

// FindingCount returns the number of findings of the active revision.
func (a *OpenApiSecurityAuditor) FindingCount(docID string) int {
	return len(a.Audit(docID))
}

// Stats returns the counters of the auditor.
func (a *OpenApiSecurityAuditor) Stats() OpenApiStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := OpenApiStats{
		Documents:   len(a.docs),
		Revisions:   a.revisions,
		Activations: a.activations,
	}
	for _, doc := range a.docs {
		stats.Operations += len(doc.activeOps) + len(doc.draftOps)
		stats.Schemes += len(doc.activeSchemes) + len(doc.draftSchemes)
	}
	return stats
}

// Snapshot exports documents, revisions and counters.
func (a *OpenApiSecurityAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := snapshotData{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Revisions:   a.revisions,
		Activations: a.activations,
		Docs:        make([]snapshotDoc, 0, len(a.docs)),
	}
	for _, doc := range a.docs {
		snap.Docs = append(snap.Docs, snapshotDoc{
			ID:            doc.id,
			ActiveRev:     doc.activeRev,
			DraftRev:      doc.draftRev,
			ActiveOps:     doc.activeOps,
			DraftOps:      doc.draftOps,
			ActiveSchemes: doc.activeSchemes,
			DraftSchemes:  doc.draftSchemes,
			ActiveGlobal:  doc.activeGlobal,
			DraftGlobal:   doc.draftGlobal,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole auditor state from a snapshot.
func (a *OpenApiSecurityAuditor) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion ||
		snap.Revisions < 0 || snap.Activations < 0 {
		return ErrBadSnapshot
	}

	docs := make(map[string]*openApiDoc, len(snap.Docs))
	for _, sd := range snap.Docs {
		if sd.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := docs[sd.ID]; duplicate {
			return ErrBadSnapshot
		}
		if sd.DraftRev != 0 && sd.DraftRev <= sd.ActiveRev {
			return ErrBadSnapshot
		}

		activeOps, err := rebuildOperationMap(sd.ActiveOps)
		if err != nil {
			return err
		}
		draftOps, err := rebuildOperationMap(sd.DraftOps)
		if err != nil {
			return err
		}
		activeSchemes, err := rebuildSchemeMap(sd.ActiveSchemes)
		if err != nil {
			return err
		}
		draftSchemes, err := rebuildSchemeMap(sd.DraftSchemes)
		if err != nil {
			return err
		}
		if err := validateRequirements(sd.ActiveGlobal); err != nil {
			return ErrBadSnapshot
		}
		if err := validateRequirements(sd.DraftGlobal); err != nil {
			return ErrBadSnapshot
		}

		docs[sd.ID] = &openApiDoc{
			id:            sd.ID,
			activeRev:     sd.ActiveRev,
			draftRev:      sd.DraftRev,
			activeOps:     activeOps,
			draftOps:      draftOps,
			activeSchemes: activeSchemes,
			draftSchemes:  draftSchemes,
			activeGlobal:  cloneRequirements(sd.ActiveGlobal),
			draftGlobal:   cloneRequirements(sd.DraftGlobal),
		}
	}

	// Commit only after the full payload is decoded and validated, so a corrupt
	// snapshot can never partially replace the live state.
	a.docs = docs
	a.revisions = snap.Revisions
	a.activations = snap.Activations
	return nil
}

// auditLocked builds the stable findings for the active revision. The caller
// must hold a.mu.
func (a *OpenApiSecurityAuditor) auditLocked(docID string) []SecurityFinding {
	doc := a.docs[docID]
	if doc == nil || doc.activeRev == 0 {
		return nil
	}

	findings := make([]SecurityFinding, 0)
	seen := make(map[string]struct{})
	add := func(operation, scheme, kind string, severity int) {
		fingerprint := buildFingerprint(doc.id, doc.activeRev, operation, kind, scheme)
		if _, duplicate := seen[fingerprint]; duplicate {
			return
		}
		seen[fingerprint] = struct{}{}
		findings = append(findings, SecurityFinding{
			Fingerprint: fingerprint,
			Document:    doc.id,
			Operation:   operation,
			Scheme:      scheme,
			Kind:        kind,
			Severity:    severity,
		})
	}

	queryKeySchemes := make(map[string]struct{})
	for _, op := range sortedOperations(doc.activeOps) {
		label := operationLabel(op)
		effective := effectiveRequirements(op, doc.activeGlobal)

		for _, requirement := range effective {
			scheme, declared := doc.activeSchemes[requirement.Scheme]
			if !declared {
				add(label, requirement.Scheme, kindUndefinedScheme, severityUndefinedScheme)
				continue
			}
			if scheme.Type == "oauth2" && len(requirement.Scopes) == 0 {
				add(label, requirement.Scheme, kindOAuth2EmptyScope, severityOAuth2EmptyScope)
			}
			if scheme.Type == "apiKey" && scheme.In == "query" {
				queryKeySchemes[scheme.Name] = struct{}{}
			}
		}

		if isWriteMethod(op.Method) && len(effective) == 0 {
			add(label, "", kindUnauthenticatedWrite, severityUnauthenticatedWrite)
		}
	}

	// Query-located apiKey schemes are reported once per scheme, independently
	// of how many effective operations reference them.
	for name := range queryKeySchemes {
		add("-", name, kindAPIKeyInQuery, severityAPIKeyInQuery)
	}

	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].Severity != findings[j].Severity {
			return findings[i].Severity > findings[j].Severity
		}
		return findings[i].Fingerprint < findings[j].Fingerprint
	})
	return findings
}

func sortedOperations(ops map[string]OperationSpec) []OperationSpec {
	result := make([]OperationSpec, 0, len(ops))
	for _, op := range ops {
		result = append(result, op)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Method != result[j].Method {
			return result[i].Method < result[j].Method
		}
		return result[i].Path < result[j].Path
	})
	return result
}

func effectiveRequirements(op OperationSpec, global []SecurityRequirement) []SecurityRequirement {
	if op.SecuritySet {
		return op.Requirements
	}
	return global
}

func validateScheme(scheme SecurityScheme) error {
	if scheme.Name == "" {
		return ErrInvalidSpec
	}
	switch scheme.Type {
	case "apiKey":
		switch scheme.In {
		case "header", "query", "cookie":
			return nil
		}
		return ErrInvalidSpec
	case "http":
		if scheme.HTTPScheme == "bearer" || scheme.HTTPScheme == "basic" {
			return nil
		}
		return ErrInvalidSpec
	case "oauth2", "openIdConnect":
		return nil
	default:
		return ErrInvalidSpec
	}
}

func validateRequirements(requirements []SecurityRequirement) error {
	for _, requirement := range requirements {
		if requirement.Scheme == "" {
			return ErrInvalidSpec
		}
	}
	return nil
}

func validMethod(method string) bool {
	_, ok := allowedMethods[strings.ToUpper(method)]
	return ok
}

func isWriteMethod(method string) bool {
	_, ok := writeMethods[strings.ToUpper(method)]
	return ok
}

func operationKey(method, path string) string {
	return strings.ToLower(method) + "\x00" + strings.ToLower(path)
}

func operationLabel(op OperationSpec) string {
	return op.Method + " " + op.Path
}

func buildFingerprint(docID string, revision uint64, operation, kind, scheme string) string {
	return strings.Join([]string{
		docID,
		strconv.FormatUint(revision, 10),
		operation,
		kind,
		scheme,
	}, "\x1f")
}

func cloneRequirements(requirements []SecurityRequirement) []SecurityRequirement {
	if requirements == nil {
		return nil
	}
	cloned := make([]SecurityRequirement, len(requirements))
	for i, requirement := range requirements {
		cloned[i] = requirement
		if requirement.Scopes != nil {
			cloned[i].Scopes = append([]string(nil), requirement.Scopes...)
		}
	}
	return cloned
}

func rebuildOperationMap(input map[string]OperationSpec) (map[string]OperationSpec, error) {
	output := make(map[string]OperationSpec, len(input))
	for _, op := range input {
		if !validMethod(op.Method) || !strings.HasPrefix(op.Path, "/") {
			return nil, ErrBadSnapshot
		}
		if err := validateRequirements(op.Requirements); err != nil {
			return nil, ErrBadSnapshot
		}
		key := operationKey(op.Method, op.Path)
		if _, exists := output[key]; exists {
			return nil, ErrBadSnapshot
		}
		op.Requirements = cloneRequirements(op.Requirements)
		output[key] = op
	}
	return output, nil
}

func rebuildSchemeMap(input map[string]SecurityScheme) (map[string]SecurityScheme, error) {
	output := make(map[string]SecurityScheme, len(input))
	for keyName, scheme := range input {
		if err := validateScheme(scheme); err != nil {
			return nil, ErrBadSnapshot
		}
		if scheme.Name != keyName {
			return nil, ErrBadSnapshot
		}
		output[scheme.Name] = scheme
	}
	return output, nil
}
