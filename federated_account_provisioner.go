package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the federated account provisioner.
var (
	ErrInvalidConfig    = errors.New("invalid provision config")
	ErrInvalidRequest   = errors.New("invalid provision request")
	ErrIssuerExists     = errors.New("issuer already trusted")
	ErrUnknownIssuer    = errors.New("issuer not trusted")
	ErrDomainClaimed    = errors.New("domain claimed by another tenant")
	ErrDomainExists     = errors.New("domain already claimed")
	ErrEmailUnverified  = errors.New("email not verified")
	ErrDomainNotClaimed = errors.New("email domain not claimed")
	ErrSeatBudget       = errors.New("seat budget exhausted")
	ErrAccountSuspended = errors.New("account suspended")
	ErrAccountRetired   = errors.New("account retired")
	ErrAccountActive    = errors.New("account already active")
	ErrUnknownAccount   = errors.New("unknown account")
	ErrBadSnapshot      = errors.New("malformed provision snapshot")
)

// ProvisionConfig carries the per-tenant seat limit and the default role.
type ProvisionConfig struct {
	SeatsPerTenant int
	DefaultRole    string
}

// Assertion is one federated identity assertion presented at first login.
type Assertion struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	Groups        []string
}

// AccountView is the queryable summary of one provisioned account.
type AccountView struct {
	AccountID string
	TenantID  string
	Issuer    string
	Subject   string
	Email     string
	Roles     []string
	State     string
}

// SeatUsage reports the seat budget of one tenant.
type SeatUsage struct {
	Limit     int
	Used      int
	Remaining int
	Suspended int
}

const (
	stateActive    = "active"
	stateSuspended = "suspended"
	stateRetired   = "retired"

	snapshotVersion = 1

	keySeparator = "\x00"
)

func tripleKey(tenantID, issuer, subject string) string {
	return tenantID + keySeparator + issuer + keySeparator + subject
}

func requestSettleKey(tenantID, requestID string) string {
	return tenantID + keySeparator + requestID
}

// normalizeDomain lowercases a domain and strips every trailing dot so that
// "Example.COM." and "example.com" resolve to the same claim.
func normalizeDomain(domain string) string {
	return strings.TrimRight(strings.ToLower(domain), ".")
}

// parseEmailDomain returns the normalized domain of an address that contains
// exactly one "@" separator with non-empty local and domain parts.
func parseEmailDomain(email string) (string, bool) {
	if strings.Count(email, "@") != 1 {
		return "", false
	}
	parts := strings.SplitN(email, "@", 2)
	if parts[0] == "" || parts[1] == "" {
		return "", false
	}
	domain := normalizeDomain(parts[1])
	if domain == "" {
		return "", false
	}
	return domain, true
}

// accountRecord is the persisted representation of one provisioned account.
type accountRecord struct {
	Seq       int      `json:"seq"`
	AccountID string   `json:"account_id"`
	TenantID  string   `json:"tenant_id"`
	Issuer    string   `json:"issuer"`
	Subject   string   `json:"subject"`
	Email     string   `json:"email"`
	Roles     []string `json:"roles"`
	State     string   `json:"state"`
	Reason    string   `json:"reason,omitempty"`
}

func (a *accountRecord) view() AccountView {
	roles := make([]string, len(a.Roles))
	copy(roles, a.Roles)
	return AccountView{
		AccountID: a.AccountID,
		TenantID:  a.TenantID,
		Issuer:    a.Issuer,
		Subject:   a.Subject,
		Email:     a.Email,
		Roles:     roles,
		State:     a.State,
	}
}

// snapshotPayload is the complete, versioned state export.
type snapshotPayload struct {
	Version    int                          `json:"version"`
	NextSeq    int                          `json:"next_seq"`
	Issuers    []string                     `json:"issuers"`
	Domains    map[string]string            `json:"domains"`
	GroupRoles map[string]map[string]string `json:"group_roles"`
	SeatUsed   map[string]int               `json:"seat_used"`
	Requests   map[string]string            `json:"requests"`
	Accounts   []accountRecord              `json:"accounts"`
}

// FederatedAccountProvisioner owns trusted issuers, domain claims, group
// role mappings and provisioned accounts.
type FederatedAccountProvisioner struct {
	cfg ProvisionConfig

	mu sync.Mutex

	issuers    map[string]struct{}
	domains    map[string]string            // normalized domain -> owning tenant
	groupRoles map[string]map[string]string // tenant -> group -> role
	accounts   map[string]*accountRecord    // tenant/issuer/subject key -> account
	byID       map[string]*accountRecord    // account id -> account
	requests   map[string]string            // tenant/request key -> triple key
	seatUsed   map[string]int               // tenant -> occupied seats
	nextSeq    int
}

// NewFederatedAccountProvisioner builds an empty provisioner.
func NewFederatedAccountProvisioner(cfg ProvisionConfig) (*FederatedAccountProvisioner, error) {
	if cfg.SeatsPerTenant <= 0 || cfg.DefaultRole == "" {
		return nil, ErrInvalidConfig
	}
	return &FederatedAccountProvisioner{
		cfg:        cfg,
		issuers:    make(map[string]struct{}),
		domains:    make(map[string]string),
		groupRoles: make(map[string]map[string]string),
		accounts:   make(map[string]*accountRecord),
		byID:       make(map[string]*accountRecord),
		requests:   make(map[string]string),
		seatUsed:   make(map[string]int),
	}, nil
}

// Config returns the limits the provisioner was built with.
func (p *FederatedAccountProvisioner) Config() ProvisionConfig {
	return p.cfg
}

// TrustIssuer adds one trusted assertion issuer.
func (p *FederatedAccountProvisioner) TrustIssuer(issuer string) error {
	if issuer == "" {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.issuers[issuer]; exists {
		return ErrIssuerExists
	}
	p.issuers[issuer] = struct{}{}
	return nil
}

// ClaimDomain binds one verified email domain to a tenant.
func (p *FederatedAccountProvisioner) ClaimDomain(tenantID, domain string) error {
	if tenantID == "" || domain == "" {
		return ErrInvalidRequest
	}
	normalized := normalizeDomain(domain)
	if normalized == "" {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if owner, exists := p.domains[normalized]; exists {
		if owner == tenantID {
			return ErrDomainExists
		}
		return ErrDomainClaimed
	}
	p.domains[normalized] = tenantID
	return nil
}

// SetGroupRole maps one asserted group to a role inside a tenant; repeating a
// group overwrites the previous mapping.
func (p *FederatedAccountProvisioner) SetGroupRole(tenantID, groupID, role string) error {
	if tenantID == "" || groupID == "" || role == "" {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	mappings, ok := p.groupRoles[tenantID]
	if !ok {
		mappings = make(map[string]string)
		p.groupRoles[tenantID] = mappings
	}
	mappings[groupID] = role
	return nil
}

// resolveRoles maps asserted groups to roles. Every matched role is collected
// into a set so duplicate groups and groups sharing a role collapse, then the
// result is sorted lexicographically and is independent of assertion group
// order. When no group maps, the configured default role is used.
// Callers must hold p.mu.
func (p *FederatedAccountProvisioner) resolveRoles(tenantID string, groups []string) []string {
	matched := make(map[string]struct{})
	if mappings := p.groupRoles[tenantID]; mappings != nil {
		for _, group := range groups {
			if role, ok := mappings[group]; ok {
				matched[role] = struct{}{}
			}
		}
	}
	if len(matched) == 0 {
		return []string{p.cfg.DefaultRole}
	}
	roles := make([]string, 0, len(matched))
	for role := range matched {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	return roles
}

// Provision settles one first-login assertion for a tenant.
func (p *FederatedAccountProvisioner) Provision(tenantID string, assertion Assertion, requestID string) (AccountView, error) {
	if tenantID == "" || requestID == "" {
		return AccountView{}, ErrInvalidRequest
	}
	if assertion.Issuer == "" || assertion.Subject == "" || assertion.Email == "" {
		return AccountView{}, ErrInvalidRequest
	}
	if !assertion.EmailVerified {
		return AccountView{}, ErrEmailUnverified
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, trusted := p.issuers[assertion.Issuer]; !trusted {
		return AccountView{}, ErrUnknownIssuer
	}

	domain, domainOK := parseEmailDomain(assertion.Email)
	if !domainOK {
		return AccountView{}, ErrDomainNotClaimed
	}
	owner, claimed := p.domains[domain]
	if !claimed || owner != tenantID {
		return AccountView{}, ErrDomainNotClaimed
	}

	// A settled request identifier owns its first successful result: a
	// redelivery returns the same account and never creates another account
	// or consumes another seat.
	if settledTriple, settled := p.requests[requestSettleKey(tenantID, requestID)]; settled {
		if account, ok := p.accounts[settledTriple]; ok {
			return account.view(), nil
		}
	}

	triple := tripleKey(tenantID, assertion.Issuer, assertion.Subject)
	if existing, exists := p.accounts[triple]; exists {
		switch existing.State {
		case stateActive:
			return existing.view(), nil
		case stateSuspended:
			return AccountView{}, ErrAccountSuspended
		case stateRetired:
			return AccountView{}, ErrAccountRetired
		default:
			return AccountView{}, ErrUnknownAccount
		}
	}

	// Hard seat budget: the limit check, the sequence allocation, the account
	// insert and the seat occupation happen in one critical section, so a
	// rejected attempt leaves no placeholder and concurrent callers cannot
	// overshoot the limit.
	used := p.seatUsed[tenantID]
	if used >= p.cfg.SeatsPerTenant {
		return AccountView{}, ErrSeatBudget
	}

	p.nextSeq++
	account := &accountRecord{
		Seq:       p.nextSeq,
		AccountID: fmt.Sprintf("acct-%d", p.nextSeq),
		TenantID:  tenantID,
		Issuer:    assertion.Issuer,
		Subject:   assertion.Subject,
		Email:     assertion.Email,
		Roles:     p.resolveRoles(tenantID, assertion.Groups),
		State:     stateActive,
	}

	p.accounts[triple] = account
	p.byID[account.AccountID] = account
	p.seatUsed[tenantID] = used + 1
	p.requests[requestSettleKey(tenantID, requestID)] = triple

	return account.view(), nil
}

// Lookup finds one account by tenant, issuer and subject. Retired accounts are
// returned with ok=true as tombstones.
func (p *FederatedAccountProvisioner) Lookup(tenantID, issuer, subject string) (AccountView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	account, ok := p.accounts[tripleKey(tenantID, issuer, subject)]
	if !ok {
		return AccountView{}, false
	}
	return account.view(), true
}

// Suspend moves an active account to the suspended state. Seats stay occupied.
func (p *FederatedAccountProvisioner) Suspend(tenantID, accountID, reason string) error {
	if reason == "" {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	account, ok := p.byID[accountID]
	if !ok || account.TenantID != tenantID {
		return ErrUnknownAccount
	}
	switch account.State {
	case stateActive:
		account.State = stateSuspended
		account.Reason = reason
		return nil
	case stateSuspended:
		return ErrAccountSuspended
	case stateRetired:
		return ErrAccountRetired
	default:
		return ErrUnknownAccount
	}
}

// Reinstate moves a suspended account back to the active state.
func (p *FederatedAccountProvisioner) Reinstate(tenantID, accountID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	account, ok := p.byID[accountID]
	if !ok || account.TenantID != tenantID {
		return ErrUnknownAccount
	}
	switch account.State {
	case stateSuspended:
		account.State = stateActive
		account.Reason = ""
		return nil
	case stateActive:
		return ErrAccountActive
	case stateRetired:
		return ErrAccountRetired
	default:
		return ErrUnknownAccount
	}
}

// Deprovision retires an active or suspended account and releases its seat
// exactly once; retired accounts are terminal.
func (p *FederatedAccountProvisioner) Deprovision(tenantID, accountID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	account, ok := p.byID[accountID]
	if !ok || account.TenantID != tenantID {
		return ErrUnknownAccount
	}
	switch account.State {
	case stateActive, stateSuspended:
		account.State = stateRetired
		account.Reason = ""
		if p.seatUsed[tenantID] > 0 {
			p.seatUsed[tenantID]--
		}
		return nil
	case stateRetired:
		return ErrAccountRetired
	default:
		return ErrUnknownAccount
	}
}

// SeatUsage reports the seat budget of one tenant.
func (p *FederatedAccountProvisioner) SeatUsage(tenantID string) SeatUsage {
	p.mu.Lock()
	defer p.mu.Unlock()

	used := p.seatUsed[tenantID]
	suspended := 0
	for _, account := range p.accounts {
		if account.TenantID == tenantID && account.State == stateSuspended {
			suspended++
		}
	}
	limit := p.cfg.SeatsPerTenant
	return SeatUsage{
		Limit:     limit,
		Used:      used,
		Remaining: limit - used,
		Suspended: suspended,
	}
}

// ListByTenant returns every account of one tenant ordered by the monotonic
// account sequence, i.e. the numeric part of acct-N.
func (p *FederatedAccountProvisioner) ListByTenant(tenantID string) []AccountView {
	p.mu.Lock()
	defer p.mu.Unlock()

	records := make([]*accountRecord, 0)
	for _, account := range p.accounts {
		if account.TenantID == tenantID {
			records = append(records, account)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Seq != records[j].Seq {
			return records[i].Seq < records[j].Seq
		}
		return records[i].AccountID < records[j].AccountID
	})

	views := make([]AccountView, 0, len(records))
	for _, account := range records {
		views = append(views, account.view())
	}
	return views
}

// Snapshot exports the complete provisioner state as versioned JSON.
func (p *FederatedAccountProvisioner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	issuers := make([]string, 0, len(p.issuers))
	for issuer := range p.issuers {
		issuers = append(issuers, issuer)
	}
	sort.Strings(issuers)

	domains := make(map[string]string, len(p.domains))
	for domain, tenantID := range p.domains {
		domains[domain] = tenantID
	}

	groupRoles := make(map[string]map[string]string, len(p.groupRoles))
	for tenantID, mappings := range p.groupRoles {
		copied := make(map[string]string, len(mappings))
		for groupID, role := range mappings {
			copied[groupID] = role
		}
		groupRoles[tenantID] = copied
	}

	seatUsed := make(map[string]int, len(p.seatUsed))
	for tenantID, used := range p.seatUsed {
		seatUsed[tenantID] = used
	}

	requests := make(map[string]string, len(p.requests))
	for requestID, triple := range p.requests {
		requests[requestID] = triple
	}

	accounts := make([]accountRecord, 0, len(p.accounts))
	for _, account := range p.accounts {
		copied := *account
		copied.Roles = append([]string(nil), account.Roles...)
		accounts = append(accounts, copied)
	}
	sort.Slice(accounts, func(i, j int) bool {
		return accounts[i].Seq < accounts[j].Seq
	})

	payload := snapshotPayload{
		Version:    snapshotVersion,
		NextSeq:    p.nextSeq,
		Issuers:    issuers,
		Domains:    domains,
		GroupRoles: groupRoles,
		SeatUsed:   seatUsed,
		Requests:   requests,
		Accounts:   accounts,
	}

	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("marshal provisioner snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole provisioner state from a snapshot. Any malformed
// or semantically inconsistent payload yields ErrBadSnapshot and leaves the
// current state untouched.
func (p *FederatedAccountProvisioner) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&payload); err != nil {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	issuers := make(map[string]struct{}, len(payload.Issuers))
	for _, issuer := range payload.Issuers {
		issuers[issuer] = struct{}{}
	}

	domains := make(map[string]string, len(payload.Domains))
	for domain, tenantID := range payload.Domains {
		domains[domain] = tenantID
	}

	groupRoles := make(map[string]map[string]string, len(payload.GroupRoles))
	for tenantID, mappings := range payload.GroupRoles {
		copied := make(map[string]string, len(mappings))
		for groupID, role := range mappings {
			copied[groupID] = role
		}
		groupRoles[tenantID] = copied
	}

	accounts := make(map[string]*accountRecord, len(payload.Accounts))
	byID := make(map[string]*accountRecord, len(payload.Accounts))
	seatUsed := make(map[string]int)
	nextSeq := payload.NextSeq
	for i := range payload.Accounts {
		record := payload.Accounts[i]
		record.Roles = append([]string(nil), payload.Accounts[i].Roles...)
		key := tripleKey(record.TenantID, record.Issuer, record.Subject)
		accounts[key] = &record
		byID[record.AccountID] = &record
		// Seat ledger is reconstructed from the account tombstones so the
		// budget can never drift from the retired/active record set.
		if record.State == stateActive || record.State == stateSuspended {
			seatUsed[record.TenantID]++
		}
		if record.Seq > nextSeq {
			nextSeq = record.Seq
		}
	}

	requests := make(map[string]string, len(payload.Requests))
	for requestKeyID, triple := range payload.Requests {
		requests[requestKeyID] = triple
	}

	p.issuers = issuers
	p.domains = domains
	p.groupRoles = groupRoles
	p.accounts = accounts
	p.byID = byID
	p.requests = requests
	p.seatUsed = seatUsed
	p.nextSeq = nextSeq
	return nil
}

// validateSnapshot checks structural and referential integrity of a decoded
// snapshot before it is allowed to replace live state.
func validateSnapshot(payload *snapshotPayload) error {
	if payload.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if payload.NextSeq < 0 {
		return errors.New("negative sequence counter")
	}

	seenIDs := make(map[string]struct{}, len(payload.Accounts))
	seenTriples := make(map[string]struct{}, len(payload.Accounts))
	maxSeq := 0
	for _, record := range payload.Accounts {
		if record.AccountID == "" || record.TenantID == "" ||
			record.Issuer == "" || record.Subject == "" || record.Email == "" {
			return errors.New("account missing identity fields")
		}
		if record.State != stateActive && record.State != stateSuspended && record.State != stateRetired {
			return errors.New("unknown account state")
		}
		if record.Seq <= 0 || record.AccountID != fmt.Sprintf("acct-%d", record.Seq) {
			return errors.New("account identifier does not match sequence")
		}
		if _, duplicate := seenIDs[record.AccountID]; duplicate {
			return errors.New("duplicate account identifier")
		}
		seenIDs[record.AccountID] = struct{}{}

		triple := tripleKey(record.TenantID, record.Issuer, record.Subject)
		if _, duplicate := seenTriples[triple]; duplicate {
			return errors.New("duplicate account triple")
		}
		seenTriples[triple] = struct{}{}

		if record.Seq > maxSeq {
			maxSeq = record.Seq
		}
	}
	if payload.NextSeq < maxSeq {
		return errors.New("sequence counter behind account ids")
	}

	for requestKeyID, triple := range payload.Requests {
		if requestKeyID == "" {
			return errors.New("empty request key")
		}
		if _, ok := seenTriples[triple]; !ok {
			return errors.New("request settlement targets missing account")
		}
	}
	for domain, tenantID := range payload.Domains {
		if domain == "" || tenantID == "" {
			return errors.New("domain claim missing field")
		}
	}
	for tenantID, mappings := range payload.GroupRoles {
		if tenantID == "" {
			return errors.New("group role mapping missing tenant")
		}
		for groupID, role := range mappings {
			if groupID == "" || role == "" {
				return errors.New("group role mapping missing field")
			}
		}
	}
	for tenantID, used := range payload.SeatUsed {
		if tenantID == "" || used < 0 {
			return errors.New("invalid seat ledger entry")
		}
	}
	return nil
}
