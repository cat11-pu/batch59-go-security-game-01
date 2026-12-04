package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while publishing TLSA policies and while judging presented
// certificate chains.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrUnsupportedRecord = errors.New("unsupported tlsa record")
	ErrRecordBudget      = errors.New("tlsa record budget exhausted")
	ErrNoPolicy          = errors.New("no tlsa policy for service")
	ErrPolicyExpired     = errors.New("tlsa policy expired")
	ErrInsecurePolicy    = errors.New("tlsa policy not dnssec authenticated")
	ErrBogusPolicy       = errors.New("tlsa policy marked dnssec bogus")
	ErrNotPkixTrusted    = errors.New("presented chain is not pkix trusted")
	ErrNoMatch           = errors.New("no tlsa record matches the presented chain")
	ErrBadSnapshot       = errors.New("malformed tlsa snapshot")
)

// DaneConfig carries the per-service record bound and the longest policy
// lifetime the arbiter accepts.
type DaneConfig struct {
	MaxRecordsPerService int
	MaxTTL               time.Duration
}

// ServiceKey identifies one TLS service.
type ServiceKey struct {
	Host      string
	Port      int
	Transport string
}

// TlsaRecord is one certificate association.
type TlsaRecord struct {
	Usage    int
	Selector int
	Matching int
	Data     string
}

// TlsaPublication is one DNS response holding TLSA records for a service.
type TlsaPublication struct {
	Service       ServiceKey
	Records       []TlsaRecord
	Authenticated bool
	Bogus         bool
	TTL           time.Duration
}

// TlsaPolicy is the stored form of one published record set.
type TlsaPolicy struct {
	Service       ServiceKey
	Records       []TlsaRecord
	Authenticated bool
	Bogus         bool
	PublishedAt   time.Time
	ExpiresAt     time.Time
	Generation    int
}

// CertView exposes the association fields of one certificate without any
// cryptographic work in this module.
type CertView struct {
	CertID     string
	SPKIID     string
	CertSHA256 string
	SPKISHA256 string
	CertSHA512 string
	SPKISHA512 string
}

// PresentedChain is the chain a client offers during one TLS handshake.
type PresentedChain struct {
	Leaf        CertView
	Issuers     []CertView
	PKIXTrusted bool
}

// Verdict reports which association accepted the presented chain.
type Verdict struct {
	Service       ServiceKey
	Record        TlsaRecord
	Generation    int
	ExpiresAt     time.Time
	ChainPosition int
}

// DaneStats reports published services and evaluation outcomes.
type DaneStats struct {
	Services int
	Records  int
	Matched  int
	Rejected int
}

// DaneTlsaArbiter owns published TLSA policies and their expiry tombstones.
type DaneTlsaArbiter struct {
	cfg DaneConfig
	now time.Time
	mu  sync.Mutex
}

// NewDaneTlsaArbiter builds an empty arbiter with the given bounds.
func NewDaneTlsaArbiter(cfg DaneConfig) *DaneTlsaArbiter {
	return &DaneTlsaArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *DaneTlsaArbiter) Config() DaneConfig {
	return a.cfg
}

// SetNow moves the module clock used for every expiry decision.
func (a *DaneTlsaArbiter) SetNow(now time.Time) {
	a.now = now
}

// Publish validates one TLSA response and atomically replaces the policy of
// its service.
func (a *DaneTlsaArbiter) Publish(pub TlsaPublication) (TlsaPolicy, error) {
	return TlsaPolicy{}, errNotImplemented
}

// Evaluate judges one presented chain against the policy of a service.
func (a *DaneTlsaArbiter) Evaluate(service ServiceKey, chain PresentedChain) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Lookup returns a copy of the current policy of one service.
func (a *DaneTlsaArbiter) Lookup(service ServiceKey) (TlsaPolicy, bool) {
	return TlsaPolicy{}, false
}

// Withdraw removes the policy of one service.
func (a *DaneTlsaArbiter) Withdraw(service ServiceKey) error {
	return errNotImplemented
}

// SweepExpired moves expired policies into expiry tombstones and returns how
// many policies were moved.
func (a *DaneTlsaArbiter) SweepExpired() int {
	return 0
}

// Stats reports published services, records and evaluation outcomes.
func (a *DaneTlsaArbiter) Stats() DaneStats {
	return DaneStats{}
}

// Snapshot exports policies, expiry tombstones and per-service generations.
func (a *DaneTlsaArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *DaneTlsaArbiter) Restore(data []byte) error {
	return errNotImplemented
}
