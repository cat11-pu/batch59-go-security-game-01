package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalid      = errors.New("invalid argument")
	ErrUnknownHop   = errors.New("unknown hop")
	ErrDuplicateHop = errors.New("duplicate hop")
	ErrLimit        = errors.New("limit exceeded")
	ErrConflict     = errors.New("conflict")
)

// FrameMode decides how a hop treats a request that carries both a length and
// a transfer-encoding header.
type FrameMode int

const (
	FrameStrict FrameMode = iota
	FramePreferTransfer
	FramePreferLength
)

// Limits bounds the registry, the observation size and the evidence ledger.
type Limits struct {
	MaxHops     int
	MaxHeaders  int
	MaxFindings int
}

// HopPolicy is one forwarding hop in the request path.
type HopPolicy struct {
	ID    string
	Mode  FrameMode
	Order int
}

// HopObservation is the framing headers seen at one hop.
type HopObservation struct {
	HopID            string
	ContentLength    []string
	TransferEncoding []string
}

// Request is an inbound request recorded by its request identifier.
type Request struct {
	ID     string
	Method string
	Target string
	Hops   []HopObservation
}

// HopDecision is the framing decision taken at one hop.
type HopDecision struct {
	HopID     string
	FramedBy  string
	Length    int64
	Ambiguous bool
}

// Finding is one piece of evidence produced by an evaluation.
type Finding struct {
	ID          string
	Code        string
	Fingerprint string
	Detail      string
	HopID       string
	Severity    int
}

// Suppression hides a finding until an absolute logical tick.
type Suppression struct {
	Fingerprint string
	Until       int64
	Reason      string
}

// Verdict is the result of evaluating one request.
type Verdict struct {
	AuditID    string
	RequestID  string
	Status     string
	Decisions  []HopDecision
	FindingIDs []string
}

// Stats is a snapshot of ledger counters.
type Stats struct {
	Hops     int
	Requests int
	Clean    int
	Suspect  int
	Blocked  int
	Findings int
}

// State is the complete restorable state of the arbiter.
type State struct {
	Limits       Limits
	Hops         []HopPolicy
	Requests     []Request
	Verdicts     []Verdict
	Findings     []Finding
	Suppressions []Suppression
	NextAudit    int
}

// SmuggleBoundaryArbiter arbitrates request framing across a forwarding chain.
type SmuggleBoundaryArbiter struct {
	limits Limits
}

// NewSmuggleBoundaryArbiter creates an empty arbiter with the supplied limits.
func NewSmuggleBoundaryArbiter(limits Limits) *SmuggleBoundaryArbiter {
	return &SmuggleBoundaryArbiter{limits: limits}
}

// RegisterHop adds a forwarding hop to the chain.
func (a *SmuggleBoundaryArbiter) RegisterHop(policy HopPolicy) error {
	return errNotImplemented
}

// Submit records a request and returns its audit identifier.
func (a *SmuggleBoundaryArbiter) Submit(req Request) (string, error) {
	return "", errNotImplemented
}

// Evaluate produces, or returns, the verdict for one audit identifier.
func (a *SmuggleBoundaryArbiter) Evaluate(auditID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// VerdictFor returns the verdict stored for a request identifier.
func (a *SmuggleBoundaryArbiter) VerdictFor(requestID string) (Verdict, bool) {
	return Verdict{}, false
}

// Findings returns visible evidence at the supplied logical tick.
func (a *SmuggleBoundaryArbiter) Findings(now int64) []Finding {
	return nil
}

// Suppress hides one fingerprint until the supplied tick.
func (a *SmuggleBoundaryArbiter) Suppress(fingerprint string, until int64, reason string) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (a *SmuggleBoundaryArbiter) Stats() Stats {
	return Stats{}
}

// Snapshot captures the complete state.
func (a *SmuggleBoundaryArbiter) Snapshot() (State, error) {
	return State{}, errNotImplemented
}

// Restore replaces the complete state.
func (a *SmuggleBoundaryArbiter) Restore(state State) error {
	return errNotImplemented
}

// Reset clears the evaluation ledger while keeping the hop registry.
func (a *SmuggleBoundaryArbiter) Reset() {
}
