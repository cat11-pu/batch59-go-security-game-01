package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg SudoConfig
	now time.Time
	mu  sync.Mutex
}

// NewSudoRuleEvaluator builds an empty evaluator with the given configuration.
func NewSudoRuleEvaluator(cfg SudoConfig) *SudoRuleEvaluator {
	return &SudoRuleEvaluator{cfg: cfg}
}

// Config returns the configuration the evaluator was built with.
func (e *SudoRuleEvaluator) Config() SudoConfig {
	return e.cfg
}

// SetNow moves the module clock used for rule time windows.
func (e *SudoRuleEvaluator) SetNow(now time.Time) {
	e.now = now
}

// StageRules validates and stages a complete rule generation.
func (e *SudoRuleEvaluator) StageRules(gen uint64, rules []SudoRule) error {
	return errNotImplemented
}

// Commit activates the staged rule generation.
func (e *SudoRuleEvaluator) Commit(gen uint64) error {
	return errNotImplemented
}

// Abort drops the staged rule generation.
func (e *SudoRuleEvaluator) Abort(gen uint64) error {
	return errNotImplemented
}

// Generation returns the active generation.
func (e *SudoRuleEvaluator) Generation() uint64 {
	return 0
}

// RuleCount returns the number of rules in one generation.
func (e *SudoRuleEvaluator) RuleCount(gen uint64) int {
	return 0
}

// Evaluate returns the final decision for one request and updates counters.
func (e *SudoRuleEvaluator) Evaluate(req SudoRequest) (SudoDecision, error) {
	return SudoDecision{}, errNotImplemented
}

// Explain returns the decision together with every rule's match result
// without changing counters.
func (e *SudoRuleEvaluator) Explain(req SudoRequest) (SudoTrace, error) {
	return SudoTrace{}, errNotImplemented
}

// Stats returns generation size and evaluation counters.
func (e *SudoRuleEvaluator) Stats() SudoStats {
	return SudoStats{}
}

// Snapshot exports the committed generation and counters.
func (e *SudoRuleEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *SudoRuleEvaluator) Restore(data []byte) error {
	return errNotImplemented
}
