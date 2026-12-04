package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// FederatedAccountProvisioner owns trusted issuers, domain claims, group
// role mappings and provisioned accounts.
type FederatedAccountProvisioner struct {
	cfg ProvisionConfig
}

// NewFederatedAccountProvisioner builds an empty provisioner.
func NewFederatedAccountProvisioner(cfg ProvisionConfig) (*FederatedAccountProvisioner, error) {
	return &FederatedAccountProvisioner{cfg: cfg}, nil
}

// Config returns the limits the provisioner was built with.
func (p *FederatedAccountProvisioner) Config() ProvisionConfig {
	return p.cfg
}

// TrustIssuer adds one trusted assertion issuer.
func (p *FederatedAccountProvisioner) TrustIssuer(issuer string) error {
	return errNotImplemented
}

// ClaimDomain binds one verified email domain to a tenant.
func (p *FederatedAccountProvisioner) ClaimDomain(tenantID, domain string) error {
	return errNotImplemented
}

// SetGroupRole maps one asserted group to a role inside a tenant.
func (p *FederatedAccountProvisioner) SetGroupRole(tenantID, groupID, role string) error {
	return errNotImplemented
}

// Provision settles one first-login assertion for a tenant.
func (p *FederatedAccountProvisioner) Provision(tenantID string, assertion Assertion, requestID string) (AccountView, error) {
	return AccountView{}, errNotImplemented
}

// Lookup finds one account by tenant, issuer and subject.
func (p *FederatedAccountProvisioner) Lookup(tenantID, issuer, subject string) (AccountView, bool) {
	return AccountView{}, false
}

// Suspend moves an active account to the suspended state.
func (p *FederatedAccountProvisioner) Suspend(tenantID, accountID, reason string) error {
	return errNotImplemented
}

// Reinstate moves a suspended account back to the active state.
func (p *FederatedAccountProvisioner) Reinstate(tenantID, accountID string) error {
	return errNotImplemented
}

// Deprovision retires an account and releases its seat.
func (p *FederatedAccountProvisioner) Deprovision(tenantID, accountID string) error {
	return errNotImplemented
}

// SeatUsage reports the seat budget of one tenant.
func (p *FederatedAccountProvisioner) SeatUsage(tenantID string) SeatUsage {
	return SeatUsage{}
}

// ListByTenant returns every account of one tenant in account order.
func (p *FederatedAccountProvisioner) ListByTenant(tenantID string) []AccountView {
	return nil
}

// Snapshot exports issuers, domain claims, mappings, accounts and counters.
func (p *FederatedAccountProvisioner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole provisioner state from a snapshot.
func (p *FederatedAccountProvisioner) Restore(data []byte) error {
	return errNotImplemented
}
