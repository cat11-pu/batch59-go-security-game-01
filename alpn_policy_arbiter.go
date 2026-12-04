package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the ALPN policy arbiter.
var (
	ErrInvalidConfig     = errors.New("invalid alpn config")
	ErrInvalidPolicy     = errors.New("invalid alpn policy")
	ErrPolicyLimit       = errors.New("alpn policy limit reached")
	ErrNoPolicy          = errors.New("no alpn policy")
	ErrHandshakeNotFound = errors.New("handshake not found")
	ErrHandshakeLimit    = errors.New("handshake limit reached")
	ErrOfferLimit        = errors.New("protocol offer limit reached")
	ErrBadSnapshot       = errors.New("malformed alpn snapshot")
)

// Negotiation reason codes returned in AlpnDecision.Reason.
const (
	alpnReasonSelected        = "selected"
	alpnReasonRequiredMissing = "required-missing"
	alpnReasonFallback        = "fallback"
	alpnReasonNoOverlap       = "no-overlap"
)

// AlpnConfig carries policy, protocol, offer and handshake limits.
type AlpnConfig struct {
	MaxPolicies   int
	MaxProtocols  int
	MaxOffers     int
	MaxHandshakes int
}

func (c AlpnConfig) valid() bool {
	return c.MaxPolicies > 0 && c.MaxProtocols > 0 && c.MaxOffers > 0 && c.MaxHandshakes > 0
}

// AlpnPolicy is one policy declaration for an SNI or the wildcard fallback.
type AlpnPolicy struct {
	SNI           string
	Protocols     []string
	Required      string
	Fallback      string
	AllowFallback bool
}

// AlpnPolicyState is the public view of one installed policy.
type AlpnPolicyState struct {
	SNI           string
	Generation    uint64
	Protocols     []string
	Required      string
	Fallback      string
	AllowFallback bool
}

// AlpnDecision is the outcome of one protocol negotiation.
type AlpnDecision struct {
	Allowed    bool
	Selected   string
	Generation uint64
	Reason     string
}

// AlpnStats counts policy installs and handshake decisions.
type AlpnStats struct {
	Policies   int
	Installed  int
	Handshakes int
	Negotiated int
	Denied     int
	Ended      int
}

type alpnPolicyRecord struct {
	state AlpnPolicyState
}

type alpnHandshake struct {
	id     string
	sni    string
	policy AlpnPolicyState
}

// AlpnPolicyArbiter owns ALPN policies and in-flight handshake pins.
type AlpnPolicyArbiter struct {
	cfg        AlpnConfig
	policies   map[string]*alpnPolicyRecord
	handshakes map[string]*alpnHandshake
	nextID     uint64
	installed  int
	begun      int
	negotiated int
	denied     int
	ended      int
	mu         sync.Mutex
}

// normalizeSNI lowercases the SNI and strips trailing dots so that
// "API.Example.COM." and "api.example.com" share one policy key.
func normalizeSNI(sni string) string {
	return strings.TrimRight(strings.ToLower(sni), ".")
}

func cloneProtocolList(protocols []string) []string {
	if len(protocols) == 0 {
		return nil
	}
	cloned := make([]string, len(protocols))
	copy(cloned, protocols)
	return cloned
}

func clonePolicyState(state AlpnPolicyState) AlpnPolicyState {
	state.Protocols = cloneProtocolList(state.Protocols)
	return state
}

func protocolSet(protocols []string) map[string]struct{} {
	set := make(map[string]struct{}, len(protocols))
	for _, protocol := range protocols {
		set[protocol] = struct{}{}
	}
	return set
}

// validatePolicy normalizes and validates a policy declaration against the
// arbiter limits. It returns the normalized SNI and an independent copy of
// the protocol list so later caller mutations cannot reach the arbiter.
func validatePolicy(cfg AlpnConfig, policy AlpnPolicy) (string, []string, error) {
	sni := normalizeSNI(policy.SNI)
	if sni == "" {
		return "", nil, fmt.Errorf("%w: empty SNI", ErrInvalidPolicy)
	}
	if len(policy.Protocols) == 0 {
		return "", nil, fmt.Errorf("%w: protocol list is empty", ErrInvalidPolicy)
	}
	if len(policy.Protocols) > cfg.MaxProtocols {
		return "", nil, fmt.Errorf("%w: %d protocols exceed MaxProtocols %d", ErrInvalidPolicy, len(policy.Protocols), cfg.MaxProtocols)
	}

	protocols := make([]string, len(policy.Protocols))
	known := make(map[string]struct{}, len(policy.Protocols))
	for index, protocol := range policy.Protocols {
		if protocol == "" {
			return "", nil, fmt.Errorf("%w: empty protocol identifier at index %d", ErrInvalidPolicy, index)
		}
		if _, duplicate := known[protocol]; duplicate {
			return "", nil, fmt.Errorf("%w: duplicate protocol identifier %q", ErrInvalidPolicy, protocol)
		}
		known[protocol] = struct{}{}
		protocols[index] = protocol
	}

	if policy.Required != "" {
		if _, ok := known[policy.Required]; !ok {
			return "", nil, fmt.Errorf("%w: required protocol %q is not in the protocol list", ErrInvalidPolicy, policy.Required)
		}
	}
	if policy.Fallback != "" {
		if _, ok := known[policy.Fallback]; !ok {
			return "", nil, fmt.Errorf("%w: fallback protocol %q is not in the protocol list", ErrInvalidPolicy, policy.Fallback)
		}
	}
	if policy.AllowFallback && policy.Fallback == "" {
		return "", nil, fmt.Errorf("%w: AllowFallback requires a non-empty Fallback", ErrInvalidPolicy)
	}

	return sni, protocols, nil
}

// NewAlpnPolicyArbiter validates the config and builds an empty arbiter.
func NewAlpnPolicyArbiter(cfg AlpnConfig) (*AlpnPolicyArbiter, error) {
	if !cfg.valid() {
		return nil, fmt.Errorf("%w: MaxPolicies, MaxProtocols, MaxOffers and MaxHandshakes must all be positive", ErrInvalidConfig)
	}
	return &AlpnPolicyArbiter{
		cfg:        cfg,
		policies:   make(map[string]*alpnPolicyRecord),
		handshakes: make(map[string]*alpnHandshake),
	}, nil
}

// Config returns the limits the arbiter was created with.
func (a *AlpnPolicyArbiter) Config() AlpnConfig {
	return a.cfg
}

// InstallPolicy validates and stores one policy, bumping its generation.
// Re-installing an existing normalized SNI replaces the policy and advances
// its generation by exactly one, serialized by the arbiter mutex.
func (a *AlpnPolicyArbiter) InstallPolicy(policy AlpnPolicy) (AlpnPolicyState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	sni, protocols, err := validatePolicy(a.cfg, policy)
	if err != nil {
		return AlpnPolicyState{}, err
	}

	record, replacing := a.policies[sni]
	if !replacing && len(a.policies) >= a.cfg.MaxPolicies {
		return AlpnPolicyState{}, fmt.Errorf("%w: SNI %q", ErrPolicyLimit, sni)
	}

	generation := uint64(1)
	if replacing {
		generation = record.state.Generation + 1
	}

	state := AlpnPolicyState{
		SNI:           sni,
		Generation:    generation,
		Protocols:     protocols,
		Required:      policy.Required,
		Fallback:      policy.Fallback,
		AllowFallback: policy.AllowFallback,
	}
	a.policies[sni] = &alpnPolicyRecord{state: state}
	a.installed++

	return clonePolicyState(state), nil
}

// RemovePolicy deletes one policy by its normalized SNI.
func (a *AlpnPolicyArbiter) RemovePolicy(sni string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	key := normalizeSNI(sni)
	if _, ok := a.policies[key]; !ok {
		return false
	}
	delete(a.policies, key)
	return true
}

// LookupPolicy returns the policy of one normalized SNI.
func (a *AlpnPolicyArbiter) LookupPolicy(sni string) (AlpnPolicyState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.policies[normalizeSNI(sni)]
	if !ok {
		return AlpnPolicyState{}, false
	}
	return clonePolicyState(record.state), true
}

// PolicyCount returns the number of installed policies.
func (a *AlpnPolicyArbiter) PolicyCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.policies)
}

// resolvePolicyLocked resolves a handshake SNI to an exact policy first and
// falls back to the wildcard "*" policy. The caller must hold a.mu.
func (a *AlpnPolicyArbiter) resolvePolicyLocked(sni string) (*alpnPolicyRecord, string, bool) {
	key := normalizeSNI(sni)
	if record, ok := a.policies[key]; ok {
		return record, key, true
	}
	if record, ok := a.policies["*"]; ok {
		return record, "*", true
	}
	return nil, key, false
}

// BeginHandshake resolves a policy and pins its full state for the handshake.
// The pinned copy is immune to later replacement or removal of the policy.
func (a *AlpnPolicyArbiter) BeginHandshake(sni string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, _, ok := a.resolvePolicyLocked(sni)
	if !ok {
		return "", fmt.Errorf("%w: SNI %q", ErrNoPolicy, normalizeSNI(sni))
	}
	if len(a.handshakes) >= a.cfg.MaxHandshakes {
		return "", fmt.Errorf("%w: %d active handshakes reach MaxHandshakes %d", ErrHandshakeLimit, len(a.handshakes), a.cfg.MaxHandshakes)
	}

	a.nextID++
	handshakeID := fmt.Sprintf("alpn-hs-%d", a.nextID)
	a.handshakes[handshakeID] = &alpnHandshake{
		id:     handshakeID,
		sni:    normalizeSNI(sni),
		policy: clonePolicyState(record.state),
	}
	a.begun++

	return handshakeID, nil
}

// Negotiate selects a protocol using the policy pinned at handshake start.
// Server preference order (the policy protocol order) is the only ordering
// that matters; the client offer order never influences the choice.
func (a *AlpnPolicyArbiter) Negotiate(handshakeID string, offered []string) (AlpnDecision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	handshake, ok := a.handshakes[handshakeID]
	if !ok {
		return AlpnDecision{}, fmt.Errorf("%w: %q", ErrHandshakeNotFound, handshakeID)
	}
	if len(offered) > a.cfg.MaxOffers {
		return AlpnDecision{}, fmt.Errorf("%w: %d offers exceed MaxOffers %d", ErrOfferLimit, len(offered), a.cfg.MaxOffers)
	}

	policy := handshake.policy
	offeredSet := protocolSet(offered)
	decision := AlpnDecision{Generation: policy.Generation}

	if policy.Required != "" {
		if _, provided := offeredSet[policy.Required]; !provided {
			decision.Reason = alpnReasonRequiredMissing
			a.denied++
			return decision, nil
		}
	}

	// Walk the server preference list in policy order and take the first
	// protocol the client also offers. Comparison is case-sensitive and
	// exact; there is no case folding or alias merging.
	for _, protocol := range policy.Protocols {
		if _, provided := offeredSet[protocol]; !provided {
			continue
		}
		decision.Allowed = true
		decision.Selected = protocol
		decision.Reason = alpnReasonSelected
		// When the winning protocol is the configured fallback role, report
		// the fallback outcome; strict policy order still decides the winner.
		if policy.AllowFallback && policy.Fallback != "" && protocol == policy.Fallback {
			decision.Reason = alpnReasonFallback
		}
		a.negotiated++
		return decision, nil
	}

	// No preferred protocol overlapped the offer: the fallback is usable
	// only when explicitly allowed, configured and offered by the client.
	if policy.AllowFallback && policy.Fallback != "" {
		if _, provided := offeredSet[policy.Fallback]; provided {
			decision.Allowed = true
			decision.Selected = policy.Fallback
			decision.Reason = alpnReasonFallback
			a.negotiated++
			return decision, nil
		}
	}

	decision.Reason = alpnReasonNoOverlap
	a.denied++
	return decision, nil
}

// EndHandshake removes one in-flight handshake and reports whether it existed.
// Ending an unknown or already ended handshake returns false and leaves the
// active count and counters unchanged.
func (a *AlpnPolicyArbiter) EndHandshake(handshakeID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, active := a.handshakes[handshakeID]; !active {
		return false
	}
	delete(a.handshakes, handshakeID)
	a.ended++
	return true
}

// ActiveHandshakes returns the number of handshakes not yet ended.
func (a *AlpnPolicyArbiter) ActiveHandshakes() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.handshakes)
}

// Stats returns the counters of the arbiter.
func (a *AlpnPolicyArbiter) Stats() AlpnStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	return AlpnStats{
		Policies:   len(a.policies),
		Installed:  a.installed,
		Handshakes: a.begun,
		Negotiated: a.negotiated,
		Denied:     a.denied,
		Ended:      a.ended,
	}
}

const alpnSnapshotVersion = 1

type alpnSnapshotPolicy struct {
	SNI           string   `json:"sni"`
	Generation    uint64   `json:"generation"`
	Protocols     []string `json:"protocols"`
	Required      string   `json:"required"`
	Fallback      string   `json:"fallback"`
	AllowFallback bool     `json:"allow_fallback"`
}

type alpnSnapshotHandshake struct {
	ID     string             `json:"id"`
	SNI    string             `json:"sni"`
	Policy alpnSnapshotPolicy `json:"policy"`
}

type alpnSnapshotCounters struct {
	Installed  int `json:"installed"`
	Begun      int `json:"begun"`
	Negotiated int `json:"negotiated"`
	Denied     int `json:"denied"`
	Ended      int `json:"ended"`
}

type alpnSnapshot struct {
	Version    int                     `json:"version"`
	NextID     uint64                  `json:"next_id"`
	Counters   alpnSnapshotCounters    `json:"counters"`
	Policies   []alpnSnapshotPolicy    `json:"policies"`
	Handshakes []alpnSnapshotHandshake `json:"handshakes"`
}

func snapshotPolicyFromState(state AlpnPolicyState) alpnSnapshotPolicy {
	return alpnSnapshotPolicy{
		SNI:           state.SNI,
		Generation:    state.Generation,
		Protocols:     cloneProtocolList(state.Protocols),
		Required:      state.Required,
		Fallback:      state.Fallback,
		AllowFallback: state.AllowFallback,
	}
}

// Snapshot exports policies, generations, in-flight handshakes and their
// pinned policy states, plus the cumulative counters. The output is ordered
// by key/id so identical states produce identical bytes.
func (a *AlpnPolicyArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	policyKeys := make([]string, 0, len(a.policies))
	for key := range a.policies {
		policyKeys = append(policyKeys, key)
	}
	sort.Strings(policyKeys)

	policies := make([]alpnSnapshotPolicy, 0, len(policyKeys))
	for _, key := range policyKeys {
		policies = append(policies, snapshotPolicyFromState(a.policies[key].state))
	}

	handshakeIDs := make([]string, 0, len(a.handshakes))
	for id := range a.handshakes {
		handshakeIDs = append(handshakeIDs, id)
	}
	sort.Strings(handshakeIDs)

	handshakes := make([]alpnSnapshotHandshake, 0, len(handshakeIDs))
	for _, id := range handshakeIDs {
		handshake := a.handshakes[id]
		handshakes = append(handshakes, alpnSnapshotHandshake{
			ID:     handshake.id,
			SNI:    handshake.sni,
			Policy: snapshotPolicyFromState(handshake.policy),
		})
	}

	snapshot := alpnSnapshot{
		Version: alpnSnapshotVersion,
		NextID:  a.nextID,
		Counters: alpnSnapshotCounters{
			Installed:  a.installed,
			Begun:      a.begun,
			Negotiated: a.negotiated,
			Denied:     a.denied,
			Ended:      a.ended,
		},
		Policies:   policies,
		Handshakes: handshakes,
	}

	return json.Marshal(snapshot)
}

// snapshotPolicyToState decodes and structurally validates one snapshot
// policy. It never touches the live arbiter.
func snapshotPolicyToState(item alpnSnapshotPolicy) (AlpnPolicyState, error) {
	if normalizeSNI(item.SNI) != item.SNI || item.SNI == "" {
		return AlpnPolicyState{}, fmt.Errorf("policy SNI %q is not normalized", item.SNI)
	}
	if item.Generation == 0 {
		return AlpnPolicyState{}, fmt.Errorf("policy %q has zero generation", item.SNI)
	}
	if len(item.Protocols) == 0 {
		return AlpnPolicyState{}, fmt.Errorf("policy %q has no protocols", item.SNI)
	}

	protocols := make([]string, len(item.Protocols))
	known := make(map[string]struct{}, len(item.Protocols))
	for index, protocol := range item.Protocols {
		if protocol == "" {
			return AlpnPolicyState{}, fmt.Errorf("policy %q has an empty protocol at index %d", item.SNI, index)
		}
		if _, duplicate := known[protocol]; duplicate {
			return AlpnPolicyState{}, fmt.Errorf("policy %q has duplicate protocol %q", item.SNI, protocol)
		}
		known[protocol] = struct{}{}
		protocols[index] = protocol
	}
	if item.Required != "" {
		if _, ok := known[item.Required]; !ok {
			return AlpnPolicyState{}, fmt.Errorf("policy %q required protocol %q is absent", item.SNI, item.Required)
		}
	}
	if item.Fallback != "" {
		if _, ok := known[item.Fallback]; !ok {
			return AlpnPolicyState{}, fmt.Errorf("policy %q fallback protocol %q is absent", item.SNI, item.Fallback)
		}
	}
	if item.AllowFallback && item.Fallback == "" {
		return AlpnPolicyState{}, fmt.Errorf("policy %q allows fallback without a fallback protocol", item.SNI)
	}

	return AlpnPolicyState{
		SNI:           item.SNI,
		Generation:    item.Generation,
		Protocols:     protocols,
		Required:      item.Required,
		Fallback:      item.Fallback,
		AllowFallback: item.AllowFallback,
	}, nil
}

// Restore replaces the whole arbiter state from a snapshot. The payload is
// decoded and fully validated before any live state is touched, so a corrupt
// payload returns ErrBadSnapshot and leaves the current state unchanged.
func (a *AlpnPolicyArbiter) Restore(data []byte) error {
	var snapshot alpnSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: json decode failed: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != alpnSnapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}

	policies := make(map[string]*alpnPolicyRecord, len(snapshot.Policies))
	for index, item := range snapshot.Policies {
		state, err := snapshotPolicyToState(item)
		if err != nil {
			return fmt.Errorf("%w: policy entry %d: %v", ErrBadSnapshot, index, err)
		}
		if _, exists := policies[state.SNI]; exists {
			return fmt.Errorf("%w: duplicate policy SNI %q", ErrBadSnapshot, state.SNI)
		}
		policies[state.SNI] = &alpnPolicyRecord{state: state}
	}

	handshakes := make(map[string]*alpnHandshake, len(snapshot.Handshakes))
	for index, item := range snapshot.Handshakes {
		if item.ID == "" {
			return fmt.Errorf("%w: handshake entry %d has an empty id", ErrBadSnapshot, index)
		}
		if _, exists := handshakes[item.ID]; exists {
			return fmt.Errorf("%w: duplicate handshake id %q", ErrBadSnapshot, item.ID)
		}
		pinned, err := snapshotPolicyToState(item.Policy)
		if err != nil {
			return fmt.Errorf("%w: handshake %q pinned policy: %v", ErrBadSnapshot, item.ID, err)
		}
		handshakes[item.ID] = &alpnHandshake{
			id:     item.ID,
			sni:    normalizeSNI(item.SNI),
			policy: pinned,
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.policies = policies
	a.handshakes = handshakes
	a.nextID = snapshot.NextID
	a.installed = snapshot.Counters.Installed
	a.begun = snapshot.Counters.Begun
	a.negotiated = snapshot.Counters.Negotiated
	a.denied = snapshot.Counters.Denied
	a.ended = snapshot.Counters.Ended
	return nil
}
