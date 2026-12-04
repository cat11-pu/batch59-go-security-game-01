package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// AlpnConfig carries policy, protocol, offer and handshake limits.
type AlpnConfig struct {
	MaxPolicies   int
	MaxProtocols  int
	MaxOffers     int
	MaxHandshakes int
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
	negotiated int
	denied     int
	ended      int
	mu         sync.Mutex
}

// NewAlpnPolicyArbiter validates the config and builds an empty arbiter.
func NewAlpnPolicyArbiter(cfg AlpnConfig) (*AlpnPolicyArbiter, error) {
	return nil, errNotImplemented
}

// Config returns the limits the arbiter was created with.
func (a *AlpnPolicyArbiter) Config() AlpnConfig {
	return a.cfg
}

// InstallPolicy validates and stores one policy, bumping its generation.
func (a *AlpnPolicyArbiter) InstallPolicy(policy AlpnPolicy) (AlpnPolicyState, error) {
	return AlpnPolicyState{}, errNotImplemented
}

// RemovePolicy deletes one policy by its normalized SNI.
func (a *AlpnPolicyArbiter) RemovePolicy(sni string) bool {
	return false
}

// LookupPolicy returns the policy of one normalized SNI.
func (a *AlpnPolicyArbiter) LookupPolicy(sni string) (AlpnPolicyState, bool) {
	return AlpnPolicyState{}, false
}

// PolicyCount returns the number of installed policies.
func (a *AlpnPolicyArbiter) PolicyCount() int {
	return 0
}

// BeginHandshake resolves a policy and pins its generation for the handshake.
func (a *AlpnPolicyArbiter) BeginHandshake(sni string) (handshakeID string, err error) {
	return "", errNotImplemented
}

// Negotiate selects a protocol using the policy pinned at handshake start.
func (a *AlpnPolicyArbiter) Negotiate(handshakeID string, offered []string) (AlpnDecision, error) {
	return AlpnDecision{}, errNotImplemented
}

// EndHandshake removes one in-flight handshake.
func (a *AlpnPolicyArbiter) EndHandshake(handshakeID string) bool {
	return false
}

// ActiveHandshakes returns the number of in-flight handshakes.
func (a *AlpnPolicyArbiter) ActiveHandshakes() int {
	return 0
}

// Stats returns the counters of the arbiter.
func (a *AlpnPolicyArbiter) Stats() AlpnStats {
	return AlpnStats{}
}

// Snapshot exports policies, pinned handshakes and counters.
func (a *AlpnPolicyArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *AlpnPolicyArbiter) Restore(data []byte) error {
	return errNotImplemented
}
