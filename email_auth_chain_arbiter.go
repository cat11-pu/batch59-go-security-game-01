package task

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/netip"
	"strconv"
	"strings"
	"sync"
)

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

type authChainCounters struct {
	evaluations   uint64
	spfPasses     uint64
	spfFailures   uint64
	dmarcPasses   uint64
	dmarcFailures uint64
}

// EmailAuthChainArbiter owns SPF records, host addresses, organization-domain
// mappings and DMARC policies for one mail perimeter.
type EmailAuthChainArbiter struct {
	cfg AuthChainConfig
	mu  sync.Mutex

	records  map[string][][]SPFTerm
	hosts    map[string][]string
	mxHosts  map[string][]string
	orgs     map[string]string
	policies map[string]DMARCPolicy
	counters authChainCounters
}

// NewEmailAuthChainArbiter builds an empty arbiter with the given limits.
func NewEmailAuthChainArbiter(cfg AuthChainConfig) *EmailAuthChainArbiter {
	return &EmailAuthChainArbiter{
		cfg:      cfg,
		records:  make(map[string][][]SPFTerm),
		hosts:    make(map[string][]string),
		mxHosts:  make(map[string][]string),
		orgs:     make(map[string]string),
		policies: make(map[string]DMARCPolicy),
	}
}

// Config returns the limits the arbiter was built with.
func (a *EmailAuthChainArbiter) Config() AuthChainConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetSPFRecord replaces every SPF record of one domain with the given terms.
func (a *EmailAuthChainArbiter) SetSPFRecord(domain string, terms []SPFTerm) error {
	domain, ok := canonicalName(domain)
	if !ok {
		return ErrInvalidTerm
	}
	normalized, ok := normalizeTerms(terms)
	if !ok {
		return ErrInvalidTerm
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	a.records[domain] = [][]SPFTerm{normalized}
	return nil
}

// AddSPFRecord appends one more SPF record for a domain.
func (a *EmailAuthChainArbiter) AddSPFRecord(domain string, terms []SPFTerm) error {
	domain, ok := canonicalName(domain)
	if !ok {
		return ErrInvalidTerm
	}
	normalized, ok := normalizeTerms(terms)
	if !ok {
		return ErrInvalidTerm
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	a.records[domain] = append(a.records[domain], normalized)
	return nil
}

// SetHostAddresses replaces the address set used by a, mx and exists terms.
func (a *EmailAuthChainArbiter) SetHostAddresses(host string, addrs []string) error {
	host, ok := canonicalName(host)
	if !ok {
		return ErrInvalidMessage
	}
	normalized, ok := normalizeAddresses(addrs)
	if !ok {
		return ErrInvalidMessage
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	a.hosts[host] = normalized
	return nil
}

// SetMX replaces the mail exchanger hosts of one domain.
func (a *EmailAuthChainArbiter) SetMX(domain string, hosts []string) error {
	domain, ok := canonicalName(domain)
	if !ok {
		return ErrInvalidMessage
	}
	normalized := make([]string, len(hosts))
	for i, host := range hosts {
		name, valid := canonicalName(host)
		if !valid {
			return ErrInvalidMessage
		}
		normalized[i] = name
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	a.mxHosts[domain] = normalized
	return nil
}

// SetOrganizationalDomain registers the organizational domain of one name.
func (a *EmailAuthChainArbiter) SetOrganizationalDomain(domain, org string) error {
	domain, ok := canonicalName(domain)
	if !ok {
		return ErrInvalidMessage
	}
	org, ok = canonicalName(org)
	if !ok {
		return ErrInvalidMessage
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	a.orgs[domain] = org
	return nil
}

// SetDMARCPolicy registers one policy record.
func (a *EmailAuthChainArbiter) SetDMARCPolicy(domain string, policy DMARCPolicy) error {
	domain, ok := canonicalName(domain)
	if !ok {
		return ErrInvalidPolicy
	}
	normalized, ok := normalizePolicy(policy)
	if !ok {
		return ErrInvalidPolicy
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	a.policies[domain] = normalized
	return nil
}

// SPFCheck evaluates the SPF record chain for one domain and client address.
func (a *EmailAuthChainArbiter) SPFCheck(domain, remoteIP string) (SPFResult, error) {
	domain, ok := canonicalName(domain)
	if !ok {
		return SPFResult{}, ErrInvalidMessage
	}
	remote, ok := parseAddress(remoteIP)
	if !ok {
		return SPFResult{}, ErrInvalidMessage
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	result := a.spfCheckLocked(domain, remote)
	if result.Result == SPFPass {
		a.counters.spfPasses++
	} else {
		a.counters.spfFailures++
	}
	return result, nil
}

// Evaluate combines SPF, DKIM alignment and the DMARC policy for one message.
func (a *EmailAuthChainArbiter) Evaluate(msg AuthMessage) (AuthVerdict, error) {
	if strings.TrimSpace(msg.ID) == "" {
		return AuthVerdict{}, ErrInvalidMessage
	}
	fromDomain, ok := canonicalName(msg.FromDomain)
	if !ok {
		return AuthVerdict{}, ErrInvalidMessage
	}
	remote, ok := parseAddress(msg.RemoteIP)
	if !ok {
		return AuthVerdict{}, ErrInvalidMessage
	}
	if len(msg.Signatures) > a.cfg.MaxSignatures {
		return AuthVerdict{}, ErrSignatureBudget
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()

	spf := a.spfCheckLocked(fromDomain, remote)
	policy, hasPolicy := a.effectivePolicyLocked(fromDomain)

	adkim := "r"
	aspf := "r"
	if hasPolicy {
		if policy.ADKIM != "" {
			adkim = policy.ADKIM
		}
		if policy.ASPF != "" {
			aspf = policy.ASPF
		}
	}

	spfAligned := spf.Result == SPFPass && a.alignsLocked(spf.AuthDomain, fromDomain, aspf)
	dkimAligned := false
	for _, signature := range msg.Signatures {
		if !strings.EqualFold(signature.Result, SPFPass) {
			continue
		}
		if a.alignsLocked(signature.Domain, fromDomain, adkim) {
			dkimAligned = true
			break
		}
	}

	verdict := AuthVerdict{
		SPF:           spf.Result,
		SPFAuthDomain: spf.AuthDomain,
		SPFAligned:    spfAligned,
		DKIMAligned:   dkimAligned,
		DMARCPass:     spfAligned || dkimAligned,
		Policy:        PolicyNone,
		Disposition:   PolicyNone,
	}
	if hasPolicy {
		verdict.Policy = policy.Policy
	}

	if !verdict.DMARCPass {
		verdict.Bucket = stableBucket(msg.ID)
		if hasPolicy && verdict.Bucket < policy.Pct {
			verdict.Applied = true
			verdict.Disposition = policy.Policy
		}
	}

	a.counters.evaluations++
	if spf.Result == SPFPass {
		a.counters.spfPasses++
	} else {
		a.counters.spfFailures++
	}
	if verdict.DMARCPass {
		a.counters.dmarcPasses++
	} else {
		a.counters.dmarcFailures++
	}
	return verdict, nil
}

// LookupPolicy returns the effective policy recorded for one domain.
func (a *EmailAuthChainArbiter) LookupPolicy(domain string) (DMARCPolicy, bool) {
	domain, ok := canonicalName(domain)
	if !ok {
		return DMARCPolicy{}, false
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()
	return a.effectivePolicyLocked(domain)
}

const snapshotVersion = 1

type snapshotCounters struct {
	Evaluations   uint64 `json:"evaluations"`
	SPFPasses     uint64 `json:"spf_passes"`
	SPFFailures   uint64 `json:"spf_failures"`
	DMARCPasses   uint64 `json:"dmarc_passes"`
	DMARCFailures uint64 `json:"dmarc_failures"`
}

type arbiterSnapshot struct {
	Version               int                    `json:"version"`
	Records               map[string][][]SPFTerm `json:"records"`
	HostAddresses         map[string][]string    `json:"host_addresses"`
	MX                    map[string][]string    `json:"mx"`
	OrganizationalDomains map[string]string      `json:"organizational_domains"`
	Policies              map[string]DMARCPolicy `json:"policies"`
	Counters              snapshotCounters       `json:"counters"`
}

// Snapshot exports records, addresses, mappings, policies and counters.
func (a *EmailAuthChainArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()

	payload := arbiterSnapshot{
		Version:               snapshotVersion,
		Records:               make(map[string][][]SPFTerm, len(a.records)),
		HostAddresses:         make(map[string][]string, len(a.hosts)),
		MX:                    make(map[string][]string, len(a.mxHosts)),
		OrganizationalDomains: make(map[string]string, len(a.orgs)),
		Policies:              make(map[string]DMARCPolicy, len(a.policies)),
		Counters: snapshotCounters{
			Evaluations:   a.counters.evaluations,
			SPFPasses:     a.counters.spfPasses,
			SPFFailures:   a.counters.spfFailures,
			DMARCPasses:   a.counters.dmarcPasses,
			DMARCFailures: a.counters.dmarcFailures,
		},
	}
	for domain, records := range a.records {
		copied := make([][]SPFTerm, len(records))
		for i, terms := range records {
			copied[i] = append([]SPFTerm(nil), terms...)
		}
		payload.Records[domain] = copied
	}
	for host, addrs := range a.hosts {
		payload.HostAddresses[host] = append([]string(nil), addrs...)
	}
	for domain, hosts := range a.mxHosts {
		payload.MX[domain] = append([]string(nil), hosts...)
	}
	for domain, org := range a.orgs {
		payload.OrganizationalDomains[domain] = org
	}
	for domain, policy := range a.policies {
		payload.Policies[domain] = policy
	}
	return json.Marshal(payload)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *EmailAuthChainArbiter) Restore(data []byte) error {
	var payload arbiterSnapshot
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	records, ok := restoreRecords(payload.Records)
	if !ok {
		return ErrBadSnapshot
	}
	hosts, ok := restoreHosts(payload.HostAddresses)
	if !ok {
		return ErrBadSnapshot
	}
	mxHosts, ok := restoreMX(payload.MX)
	if !ok {
		return ErrBadSnapshot
	}
	orgs, ok := restoreOrgs(payload.OrganizationalDomains)
	if !ok {
		return ErrBadSnapshot
	}
	policies, ok := restorePolicies(payload.Policies)
	if !ok {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.records = records
	a.hosts = hosts
	a.mxHosts = mxHosts
	a.orgs = orgs
	a.policies = policies
	a.counters = authChainCounters{
		evaluations:   payload.Counters.Evaluations,
		spfPasses:     payload.Counters.SPFPasses,
		spfFailures:   payload.Counters.SPFFailures,
		dmarcPasses:   payload.Counters.DMARCPasses,
		dmarcFailures: payload.Counters.DMARCFailures,
	}
	return nil
}

// Stats returns the current arbiter counters.
func (a *EmailAuthChainArbiter) Stats() AuthChainStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureMaps()

	records := 0
	for _, entries := range a.records {
		records += len(entries)
	}
	return AuthChainStats{
		Records:       records,
		Policies:      len(a.policies),
		Evaluations:   a.counters.evaluations,
		SPFPasses:     a.counters.spfPasses,
		SPFFailures:   a.counters.spfFailures,
		DMARCPasses:   a.counters.dmarcPasses,
		DMARCFailures: a.counters.dmarcFailures,
	}
}

func (a *EmailAuthChainArbiter) ensureMaps() {
	if a.records == nil {
		a.records = make(map[string][][]SPFTerm)
	}
	if a.hosts == nil {
		a.hosts = make(map[string][]string)
	}
	if a.mxHosts == nil {
		a.mxHosts = make(map[string][]string)
	}
	if a.orgs == nil {
		a.orgs = make(map[string]string)
	}
	if a.policies == nil {
		a.policies = make(map[string]DMARCPolicy)
	}
}

func (a *EmailAuthChainArbiter) effectivePolicyLocked(domain string) (DMARCPolicy, bool) {
	if policy, ok := a.policies[domain]; ok {
		return policy, true
	}

	org := a.orgDomainLocked(domain)
	if org == domain {
		return DMARCPolicy{}, false
	}
	policy, ok := a.policies[org]
	if !ok {
		return DMARCPolicy{}, false
	}
	if policy.SubdomainPolicy != "" {
		policy.Policy = policy.SubdomainPolicy
	}
	return policy, true
}

func (a *EmailAuthChainArbiter) orgDomainLocked(name string) string {
	if org, ok := a.orgs[name]; ok {
		return org
	}
	return name
}

func (a *EmailAuthChainArbiter) alignsLocked(authenticated, from, mode string) bool {
	var ok bool
	authenticated, ok = canonicalName(authenticated)
	if !ok {
		return false
	}
	if mode == "s" {
		return authenticated == from
	}
	return a.orgDomainLocked(authenticated) == a.orgDomainLocked(from)
}

type spfContext struct {
	lookups int
	voids   int
	active  map[string]bool
}

type spfOutcome struct {
	result string
	auth   string
}

func (a *EmailAuthChainArbiter) spfCheckLocked(domain string, remote netip.Addr) SPFResult {
	ctx := &spfContext{active: make(map[string]bool)}
	outcome := a.evaluateSPF(domain, remote, ctx)
	return SPFResult{
		Result:      outcome.result,
		AuthDomain:  outcome.auth,
		Lookups:     ctx.lookups,
		VoidLookups: ctx.voids,
	}
}

func (a *EmailAuthChainArbiter) evaluateSPF(domain string, remote netip.Addr, ctx *spfContext) spfOutcome {
	if ctx.active[domain] {
		return spfOutcome{result: SPFPermerror, auth: domain}
	}
	ctx.active[domain] = true
	defer delete(ctx.active, domain)

	records, found := a.records[domain]
	if !found || len(records) == 0 {
		return spfOutcome{result: SPFNone, auth: domain}
	}
	if len(records) != 1 {
		return spfOutcome{result: SPFPermerror, auth: domain}
	}

	terms := records[0]
	redirectCount := 0
	redirectTarget := ""
	hasAll := false
	for _, term := range terms {
		switch term.Kind {
		case "all":
			hasAll = true
		case "redirect":
			redirectCount++
			redirectTarget = term.Value
		}
	}
	if hasAll && redirectCount > 0 {
		return spfOutcome{result: SPFPermerror, auth: domain}
	}
	if redirectCount > 1 {
		return spfOutcome{result: SPFPermerror, auth: domain}
	}

	for _, term := range terms {
		switch term.Kind {
		case "all":
			return spfOutcome{result: qualifierResult(term.Qualifier), auth: domain}

		case "ip4", "ip6":
			prefix, ok := parseIPPrefix(term.Value, term.Kind == "ip4")
			if !ok {
				return spfOutcome{result: SPFPermerror, auth: domain}
			}
			if prefixContains(prefix, remote) {
				return spfOutcome{result: qualifierResult(term.Qualifier), auth: domain}
			}

		case "a":
			if !ctx.consumeLookup(a.cfg.MaxLookups) {
				return spfOutcome{result: SPFPermerror, auth: domain}
			}
			host, bits := hostAndBits(term.Value, domain)
			addresses := a.hosts[host]
			if len(addresses) == 0 {
				if !ctx.consumeVoid(a.cfg.MaxVoidLookups) {
					return spfOutcome{result: SPFPermerror, auth: domain}
				}
				continue
			}
			if addressesContain(addresses, bits, remote) {
				return spfOutcome{result: qualifierResult(term.Qualifier), auth: domain}
			}

		case "mx":
			if !ctx.consumeLookup(a.cfg.MaxLookups) {
				return spfOutcome{result: SPFPermerror, auth: domain}
			}
			target, bits := hostAndBits(term.Value, domain)
			mxHosts := a.mxHosts[target]
			addresses := make([]string, 0)
			for _, mxHost := range mxHosts {
				addresses = append(addresses, a.hosts[mxHost]...)
			}
			if len(addresses) == 0 {
				if !ctx.consumeVoid(a.cfg.MaxVoidLookups) {
					return spfOutcome{result: SPFPermerror, auth: domain}
				}
				continue
			}
			if addressesContain(addresses, bits, remote) {
				return spfOutcome{result: qualifierResult(term.Qualifier), auth: domain}
			}

		case "exists":
			if !ctx.consumeLookup(a.cfg.MaxLookups) {
				return spfOutcome{result: SPFPermerror, auth: domain}
			}
			host := term.Value
			if host == "" {
				host = domain
			}
			if len(a.hosts[host]) == 0 {
				if !ctx.consumeVoid(a.cfg.MaxVoidLookups) {
					return spfOutcome{result: SPFPermerror, auth: domain}
				}
				continue
			}
			return spfOutcome{result: qualifierResult(term.Qualifier), auth: domain}

		case "include":
			if !ctx.consumeLookup(a.cfg.MaxLookups) {
				return spfOutcome{result: SPFPermerror, auth: term.Value}
			}
			included := a.evaluateSPF(term.Value, remote, ctx)
			switch included.result {
			case SPFPass:
				return spfOutcome{result: qualifierResult(term.Qualifier), auth: term.Value}
			case SPFFail, SPFSoftfail, SPFNeutral:
				continue
			default:
				return spfOutcome{result: SPFPermerror, auth: term.Value}
			}

		case "redirect":
			continue
		}
	}

	if redirectCount == 1 {
		if !ctx.consumeLookup(a.cfg.MaxLookups) {
			return spfOutcome{result: SPFPermerror, auth: redirectTarget}
		}
		redirected := a.evaluateSPF(redirectTarget, remote, ctx)
		if redirected.result == SPFNone || redirected.result == SPFPermerror {
			return spfOutcome{result: SPFPermerror, auth: redirectTarget}
		}
		return spfOutcome{result: redirected.result, auth: redirectTarget}
	}
	return spfOutcome{result: SPFNeutral, auth: domain}
}

func (ctx *spfContext) consumeLookup(max int) bool {
	ctx.lookups++
	return ctx.lookups <= max
}

func (ctx *spfContext) consumeVoid(max int) bool {
	ctx.voids++
	return ctx.voids <= max
}

func qualifierResult(qualifier string) string {
	switch qualifier {
	case "-":
		return SPFFail
	case "~":
		return SPFSoftfail
	case "?":
		return SPFNeutral
	default:
		return SPFPass
	}
}

func hostAndBits(value, fallback string) (string, int) {
	if value == "" {
		return fallback, -1
	}
	if index := strings.LastIndexByte(value, '/'); index >= 0 {
		bits, err := strconv.Atoi(value[index+1:])
		if err != nil {
			return value, -1
		}
		return value[:index], bits
	}
	return value, -1
}

func addressesContain(addresses []string, bits int, remote netip.Addr) bool {
	for _, raw := range addresses {
		address, err := netip.ParseAddr(raw)
		if err != nil {
			continue
		}
		if bits < 0 {
			if address == remote {
				return true
			}
			continue
		}
		if address.Is4() != remote.Is4() || bits > address.BitLen() {
			continue
		}
		if netip.PrefixFrom(address, bits).Masked().Contains(remote) {
			return true
		}
	}
	return false
}

func prefixContains(prefix netip.Prefix, remote netip.Addr) bool {
	if prefix.Addr().Is4() != remote.Is4() {
		return false
	}
	return prefix.Contains(remote)
}

func parseIPPrefix(value string, wantIPv4 bool) (netip.Prefix, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return netip.Prefix{}, false
	}
	if strings.Contains(value, "/") {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return netip.Prefix{}, false
		}
		if wantIPv4 != prefix.Addr().Is4() {
			return netip.Prefix{}, false
		}
		return prefix.Masked(), true
	}
	address, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Prefix{}, false
	}
	if wantIPv4 != address.Is4() {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(address, address.BitLen()), true
}

func parseAddress(value string) (netip.Addr, bool) {
	address, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return netip.Addr{}, false
	}
	return address, true
}

func stableBucket(id string) int {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(id))
	return int(hash.Sum32() % 100)
}

func canonicalName(value string) (string, bool) {
	name := strings.TrimSpace(value)
	if name == "" {
		return "", false
	}
	name = strings.TrimSuffix(name, ".")
	if name == "" || len(name) > 253 {
		return "", false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 {
			return "", false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || c == '-' || c == '_' {
				continue
			}
			return "", false
		}
	}
	return strings.ToLower(name), true
}

func normalizeTerms(terms []SPFTerm) ([]SPFTerm, bool) {
	normalized := make([]SPFTerm, len(terms))
	for i, term := range terms {
		value, ok := normalizeTerm(term)
		if !ok {
			return nil, false
		}
		normalized[i] = value
	}
	return normalized, true
}

func normalizeTerm(term SPFTerm) (SPFTerm, bool) {
	switch term.Qualifier {
	case "", "+", "-", "~", "?":
	default:
		return SPFTerm{}, false
	}

	kind := term.Kind
	value := strings.TrimSpace(term.Value)
	normalized := SPFTerm{Kind: kind, Qualifier: term.Qualifier}

	switch kind {
	case "all":
		if value != "" {
			return SPFTerm{}, false
		}
	case "ip4", "ip6":
		prefix, ok := parseIPPrefix(value, kind == "ip4")
		if !ok {
			return SPFTerm{}, false
		}
		normalized.Value = prefix.String()
	case "a", "mx":
		if value == "" {
			break
		}
		host, bits, ok := splitValueBits(value)
		if !ok || host == "" {
			return SPFTerm{}, false
		}
		name, ok := canonicalName(host)
		if !ok {
			return SPFTerm{}, false
		}
		if bits >= 0 {
			normalized.Value = name + "/" + strconv.Itoa(bits)
		} else {
			normalized.Value = name
		}
	case "exists":
		if value == "" {
			break
		}
		name, ok := canonicalName(value)
		if !ok {
			return SPFTerm{}, false
		}
		normalized.Value = name
	case "include", "redirect":
		name, ok := canonicalName(value)
		if !ok {
			return SPFTerm{}, false
		}
		normalized.Value = name
	default:
		return SPFTerm{}, false
	}
	return normalized, true
}

func splitValueBits(value string) (string, int, bool) {
	index := strings.LastIndexByte(value, '/')
	if index < 0 {
		return value, -1, true
	}
	bits, err := strconv.Atoi(value[index+1:])
	if err != nil || bits < 0 || bits > 128 {
		return "", 0, false
	}
	return value[:index], bits, true
}

func normalizeAddresses(addrs []string) ([]string, bool) {
	normalized := make([]string, len(addrs))
	for i, raw := range addrs {
		address, ok := parseAddress(raw)
		if !ok {
			return nil, false
		}
		normalized[i] = address.String()
	}
	return normalized, true
}

func normalizePolicy(policy DMARCPolicy) (DMARCPolicy, bool) {
	switch policy.Policy {
	case PolicyNone, PolicyQuarantine, PolicyReject:
	default:
		return DMARCPolicy{}, false
	}
	switch policy.SubdomainPolicy {
	case "", PolicyNone, PolicyQuarantine, PolicyReject:
	default:
		return DMARCPolicy{}, false
	}
	if policy.Pct < 0 || policy.Pct > 100 {
		return DMARCPolicy{}, false
	}
	switch policy.ADKIM {
	case "":
		policy.ADKIM = "r"
	case "r", "s":
	default:
		return DMARCPolicy{}, false
	}
	switch policy.ASPF {
	case "":
		policy.ASPF = "r"
	case "r", "s":
	default:
		return DMARCPolicy{}, false
	}
	return policy, true
}

func duplicateKey(dst map[string]struct{}, key string) bool {
	if _, exists := dst[key]; exists {
		return true
	}
	dst[key] = struct{}{}
	return false
}

func restoreRecords(in map[string][][]SPFTerm) (map[string][][]SPFTerm, bool) {
	out := make(map[string][][]SPFTerm, len(in))
	seen := make(map[string]struct{}, len(in))
	for raw, records := range in {
		domain, ok := canonicalName(raw)
		if !ok || len(records) == 0 || duplicateKey(seen, domain) {
			return nil, false
		}
		copied := make([][]SPFTerm, len(records))
		for i, terms := range records {
			normalized, ok := normalizeTerms(terms)
			if !ok {
				return nil, false
			}
			copied[i] = normalized
		}
		out[domain] = copied
	}
	return out, true
}

func restoreHosts(in map[string][]string) (map[string][]string, bool) {
	out := make(map[string][]string, len(in))
	seen := make(map[string]struct{}, len(in))
	for raw, addrs := range in {
		host, ok := canonicalName(raw)
		if !ok || duplicateKey(seen, host) {
			return nil, false
		}
		normalized, ok := normalizeAddresses(addrs)
		if !ok {
			return nil, false
		}
		out[host] = normalized
	}
	return out, true
}

func restoreMX(in map[string][]string) (map[string][]string, bool) {
	out := make(map[string][]string, len(in))
	seen := make(map[string]struct{}, len(in))
	for raw, hosts := range in {
		domain, ok := canonicalName(raw)
		if !ok || duplicateKey(seen, domain) {
			return nil, false
		}
		normalized := make([]string, len(hosts))
		for i, host := range hosts {
			name, ok := canonicalName(host)
			if !ok {
				return nil, false
			}
			normalized[i] = name
		}
		out[domain] = normalized
	}
	return out, true
}

func restoreOrgs(in map[string]string) (map[string]string, bool) {
	out := make(map[string]string, len(in))
	seen := make(map[string]struct{}, len(in))
	for rawDomain, rawOrg := range in {
		domain, ok := canonicalName(rawDomain)
		if !ok || duplicateKey(seen, domain) {
			return nil, false
		}
		org, ok := canonicalName(rawOrg)
		if !ok {
			return nil, false
		}
		out[domain] = org
	}
	return out, true
}

func restorePolicies(in map[string]DMARCPolicy) (map[string]DMARCPolicy, bool) {
	out := make(map[string]DMARCPolicy, len(in))
	seen := make(map[string]struct{}, len(in))
	for raw, policy := range in {
		domain, ok := canonicalName(raw)
		if !ok || duplicateKey(seen, domain) {
			return nil, false
		}
		normalized, ok := normalizePolicy(policy)
		if !ok {
			return nil, false
		}
		out[domain] = normalized
	}
	return out, true
}
