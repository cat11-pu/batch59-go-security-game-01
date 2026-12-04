package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrNoEndpoint  = errors.New("endpoint not found")
	ErrEmptyField  = errors.New("empty required field")
	ErrSnapshot    = errors.New("invalid snapshot")
	ErrBudgetRange = errors.New("invalid finding budget")
)

// Finding categories produced by policy inspection.
const (
	FindingWildcardCredentials = "wildcard_credentials"
	FindingNullOrigin          = "null_origin"
	FindingMaxAgeOverCap       = "max_age_over_cap"
	FindingMissingVary         = "missing_vary"
	FindingWildcardMethods     = "wildcard_methods_credentials"
	FindingWildcardHeaders     = "wildcard_headers_credentials"
)

// CorsPolicy is an observed cross-origin resource sharing policy.
type CorsPolicy struct {
	AllowOrigins     []string
	AllowCredentials bool
	AllowMethods     []string
	AllowHeaders     []string
	ExposeHeaders    []string
	MaxAgeSeconds    int
	VaryOrigin       bool
}

// CorsRequest describes a preflight or actual cross-origin request.
type CorsRequest struct {
	Origin      string
	Method      string
	Headers     []string
	Credentials bool
}

// Decision is the outcome of a policy evaluation.
type Decision struct {
	Allowed          bool
	AllowOrigin      string
	AllowCredentials bool
	AllowMethods     []string
	AllowHeaders     []string
	MaxAgeSeconds    int
	Reasons          []string
}

// Finding is one deduplicated policy defect.
type Finding struct {
	Endpoint      string
	Category      string
	PolicyVersion int
	Detail        string
}

// InstallResult reports the outcome of installing a policy.
type InstallResult struct {
	Version  int
	Changed  bool
	Findings int
}

// CorsStats is a point in time view of the auditor counters.
type CorsStats struct {
	Endpoints   int
	Installs    int
	Unchanged   int
	Changed     int
	Removed     int
	Findings    int
	Dropped     int
	Evaluations int
	Denied      int
}

type corsEndpoint struct {
	policy  CorsPolicy
	digest  string
	version int
}

// CorsPolicyAuditor serves endpoint policies and audits their decisions.
type CorsPolicyAuditor struct {
	mu        sync.Mutex
	maxAgeCap int
	budget    int
	endpoints map[string]*corsEndpoint
	findings  []Finding
	stats     CorsStats
}

// NewCorsPolicyAuditor returns an empty auditor with a cache age cap and a finding budget.
func NewCorsPolicyAuditor(maxAgeCap, findingBudget int) *CorsPolicyAuditor {
	if maxAgeCap < 0 {
		maxAgeCap = 0
	}
	if findingBudget < 0 {
		findingBudget = 0
	}
	return &CorsPolicyAuditor{
		maxAgeCap: maxAgeCap,
		budget:    findingBudget,
		endpoints: make(map[string]*corsEndpoint),
	}
}

// Install registers or replaces the policy of an endpoint.
func (a *CorsPolicyAuditor) Install(endpoint string, p CorsPolicy) (InstallResult, error) {
	return InstallResult{}, errNotImplemented
}

// Remove deletes an endpoint policy.
func (a *CorsPolicyAuditor) Remove(endpoint string) error {
	return errNotImplemented
}

// Policy returns the current policy of an endpoint.
func (a *CorsPolicyAuditor) Policy(endpoint string) (CorsPolicy, bool) {
	return CorsPolicy{}, false
}

// Preflight evaluates a preflight request against an endpoint policy.
func (a *CorsPolicyAuditor) Preflight(endpoint string, req CorsRequest) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Evaluate evaluates an actual cross-origin request against an endpoint policy.
func (a *CorsPolicyAuditor) Evaluate(endpoint string, req CorsRequest) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Findings returns the retained policy defects.
func (a *CorsPolicyAuditor) Findings() []Finding {
	return nil
}

// SetFindingBudget replaces the retained finding budget.
func (a *CorsPolicyAuditor) SetFindingBudget(n int) error {
	return errNotImplemented
}

// Snapshot serializes the auditor state.
func (a *CorsPolicyAuditor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the auditor state from a snapshot.
func (a *CorsPolicyAuditor) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a point in time view of the auditor counters.
func (a *CorsPolicyAuditor) Stats() CorsStats {
	return CorsStats{}
}
