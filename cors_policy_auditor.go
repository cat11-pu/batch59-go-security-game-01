package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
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

// compiledPolicy is the normalized, comparison-only view of a stored policy.
// The original policy text is kept untouched for read-back and snapshots.
type compiledPolicy struct {
	originRaw     map[string]string
	hasWildcard   bool
	methods       map[string]struct{}
	hasMethodWild bool
	headers       map[string]struct{}
	hasHeaderWild bool
}

type corsEndpoint struct {
	policy  CorsPolicy
	norm    *compiledPolicy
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

func normalizeOrigin(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func normalizeMethod(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

func normalizeHeader(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func clonePolicy(p CorsPolicy) CorsPolicy {
	return CorsPolicy{
		AllowOrigins:     cloneStrings(p.AllowOrigins),
		AllowCredentials: p.AllowCredentials,
		AllowMethods:     cloneStrings(p.AllowMethods),
		AllowHeaders:     cloneStrings(p.AllowHeaders),
		ExposeHeaders:    cloneStrings(p.ExposeHeaders),
		MaxAgeSeconds:    p.MaxAgeSeconds,
		VaryOrigin:       p.VaryOrigin,
	}
}

func cloneFindings(in []Finding) []Finding {
	if len(in) == 0 {
		return []Finding{}
	}
	out := make([]Finding, len(in))
	copy(out, in)
	return out
}

// compilePolicy builds the case-insensitive / trimmed matching view. Wildcard
// entries are tracked separately and never participate in exact matching.
func compilePolicy(p CorsPolicy) *compiledPolicy {
	c := &compiledPolicy{
		originRaw: make(map[string]string),
		methods:   make(map[string]struct{}),
		headers:   make(map[string]struct{}),
	}
	for _, origin := range p.AllowOrigins {
		n := normalizeOrigin(origin)
		if n == "" {
			continue
		}
		if n == "*" {
			c.hasWildcard = true
			continue
		}
		if _, exists := c.originRaw[n]; !exists {
			c.originRaw[n] = origin
		}
	}
	for _, method := range p.AllowMethods {
		n := normalizeMethod(method)
		if n == "" {
			continue
		}
		if n == "*" {
			c.hasMethodWild = true
			continue
		}
		c.methods[n] = struct{}{}
	}
	for _, header := range p.AllowHeaders {
		n := normalizeHeader(header)
		if n == "" {
			continue
		}
		if n == "*" {
			c.hasHeaderWild = true
			continue
		}
		c.headers[n] = struct{}{}
	}
	return c
}

// canonicalList normalizes and sorts a allow list so that content equivalence
// ignores casing, surrounding whitespace and list ordering.
func canonicalList(in []string, normalize func(string) string) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		if n := normalize(item); n != "" {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// policyDigest fingerprints the semantically normalized policy content.
func policyDigest(p CorsPolicy) string {
	canonical := struct {
		AllowOrigins     []string `json:"allow_origins"`
		AllowCredentials bool     `json:"allow_credentials"`
		AllowMethods     []string `json:"allow_methods"`
		AllowHeaders     []string `json:"allow_headers"`
		ExposeHeaders    []string `json:"expose_headers"`
		MaxAgeSeconds    int      `json:"max_age_seconds"`
		VaryOrigin       bool     `json:"vary_origin"`
	}{
		AllowOrigins:     canonicalList(p.AllowOrigins, normalizeOrigin),
		AllowCredentials: p.AllowCredentials,
		AllowMethods:     canonicalList(p.AllowMethods, normalizeMethod),
		AllowHeaders:     canonicalList(p.AllowHeaders, normalizeHeader),
		ExposeHeaders:    canonicalList(p.ExposeHeaders, normalizeHeader),
		MaxAgeSeconds:    p.MaxAgeSeconds,
		VaryOrigin:       p.VaryOrigin,
	}
	raw, _ := json.Marshal(canonical)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// clampMaxAge applies the audit cap and treats negative declarations as zero
// without mutating the stored policy.
func clampMaxAge(declared, cap int) int {
	if declared < 0 {
		declared = 0
	}
	if cap < 0 {
		cap = 0
	}
	if declared > cap {
		return cap
	}
	return declared
}

// simpleRequestHeaders are the CORS-safelisted request header names. A header
// wildcard granted under credentials may still cover these names.
var simpleRequestHeaders = map[string]struct{}{
	"accept":           {},
	"accept-language":  {},
	"content-language": {},
	"content-type":     {},
}

func isSimpleHeader(normalizedHeader string) bool {
	_, ok := simpleRequestHeaders[normalizedHeader]
	return ok
}

// auditPolicy produces the structural policy-defect findings for one version.
func auditPolicy(endpoint string, version, cap int, p CorsPolicy, c *compiledPolicy) []Finding {
	candidates := make([]Finding, 0, 6)
	if c.hasWildcard && p.AllowCredentials {
		candidates = append(candidates, Finding{
			Endpoint:      endpoint,
			Category:      FindingWildcardCredentials,
			PolicyVersion: version,
			Detail:        fmt.Sprintf("endpoint %q version %d allows wildcard origin together with credentials", endpoint, version),
		})
	}
	if _, ok := c.originRaw["null"]; ok {
		candidates = append(candidates, Finding{
			Endpoint:      endpoint,
			Category:      FindingNullOrigin,
			PolicyVersion: version,
			Detail:        fmt.Sprintf("endpoint %q version %d allows the literal null origin", endpoint, version),
		})
	}
	if p.MaxAgeSeconds > cap {
		candidates = append(candidates, Finding{
			Endpoint:      endpoint,
			Category:      FindingMaxAgeOverCap,
			PolicyVersion: version,
			Detail:        fmt.Sprintf("endpoint %q version %d declares MaxAgeSeconds=%d above the auditor cap %d", endpoint, version, p.MaxAgeSeconds, cap),
		})
	}
	if c.hasMethodWild && p.AllowCredentials {
		candidates = append(candidates, Finding{
			Endpoint:      endpoint,
			Category:      FindingWildcardMethods,
			PolicyVersion: version,
			Detail:        fmt.Sprintf("endpoint %q version %d allows wildcard methods together with credentials", endpoint, version),
		})
	}
	if c.hasHeaderWild && p.AllowCredentials {
		candidates = append(candidates, Finding{
			Endpoint:      endpoint,
			Category:      FindingWildcardHeaders,
			PolicyVersion: version,
			Detail:        fmt.Sprintf("endpoint %q version %d allows wildcard headers together with credentials", endpoint, version),
		})
	}
	return candidates
}

func findingExists(findings []Finding, f Finding) bool {
	for _, existing := range findings {
		if existing.Endpoint == f.Endpoint &&
			existing.Category == f.Category &&
			existing.PolicyVersion == f.PolicyVersion {
			return true
		}
	}
	return false
}

// addFindingsLocked deduplicates by (endpoint, category, version) and enforces
// the global retained-finding budget. Over-budget candidates are dropped and
// counted; callers must hold a.mu.
func (a *CorsPolicyAuditor) addFindingsLocked(candidates []Finding) int {
	added := 0
	for _, candidate := range candidates {
		if findingExists(a.findings, candidate) {
			continue
		}
		if len(a.findings) >= a.budget {
			a.stats.Dropped++
			continue
		}
		a.findings = append(a.findings, candidate)
		added++
	}
	a.stats.Findings = len(a.findings)
	return added
}

func (a *CorsPolicyAuditor) recordFindingLocked(f Finding) {
	a.addFindingsLocked([]Finding{f})
}

func (a *CorsPolicyAuditor) removeEndpointFindingsLocked(endpoint string) {
	kept := a.findings[:0]
	for _, f := range a.findings {
		if f.Endpoint != endpoint {
			kept = append(kept, f)
		}
	}
	a.findings = kept
	a.stats.Findings = len(a.findings)
}

func (a *CorsPolicyAuditor) countEndpointVersionFindingsLocked(endpoint string, version int) int {
	count := 0
	for _, f := range a.findings {
		if f.Endpoint == endpoint && f.PolicyVersion == version {
			count++
		}
	}
	return count
}

func (a *CorsPolicyAuditor) refreshStatsLocked() {
	a.stats.Endpoints = len(a.endpoints)
	a.stats.Findings = len(a.findings)
}

// Install registers or replaces the policy of an endpoint.
func (a *CorsPolicyAuditor) Install(endpoint string, p CorsPolicy) (InstallResult, error) {
	if strings.TrimSpace(endpoint) == "" {
		return InstallResult{}, fmt.Errorf("%w: endpoint name must not be empty", ErrEmptyField)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	stored := clonePolicy(p)
	digest := policyDigest(p)

	if existing, ok := a.endpoints[endpoint]; ok && existing.digest == digest {
		a.stats.Installs++
		a.stats.Unchanged++
		a.refreshStatsLocked()
		return InstallResult{
			Version:  existing.version,
			Changed:  false,
			Findings: a.countEndpointVersionFindingsLocked(endpoint, existing.version),
		}, nil
	}

	version := 1
	if existing, ok := a.endpoints[endpoint]; ok {
		version = existing.version + 1
		a.removeEndpointFindingsLocked(endpoint)
		existing.policy = stored
		existing.norm = compilePolicy(stored)
		existing.digest = digest
		existing.version = version
	} else {
		a.endpoints[endpoint] = &corsEndpoint{
			policy:  stored,
			norm:    compilePolicy(stored),
			digest:  digest,
			version: 1,
		}
	}

	a.stats.Installs++
	a.stats.Changed++

	ep := a.endpoints[endpoint]
	a.addFindingsLocked(auditPolicy(endpoint, version, a.maxAgeCap, stored, ep.norm))
	a.refreshStatsLocked()

	return InstallResult{
		Version:  version,
		Changed:  true,
		Findings: a.countEndpointVersionFindingsLocked(endpoint, version),
	}, nil
}

// Remove deletes an endpoint policy and its findings.
func (a *CorsPolicyAuditor) Remove(endpoint string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.endpoints[endpoint]; !ok {
		return fmt.Errorf("%w: %q", ErrNoEndpoint, endpoint)
	}
	delete(a.endpoints, endpoint)
	a.removeEndpointFindingsLocked(endpoint)
	a.stats.Removed++
	a.refreshStatsLocked()
	return nil
}

// Policy returns the current policy of an endpoint as installed.
func (a *CorsPolicyAuditor) Policy(endpoint string) (CorsPolicy, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	ep, ok := a.endpoints[endpoint]
	if !ok {
		return CorsPolicy{}, false
	}
	return clonePolicy(ep.policy), true
}

type originVerdict struct {
	allowed     bool
	allowOrigin string
	kind        string
	reason      string
}

// matchOrigin applies the origin rules: exact normalized match; wildcard only
// without credential allowance; literal "null" only matches "null".
func matchOrigin(requestOrigin string, c *compiledPolicy, credentialsAllowed bool) originVerdict {
	normalized := normalizeOrigin(requestOrigin)
	if normalized == "null" {
		if _, ok := c.originRaw["null"]; ok {
			return originVerdict{
				allowed:     true,
				allowOrigin: "null",
				kind:        "null",
				reason:      `literal null origin matches the declared null origin`,
			}
		}
		return originVerdict{
			allowed: false,
			kind:    "null",
			reason:  `literal null origin is only allowed by a literal "null" allowlist entry`,
		}
	}
	if _, ok := c.originRaw[normalized]; ok {
		return originVerdict{
			allowed:     true,
			allowOrigin: strings.TrimSpace(requestOrigin),
			kind:        "exact",
			reason:      fmt.Sprintf("origin %q matches an allowlist entry (case-insensitive, trimmed)", requestOrigin),
		}
	}
	if c.hasWildcard {
		if credentialsAllowed {
			return originVerdict{
				allowed: false,
				kind:    "wildcard-credentials",
				reason:  "wildcard origin cannot be granted when the policy allows credentials",
			}
		}
		return originVerdict{
			allowed:     true,
			allowOrigin: "*",
			kind:        "wildcard",
			reason:      "wildcard origin matches because the policy does not allow credentials",
		}
	}
	return originVerdict{
		allowed: false,
		kind:    "none",
		reason:  fmt.Sprintf("origin %q is not covered by the endpoint allowlist", requestOrigin),
	}
}

func requireRequestFields(req CorsRequest) error {
	if strings.TrimSpace(req.Origin) == "" {
		return fmt.Errorf("%w: origin is empty", ErrEmptyField)
	}
	if strings.TrimSpace(req.Method) == "" {
		return fmt.Errorf("%w: method is empty", ErrEmptyField)
	}
	return nil
}

// Preflight evaluates a preflight request against an endpoint policy.
func (a *CorsPolicyAuditor) Preflight(endpoint string, req CorsRequest) (Decision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	d, err := a.preflightLocked(endpoint, req)
	if err != nil {
		return Decision{}, err
	}
	a.stats.Evaluations++
	if !d.Allowed {
		a.stats.Denied++
	}
	return d, nil
}

func (a *CorsPolicyAuditor) preflightLocked(endpoint string, req CorsRequest) (Decision, error) {
	ep, ok := a.endpoints[endpoint]
	if !ok {
		return Decision{}, fmt.Errorf("%w: %q", ErrNoEndpoint, endpoint)
	}
	if err := requireRequestFields(req); err != nil {
		return Decision{}, err
	}

	policy := ep.policy
	d := Decision{
		AllowCredentials: policy.AllowCredentials,
		AllowMethods:     cloneStrings(policy.AllowMethods),
		AllowHeaders:     cloneStrings(policy.AllowHeaders),
		MaxAgeSeconds:    clampMaxAge(policy.MaxAgeSeconds, a.maxAgeCap),
		Reasons:          []string{},
	}

	origin := matchOrigin(req.Origin, ep.norm, policy.AllowCredentials)
	if !origin.allowed {
		d.Reasons = append(d.Reasons, origin.reason)
		return d, nil
	}
	d.AllowOrigin = origin.allowOrigin
	d.Reasons = append(d.Reasons, origin.reason)

	method := normalizeMethod(req.Method)
	if _, explicit := ep.norm.methods[method]; explicit {
		d.Reasons = append(d.Reasons, fmt.Sprintf("method %q is within the method allowlist", req.Method))
	} else if ep.norm.hasMethodWild && !policy.AllowCredentials {
		d.Reasons = append(d.Reasons, "method wildcard matches because the policy does not allow credentials")
	} else if ep.norm.hasMethodWild {
		d.Reasons = append(d.Reasons, fmt.Sprintf("method %q denied: method wildcard cannot be used with credentials", req.Method))
		return d, nil
	} else {
		d.Reasons = append(d.Reasons, fmt.Sprintf("method %q is not within the method allowlist", req.Method))
		return d, nil
	}

	for _, header := range req.Headers {
		normalized := normalizeHeader(header)
		if _, explicit := ep.norm.headers[normalized]; explicit {
			d.Reasons = append(d.Reasons, fmt.Sprintf("header %q is within the header allowlist", header))
			continue
		}
		if ep.norm.hasHeaderWild {
			if !policy.AllowCredentials || isSimpleHeader(normalized) {
				d.Reasons = append(d.Reasons, fmt.Sprintf("header %q is covered by the header wildcard", header))
				continue
			}
			d.Reasons = append(d.Reasons, fmt.Sprintf("header %q denied: header wildcard cannot cover non-simple headers with credentials", header))
			return d, nil
		}
		d.Reasons = append(d.Reasons, fmt.Sprintf("header %q is not within the header allowlist", header))
		return d, nil
	}

	d.Allowed = true
	if origin.kind == "exact" && !policy.VaryOrigin {
		a.recordFindingLocked(Finding{
			Endpoint:      endpoint,
			Category:      FindingMissingVary,
			PolicyVersion: ep.version,
			Detail:        fmt.Sprintf("endpoint %q version %d echoes the request origin but does not declare the Origin cache-key dimension (VaryOrigin=false)", endpoint, ep.version),
		})
	}
	return d, nil
}

// Evaluate evaluates an actual cross-origin request against an endpoint policy.
func (a *CorsPolicyAuditor) Evaluate(endpoint string, req CorsRequest) (Decision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	d, err := a.evaluateLocked(endpoint, req)
	if err != nil {
		return Decision{}, err
	}
	a.stats.Evaluations++
	if !d.Allowed {
		a.stats.Denied++
	}
	return d, nil
}

func (a *CorsPolicyAuditor) evaluateLocked(endpoint string, req CorsRequest) (Decision, error) {
	ep, ok := a.endpoints[endpoint]
	if !ok {
		return Decision{}, fmt.Errorf("%w: %q", ErrNoEndpoint, endpoint)
	}
	if err := requireRequestFields(req); err != nil {
		return Decision{}, err
	}

	policy := ep.policy
	d := Decision{
		AllowCredentials: policy.AllowCredentials,
		AllowMethods:     cloneStrings(policy.AllowMethods),
		AllowHeaders:     cloneStrings(policy.AllowHeaders),
		MaxAgeSeconds:    clampMaxAge(policy.MaxAgeSeconds, a.maxAgeCap),
		Reasons:          []string{},
	}

	// Hard invariant: a wildcard origin combined with credential allowance is
	// never granted to an actual request, regardless of other entries.
	if ep.norm.hasWildcard && policy.AllowCredentials {
		d.Reasons = append(d.Reasons, "wildcard origin with allowed credentials is forbidden for actual requests")
		return d, nil
	}

	origin := matchOrigin(req.Origin, ep.norm, policy.AllowCredentials)
	if !origin.allowed {
		d.Reasons = append(d.Reasons, origin.reason)
		return d, nil
	}
	d.AllowOrigin = origin.allowOrigin
	d.Reasons = append(d.Reasons, origin.reason)
	d.Allowed = true

	if origin.kind == "exact" && !policy.VaryOrigin {
		a.recordFindingLocked(Finding{
			Endpoint:      endpoint,
			Category:      FindingMissingVary,
			PolicyVersion: ep.version,
			Detail:        fmt.Sprintf("endpoint %q version %d echoes the request origin but does not declare the Origin cache-key dimension (VaryOrigin=false)", endpoint, ep.version),
		})
	}
	return d, nil
}

// Findings returns the retained policy defects in recording order.
func (a *CorsPolicyAuditor) Findings() []Finding {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneFindings(a.findings)
}

// SetFindingBudget replaces the retained finding budget. Negative values are
// rejected; existing retained findings are not evicted.
func (a *CorsPolicyAuditor) SetFindingBudget(n int) error {
	if n < 0 {
		return fmt.Errorf("%w: finding budget must be non-negative, got %d", ErrBudgetRange, n)
	}
	a.mu.Lock()
	a.budget = n
	a.mu.Unlock()
	return nil
}

const (
	snapshotMagic         = "gsb/batch59-go-safety-vuln-07/cors-policy-auditor"
	snapshotFormatVersion = 1
)

type snapshotPolicy struct {
	AllowOrigins     []string `json:"allow_origins"`
	AllowCredentials bool     `json:"allow_credentials"`
	AllowMethods     []string `json:"allow_methods"`
	AllowHeaders     []string `json:"allow_headers"`
	ExposeHeaders    []string `json:"expose_headers"`
	MaxAgeSeconds    int      `json:"max_age_seconds"`
	VaryOrigin       bool     `json:"vary_origin"`
}

type snapshotEndpoint struct {
	Endpoint string         `json:"endpoint"`
	Version  int            `json:"version"`
	Digest   string         `json:"digest"`
	Policy   snapshotPolicy `json:"policy"`
}

type snapshotState struct {
	Endpoints []snapshotEndpoint `json:"endpoints"`
	Findings  []Finding          `json:"findings"`
	Stats     CorsStats          `json:"stats"`
}

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Format   int             `json:"format"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

func toSnapshotPolicy(p CorsPolicy) snapshotPolicy {
	return snapshotPolicy{
		AllowOrigins:     cloneStrings(p.AllowOrigins),
		AllowCredentials: p.AllowCredentials,
		AllowMethods:     cloneStrings(p.AllowMethods),
		AllowHeaders:     cloneStrings(p.AllowHeaders),
		ExposeHeaders:    cloneStrings(p.ExposeHeaders),
		MaxAgeSeconds:    p.MaxAgeSeconds,
		VaryOrigin:       p.VaryOrigin,
	}
}

func fromSnapshotPolicy(p snapshotPolicy) CorsPolicy {
	return CorsPolicy{
		AllowOrigins:     cloneStrings(p.AllowOrigins),
		AllowCredentials: p.AllowCredentials,
		AllowMethods:     cloneStrings(p.AllowMethods),
		AllowHeaders:     cloneStrings(p.AllowHeaders),
		ExposeHeaders:    cloneStrings(p.ExposeHeaders),
		MaxAgeSeconds:    p.MaxAgeSeconds,
		VaryOrigin:       p.VaryOrigin,
	}
}

// Snapshot serializes endpoints, versions, findings and counters with a
// checksum covering the state payload.
func (a *CorsPolicyAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := snapshotState{
		Endpoints: make([]snapshotEndpoint, 0, len(a.endpoints)),
		Findings:  cloneFindings(a.findings),
		Stats:     a.currentStatsLocked(),
	}
	keys := make([]string, 0, len(a.endpoints))
	for endpoint := range a.endpoints {
		keys = append(keys, endpoint)
	}
	sort.Strings(keys)
	for _, endpoint := range keys {
		ep := a.endpoints[endpoint]
		state.Endpoints = append(state.Endpoints, snapshotEndpoint{
			Endpoint: endpoint,
			Version:  ep.version,
			Digest:   ep.digest,
			Policy:   toSnapshotPolicy(ep.policy),
		})
	}

	rawState, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("%w: encode state: %v", ErrSnapshot, err)
	}
	sum := sha256.Sum256(rawState)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Format:   snapshotFormatVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    rawState,
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrSnapshot, err)
	}
	return data, nil
}

func (a *CorsPolicyAuditor) currentStatsLocked() CorsStats {
	stats := a.stats
	stats.Endpoints = len(a.endpoints)
	stats.Findings = len(a.findings)
	return stats
}

// Restore validates the whole snapshot (magic, format version, checksum,
// per-endpoint digest and cross-references) before swapping state. Any error
// leaves the auditor exactly as it was.
func (a *CorsPolicyAuditor) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot payload", ErrSnapshot)
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: malformed snapshot envelope: %v", ErrSnapshot, err)
	}
	if envelope.Magic != snapshotMagic {
		return fmt.Errorf("%w: unrecognized snapshot magic", ErrSnapshot)
	}
	if envelope.Format != snapshotFormatVersion {
		return fmt.Errorf("%w: unsupported snapshot format version %d", ErrSnapshot, envelope.Format)
	}
	if len(envelope.State) == 0 {
		return fmt.Errorf("%w: missing snapshot state", ErrSnapshot)
	}

	sum := sha256.Sum256(envelope.State)
	if hex.EncodeToString(sum[:]) != envelope.Checksum {
		return fmt.Errorf("%w: state checksum mismatch", ErrSnapshot)
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.State, &state); err != nil {
		return fmt.Errorf("%w: malformed snapshot state: %v", ErrSnapshot, err)
	}

	newEndpoints := make(map[string]*corsEndpoint, len(state.Endpoints))
	for _, entry := range state.Endpoints {
		if strings.TrimSpace(entry.Endpoint) == "" {
			return fmt.Errorf("%w: snapshot contains an empty endpoint", ErrSnapshot)
		}
		if entry.Version < 1 {
			return fmt.Errorf("%w: endpoint %q has invalid version %d", ErrSnapshot, entry.Endpoint, entry.Version)
		}
		policy := fromSnapshotPolicy(entry.Policy)
		if policyDigest(policy) != entry.Digest {
			return fmt.Errorf("%w: policy digest mismatch for endpoint %q", ErrSnapshot, entry.Endpoint)
		}
		if _, duplicate := newEndpoints[entry.Endpoint]; duplicate {
			return fmt.Errorf("%w: duplicate endpoint %q in snapshot", ErrSnapshot, entry.Endpoint)
		}
		newEndpoints[entry.Endpoint] = &corsEndpoint{
			policy:  policy,
			norm:    compilePolicy(policy),
			digest:  entry.Digest,
			version: entry.Version,
		}
	}

	newFindings := make([]Finding, 0, len(state.Findings))
	for _, finding := range state.Findings {
		if finding.Endpoint == "" || finding.Category == "" || finding.PolicyVersion < 1 {
			return fmt.Errorf("%w: malformed finding in snapshot", ErrSnapshot)
		}
		if _, ok := newEndpoints[finding.Endpoint]; !ok {
			return fmt.Errorf("%w: finding references unknown endpoint %q", ErrSnapshot, finding.Endpoint)
		}
		newFindings = append(newFindings, finding)
	}

	restoredStats := state.Stats
	if restoredStats.Installs < 0 || restoredStats.Unchanged < 0 || restoredStats.Changed < 0 ||
		restoredStats.Removed < 0 || restoredStats.Dropped < 0 || restoredStats.Evaluations < 0 ||
		restoredStats.Denied < 0 {
		return fmt.Errorf("%w: negative counters in snapshot stats", ErrSnapshot)
	}
	restoredStats.Endpoints = len(newEndpoints)
	restoredStats.Findings = len(newFindings)

	a.endpoints = newEndpoints
	a.findings = newFindings
	a.stats = restoredStats
	return nil
}

// Stats returns a point in time view of the auditor counters.
func (a *CorsPolicyAuditor) Stats() CorsStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentStatsLocked()
}
