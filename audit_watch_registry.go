package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the audit watch registry.
var (
	ErrBadConfig    = errors.New("invalid watch config")
	ErrBadRule      = errors.New("invalid watch rule")
	ErrBadEvent     = errors.New("invalid audit event path")
	ErrRuleExists   = errors.New("watch rule already exists")
	ErrRuleConflict = errors.New("watch rule subtree flag conflicts")
	ErrRuleNotFound = errors.New("watch rule not found")
	ErrRuleBudget   = errors.New("watch rule budget exceeded")
	ErrLocked       = errors.New("watch registry is locked")
	ErrMatchBudget  = errors.New("match budget exceeded")
	ErrBadSnapshot  = errors.New("malformed watch snapshot")
)

// Watch permission bits.
const (
	MaskRead uint32 = 1 << iota
	MaskWrite
	MaskExec
	MaskAttr
	MaskAll = MaskRead | MaskWrite | MaskExec | MaskAttr
)

// WatchConfig carries the rule and match budgets.
type WatchConfig struct {
	MaxRules           int
	MaxMatchesPerEvent int
}

// WatchRule is one file audit watch.
type WatchRule struct {
	Path    string
	Key     string
	Mask    uint32
	Subtree bool
}

// MatchResult is the ordered set of rules that observe one event path.
type MatchResult struct {
	EventPath string
	Rules     []WatchRule
	Count     int
}

// WatchStats reports cumulative counters.
type WatchStats struct {
	Adds            int
	Merges          int
	Removes         int
	Matches         int
	MatchRejections int
}

// AuditWatchRegistry owns file audit watches and their budgets.
type AuditWatchRegistry struct {
	cfg WatchConfig
	mu  sync.Mutex
}

// NewAuditWatchRegistry builds an empty registry with the given budgets.
func NewAuditWatchRegistry(cfg WatchConfig) *AuditWatchRegistry {
	return &AuditWatchRegistry{cfg: cfg}
}

// Config returns the budgets the registry was built with.
func (r *AuditWatchRegistry) Config() WatchConfig {
	return r.cfg
}

// Add stores or merges one watch rule.
func (r *AuditWatchRegistry) Add(rule WatchRule) (WatchRule, bool, error) {
	return WatchRule{}, false, errNotImplemented
}

// Remove drops one watch rule by path and key.
func (r *AuditWatchRegistry) Remove(path, key string) error {
	return errNotImplemented
}

// Lock makes the registry immutable.
func (r *AuditWatchRegistry) Lock() error {
	return errNotImplemented
}

// Locked reports whether the registry is immutable.
func (r *AuditWatchRegistry) Locked() bool {
	return false
}

// Rules returns every rule in deterministic order.
func (r *AuditWatchRegistry) Rules() []WatchRule {
	return nil
}

// RuleCount returns the number of stored rules.
func (r *AuditWatchRegistry) RuleCount() int {
	return 0
}

// Rule returns one rule by path and key.
func (r *AuditWatchRegistry) Rule(path, key string) (WatchRule, bool) {
	return WatchRule{}, false
}

// Match returns the ordered rules that observe one event path.
func (r *AuditWatchRegistry) Match(eventPath string) (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// Stats returns cumulative counters.
func (r *AuditWatchRegistry) Stats() WatchStats {
	return WatchStats{}
}

// Snapshot exports rules, the lock flag and the counters.
func (r *AuditWatchRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (r *AuditWatchRegistry) Restore(data []byte) error {
	return errNotImplemented
}
