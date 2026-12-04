package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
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

const (
	statusClean   = "clean"
	statusSuspect = "suspect"
	statusBlocked = "blocked"

	codeAmbiguousFraming  = "ambiguous_framing"
	codeFramingDivergence = "framing_divergence"

	frameLength    = "length"
	frameChunked   = "chunked"
	frameAmbiguous = "ambiguous"
)

const (
	severityAmbiguous = 3
	severityDivergent = 2

	auditIDPrefix   = "audit-"
	findingIDPrefix = "finding-"
)

// SmuggleBoundaryArbiter arbitrates request framing across a forwarding chain.
//
// Every public operation is serialized by a single mutex so that concurrent
// submissions and evaluations form one visible ledger history.
type SmuggleBoundaryArbiter struct {
	mu sync.Mutex

	limits Limits

	// hops is the forwarding chain kept in canonical Order ascending sequence.
	hops    []HopPolicy
	hopByID map[string]HopPolicy

	requests     []Request
	requestIndex map[string]int

	auditOfRequest map[string]string
	requestOfAudit map[string]string

	verdicts         []Verdict
	verdictIndex     map[string]int
	verdictByRequest map[string]string

	findings     []Finding
	suppressions map[string]Suppression

	// nextAudit is the 1-based sequence number assigned to the next new audit.
	nextAudit int
	// nextFindingSeq numbers evidence records consecutively within the ledger.
	nextFindingSeq int
}

// NewSmuggleBoundaryArbiter creates an empty arbiter with the supplied limits.
func NewSmuggleBoundaryArbiter(limits Limits) *SmuggleBoundaryArbiter {
	return &SmuggleBoundaryArbiter{
		limits:           limits,
		hopByID:          make(map[string]HopPolicy),
		requestIndex:     make(map[string]int),
		auditOfRequest:   make(map[string]string),
		requestOfAudit:   make(map[string]string),
		verdictIndex:     make(map[string]int),
		verdictByRequest: make(map[string]string),
		suppressions:     make(map[string]Suppression),
		nextAudit:        1,
		nextFindingSeq:   1,
	}
}

func auditIDForSeq(seq int) string { return auditIDPrefix + strconv.Itoa(seq) }

// fingerprintFor builds the stable evidence fingerprint from the four
// traceable coordinates: method, target, hop identifier and evidence code.
func fingerprintFor(method, target, hopID, code string) string {
	canonical := strings.Join([]string{method, target, hopID, code}, "\x00")
	sum := sha256.Sum256([]byte(canonical))
	return "fp-" + hex.EncodeToString(sum[:])[:32]
}

// lengthParseResult is the parsed view of one Content-Length header list.
type lengthParseResult struct {
	present   bool
	value     int64
	ambiguous bool
	reason    string
}

// parseContentLength trims every value and parses it as a base-10 integer.
// Empty values, parse failures, negative values and multiple distinct values
// all make the frame ambiguous.
func parseContentLength(values []string) lengthParseResult {
	if len(values) == 0 {
		return lengthParseResult{}
	}
	distinct := make(map[int64]struct{}, len(values))
	for _, raw := range values {
		token := strings.TrimSpace(raw)
		if token == "" {
			return lengthParseResult{present: true, ambiguous: true, reason: "empty content-length value"}
		}
		value, err := strconv.ParseInt(token, 10, 64)
		if err != nil {
			return lengthParseResult{present: true, ambiguous: true, reason: fmt.Sprintf("illegal content-length value %q", raw)}
		}
		if value < 0 {
			return lengthParseResult{present: true, ambiguous: true, reason: fmt.Sprintf("negative content-length value %d", value)}
		}
		distinct[value] = struct{}{}
	}
	if len(distinct) > 1 {
		shown := make([]string, 0, len(distinct))
		for value := range distinct {
			shown = append(shown, strconv.FormatInt(value, 10))
		}
		sort.Strings(shown)
		return lengthParseResult{present: true, ambiguous: true, reason: "multiple distinct content-length values: " + strings.Join(shown, ", ")}
	}
	for value := range distinct {
		return lengthParseResult{present: true, value: value}
	}
	return lengthParseResult{}
}

// transferParseResult is the normalized view of one Transfer-Encoding list.
type transferParseResult struct {
	present   bool
	chunked   bool
	ambiguous bool
	reason    string
	tokens    []string
}

// parseTransferEncoding splits on commas, trims and lower-cases every token.
// Chunked is only valid as the final coding with no earlier chunked token.
func parseTransferEncoding(values []string) transferParseResult {
	if len(values) == 0 {
		return transferParseResult{}
	}
	tokens := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			tokens = append(tokens, strings.ToLower(strings.TrimSpace(part)))
		}
	}
	if len(tokens) == 0 {
		return transferParseResult{present: true, ambiguous: true, reason: "empty transfer-encoding header"}
	}
	last := tokens[len(tokens)-1]
	if last != "chunked" {
		return transferParseResult{
			present: true, ambiguous: true, tokens: tokens,
			reason: "final transfer coding is " + strconv.Quote(last) + ", want chunked",
		}
	}
	for _, token := range tokens[:len(tokens)-1] {
		if token == "chunked" {
			return transferParseResult{
				present: true, ambiguous: true, tokens: tokens,
				reason: "chunked transfer coding appears before the final position",
			}
		}
	}
	return transferParseResult{present: true, chunked: true, tokens: tokens}
}

// hopAnalysis pairs the recorded decision with human-readable ambiguity
// reasons used in evidence details.
type hopAnalysis struct {
	decision HopDecision
	reasons  []string
}

// analyzeHop adjudicates the framing at one hop using that hop's policy.
func analyzeHop(policy HopPolicy, observation HopObservation) hopAnalysis {
	length := parseContentLength(observation.ContentLength)
	transfer := parseTransferEncoding(observation.TransferEncoding)

	decision := HopDecision{HopID: policy.ID}
	reasons := make([]string, 0, 2)

	if length.ambiguous {
		decision.Ambiguous = true
		reasons = append(reasons, length.reason)
	}
	if transfer.ambiguous {
		decision.Ambiguous = true
		reasons = append(reasons, transfer.reason)
	}
	if decision.Ambiguous {
		decision.FramedBy = frameAmbiguous
		return hopAnalysis{decision: decision, reasons: reasons}
	}

	switch {
	case length.present && transfer.present:
		switch policy.Mode {
		case FramePreferTransfer:
			decision.FramedBy = frameChunked
		case FramePreferLength:
			decision.FramedBy = frameLength
			decision.Length = length.value
		case FrameStrict:
			decision.FramedBy = frameAmbiguous
			decision.Ambiguous = true
			reasons = append(reasons, fmt.Sprintf(
				"strict policy rejects coexisting content-length %d and transfer-encoding %s",
				length.value, strings.Join(transfer.tokens, ", ")))
		default:
			decision.FramedBy = frameAmbiguous
			decision.Ambiguous = true
			reasons = append(reasons, fmt.Sprintf("unknown frame mode %d for coexisting length and transfer-encoding", policy.Mode))
		}
	case length.present:
		decision.FramedBy = frameLength
		decision.Length = length.value
	case transfer.present:
		decision.FramedBy = frameChunked
	default:
		// No framing headers: the hop carries no request body boundary.
		decision.FramedBy = ""
	}

	return hopAnalysis{decision: decision, reasons: reasons}
}

func frameLabel(mode string) string {
	if mode == "" {
		return "none"
	}
	return mode
}

func stringSlicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func observationsByHop(hops []HopObservation) map[string]HopObservation {
	byHop := make(map[string]HopObservation, len(hops))
	for _, observation := range hops {
		byHop[observation.HopID] = observation
	}
	return byHop
}

// requestsEqual compares request content semantically: method, target and the
// per-hop header values. Observation ordering inside Request.Hops is not
// significant because observations are addressed by hop identifier.
func requestsEqual(left, right Request) bool {
	if left.ID != right.ID || left.Method != right.Method || left.Target != right.Target {
		return false
	}
	leftByHop := observationsByHop(left.Hops)
	rightByHop := observationsByHop(right.Hops)
	if len(leftByHop) != len(rightByHop) {
		return false
	}
	for hopID, leftObs := range leftByHop {
		rightObs, ok := rightByHop[hopID]
		if !ok {
			return false
		}
		if !stringSlicesEqual(leftObs.ContentLength, rightObs.ContentLength) ||
			!stringSlicesEqual(leftObs.TransferEncoding, rightObs.TransferEncoding) {
			return false
		}
	}
	return true
}

func cloneStringSlice(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneHopPolicies(hops []HopPolicy) []HopPolicy {
	if hops == nil {
		return nil
	}
	cloned := make([]HopPolicy, len(hops))
	copy(cloned, hops)
	return cloned
}

func cloneRequest(request Request) Request {
	cloned := request
	cloned.Hops = make([]HopObservation, len(request.Hops))
	for i, observation := range request.Hops {
		cloned.Hops[i] = HopObservation{
			HopID:            observation.HopID,
			ContentLength:    cloneStringSlice(observation.ContentLength),
			TransferEncoding: cloneStringSlice(observation.TransferEncoding),
		}
	}
	return cloned
}

func cloneRequests(requests []Request) []Request {
	if requests == nil {
		return nil
	}
	cloned := make([]Request, len(requests))
	for i, request := range requests {
		cloned[i] = cloneRequest(request)
	}
	return cloned
}

func cloneHopDecisions(decisions []HopDecision) []HopDecision {
	if decisions == nil {
		return nil
	}
	cloned := make([]HopDecision, len(decisions))
	copy(cloned, decisions)
	return cloned
}

func cloneVerdict(verdict Verdict) Verdict {
	cloned := verdict
	cloned.Decisions = cloneHopDecisions(verdict.Decisions)
	cloned.FindingIDs = cloneStringSlice(verdict.FindingIDs)
	return cloned
}

func cloneVerdicts(verdicts []Verdict) []Verdict {
	if verdicts == nil {
		return nil
	}
	cloned := make([]Verdict, len(verdicts))
	for i, verdict := range verdicts {
		cloned[i] = cloneVerdict(verdict)
	}
	return cloned
}

func cloneFindings(findings []Finding) []Finding {
	if findings == nil {
		return nil
	}
	cloned := make([]Finding, len(findings))
	copy(cloned, findings)
	return cloned
}

func parseFindingSequence(id string) (int, bool) {
	if !strings.HasPrefix(id, findingIDPrefix) {
		return 0, false
	}
	sequence, err := strconv.Atoi(strings.TrimPrefix(id, findingIDPrefix))
	if err != nil || sequence <= 0 {
		return 0, false
	}
	return sequence, true
}

// RegisterHop adds a forwarding hop to the chain.
func (a *SmuggleBoundaryArbiter) RegisterHop(policy HopPolicy) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(policy.ID) == "" {
		return fmt.Errorf("%w: hop identifier must not be empty", ErrInvalid)
	}
	for _, existing := range a.hops {
		if existing.ID == policy.ID {
			return fmt.Errorf("%w: hop %q is already registered", ErrDuplicateHop, policy.ID)
		}
		if existing.Order == policy.Order {
			// A repeated sequence number breaks chain ordering; it is both a
			// duplicate registration and an invalid policy argument.
			return errors.Join(
				fmt.Errorf("%w: order %d is already used by hop %q", ErrDuplicateHop, policy.Order, existing.ID),
				fmt.Errorf("%w: duplicate hop order %d", ErrInvalid, policy.Order),
			)
		}
	}
	if len(a.hops) >= a.limits.MaxHops {
		return fmt.Errorf("%w: max hops %d reached", ErrLimit, a.limits.MaxHops)
	}

	a.hops = append(a.hops, policy)
	sort.SliceStable(a.hops, func(i, j int) bool {
		return a.hops[i].Order < a.hops[j].Order
	})
	a.hopByID[policy.ID] = policy
	return nil
}

// Submit records a request and returns its audit identifier.
//
// Validation and the ledger write happen in one critical section: an invalid
// request is rejected before any state is touched. Re-submitting the same
// request identifier with identical content is idempotent and returns the
// original audit identifier.
func (a *SmuggleBoundaryArbiter) Submit(req Request) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(req.ID) == "" {
		return "", fmt.Errorf("%w: request identifier must not be empty", ErrInvalid)
	}

	observationCount := make(map[string]int, len(req.Hops))
	headerValueCount := 0
	for _, observation := range req.Hops {
		if _, ok := a.hopByID[observation.HopID]; !ok {
			return "", fmt.Errorf("%w: observation for unregistered hop %q", ErrUnknownHop, observation.HopID)
		}
		observationCount[observation.HopID]++
		headerValueCount += len(observation.ContentLength) + len(observation.TransferEncoding)
	}
	for hopID, count := range observationCount {
		if count > 1 {
			return "", fmt.Errorf("%w: duplicate observation for hop %q", ErrInvalid, hopID)
		}
	}
	for _, hop := range a.hops {
		if observationCount[hop.ID] == 0 {
			return "", fmt.Errorf("%w: missing observation for hop %q", ErrInvalid, hop.ID)
		}
	}
	if headerValueCount > a.limits.MaxHeaders {
		return "", fmt.Errorf("%w: request carries %d header values, MaxHeaders is %d",
			ErrLimit, headerValueCount, a.limits.MaxHeaders)
	}

	if existingAudit, ok := a.auditOfRequest[req.ID]; ok {
		if requestsEqual(a.requests[a.requestIndex[req.ID]], req) {
			return existingAudit, nil
		}
		return "", fmt.Errorf("%w: request %q was already submitted with different content", ErrConflict, req.ID)
	}

	auditID := auditIDForSeq(a.nextAudit)
	a.nextAudit++

	stored := cloneRequest(req)
	a.requests = append(a.requests, stored)
	a.requestIndex[req.ID] = len(a.requests) - 1
	a.auditOfRequest[req.ID] = auditID
	a.requestOfAudit[auditID] = req.ID

	return auditID, nil
}

// evaluateLocked replays the chain in registration (Order) order and commits
// the verdict together with any evidence in one critical section. The caller
// must hold a.mu.
func (a *SmuggleBoundaryArbiter) evaluateLocked(auditID string) (Verdict, error) {
	requestID, ok := a.requestOfAudit[auditID]
	if !ok {
		return Verdict{}, fmt.Errorf("%w: unknown audit identifier %q", ErrInvalid, auditID)
	}
	request := a.requests[a.requestIndex[requestID]]
	observations := observationsByHop(request.Hops)

	analyses := make([]hopAnalysis, 0, len(a.hops))
	for _, hop := range a.hops {
		// Submit validated that every registered hop has exactly one observation.
		analyses = append(analyses, analyzeHop(hop, observations[hop.ID]))
	}

	decisions := make([]HopDecision, 0, len(analyses))
	anyAmbiguous := false
	for _, analysis := range analyses {
		decisions = append(decisions, analysis.decision)
		if analysis.decision.Ambiguous {
			anyAmbiguous = true
		}
	}

	candidates := make([]Finding, 0)
	for _, analysis := range analyses {
		decision := analysis.decision
		if !decision.Ambiguous {
			continue
		}
		detail := fmt.Sprintf("hop %s framing ambiguous: %s", decision.HopID, strings.Join(analysis.reasons, "; "))
		candidates = append(candidates, Finding{
			Code:        codeAmbiguousFraming,
			Fingerprint: fingerprintFor(request.Method, request.Target, decision.HopID, codeAmbiguousFraming),
			Detail:      detail,
			HopID:       decision.HopID,
			Severity:    severityAmbiguous,
		})
	}

	anyDivergent := false
	for i := 0; i+1 < len(analyses); i++ {
		previous := analyses[i].decision
		current := analyses[i+1].decision
		// An ambiguous hop has no reliable frame/length to compare, so the
		// pair only yields a divergence when both sides adjudicated cleanly.
		if previous.Ambiguous || current.Ambiguous {
			continue
		}
		if previous.FramedBy == current.FramedBy && previous.Length == current.Length {
			continue
		}
		anyDivergent = true
		detail := fmt.Sprintf(
			"adjacent hops %s -> %s boundary mismatch: %s(length=%d) vs %s(length=%d)",
			previous.HopID, current.HopID,
			frameLabel(previous.FramedBy), previous.Length,
			frameLabel(current.FramedBy), current.Length,
		)
		candidates = append(candidates, Finding{
			Code:        codeFramingDivergence,
			Fingerprint: fingerprintFor(request.Method, request.Target, current.HopID, codeFramingDivergence),
			Detail:      detail,
			HopID:       current.HopID,
			Severity:    severityDivergent,
		})
	}

	status := statusClean
	switch {
	case anyAmbiguous:
		// Blocking takes precedence over suspicion.
		status = statusBlocked
	case anyDivergent:
		status = statusSuspect
	}

	verdict := Verdict{
		AuditID:    auditID,
		RequestID:  request.ID,
		Status:     status,
		Decisions:  decisions,
		FindingIDs: make([]string, 0),
	}

	// Evidence budget: once the ledger is full, later evaluations keep their
	// verdict but append no new evidence; existing records are untouched.
	for _, candidate := range candidates {
		if len(a.findings) >= a.limits.MaxFindings {
			break
		}
		finding := candidate
		finding.ID = fmt.Sprintf("%s%d", findingIDPrefix, a.nextFindingSeq)
		a.nextFindingSeq++
		a.findings = append(a.findings, finding)
		verdict.FindingIDs = append(verdict.FindingIDs, finding.ID)
	}

	a.verdicts = append(a.verdicts, verdict)
	a.verdictIndex[auditID] = len(a.verdicts) - 1
	a.verdictByRequest[request.ID] = auditID

	return cloneVerdict(verdict), nil
}

// Evaluate produces, or returns the stored verdict for, one audit identifier.
// Repeated evaluation is idempotent and never duplicates evidence.
func (a *SmuggleBoundaryArbiter) Evaluate(auditID string) (Verdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if index, ok := a.verdictIndex[auditID]; ok {
		return cloneVerdict(a.verdicts[index]), nil
	}
	return a.evaluateLocked(auditID)
}

// VerdictFor returns the verdict stored for a request identifier.
func (a *SmuggleBoundaryArbiter) VerdictFor(requestID string) (Verdict, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	auditID, ok := a.verdictByRequest[requestID]
	if !ok {
		return Verdict{}, false
	}
	return cloneVerdict(a.verdicts[a.verdictIndex[auditID]]), true
}

// Findings returns the evidence visible at the supplied logical tick.
// Suppressed fingerprints are hidden while now is before their expiry tick;
// at and after Until the evidence becomes visible again.
func (a *SmuggleBoundaryArbiter) Findings(now int64) []Finding {
	a.mu.Lock()
	defer a.mu.Unlock()

	visible := make([]Finding, 0, len(a.findings))
	for _, finding := range a.findings {
		if suppression, ok := a.suppressions[finding.Fingerprint]; ok && now < suppression.Until {
			continue
		}
		visible = append(visible, finding)
	}
	return visible
}

// Suppress hides one fingerprint until the supplied absolute logical tick.
// Suppression changes the visible set only; stored verdicts are unaffected.
func (a *SmuggleBoundaryArbiter) Suppress(fingerprint string, until int64, reason string) error {
	if strings.TrimSpace(fingerprint) == "" {
		return fmt.Errorf("%w: suppression fingerprint must not be empty", ErrInvalid)
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	a.suppressions[fingerprint] = Suppression{
		Fingerprint: fingerprint,
		Until:       until,
		Reason:      reason,
	}
	return nil
}

// Stats returns the current counters.
func (a *SmuggleBoundaryArbiter) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := Stats{
		Hops:     len(a.hops),
		Requests: len(a.requests),
		Findings: len(a.findings),
	}
	for _, verdict := range a.verdicts {
		switch verdict.Status {
		case statusClean:
			stats.Clean++
		case statusSuspect:
			stats.Suspect++
		case statusBlocked:
			stats.Blocked++
		}
	}
	return stats
}

// Snapshot captures the complete restorable state with independent copies.
func (a *SmuggleBoundaryArbiter) Snapshot() (State, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	suppressions := make([]Suppression, 0, len(a.suppressions))
	for _, suppression := range a.suppressions {
		suppressions = append(suppressions, suppression)
	}
	sort.Slice(suppressions, func(i, j int) bool {
		return suppressions[i].Fingerprint < suppressions[j].Fingerprint
	})

	return State{
		Limits:       a.limits,
		Hops:         cloneHopPolicies(a.hops),
		Requests:     cloneRequests(a.requests),
		Verdicts:     cloneVerdicts(a.verdicts),
		Findings:     cloneFindings(a.findings),
		Suppressions: suppressions,
		NextAudit:    a.nextAudit,
	}, nil
}

// Restore replaces the complete arbiter state with the supplied snapshot.
// The audit counter is restored so consumed audit numbers are never revived.
func (a *SmuggleBoundaryArbiter) Restore(state State) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	hops := cloneHopPolicies(state.Hops)
	sort.SliceStable(hops, func(i, j int) bool {
		return hops[i].Order < hops[j].Order
	})
	hopByID := make(map[string]HopPolicy, len(hops))
	for _, hop := range hops {
		hopByID[hop.ID] = hop
	}

	requests := cloneRequests(state.Requests)
	requestIndex := make(map[string]int, len(requests))
	auditOfRequest := make(map[string]string, len(requests))
	requestOfAudit := make(map[string]string, len(requests))
	for index, request := range requests {
		requestIndex[request.ID] = index
		auditID := auditIDForSeq(index + 1)
		auditOfRequest[request.ID] = auditID
		requestOfAudit[auditID] = request.ID
	}

	verdicts := cloneVerdicts(state.Verdicts)
	verdictIndex := make(map[string]int, len(verdicts))
	verdictByRequest := make(map[string]string, len(verdicts))
	for index, verdict := range verdicts {
		verdictIndex[verdict.AuditID] = index
		verdictByRequest[verdict.RequestID] = verdict.AuditID
		auditOfRequest[verdict.RequestID] = verdict.AuditID
		requestOfAudit[verdict.AuditID] = verdict.RequestID
	}

	findings := cloneFindings(state.Findings)
	suppressions := make(map[string]Suppression, len(state.Suppressions))
	for _, suppression := range state.Suppressions {
		suppressions[suppression.Fingerprint] = suppression
	}

	nextFindingSeq := 1
	for _, finding := range findings {
		if sequence, ok := parseFindingSequence(finding.ID); ok && sequence >= nextFindingSeq {
			nextFindingSeq = sequence + 1
		}
	}

	nextAudit := state.NextAudit
	if nextAudit < 1 {
		nextAudit = 1
	}

	a.limits = state.Limits
	a.hops = hops
	a.hopByID = hopByID
	a.requests = requests
	a.requestIndex = requestIndex
	a.auditOfRequest = auditOfRequest
	a.requestOfAudit = requestOfAudit
	a.verdicts = verdicts
	a.verdictIndex = verdictIndex
	a.verdictByRequest = verdictByRequest
	a.findings = findings
	a.suppressions = suppressions
	a.nextAudit = nextAudit
	a.nextFindingSeq = nextFindingSeq

	return nil
}

// Reset clears the evaluation ledger (requests, verdicts, evidence,
// suppressions and audit numbering) while retaining the hop registry.
func (a *SmuggleBoundaryArbiter) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.requests = nil
	a.requestIndex = make(map[string]int)
	a.auditOfRequest = make(map[string]string)
	a.requestOfAudit = make(map[string]string)
	a.verdicts = nil
	a.verdictIndex = make(map[string]int)
	a.verdictByRequest = make(map[string]string)
	a.findings = nil
	a.suppressions = make(map[string]Suppression)
	a.nextAudit = 1
	a.nextFindingSeq = 1
}
