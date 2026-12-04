package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the alignment arbiter.
var (
	ErrBadConfig      = errors.New("invalid alignment config")
	ErrBadPolicy      = errors.New("invalid alignment policy")
	ErrPolicyExists   = errors.New("policy already registered")
	ErrPolicyNotFound = errors.New("policy not found")
	ErrPolicyBudget   = errors.New("policy budget exceeded")
	ErrPolicyStale    = errors.New("policy version is stale")
	ErrInvalidMessage = errors.New("invalid message")
	ErrProbeBudget    = errors.New("policy probe budget exceeded")
	ErrBadSnapshot    = errors.New("malformed alignment snapshot")
)

// Mode is the enforcement disposition of a policy.
type Mode string

// Enforcement dispositions.
const (
	ModeNone       Mode = "none"
	ModeQuarantine Mode = "quarantine"
	ModeReject     Mode = "reject"
)

// Alignment is the domain alignment mode of a policy.
type Alignment string

// Alignment modes.
const (
	AlignmentRelaxed Alignment = "relaxed"
	AlignmentStrict  Alignment = "strict"
)

// Reason explains one evaluation result.
type Reason string

// Evaluation reasons.
const (
	ReasonNoPolicy      Reason = "no-policy"
	ReasonAlignedSPF    Reason = "aligned-spf"
	ReasonAlignedDKIM   Reason = "aligned-dkim"
	ReasonAlignedBoth   Reason = "aligned-both"
	ReasonNoAlignedAuth Reason = "no-aligned-auth"
)

// DmarcConfig carries the policy and probe budgets.
type DmarcConfig struct {
	MaxPolicies     int
	MaxPolicyProbes int
}

// Policy is one registered sending-domain policy.
type Policy struct {
	Domain        string
	Mode          Mode
	SubdomainMode Mode
	Alignment     Alignment
}

// PolicyInfo is the stored view of one policy.
type PolicyInfo struct {
	Domain        string
	Mode          Mode
	SubdomainMode Mode
	Alignment     Alignment
	Version       int
}

// Message carries the authentication results of one message.
type Message struct {
	MessageID   string
	FromDomain  string
	SPFPass     bool
	SPFDomain   string
	DKIMPass    bool
	DKIMDomains []string
}

// Verdict is the disposition of one evaluated message.
type Verdict struct {
	MessageID    string
	FromDomain   string
	PolicyDomain string
	Disposition  Mode
	Reason       Reason
	SPFAligned   bool
	DKIMAligned  bool
	Probes       int
}

// DmarcStats reports cumulative counters.
type DmarcStats struct {
	Evaluations  int
	None         int
	Quarantine   int
	Reject       int
	Probes       int
	PolicyWrites int
	Rejections   int
}

// snapshotFormatVersion tags the serialized snapshot layout.
const snapshotFormatVersion = 1

// policyRecord is the mutable stored state of one policy.
type policyRecord struct {
	info PolicyInfo
}

// snapshotEnvelope is the serializable arbiter state.
type snapshotEnvelope struct {
	Format   int          `json:"format"`
	Config   DmarcConfig  `json:"config"`
	Policies []PolicyInfo `json:"policies"`
	Stats    DmarcStats   `json:"stats"`
}

// DmarcAlignmentArbiter owns sending-domain policies and evaluates messages.
type DmarcAlignmentArbiter struct {
	cfg      DmarcConfig
	mu       sync.Mutex
	policies map[string]*policyRecord
	stats    DmarcStats
}

// NewDmarcAlignmentArbiter builds an empty arbiter with the given budgets.
// Budgets are enforced by the entry points that consume them; the constructor
// keeps the fixed signature and cannot return an error.
func NewDmarcAlignmentArbiter(cfg DmarcConfig) *DmarcAlignmentArbiter {
	return &DmarcAlignmentArbiter{
		cfg:      cfg,
		policies: make(map[string]*policyRecord),
	}
}

// Config returns the budgets the arbiter was built with, or the config loaded
// by the most recent successful Restore.
func (a *DmarcAlignmentArbiter) Config() DmarcConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// valid reports whether both hard budgets are positive.
func (c DmarcConfig) valid() bool {
	return c.MaxPolicies > 0 && c.MaxPolicyProbes > 0
}

// normalizeDomain trims whitespace, lower-cases the domain and strips trailing
// dots so that " News.Example.COM. " and "news.example.com" share one key.
func normalizeDomain(domain string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(domain)), ".")
}

// validateNormalizedDomain requires at least one dot and non-empty labels.
func validateNormalizedDomain(domain string) error {
	if domain == "" {
		return ErrBadPolicy
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return ErrBadPolicy
	}
	for _, label := range labels {
		if label == "" {
			return ErrBadPolicy
		}
	}
	return nil
}

// normalizeMode validates a mode value. An empty string is accepted only for
// the optional subdomain mode, where it means "inherit the main mode".
func normalizeMode(mode Mode, allowEmpty bool) (Mode, error) {
	switch mode {
	case ModeNone, ModeQuarantine, ModeReject:
		return mode, nil
	case "":
		if allowEmpty {
			return "", nil
		}
		return "", ErrBadPolicy
	default:
		return "", ErrBadPolicy
	}
}

// preparePolicy normalizes and validates a policy payload and returns the
// canonical domain together with the canonical policy values.
func preparePolicy(p Policy) (string, Policy, error) {
	domain := normalizeDomain(p.Domain)
	if err := validateNormalizedDomain(domain); err != nil {
		return "", Policy{}, err
	}
	mainMode, err := normalizeMode(p.Mode, false)
	if err != nil {
		return "", Policy{}, err
	}
	subdomainMode, err := normalizeMode(p.SubdomainMode, true)
	if err != nil {
		return "", Policy{}, err
	}
	alignment := p.Alignment
	if alignment == "" {
		alignment = AlignmentRelaxed
	}
	if alignment != AlignmentRelaxed && alignment != AlignmentStrict {
		return "", Policy{}, ErrBadPolicy
	}
	return domain, Policy{
		Domain:        domain,
		Mode:          mainMode,
		SubdomainMode: subdomainMode,
		Alignment:     alignment,
	}, nil
}

// effectiveSubdomainMode resolves the mode applied to a sender that matches a
// registered parent domain: an explicit subdomain mode wins, otherwise the
// parent main mode is inherited.
func effectiveSubdomainMode(info PolicyInfo) Mode {
	if info.SubdomainMode != "" {
		return info.SubdomainMode
	}
	return info.Mode
}

// domainsAligned reports whether authenticatedDomain aligns with policyDomain
// under the given alignment mode. Strict requires exact equality; relaxed
// matches the exact domain or a proper label-boundary subdomain.
func domainsAligned(authenticatedDomain, policyDomain string, alignment Alignment) bool {
	if authenticatedDomain == "" || policyDomain == "" {
		return false
	}
	if alignment == AlignmentStrict {
		return authenticatedDomain == policyDomain
	}
	return authenticatedDomain == policyDomain ||
		strings.HasSuffix(authenticatedDomain, "."+policyDomain)
}

// RegisterPolicy stores a new policy at version one.
func (a *DmarcAlignmentArbiter) RegisterPolicy(p Policy) (PolicyInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.cfg.valid() {
		return PolicyInfo{}, ErrBadConfig
	}
	domain, canonical, err := preparePolicy(p)
	if err != nil {
		return PolicyInfo{}, err
	}
	if _, exists := a.policies[domain]; exists {
		return PolicyInfo{}, ErrPolicyExists
	}
	if len(a.policies) >= a.cfg.MaxPolicies {
		return PolicyInfo{}, ErrPolicyBudget
	}

	info := PolicyInfo{
		Domain:        canonical.Domain,
		Mode:          canonical.Mode,
		SubdomainMode: canonical.SubdomainMode,
		Alignment:     canonical.Alignment,
		Version:       1,
	}
	a.policies[domain] = &policyRecord{info: info}
	a.stats.PolicyWrites++
	return info, nil
}

// UpdatePolicy replaces a policy when the expected version still matches.
func (a *DmarcAlignmentArbiter) UpdatePolicy(domain string, p Policy, expectedVersion int) (PolicyInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	key := normalizeDomain(domain)
	record, ok := a.policies[key]
	if !ok {
		return PolicyInfo{}, ErrPolicyNotFound
	}
	if record.info.Version != expectedVersion {
		return PolicyInfo{}, ErrPolicyStale
	}
	payloadDomain, canonical, err := preparePolicy(p)
	if err != nil {
		return PolicyInfo{}, err
	}
	if payloadDomain != key {
		return PolicyInfo{}, ErrBadPolicy
	}

	record.info = PolicyInfo{
		Domain:        canonical.Domain,
		Mode:          canonical.Mode,
		SubdomainMode: canonical.SubdomainMode,
		Alignment:     canonical.Alignment,
		Version:       record.info.Version + 1,
	}
	a.stats.PolicyWrites++
	return record.info, nil
}

// RemovePolicy drops one policy by domain.
func (a *DmarcAlignmentArbiter) RemovePolicy(domain string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	key := normalizeDomain(domain)
	if _, ok := a.policies[key]; !ok {
		return ErrPolicyNotFound
	}
	delete(a.policies, key)
	return nil
}

// PolicyInfo returns one stored policy by exact domain.
func (a *DmarcAlignmentArbiter) PolicyInfo(domain string) (PolicyInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.policies[normalizeDomain(domain)]
	if !ok {
		return PolicyInfo{}, false
	}
	return record.info, true
}

// DomainCount returns the number of stored policies.
func (a *DmarcAlignmentArbiter) DomainCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.policies)
}

// Evaluate resolves the policy and alignment result of one message.
func (a *DmarcAlignmentArbiter) Evaluate(m Message) (Verdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	// Validate the message before any policy traversal so malformed messages
	// neither consume probe budget nor move counters.
	if strings.TrimSpace(m.MessageID) == "" || strings.TrimSpace(m.FromDomain) == "" {
		return Verdict{}, ErrInvalidMessage
	}
	if m.SPFPass && strings.TrimSpace(m.SPFDomain) == "" {
		return Verdict{}, ErrInvalidMessage
	}
	if m.DKIMPass {
		hasSigningDomain := false
		for _, signingDomain := range m.DKIMDomains {
			if strings.TrimSpace(signingDomain) != "" {
				hasSigningDomain = true
				break
			}
		}
		if !hasSigningDomain {
			return Verdict{}, ErrInvalidMessage
		}
	}
	if !a.cfg.valid() {
		return Verdict{}, ErrBadConfig
	}

	fromDomain := normalizeDomain(m.FromDomain)
	verdict := Verdict{
		MessageID:  m.MessageID,
		FromDomain: fromDomain,
	}

	// Walk suffixes from the full sender domain down to the single-label
	// suffix. Every examined level is one probe against the hard cap; the
	// first registered suffix stops the walk.
	labels := strings.Split(fromDomain, ".")
	probes := 0
	var record *policyRecord
	policyDomain := ""
	exactHit := false

	for index := 0; index < len(labels); index++ {
		suffix := strings.Join(labels[index:], ".")
		probes++
		if probes > a.cfg.MaxPolicyProbes {
			a.stats.Rejections++
			return Verdict{}, ErrProbeBudget
		}
		if hit, ok := a.policies[suffix]; ok {
			record = hit
			policyDomain = suffix
			exactHit = index == 0
			break
		}
	}

	if record == nil {
		verdict.PolicyDomain = ""
		verdict.Disposition = ModeNone
		verdict.Reason = ReasonNoPolicy
		verdict.Probes = probes
		a.accountEvaluationLocked(verdict)
		return verdict, nil
	}

	info := record.info
	verdict.PolicyDomain = policyDomain
	verdict.Probes = probes

	if m.SPFPass {
		verdict.SPFAligned = domainsAligned(normalizeDomain(m.SPFDomain), policyDomain, info.Alignment)
	}
	if m.DKIMPass {
		for _, signingDomain := range m.DKIMDomains {
			canonical := normalizeDomain(signingDomain)
			if canonical == "" {
				continue
			}
			if domainsAligned(canonical, policyDomain, info.Alignment) {
				verdict.DKIMAligned = true
				break
			}
		}
	}

	switch {
	case verdict.SPFAligned && verdict.DKIMAligned:
		verdict.Disposition = ModeNone
		verdict.Reason = ReasonAlignedBoth
	case verdict.SPFAligned:
		verdict.Disposition = ModeNone
		verdict.Reason = ReasonAlignedSPF
	case verdict.DKIMAligned:
		verdict.Disposition = ModeNone
		verdict.Reason = ReasonAlignedDKIM
	default:
		verdict.Reason = ReasonNoAlignedAuth
		if exactHit {
			verdict.Disposition = info.Mode
		} else {
			verdict.Disposition = effectiveSubdomainMode(info)
		}
	}

	a.accountEvaluationLocked(verdict)
	return verdict, nil
}

// accountEvaluationLocked folds one completed verdict into cumulative stats.
// The caller must hold a.mu.
func (a *DmarcAlignmentArbiter) accountEvaluationLocked(v Verdict) {
	a.stats.Evaluations++
	a.stats.Probes += v.Probes
	switch v.Disposition {
	case ModeNone:
		a.stats.None++
	case ModeQuarantine:
		a.stats.Quarantine++
	case ModeReject:
		a.stats.Reject++
	}
}

// Stats returns cumulative counters.
func (a *DmarcAlignmentArbiter) Stats() DmarcStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Snapshot exports every policy together with its version, the budgets and
// the cumulative counters.
func (a *DmarcAlignmentArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	keys := make([]string, 0, len(a.policies))
	for domain := range a.policies {
		keys = append(keys, domain)
	}
	sort.Strings(keys)

	policies := make([]PolicyInfo, 0, len(keys))
	for _, domain := range keys {
		policies = append(policies, a.policies[domain].info)
	}

	data, err := json.Marshal(snapshotEnvelope{
		Format:   snapshotFormatVersion,
		Config:   a.cfg,
		Policies: policies,
		Stats:    a.stats,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole arbiter from a snapshot. The payload is decoded
// and fully validated before live state is touched, so a corrupt payload
// returns ErrBadSnapshot and leaves the current state unchanged.
func (a *DmarcAlignmentArbiter) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: json decode failed: %v", ErrBadSnapshot, err)
	}
	if envelope.Format != snapshotFormatVersion {
		return fmt.Errorf("%w: unsupported snapshot format %d", ErrBadSnapshot, envelope.Format)
	}

	policies := make(map[string]*policyRecord, len(envelope.Policies))
	for index, info := range envelope.Policies {
		if info.Version < 1 {
			return fmt.Errorf("%w: policy entry %d has invalid version %d", ErrBadSnapshot, index, info.Version)
		}
		if normalizeDomain(info.Domain) != info.Domain {
			return fmt.Errorf("%w: policy entry %d domain is not normalized", ErrBadSnapshot, index)
		}
		domain, canonical, err := preparePolicy(Policy{
			Domain:        info.Domain,
			Mode:          info.Mode,
			SubdomainMode: info.SubdomainMode,
			Alignment:     info.Alignment,
		})
		if err != nil {
			return fmt.Errorf("%w: policy entry %d is invalid: %v", ErrBadSnapshot, index, err)
		}
		if _, exists := policies[domain]; exists {
			return fmt.Errorf("%w: duplicate policy domain %q", ErrBadSnapshot, domain)
		}
		restored := info
		restored.Domain = canonical.Domain
		restored.Mode = canonical.Mode
		restored.SubdomainMode = canonical.SubdomainMode
		restored.Alignment = canonical.Alignment
		policies[domain] = &policyRecord{info: restored}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.policies = policies
	a.cfg = envelope.Config
	a.stats = envelope.Stats
	return nil
}

// Reset clears every policy and counter while keeping the config.
func (a *DmarcAlignmentArbiter) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.policies = make(map[string]*policyRecord)
	a.stats = DmarcStats{}
}
