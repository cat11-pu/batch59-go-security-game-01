package task

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"
	"time"
)

// Errors reported while staging rules and evaluating one privilege request.
var (
	ErrInvalidRequest     = errors.New("invalid evaluation request")
	ErrDuplicateRule      = errors.New("duplicate rule identifier")
	ErrRuleBudget         = errors.New("rule budget exhausted")
	ErrBadRule            = errors.New("malformed rule")
	ErrGenerationMismatch = errors.New("staging generation does not follow the active generation")
	ErrStagingBusy        = errors.New("a staging generation is already open")
	ErrNoStaging          = errors.New("no staging generation to commit or abort")
	ErrBadSnapshot        = errors.New("malformed rule snapshot")
)

// SudoConfig carries the rule budget and the default run-as identity.
type SudoConfig struct {
	MaxRules     int
	DefaultRunAs string
	Hostname     string
}

// SudoRule is one ordered privilege rule.
type SudoRule struct {
	RuleID    string
	Principal string
	Host      string
	RunAs     string
	Command   string
	Args      []string
	Password  bool
	Deny      bool
	Digest    string
	NotBefore time.Time
	NotAfter  time.Time
}

// SudoRequest is one privilege request to evaluate.
type SudoRequest struct {
	User    string
	Groups  []string
	Host    string
	RunAs   string
	Command string
	Args    []string
	Digest  string
}

// SudoDecision is the final decision after the last matching rule.
type SudoDecision struct {
	Allowed          bool
	Matched          bool
	Deny             bool
	RequiresPassword bool
	RunAs            string
	RuleID           string
	Index            int
}

// RuleMatch is one rule's evaluation trace.
type RuleMatch struct {
	RuleID  string
	Index   int
	Matched bool
	Reason  string
}

// SudoTrace carries the decision and every rule's match result in order.
type SudoTrace struct {
	Decision SudoDecision
	Matches  []RuleMatch
}

// SudoStats reports generation size and evaluation counters.
type SudoStats struct {
	Generation  uint64
	Rules       int
	Evaluations int
	Allowed     int
	Denied      int
	NoMatch     int
}

// SudoRuleEvaluator owns the committed rule generation and one staging
// generation.
type SudoRuleEvaluator struct {
	cfg          SudoConfig
	now          time.Time
	mu           sync.Mutex
	committedGen uint64
	rules        []SudoRule
	stagingGen   uint64
	staging      []SudoRule
	hasStaging   bool
	evaluations  int
	allowed      int
	denied       int
	noMatch      int
}

// snapshotPayload is the on-disk shape of Snapshot.
type snapshotPayload struct {
	Version     uint64     `json:"version"`
	Generation  uint64     `json:"generation"`
	Rules       []SudoRule `json:"rules"`
	Evaluations int        `json:"evaluations"`
	Allowed     int        `json:"allowed"`
	Denied      int        `json:"denied"`
	NoMatch     int        `json:"no_match"`
}

const snapshotVersion = 1

// NewSudoRuleEvaluator builds an empty evaluator with the given configuration.
func NewSudoRuleEvaluator(cfg SudoConfig) *SudoRuleEvaluator {
	return &SudoRuleEvaluator{cfg: cfg, rules: []SudoRule{}}
}

// Config returns the configuration the evaluator was built with.
func (e *SudoRuleEvaluator) Config() SudoConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// SetNow moves the module clock used for rule time windows.
func (e *SudoRuleEvaluator) SetNow(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

// StageRules validates and stages a complete rule generation.
func (e *SudoRuleEvaluator) StageRules(gen uint64, rules []SudoRule) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.hasStaging {
		return ErrStagingBusy
	}
	if gen != e.committedGen+1 {
		return ErrGenerationMismatch
	}
	if len(rules) > e.cfg.MaxRules {
		return ErrRuleBudget
	}

	seen := make(map[string]struct{}, len(rules))
	staged := make([]SudoRule, len(rules))
	for i, rule := range rules {
		if err := validateRule(rule); err != nil {
			return err
		}
		if _, ok := seen[rule.RuleID]; ok {
			return ErrDuplicateRule
		}
		seen[rule.RuleID] = struct{}{}
		copied := rule
		if rule.Args != nil {
			copied.Args = append([]string(nil), rule.Args...)
		}
		staged[i] = copied
	}

	e.stagingGen = gen
	e.staging = staged
	e.hasStaging = true
	return nil
}

// Commit activates the staged rule generation.
func (e *SudoRuleEvaluator) Commit(gen uint64) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.hasStaging {
		return ErrNoStaging
	}
	if gen != e.stagingGen {
		return ErrGenerationMismatch
	}
	e.committedGen = e.stagingGen
	e.rules = e.staging
	e.staging = nil
	e.stagingGen = 0
	e.hasStaging = false
	return nil
}

// Abort drops the staged rule generation.
func (e *SudoRuleEvaluator) Abort(gen uint64) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.hasStaging {
		return ErrNoStaging
	}
	if gen != e.stagingGen {
		return ErrGenerationMismatch
	}
	e.staging = nil
	e.stagingGen = 0
	e.hasStaging = false
	return nil
}

// Generation returns the active generation.
func (e *SudoRuleEvaluator) Generation() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.committedGen
}

// RuleCount returns the number of rules in one committed generation.
func (e *SudoRuleEvaluator) RuleCount(gen uint64) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if gen != e.committedGen {
		return 0
	}
	return len(e.rules)
}

// Evaluate returns the final decision for one request and updates counters.
func (e *SudoRuleEvaluator) Evaluate(req SudoRequest) (SudoDecision, error) {
	if !isCanonicalAbsolutePath(req.Command) {
		return SudoDecision{}, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	rules := append([]SudoRule(nil), e.rules...)
	decision := evaluateRules(rules, req, e.now, e.cfg.DefaultRunAs)

	e.evaluations++
	if !decision.Matched {
		e.noMatch++
	} else if decision.Deny {
		e.denied++
	} else {
		e.allowed++
	}
	return decision, nil
}

// Explain returns the decision together with every rule's match result
// without changing counters.
func (e *SudoRuleEvaluator) Explain(req SudoRequest) (SudoTrace, error) {
	if !isCanonicalAbsolutePath(req.Command) {
		return SudoTrace{}, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	rules := append([]SudoRule(nil), e.rules...)
	decision, matches := evaluateWithTrace(rules, req, e.now, e.cfg.DefaultRunAs)
	return SudoTrace{Decision: decision, Matches: matches}, nil
}

// Stats returns generation size and evaluation counters.
func (e *SudoRuleEvaluator) Stats() SudoStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return SudoStats{
		Generation:  e.committedGen,
		Rules:       len(e.rules),
		Evaluations: e.evaluations,
		Allowed:     e.allowed,
		Denied:      e.denied,
		NoMatch:     e.noMatch,
	}
}

// Snapshot exports the committed generation and counters.
func (e *SudoRuleEvaluator) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	rules := make([]SudoRule, len(e.rules))
	copy(rules, e.rules)
	payload := snapshotPayload{
		Version:     snapshotVersion,
		Generation:  e.committedGen,
		Rules:       rules,
		Evaluations: e.evaluations,
		Allowed:     e.allowed,
		Denied:      e.denied,
		NoMatch:     e.noMatch,
	}
	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *SudoRuleEvaluator) Restore(data []byte) error {
	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if decoder.More() {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	rules := make([]SudoRule, len(payload.Rules))
	copy(rules, payload.Rules)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.committedGen = payload.Generation
	e.rules = rules
	e.evaluations = payload.Evaluations
	e.allowed = payload.Allowed
	e.denied = payload.Denied
	e.noMatch = payload.NoMatch
	e.staging = nil
	e.stagingGen = 0
	e.hasStaging = false
	return nil
}

// validateRule rejects any rule that cannot be evaluated safely.
func validateRule(rule SudoRule) error {
	if rule.RuleID == "" {
		return ErrBadRule
	}
	if !isCanonicalAbsolutePath(rule.Command) {
		return ErrBadRule
	}
	if rule.Principal == "" {
		return ErrBadRule
	}
	if strings.HasPrefix(rule.Principal, "%") && rule.Principal == "%" {
		return ErrBadRule
	}
	if rule.Host != "*" && rule.Host == "" {
		return ErrBadRule
	}
	if rule.Digest != "" && !isValidDigest(rule.Digest) {
		return ErrBadRule
	}
	return nil
}

// isCanonicalAbsolutePath requires an absolute path without relative
// segments, duplicate separators, a trailing slash or wildcard characters.
func isCanonicalAbsolutePath(command string) bool {
	if command == "" || !path.IsAbs(command) {
		return false
	}
	if path.Clean(command) != command {
		return false
	}
	if strings.ContainsAny(command, "*?[") {
		return false
	}
	return true
}

// isValidDigest accepts the "sha256:" prefix followed by 64 lowercase or
// uppercase hexadecimal characters.
func isValidDigest(digest string) bool {
	const prefix = "sha256:"
	if !strings.HasPrefix(digest, prefix) {
		return false
	}
	hexPart := digest[len(prefix):]
	if len(hexPart) != 64 {
		return false
	}
	_, err := hex.DecodeString(hexPart)
	return err == nil
}

// evaluateRules returns the decision implied by the last matching rule.
func evaluateRules(rules []SudoRule, req SudoRequest, now time.Time, defaultRunAs string) SudoDecision {
	decision, _ := evaluateWithTrace(rules, req, now, defaultRunAs)
	return decision
}

// evaluateWithTrace walks every rule in committed order and records why each
// one matched or did not match.
func evaluateWithTrace(rules []SudoRule, req SudoRequest, now time.Time, defaultRunAs string) (SudoDecision, []RuleMatch) {
	matches := make([]RuleMatch, 0, len(rules))
	var last *SudoRule
	lastIndex := -1

	for i := range rules {
		rule := &rules[i]
		reason := matchReason(rule, req, now)
		matched := reason == ""
		matches = append(matches, RuleMatch{
			RuleID:  rule.RuleID,
			Index:   i,
			Matched: matched,
			Reason:  reason,
		})
		if matched {
			last = rule
			lastIndex = i
		}
	}

	if last == nil {
		return SudoDecision{Matched: false, Index: -1}, matches
	}

	runAs := last.RunAs
	if runAs == "" {
		runAs = defaultRunAs
	}
	decision := SudoDecision{
		Matched:          true,
		Deny:             last.Deny,
		Allowed:          !last.Deny,
		RequiresPassword: last.Password,
		RunAs:            runAs,
		RuleID:           last.RuleID,
		Index:            lastIndex,
	}
	return decision, matches
}

// matchReason returns "" when the rule matches and a short reason otherwise.
func matchReason(rule *SudoRule, req SudoRequest, now time.Time) string {
	if !principalMatches(rule.Principal, req) {
		return "principal mismatch"
	}
	if rule.Host != "*" && rule.Host != req.Host {
		return "host mismatch"
	}
	if rule.Command != req.Command {
		return "command mismatch"
	}
	if !argsMatch(rule.Args, req.Args) {
		return "args mismatch"
	}
	if rule.Digest != "" && rule.Digest != req.Digest {
		return "digest mismatch"
	}
	if !rule.NotBefore.IsZero() && now.Before(rule.NotBefore) {
		return "before time window"
	}
	if !rule.NotAfter.IsZero() && !now.Before(rule.NotAfter) {
		return "after time window"
	}
	return ""
}

// principalMatches handles plain users and percent-prefixed groups with
// byte-exact, case-sensitive comparison.
func principalMatches(principal string, req SudoRequest) bool {
	if strings.HasPrefix(principal, "%") {
		group := principal[1:]
		for _, member := range req.Groups {
			if member == group {
				return true
			}
		}
		return false
	}
	return principal == req.User
}

// argsMatch compares arguments positionally; "*" stands in for exactly one
// argument and never spans an argument boundary. Matching is byte-exact and
// case-sensitive, so a wildcard does not cover an upper-case spelling of a
// lower-case argument.
func argsMatch(pattern, actual []string) bool {
	if len(pattern) == 0 {
		return true
	}
	if len(pattern) != len(actual) {
		return false
	}
	for i, expected := range pattern {
		if !argumentMatches(expected, actual[i]) {
			return false
		}
	}
	return true
}

// argumentMatches compares one pattern position with one request argument.
// A bare "*" accepts exactly one non-empty argument whose bytes are all
// lower-case; every other pattern token must equal the argument byte-for-byte.
func argumentMatches(pattern, actual string) bool {
	if pattern != "*" {
		return pattern == actual
	}
	if actual == "" {
		return false
	}
	for i := 0; i < len(actual); i++ {
		if actual[i] < 'a' || actual[i] > 'z' {
			return false
		}
	}
	return true
}
