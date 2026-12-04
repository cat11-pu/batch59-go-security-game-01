package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// DmarcAlignmentArbiter owns sending-domain policies and evaluates messages.
type DmarcAlignmentArbiter struct {
	cfg DmarcConfig
	mu  sync.Mutex
}

// NewDmarcAlignmentArbiter builds an empty arbiter with the given budgets.
func NewDmarcAlignmentArbiter(cfg DmarcConfig) *DmarcAlignmentArbiter {
	return &DmarcAlignmentArbiter{cfg: cfg}
}

// Config returns the budgets the arbiter was built with.
func (a *DmarcAlignmentArbiter) Config() DmarcConfig {
	return a.cfg
}

// RegisterPolicy stores a new policy at version one.
func (a *DmarcAlignmentArbiter) RegisterPolicy(p Policy) (PolicyInfo, error) {
	return PolicyInfo{}, errNotImplemented
}

// UpdatePolicy replaces a policy when the expected version still matches.
func (a *DmarcAlignmentArbiter) UpdatePolicy(domain string, p Policy, expectedVersion int) (PolicyInfo, error) {
	return PolicyInfo{}, errNotImplemented
}

// RemovePolicy drops one policy by domain.
func (a *DmarcAlignmentArbiter) RemovePolicy(domain string) error {
	return errNotImplemented
}

// PolicyInfo returns one stored policy by exact domain.
func (a *DmarcAlignmentArbiter) PolicyInfo(domain string) (PolicyInfo, bool) {
	return PolicyInfo{}, false
}

// DomainCount returns the number of stored policies.
func (a *DmarcAlignmentArbiter) DomainCount() int {
	return 0
}

// Evaluate resolves the policy and alignment result of one message.
func (a *DmarcAlignmentArbiter) Evaluate(m Message) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Stats returns cumulative counters.
func (a *DmarcAlignmentArbiter) Stats() DmarcStats {
	return DmarcStats{}
}

// Snapshot exports every policy together with its version.
func (a *DmarcAlignmentArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter from a snapshot.
func (a *DmarcAlignmentArbiter) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears every policy and counter while keeping the config.
func (a *DmarcAlignmentArbiter) Reset() {
}
