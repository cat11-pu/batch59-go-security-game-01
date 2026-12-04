package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const daneSnapshotVersion = 1

type daneSnapshotGeneration struct {
	Service    ServiceKey `json:"service"`
	Generation int        `json:"generation"`
}

type daneSnapshotWire struct {
	Version     int                       `json:"version"`
	Policies    *[]TlsaPolicy             `json:"policies"`
	Tombstones  *[]TlsaPolicy             `json:"tombstones"`
	Generations *[]daneSnapshotGeneration `json:"generations"`
}

// DaneTlsaArbiter owns published TLSA policies and their expiry tombstones.
type DaneTlsaArbiter struct {
	cfg DaneConfig

	mu          sync.Mutex
	now         time.Time
	active      map[ServiceKey]TlsaPolicy
	tombstones  map[ServiceKey]TlsaPolicy
	generations map[ServiceKey]int
	matched     int
	rejected    int
}

// NewDaneTlsaArbiter builds an empty arbiter with the given bounds.
func NewDaneTlsaArbiter(cfg DaneConfig) *DaneTlsaArbiter {
	return &DaneTlsaArbiter{
		cfg:         cfg,
		active:      make(map[ServiceKey]TlsaPolicy),
		tombstones:  make(map[ServiceKey]TlsaPolicy),
		generations: make(map[ServiceKey]int),
	}
}

// Config returns the limits the arbiter was built with.
func (a *DaneTlsaArbiter) Config() DaneConfig {
	return a.cfg
}

// SetNow moves the module clock used for every expiry decision.
func (a *DaneTlsaArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	a.now = now
	a.mu.Unlock()
}

// Publish validates one TLSA response and atomically replaces the policy of
// its service.
func (a *DaneTlsaArbiter) Publish(pub TlsaPublication) (TlsaPolicy, error) {
	service, err := normalizeService(pub.Service)
	if err != nil {
		return TlsaPolicy{}, ErrInvalidRequest
	}
	if len(pub.Records) == 0 || pub.TTL <= 0 {
		return TlsaPolicy{}, ErrInvalidRequest
	}

	records, err := validateAndDedupeRecords(pub.Records)
	if err != nil {
		return TlsaPolicy{}, err
	}
	if len(records) > a.cfg.MaxRecordsPerService {
		return TlsaPolicy{}, ErrRecordBudget
	}

	ttl := pub.TTL
	if a.cfg.MaxTTL > 0 && ttl > a.cfg.MaxTTL {
		ttl = a.cfg.MaxTTL
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMapsLocked()

	a.generations[service]++
	policy := TlsaPolicy{
		Service:       service,
		Records:       cloneRecords(records),
		Authenticated: pub.Authenticated,
		Bogus:         pub.Bogus,
		PublishedAt:   a.now,
		ExpiresAt:     a.now.Add(ttl),
		Generation:    a.generations[service],
	}

	// Replacing the active policy and retiring the prior tombstone are one
	// critical-section update, so evaluations observe either whole policy.
	a.active[service] = policy
	delete(a.tombstones, service)
	return clonePolicy(policy), nil
}

// Evaluate judges one presented chain against the policy of a service.
func (a *DaneTlsaArbiter) Evaluate(service ServiceKey, chain PresentedChain) (Verdict, error) {
	key, err := normalizeService(service)
	if err != nil {
		a.mu.Lock()
		a.rejected++
		a.mu.Unlock()
		return Verdict{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMapsLocked()

	policy, ok := a.active[key]
	if !ok {
		a.rejected++
		if _, expired := a.tombstones[key]; expired {
			return Verdict{}, ErrPolicyExpired
		}
		return Verdict{}, ErrNoPolicy
	}

	// Expiry is inclusive: equality with the current instant is expired.
	if !a.now.Before(policy.ExpiresAt) {
		a.rejected++
		return Verdict{}, ErrPolicyExpired
	}
	if policy.Bogus {
		a.rejected++
		return Verdict{}, ErrBogusPolicy
	}
	if !policy.Authenticated {
		a.rejected++
		return Verdict{}, ErrInsecurePolicy
	}

	// A policy that mixes PKIX-dependent records with DANE records fails
	// closed unless the whole presented chain passed PKIX validation.
	requiresPKIX := false
	for _, record := range policy.Records {
		if record.Usage == 0 || record.Usage == 1 {
			requiresPKIX = true
			break
		}
	}
	if requiresPKIX && !chain.PKIXTrusted {
		a.rejected++
		return Verdict{}, ErrNotPkixTrusted
	}

	records := cloneRecords(policy.Records)
	sort.Slice(records, func(i, j int) bool {
		return recordLess(records[i], records[j])
	})

	for _, record := range records {
		for _, candidate := range candidatesForUsage(chain, record.Usage) {
			if recordMatches(record, candidate.cert) {
				a.matched++
				return Verdict{
					Service:       key,
					Record:        record,
					Generation:    policy.Generation,
					ExpiresAt:     policy.ExpiresAt,
					ChainPosition: candidate.position,
				}, nil
			}
		}
	}

	a.rejected++
	return Verdict{}, ErrNoMatch
}

// Lookup returns a copy of the current policy of one service.
func (a *DaneTlsaArbiter) Lookup(service ServiceKey) (TlsaPolicy, bool) {
	key, err := normalizeService(service)
	if err != nil {
		return TlsaPolicy{}, false
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMapsLocked()

	policy, ok := a.active[key]
	if !ok {
		return TlsaPolicy{}, false
	}
	return clonePolicy(policy), true
}

// Withdraw removes the policy of one service.
func (a *DaneTlsaArbiter) Withdraw(service ServiceKey) error {
	key, err := normalizeService(service)
	if err != nil {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMapsLocked()

	if _, ok := a.active[key]; !ok {
		return ErrNoPolicy
	}
	delete(a.active, key)
	return nil
}

// SweepExpired moves expired policies into expiry tombstones and returns how
// many policies were moved.
func (a *DaneTlsaArbiter) SweepExpired() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMapsLocked()

	expired := make([]ServiceKey, 0)
	for service, policy := range a.active {
		if !a.now.Before(policy.ExpiresAt) {
			expired = append(expired, service)
		}
	}
	for _, service := range expired {
		policy := a.active[service]
		a.tombstones[service] = clonePolicy(policy)
		delete(a.active, service)
	}
	return len(expired)
}

// Stats reports published services, records and evaluation outcomes.
func (a *DaneTlsaArbiter) Stats() DaneStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMapsLocked()

	stats := DaneStats{
		Services: len(a.active),
		Matched:  a.matched,
		Rejected: a.rejected,
	}
	for _, policy := range a.active {
		stats.Records += len(policy.Records)
	}
	return stats
}

// Snapshot exports policies, expiry tombstones and per-service generations.
func (a *DaneTlsaArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMapsLocked()

	activeKeys := sortedServiceKeys(a.active)
	policies := make([]TlsaPolicy, 0, len(activeKeys))
	for _, service := range activeKeys {
		policies = append(policies, clonePolicy(a.active[service]))
	}

	tombstoneKeys := sortedServiceKeys(a.tombstones)
	tombstones := make([]TlsaPolicy, 0, len(tombstoneKeys))
	for _, service := range tombstoneKeys {
		tombstones = append(tombstones, clonePolicy(a.tombstones[service]))
	}

	generationKeys := make([]ServiceKey, 0, len(a.generations))
	for service := range a.generations {
		generationKeys = append(generationKeys, service)
	}
	sort.Slice(generationKeys, func(i, j int) bool {
		return serviceLess(generationKeys[i], generationKeys[j])
	})
	generations := make([]daneSnapshotGeneration, 0, len(generationKeys))
	for _, service := range generationKeys {
		generations = append(generations, daneSnapshotGeneration{
			Service:    service,
			Generation: a.generations[service],
		})
	}

	wire := daneSnapshotWire{
		Version:     daneSnapshotVersion,
		Policies:    &policies,
		Tombstones:  &tombstones,
		Generations: &generations,
	}
	return json.Marshal(wire)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *DaneTlsaArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var wire daneSnapshotWire
	if err := decoder.Decode(&wire); err != nil {
		return ErrBadSnapshot
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	if wire.Version != daneSnapshotVersion || wire.Policies == nil || wire.Tombstones == nil || wire.Generations == nil {
		return ErrBadSnapshot
	}

	active := make(map[ServiceKey]TlsaPolicy, len(*wire.Policies))
	for _, policy := range *wire.Policies {
		key, err := validateSnapshotPolicy(policy, a.cfg)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := active[key]; exists {
			return ErrBadSnapshot
		}
		active[key] = clonePolicy(policy)
	}

	tombstones := make(map[ServiceKey]TlsaPolicy, len(*wire.Tombstones))
	for _, policy := range *wire.Tombstones {
		key, err := validateSnapshotPolicy(policy, a.cfg)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := active[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := tombstones[key]; exists {
			return ErrBadSnapshot
		}
		tombstones[key] = clonePolicy(policy)
	}

	generations := make(map[ServiceKey]int, len(*wire.Generations))
	for _, entry := range *wire.Generations {
		key, err := normalizeService(entry.Service)
		if err != nil || key != entry.Service || entry.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := generations[key]; exists {
			return ErrBadSnapshot
		}
		generations[key] = entry.Generation
	}
	for key, policy := range active {
		if generation, ok := generations[key]; !ok || generation < policy.Generation {
			return ErrBadSnapshot
		}
	}
	for key, policy := range tombstones {
		if generation, ok := generations[key]; !ok || generation < policy.Generation {
			return ErrBadSnapshot
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.active = active
	a.tombstones = tombstones
	a.generations = generations
	a.matched = 0
	a.rejected = 0
	return nil
}

func (a *DaneTlsaArbiter) ensureMapsLocked() {
	if a.active == nil {
		a.active = make(map[ServiceKey]TlsaPolicy)
	}
	if a.tombstones == nil {
		a.tombstones = make(map[ServiceKey]TlsaPolicy)
	}
	if a.generations == nil {
		a.generations = make(map[ServiceKey]int)
	}
}

func normalizeService(service ServiceKey) (ServiceKey, error) {
	host := strings.TrimSpace(service.Host)
	host = strings.ToLower(host)
	host = strings.TrimRight(host, ".")
	host = strings.TrimSpace(host)
	if host == "" || service.Port < 1 || service.Port > 65535 {
		return ServiceKey{}, ErrInvalidRequest
	}
	if service.Transport != "tcp" && service.Transport != "udp" {
		return ServiceKey{}, ErrInvalidRequest
	}
	return ServiceKey{Host: host, Port: service.Port, Transport: service.Transport}, nil
}

func validateAndDedupeRecords(records []TlsaRecord) ([]TlsaRecord, error) {
	seen := make(map[TlsaRecord]struct{}, len(records))
	unique := make([]TlsaRecord, 0, len(records))
	for _, record := range records {
		if record.Usage < 0 || record.Usage > 3 || record.Selector < 0 || record.Selector > 1 || record.Matching < 0 || record.Matching > 2 {
			return nil, ErrUnsupportedRecord
		}
		if strings.TrimSpace(record.Data) == "" {
			return nil, ErrInvalidRequest
		}
		if _, exists := seen[record]; exists {
			continue
		}
		seen[record] = struct{}{}
		unique = append(unique, record)
	}
	return unique, nil
}

func validateSnapshotPolicy(policy TlsaPolicy, cfg DaneConfig) (ServiceKey, error) {
	key, err := normalizeService(policy.Service)
	if err != nil || key != policy.Service {
		return ServiceKey{}, ErrBadSnapshot
	}
	if policy.Generation <= 0 || policy.ExpiresAt.IsZero() || len(policy.Records) == 0 {
		return ServiceKey{}, ErrBadSnapshot
	}
	if !policy.PublishedAt.IsZero() && policy.ExpiresAt.Before(policy.PublishedAt) {
		return ServiceKey{}, ErrBadSnapshot
	}
	records, err := validateAndDedupeRecords(policy.Records)
	if err != nil || len(records) != len(policy.Records) {
		return ServiceKey{}, ErrBadSnapshot
	}
	if cfg.MaxRecordsPerService > 0 && len(records) > cfg.MaxRecordsPerService {
		return ServiceKey{}, ErrBadSnapshot
	}
	return key, nil
}

func clonePolicy(policy TlsaPolicy) TlsaPolicy {
	policy.Records = cloneRecords(policy.Records)
	return policy
}

func cloneRecords(records []TlsaRecord) []TlsaRecord {
	if records == nil {
		return nil
	}
	return append([]TlsaRecord(nil), records...)
}

func sortedServiceKeys[T any](values map[ServiceKey]T) []ServiceKey {
	keys := make([]ServiceKey, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return serviceLess(keys[i], keys[j])
	})
	return keys
}

func serviceLess(a, b ServiceKey) bool {
	if a.Host != b.Host {
		return a.Host < b.Host
	}
	if a.Port != b.Port {
		return a.Port < b.Port
	}
	return a.Transport < b.Transport
}

func recordLess(a, b TlsaRecord) bool {
	if a.Usage != b.Usage {
		return a.Usage < b.Usage
	}
	if a.Selector != b.Selector {
		return a.Selector < b.Selector
	}
	if a.Matching != b.Matching {
		return a.Matching < b.Matching
	}
	lowerA := strings.ToLower(a.Data)
	lowerB := strings.ToLower(b.Data)
	if lowerA != lowerB {
		return lowerA < lowerB
	}
	return a.Data < b.Data
}

type chainCandidate struct {
	cert     CertView
	position int
}

func candidatesForUsage(chain PresentedChain, usage int) []chainCandidate {
	switch usage {
	case 3:
		return []chainCandidate{{cert: chain.Leaf, position: 0}}
	case 2:
		return issuerCandidates(chain.Issuers)
	default:
		return append([]chainCandidate{{cert: chain.Leaf, position: 0}}, issuerCandidates(chain.Issuers)...)
	}
}

func issuerCandidates(issuers []CertView) []chainCandidate {
	candidates := make([]chainCandidate, 0, len(issuers))
	for i, cert := range issuers {
		candidates = append(candidates, chainCandidate{cert: cert, position: i + 1})
	}
	return candidates
}

func recordMatches(record TlsaRecord, cert CertView) bool {
	var value string
	if record.Selector == 0 {
		switch record.Matching {
		case 0:
			value = cert.CertID
		case 1:
			value = cert.CertSHA256
		case 2:
			value = cert.CertSHA512
		}
	} else {
		switch record.Matching {
		case 0:
			value = cert.SPKIID
		case 1:
			value = cert.SPKISHA256
		case 2:
			value = cert.SPKISHA512
		}
	}
	return strings.EqualFold(record.Data, value)
}
