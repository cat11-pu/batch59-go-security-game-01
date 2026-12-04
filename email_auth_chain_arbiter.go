package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the email authentication chain arbiter.
var (
	ErrInvalidTerm     = errors.New("invalid SPF term")
	ErrInvalidPolicy   = errors.New("invalid DMARC policy")
	ErrInvalidMessage  = errors.New("invalid authentication message")
	ErrSignatureBudget = errors.New("signature budget exceeded")
	ErrBadSnapshot     = errors.New("malformed authentication snapshot")
)

// SPF result values.
const (
	SPFPass      = "pass"
	SPFFail      = "fail"
	SPFSoftfail  = "softfail"
	SPFNeutral   = "neutral"
	SPFNone      = "none"
	SPFPermerror = "permerror"
)

// DMARC policy values.
const (
	PolicyNone       = "none"
	PolicyQuarantine = "quarantine"
	PolicyReject     = "reject"
)

// AuthChainConfig carries the hard limits for one arbiter.
type AuthChainConfig struct {
	MaxLookups     int
	MaxVoidLookups int
	MaxSignatures  int
}

// SPFTerm is one term of an SPF record.
type SPFTerm struct {
	Kind      string
	Value     string
	Qualifier string
}

// SPFResult is the outcome of one SPF evaluation.
type SPFResult struct {
	Result      string
	AuthDomain  string
	Lookups     int
	VoidLookups int
}

// DKIMSignature is one signature result attached to a message.
type DKIMSignature struct {
	Domain   string
	Selector string
	Result   string
}

// AuthMessage is the authentication input for one message.
type AuthMessage struct {
	ID         string
	FromDomain string
	RemoteIP   string
	Signatures []DKIMSignature
}

// DMARCPolicy is one published policy record.
type DMARCPolicy struct {
	Policy          string
	SubdomainPolicy string
	Pct             int
	ADKIM           string
	ASPF            string
}

// AuthVerdict is the combined authentication and disposition decision.
type AuthVerdict struct {
	SPF           string
	SPFAuthDomain string
	SPFAligned    bool
	DKIMAligned   bool
	DMARCPass     bool
	Policy        string
	Disposition   string
	Bucket        int
	Applied       bool
}

// AuthChainStats summarises the arbiter counters.
type AuthChainStats struct {
	Records       int
	Policies      int
	Evaluations   uint64
	SPFPasses     uint64
	SPFFailures   uint64
	DMARCPasses   uint64
	DMARCFailures uint64
}

// EmailAuthChainArbiter owns SPF records, host addresses, organization-domain
// mappings and DMARC policies for one mail perimeter.
type EmailAuthChainArbiter struct {
	cfg AuthChainConfig
	mu  sync.Mutex
}

// NewEmailAuthChainArbiter builds an empty arbiter with the given limits.
func NewEmailAuthChainArbiter(cfg AuthChainConfig) *EmailAuthChainArbiter {
	return &EmailAuthChainArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *EmailAuthChainArbiter) Config() AuthChainConfig {
	return a.cfg
}

// SetSPFRecord replaces every SPF record of one domain with the given terms.
func (a *EmailAuthChainArbiter) SetSPFRecord(domain string, terms []SPFTerm) error {
	return errNotImplemented
}

// AddSPFRecord appends one more SPF record for a domain.
func (a *EmailAuthChainArbiter) AddSPFRecord(domain string, terms []SPFTerm) error {
	return errNotImplemented
}

// SetHostAddresses replaces the address set used by a, mx and exists terms.
func (a *EmailAuthChainArbiter) SetHostAddresses(host string, addrs []string) error {
	return errNotImplemented
}

// SetMX replaces the mail exchanger hosts of one domain.
func (a *EmailAuthChainArbiter) SetMX(domain string, hosts []string) error {
	return errNotImplemented
}

// SetOrganizationalDomain registers the organizational domain of one name.
func (a *EmailAuthChainArbiter) SetOrganizationalDomain(domain, org string) error {
	return errNotImplemented
}

// SetDMARCPolicy registers one policy record.
func (a *EmailAuthChainArbiter) SetDMARCPolicy(domain string, policy DMARCPolicy) error {
	return errNotImplemented
}

// SPFCheck evaluates the SPF record chain for one domain and client address.
func (a *EmailAuthChainArbiter) SPFCheck(domain, remoteIP string) (SPFResult, error) {
	return SPFResult{}, errNotImplemented
}

// Evaluate combines SPF, DKIM alignment and the DMARC policy for one message.
func (a *EmailAuthChainArbiter) Evaluate(msg AuthMessage) (AuthVerdict, error) {
	return AuthVerdict{}, errNotImplemented
}

// LookupPolicy returns the effective policy recorded for one domain.
func (a *EmailAuthChainArbiter) LookupPolicy(domain string) (DMARCPolicy, bool) {
	return DMARCPolicy{}, false
}

// Snapshot exports records, addresses, mappings, policies and counters.
func (a *EmailAuthChainArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *EmailAuthChainArbiter) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current arbiter counters.
func (a *EmailAuthChainArbiter) Stats() AuthChainStats {
	return AuthChainStats{}
}
