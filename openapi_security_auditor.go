package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return nil, errNotImplemented
}

// Config returns the limits the auditor was created with.
func (a *OpenApiSecurityAuditor) Config() OpenApiConfig {
	return a.cfg
}

// BeginRevision creates a document or opens the next draft revision.
func (a *OpenApiSecurityAuditor) BeginRevision(docID string, revision uint64) error {
	return errNotImplemented
}

// SetGlobalSecurity sets the inherited security of the current draft.
func (a *OpenApiSecurityAuditor) SetGlobalSecurity(docID string, requirements []SecurityRequirement) error {
	return errNotImplemented
}

// RegisterScheme declares one security scheme in the current draft.
func (a *OpenApiSecurityAuditor) RegisterScheme(docID string, scheme SecurityScheme) error {
	return errNotImplemented
}

// RegisterOperation declares one operation in the current draft.
func (a *OpenApiSecurityAuditor) RegisterOperation(docID string, operation OperationSpec) error {
	return errNotImplemented
}

// RemoveOperation deletes one operation from the current draft.
func (a *OpenApiSecurityAuditor) RemoveOperation(docID, method, path string) bool {
	return false
}

// Activate makes the current draft the audited revision.
func (a *OpenApiSecurityAuditor) Activate(docID string, revision uint64) error {
	return errNotImplemented
}

// Revision returns the active revision of one document.
func (a *OpenApiSecurityAuditor) Revision(docID string) (uint64, bool) {
	return 0, false
}

// Operations returns the active operations of one document in stable order.
func (a *OpenApiSecurityAuditor) Operations(docID string) []OperationSpec {
	return nil
}

// Audit returns every finding of the active revision in stable order.
func (a *OpenApiSecurityAuditor) Audit(docID string) []SecurityFinding {
	return nil
}

// FindingCount returns the number of findings of the active revision.
func (a *OpenApiSecurityAuditor) FindingCount(docID string) int {
	return 0
}

// Stats returns the counters of the auditor.
func (a *OpenApiSecurityAuditor) Stats() OpenApiStats {
	return OpenApiStats{}
}

// Snapshot exports documents, revisions and counters.
func (a *OpenApiSecurityAuditor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole auditor state from a snapshot.
func (a *OpenApiSecurityAuditor) Restore(data []byte) error {
	return errNotImplemented
}
