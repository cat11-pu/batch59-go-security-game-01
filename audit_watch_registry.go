package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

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
	cfg    WatchConfig
	rules  map[string]WatchRule
	locked bool
	stats  WatchStats
	mu     sync.Mutex
}

// NewAuditWatchRegistry builds an empty registry with the given budgets.
func NewAuditWatchRegistry(cfg WatchConfig) *AuditWatchRegistry {
	return &AuditWatchRegistry{
		cfg:   cfg,
		rules: make(map[string]WatchRule),
	}
}

// Config returns the budgets the registry was built with.
func (r *AuditWatchRegistry) Config() WatchConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Add stores or merges one watch rule.
func (r *AuditWatchRegistry) Add(rule WatchRule) (WatchRule, bool, error) {
	path, key, ok := normalizeRuleTarget(rule.Path, rule.Key)
	if !ok {
		return WatchRule{}, false, ErrBadRule
	}
	if rule.Mask == 0 || rule.Mask&^MaskAll != 0 {
		return WatchRule{}, false, ErrBadRule
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg.MaxRules <= 0 || r.cfg.MaxMatchesPerEvent <= 0 {
		return WatchRule{}, false, ErrBadConfig
	}
	if r.locked {
		return WatchRule{}, false, ErrLocked
	}

	id := ruleID(path, key)
	existing, found := r.rules[id]
	if found {
		if existing.Subtree != rule.Subtree {
			return WatchRule{}, false, ErrRuleConflict
		}
		existing.Mask |= rule.Mask
		r.rules[id] = existing
		r.stats.Merges++
		return existing, true, nil
	}

	if len(r.rules) >= r.cfg.MaxRules {
		return WatchRule{}, false, ErrRuleBudget
	}

	stored := WatchRule{
		Path:    path,
		Key:     key,
		Mask:    rule.Mask,
		Subtree: rule.Subtree,
	}
	r.rules[id] = stored
	r.stats.Adds++
	return stored, false, nil
}

// Remove drops one watch rule by path and key.
func (r *AuditWatchRegistry) Remove(path, key string) error {
	normPath, normKey, ok := normalizeRuleTarget(path, key)
	if !ok {
		return ErrBadRule
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg.MaxRules <= 0 || r.cfg.MaxMatchesPerEvent <= 0 {
		return ErrBadConfig
	}
	if r.locked {
		return ErrLocked
	}

	id := ruleID(normPath, normKey)
	if _, found := r.rules[id]; !found {
		return ErrRuleNotFound
	}
	delete(r.rules, id)
	r.stats.Removes++
	return nil
}

// Lock makes the registry immutable.
func (r *AuditWatchRegistry) Lock() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.locked {
		return ErrLocked
	}
	r.locked = true
	return nil
}

// Locked reports whether the registry is immutable.
func (r *AuditWatchRegistry) Locked() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.locked
}

// Rules returns every rule in deterministic order.
func (r *AuditWatchRegistry) Rules() []WatchRule {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sortedRulesLocked()
}

// RuleCount returns the number of stored rules.
func (r *AuditWatchRegistry) RuleCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rules)
}

// Rule returns one rule by path and key.
func (r *AuditWatchRegistry) Rule(path, key string) (WatchRule, bool) {
	normPath, normKey, ok := normalizeRuleTarget(path, key)
	if !ok {
		return WatchRule{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rule, found := r.rules[ruleID(normPath, normKey)]
	return rule, found
}

// Match returns the ordered rules that observe one event path.
func (r *AuditWatchRegistry) Match(eventPath string) (MatchResult, error) {
	normPath, err := normalizeEventPath(eventPath)
	if err != nil {
		return MatchResult{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg.MaxRules <= 0 || r.cfg.MaxMatchesPerEvent <= 0 {
		return MatchResult{}, ErrBadConfig
	}

	ordered := r.sortedRulesLocked()
	hits := make([]WatchRule, 0)
	for _, rule := range ordered {
		if ruleHit(rule, normPath) {
			hits = append(hits, rule)
		}
	}

	if len(hits) > r.cfg.MaxMatchesPerEvent {
		r.stats.MatchRejections++
		return MatchResult{}, ErrMatchBudget
	}

	r.stats.Matches++
	return MatchResult{
		EventPath: normPath,
		Rules:     hits,
		Count:     len(hits),
	}, nil
}

// Stats returns cumulative counters.
func (r *AuditWatchRegistry) Stats() WatchStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// snapshotPayload is the serialized form of a registry.
type snapshotPayload struct {
	Config WatchConfig `json:"config"`
	Locked bool        `json:"locked"`
	Rules  []WatchRule `json:"rules"`
	Stats  WatchStats  `json:"stats"`
}

// Snapshot exports rules, the lock flag, the config and the counters.
func (r *AuditWatchRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	payload := snapshotPayload{
		Config: r.cfg,
		Locked: r.locked,
		Rules:  r.sortedRulesLocked(),
		Stats:  r.stats,
	}
	r.mu.Unlock()

	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole registry from a snapshot.
func (r *AuditWatchRegistry) Restore(data []byte) error {
	var payload snapshotPayload
	if len(data) == 0 || !json.Valid(data) {
		return ErrBadSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if decoder.More() {
		return ErrBadSnapshot
	}

	if payload.Config.MaxRules <= 0 || payload.Config.MaxMatchesPerEvent <= 0 {
		return ErrBadSnapshot
	}

	restored := make(map[string]WatchRule, len(payload.Rules))
	for _, rule := range payload.Rules {
		path, key, ok := normalizeRuleTarget(rule.Path, rule.Key)
		if !ok {
			return ErrBadSnapshot
		}
		if rule.Mask == 0 || rule.Mask&^MaskAll != 0 {
			return ErrBadSnapshot
		}
		id := ruleID(path, key)
		if _, dup := restored[id]; dup {
			return ErrBadSnapshot
		}
		restored[id] = WatchRule{
			Path:    path,
			Key:     key,
			Mask:    rule.Mask,
			Subtree: rule.Subtree,
		}
	}
	if len(restored) > payload.Config.MaxRules {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	r.cfg = payload.Config
	r.rules = restored
	r.locked = payload.Locked
	r.stats = payload.Stats
	r.mu.Unlock()
	return nil
}

// sortedRulesLocked returns a copy of every rule ordered by path then key.
// The caller must hold r.mu.
func (r *AuditWatchRegistry) sortedRulesLocked() []WatchRule {
	rules := make([]WatchRule, 0, len(r.rules))
	for _, rule := range r.rules {
		rules = append(rules, rule)
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Path != rules[j].Path {
			return rules[i].Path < rules[j].Path
		}
		return rules[i].Key < rules[j].Key
	})
	return rules
}

// ruleID builds the unique storage identity of a normalized path/key pair.
func ruleID(path, key string) string {
	return path + "\x00" + key
}

// normalizeRuleTarget trims, normalizes and validates a rule path and key.
func normalizeRuleTarget(path, key string) (string, string, bool) {
	normPath := filepath.Clean(strings.TrimSpace(path))
	if !filepath.IsAbs(normPath) {
		return "", "", false
	}
	normKey := strings.TrimSpace(key)
	if normKey == "" {
		return "", "", false
	}
	return normPath, normKey, true
}

// normalizeEventPath trims, normalizes and validates an audit event path.
func normalizeEventPath(path string) (string, error) {
	normPath := filepath.Clean(strings.TrimSpace(path))
	if !filepath.IsAbs(normPath) {
		return "", ErrBadEvent
	}
	return normPath, nil
}

// ruleHit reports whether a rule observes an event, honoring separator
// boundaries so sibling directories never match each other.
func ruleHit(rule WatchRule, eventPath string) bool {
	if rule.Subtree {
		if rule.Path == "/" {
			return true
		}
		if eventPath == rule.Path {
			return true
		}
		return strings.HasPrefix(eventPath, rule.Path+string(filepath.Separator))
	}
	return eventPath == rule.Path
}
