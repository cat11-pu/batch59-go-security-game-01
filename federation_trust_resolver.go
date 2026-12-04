package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the federation trust resolver.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidStatement  = errors.New("invalid entity statement")
	ErrStatementExists   = errors.New("entity statement already registered")
	ErrStatementLimit    = errors.New("entity statement limit reached")
	ErrStatementNotFound = errors.New("entity statement not found")
	ErrInvalidTrustMark  = errors.New("invalid trust mark")
	ErrTrustMarkExists   = errors.New("trust mark already registered")
	ErrTrustMarkLimit    = errors.New("trust mark limit reached")
	ErrNoTrustPath       = errors.New("no trust path to anchor")
	ErrPolicyConflict    = errors.New("metadata policy has empty intersection")
	ErrRevoked           = errors.New("entity revoked")
	ErrTickRegression    = errors.New("tick regression")
	ErrBadSnapshot       = errors.New("malformed federation snapshot")
)

const federationSnapshotVersion = 1

// FederationConfig carries the trust anchor and hard limits.
type FederationConfig struct {
	Anchor        string
	MaxDepth      int
	MaxStatements int
	MaxTrustMarks int
}

// EntityStatement is one superior-to-subordinate federation statement.
type EntityStatement struct {
	StatementID string
	Issuer      string
	Subject     string
	KeyID       string
	Policy      map[string]string
	IssuedAt    uint64
	ExpiresAt   uint64
}

// TrustMark is one mark issued by the trust anchor for a subject.
type TrustMark struct {
	MarkID    string
	Subject   string
	Issuer    string
	ExpiresAt uint64
}

// TrustChain is the resolved leaf-to-anchor path and its effective policy.
type TrustChain struct {
	Entity       string
	Anchor       string
	StatementIDs []string
	Policy       map[string]string
	ExpiresAt    uint64
}

// FederationStats is a read-only summary of the resolver state.
type FederationStats struct {
	Statements        int
	TrustMarks        int
	RevokedEntities   int
	RevokedStatements int
}

// FederationTrustResolver owns the entity statement graph and tombstones.
type FederationTrustResolver struct {
	cfg               FederationConfig
	mu                sync.Mutex
	tick              uint64
	statements        map[string]EntityStatement
	subjectIndex      map[string][]string
	marks             map[string]TrustMark
	revokedEntities   map[string]struct{}
	revokedStatements map[string]struct{}
}

type chainCandidate struct {
	ids      []string
	stmts    []EntityStatement
	policy   map[string]string
	expires  uint64
	conflict bool
}

func clonePolicy(policy map[string]string) map[string]string {
	cloned := make(map[string]string, len(policy))
	for key, value := range policy {
		cloned[key] = value
	}
	return cloned
}

func cloneStatement(st EntityStatement) EntityStatement {
	cloned := st
	if st.Policy != nil {
		cloned.Policy = clonePolicy(st.Policy)
	}
	return cloned
}

func validateStatement(st EntityStatement) error {
	if st.StatementID == "" || st.Issuer == "" || st.Subject == "" || st.KeyID == "" {
		return ErrInvalidStatement
	}
	if st.Issuer == st.Subject {
		return ErrInvalidStatement
	}
	if st.IssuedAt >= st.ExpiresAt {
		return ErrInvalidStatement
	}
	for key, raw := range st.Policy {
		if key == "" || raw == "" {
			return ErrInvalidStatement
		}
		for _, segment := range strings.Split(raw, ",") {
			if segment == "" {
				return ErrInvalidStatement
			}
		}
	}
	return nil
}

// intersectPolicies narrows the policies declared along one chain. A key is
// constrained by every statement that declares it, and each step keeps only
// values present so far; the result values are deduplicated and sorted.
func intersectPolicies(stmts []EntityStatement) (map[string]string, bool) {
	intersection := make(map[string]map[string]struct{})
	for _, st := range stmts {
		for key, raw := range st.Policy {
			values := make(map[string]struct{})
			for _, value := range strings.Split(raw, ",") {
				values[value] = struct{}{}
			}
			current, declared := intersection[key]
			if !declared {
				intersection[key] = values
				continue
			}
			narrowed := make(map[string]struct{})
			for value := range values {
				if _, kept := current[value]; kept {
					narrowed[value] = struct{}{}
				}
			}
			intersection[key] = narrowed
		}
	}

	policy := make(map[string]string, len(intersection))
	conflict := false
	for key, values := range intersection {
		if len(values) == 0 {
			conflict = true
			continue
		}
		ordered := make([]string, 0, len(values))
		for value := range values {
			ordered = append(ordered, value)
		}
		sort.Strings(ordered)
		policy[key] = strings.Join(ordered, ",")
	}
	return policy, conflict
}

func chainExpiry(stmts []EntityStatement) uint64 {
	expiry := stmts[0].ExpiresAt
	for _, st := range stmts[1:] {
		if st.ExpiresAt < expiry {
			expiry = st.ExpiresAt
		}
	}
	return expiry
}

// precedes implements the deterministic candidate total order: fewer
// statements first, then the pipe-joined statement identifiers.
func (candidate *chainCandidate) precedes(other *chainCandidate) bool {
	if len(candidate.ids) != len(other.ids) {
		return len(candidate.ids) < len(other.ids)
	}
	return strings.Join(candidate.ids, "|") < strings.Join(other.ids, "|")
}

// NewFederationTrustResolver builds an empty resolver with the given anchor.
func NewFederationTrustResolver(cfg FederationConfig) *FederationTrustResolver {
	return &FederationTrustResolver{
		cfg:               cfg,
		statements:        make(map[string]EntityStatement),
		subjectIndex:      make(map[string][]string),
		marks:             make(map[string]TrustMark),
		revokedEntities:   make(map[string]struct{}),
		revokedStatements: make(map[string]struct{}),
	}
}

// Config returns the limits the resolver was built with.
func (r *FederationTrustResolver) Config() FederationConfig {
	return r.cfg
}

// AdvanceTo moves the logical tick forward.
func (r *FederationTrustResolver) AdvanceTo(tick uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if tick < r.tick {
		return ErrTickRegression
	}
	r.tick = tick
	return nil
}

// Tick returns the current logical tick.
func (r *FederationTrustResolver) Tick() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tick
}

func (r *FederationTrustResolver) statementActive(st EntityStatement) bool {
	return r.tick >= st.IssuedAt && r.tick < st.ExpiresAt
}

func (r *FederationTrustResolver) entityRevoked(entity string) bool {
	_, revoked := r.revokedEntities[entity]
	return revoked
}

func (r *FederationTrustResolver) statementRevoked(statementID string) bool {
	_, revoked := r.revokedStatements[statementID]
	return revoked
}

func (r *FederationTrustResolver) validateMark(mark TrustMark) error {
	if mark.MarkID == "" || mark.Subject == "" || mark.Issuer == "" {
		return ErrInvalidTrustMark
	}
	if mark.Issuer != r.cfg.Anchor {
		return ErrInvalidTrustMark
	}
	if r.tick >= mark.ExpiresAt {
		return ErrInvalidTrustMark
	}
	return nil
}

// PutStatement registers one entity statement.
func (r *FederationTrustResolver) PutStatement(st EntityStatement) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := validateStatement(st); err != nil {
		return err
	}
	if _, exists := r.statements[st.StatementID]; exists {
		return ErrStatementExists
	}
	if len(r.statements) >= r.cfg.MaxStatements {
		return ErrStatementLimit
	}

	stored := cloneStatement(st)
	r.statements[st.StatementID] = stored
	r.subjectIndex[st.Subject] = append(r.subjectIndex[st.Subject], st.StatementID)
	return nil
}

// PutTrustMark registers one trust mark issued by the anchor.
func (r *FederationTrustResolver) PutTrustMark(mark TrustMark) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.validateMark(mark); err != nil {
		return err
	}
	if _, exists := r.marks[mark.MarkID]; exists {
		return ErrTrustMarkExists
	}
	if len(r.marks) >= r.cfg.MaxTrustMarks {
		return ErrTrustMarkLimit
	}

	r.marks[mark.MarkID] = mark
	return nil
}

// Resolve returns the unique valid chain from entity to the trust anchor.
func (r *FederationTrustResolver) Resolve(entity string) (TrustChain, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.entityRevoked(entity) {
		return TrustChain{}, ErrRevoked
	}
	if entity == r.cfg.Anchor {
		return TrustChain{
			Entity:       entity,
			Anchor:       r.cfg.Anchor,
			StatementIDs: []string{},
			Policy:       map[string]string{},
			ExpiresAt:    0,
		}, nil
	}

	var candidates []*chainCandidate
	revokedRoute := false
	policyConflictRoute := false

	visited := map[string]bool{entity: true}

	var walk func(current string, ids []string, stmts []EntityStatement)
	walk = func(current string, ids []string, stmts []EntityStatement) {
		for _, statementID := range r.subjectIndex[current] {
			st := r.statements[statementID]
			if r.statementRevoked(statementID) || !r.statementActive(st) {
				continue
			}

			next := st.Issuer
			if r.entityRevoked(next) {
				revokedRoute = true
				continue
			}
			if visited[next] {
				continue
			}

			nextIDs := make([]string, 0, len(ids)+1)
			nextIDs = append(nextIDs, ids...)
			nextIDs = append(nextIDs, statementID)
			nextStmts := make([]EntityStatement, 0, len(stmts)+1)
			nextStmts = append(nextStmts, stmts...)
			nextStmts = append(nextStmts, st)

			if len(nextIDs) > r.cfg.MaxDepth {
				continue
			}

			if next == r.cfg.Anchor {
				policy, conflict := intersectPolicies(nextStmts)
				candidate := &chainCandidate{
					ids:      nextIDs,
					stmts:    nextStmts,
					policy:   policy,
					expires:  chainExpiry(nextStmts),
					conflict: conflict,
				}
				candidates = append(candidates, candidate)
				if conflict {
					policyConflictRoute = true
				}
				continue
			}

			visited[next] = true
			walk(next, nextIDs, nextStmts)
			delete(visited, next)
		}
	}

	walk(entity, nil, nil)

	var best *chainCandidate
	for _, candidate := range candidates {
		if candidate.conflict {
			continue
		}
		if best == nil || candidate.precedes(best) {
			best = candidate
		}
	}
	if best != nil {
		return TrustChain{
			Entity:       entity,
			Anchor:       r.cfg.Anchor,
			StatementIDs: append([]string{}, best.ids...),
			Policy:       clonePolicy(best.policy),
			ExpiresAt:    best.expires,
		}, nil
	}

	if revokedRoute {
		return TrustChain{}, ErrRevoked
	}
	if policyConflictRoute {
		return TrustChain{}, ErrPolicyConflict
	}
	return TrustChain{}, ErrNoTrustPath
}

// EffectivePolicy returns the intersected policy of the resolved chain.
func (r *FederationTrustResolver) EffectivePolicy(entity string) (map[string]string, error) {
	chain, err := r.Resolve(entity)
	if err != nil {
		return nil, err
	}
	return clonePolicy(chain.Policy), nil
}

// TrustMarks returns the valid anchor-issued marks of one entity.
func (r *FederationTrustResolver) TrustMarks(entity string) ([]TrustMark, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.entityRevoked(entity) {
		return nil, ErrRevoked
	}

	marks := make([]TrustMark, 0)
	for _, mark := range r.marks {
		if mark.Subject != entity || mark.Issuer != r.cfg.Anchor {
			continue
		}
		if r.tick >= mark.ExpiresAt {
			continue
		}
		marks = append(marks, mark)
	}
	sort.Slice(marks, func(i, j int) bool {
		return marks[i].MarkID < marks[j].MarkID
	})
	return marks, nil
}

// RevokeEntity writes an irreversible entity tombstone.
func (r *FederationTrustResolver) RevokeEntity(entity string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.revokedEntities[entity] = struct{}{}
	return nil
}

// RevokeStatement writes an irreversible statement tombstone.
func (r *FederationTrustResolver) RevokeStatement(statementID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.statements[statementID]; !exists {
		return ErrStatementNotFound
	}
	r.revokedStatements[statementID] = struct{}{}
	return nil
}

// LookupStatement returns one statement by identifier.
func (r *FederationTrustResolver) LookupStatement(statementID string) (EntityStatement, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, exists := r.statements[statementID]
	if !exists {
		return EntityStatement{}, false
	}
	return cloneStatement(st), true
}

// Stats returns the current counters of the resolver.
func (r *FederationTrustResolver) Stats() FederationStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return FederationStats{
		Statements:        len(r.statements),
		TrustMarks:        len(r.marks),
		RevokedEntities:   len(r.revokedEntities),
		RevokedStatements: len(r.revokedStatements),
	}
}

type snapshotFile struct {
	Version           int               `json:"version"`
	Tick              uint64            `json:"tick"`
	Statements        []EntityStatement `json:"statements"`
	TrustMarks        []TrustMark       `json:"trust_marks"`
	RevokedEntities   []string          `json:"revoked_entities"`
	RevokedStatements []string          `json:"revoked_statements"`
}

// Snapshot exports the whole resolver state.
func (r *FederationTrustResolver) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotFile{
		Version: federationSnapshotVersion,
		Tick:    r.tick,
	}

	statementIDs := make([]string, 0, len(r.statements))
	for statementID := range r.statements {
		statementIDs = append(statementIDs, statementID)
	}
	sort.Strings(statementIDs)
	snapshot.Statements = make([]EntityStatement, 0, len(statementIDs))
	for _, statementID := range statementIDs {
		snapshot.Statements = append(snapshot.Statements, cloneStatement(r.statements[statementID]))
	}

	markIDs := make([]string, 0, len(r.marks))
	for markID := range r.marks {
		markIDs = append(markIDs, markID)
	}
	sort.Strings(markIDs)
	snapshot.TrustMarks = make([]TrustMark, 0, len(markIDs))
	for _, markID := range markIDs {
		snapshot.TrustMarks = append(snapshot.TrustMarks, r.marks[markID])
	}

	snapshot.RevokedEntities = make([]string, 0, len(r.revokedEntities))
	for entity := range r.revokedEntities {
		snapshot.RevokedEntities = append(snapshot.RevokedEntities, entity)
	}
	sort.Strings(snapshot.RevokedEntities)

	snapshot.RevokedStatements = make([]string, 0, len(r.revokedStatements))
	for statementID := range r.revokedStatements {
		snapshot.RevokedStatements = append(snapshot.RevokedStatements, statementID)
	}
	sort.Strings(snapshot.RevokedStatements)

	return json.MarshalIndent(snapshot, "", "  ")
}

// Restore replaces the whole resolver state from a snapshot.
func (r *FederationTrustResolver) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != federationSnapshotVersion {
		return ErrBadSnapshot
	}

	statements := make(map[string]EntityStatement, len(snapshot.Statements))
	subjectIndex := make(map[string][]string)
	for _, st := range snapshot.Statements {
		if err := validateStatement(st); err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := statements[st.StatementID]; duplicate {
			return ErrBadSnapshot
		}
		statements[st.StatementID] = cloneStatement(st)
		subjectIndex[st.Subject] = append(subjectIndex[st.Subject], st.StatementID)
	}

	marks := make(map[string]TrustMark, len(snapshot.TrustMarks))
	for _, mark := range snapshot.TrustMarks {
		if mark.MarkID == "" || mark.Subject == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := marks[mark.MarkID]; duplicate {
			return ErrBadSnapshot
		}
		marks[mark.MarkID] = mark
	}

	revokedEntities := make(map[string]struct{}, len(snapshot.RevokedEntities))
	for _, entity := range snapshot.RevokedEntities {
		revokedEntities[entity] = struct{}{}
	}
	revokedStatements := make(map[string]struct{}, len(snapshot.RevokedStatements))
	for _, statementID := range snapshot.RevokedStatements {
		revokedStatements[statementID] = struct{}{}
	}

	r.tick = snapshot.Tick
	r.statements = statements
	r.subjectIndex = subjectIndex
	r.marks = marks
	r.revokedEntities = revokedEntities
	r.revokedStatements = revokedStatements
	return nil
}
