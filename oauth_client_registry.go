package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the OAuth client registry.
var (
	ErrInvalidRequest     = errors.New("invalid client registration request")
	ErrInvalidConfig      = errors.New("invalid client registry config")
	ErrClientExists       = errors.New("client already registered")
	ErrClientNotFound     = errors.New("client not found")
	ErrClientSuspended    = errors.New("client suspended")
	ErrClientRetired      = errors.New("client retired")
	ErrTenantQuota        = errors.New("tenant client quota exceeded")
	ErrSecretMismatch     = errors.New("client secret mismatch")
	ErrSecretExpired      = errors.New("client secret expired")
	ErrGenerationConflict = errors.New("client secret generation conflict")
	ErrBadSnapshot        = errors.New("malformed client registry snapshot")
)

// Client states.
const (
	ClientActive    = "active"
	ClientSuspended = "suspended"
	ClientRetired   = "retired"
)

// Client types.
const (
	ClientTypeWeb    = "web"
	ClientTypeNative = "native"
)

// ClientRegistryConfig carries tenant quota, redirect cap and secret overlap.
type ClientRegistryConfig struct {
	MaxClientsPerTenant int
	MaxRedirectURIs     int
	SecretOverlap       time.Duration
}

// ClientRegistration is the metadata supplied for one dynamic registration.
type ClientRegistration struct {
	Name         string
	ClientType   string
	GrantTypes   []string
	RedirectURIs []string
}

// ClientRecord is the queryable state of one registered client.
type ClientRecord struct {
	TenantID         string
	ClientID         string
	Name             string
	ClientType       string
	GrantTypes       []string
	RedirectURIs     []string
	State            string
	SecretGeneration int
	CreatedAt        time.Time
}

// SecretIssue is returned when a client secret is created or rotated.
type SecretIssue struct {
	TenantID           string
	ClientID           string
	Secret             string
	Generation         int
	PreviousValidUntil time.Time
}

// RegistrationResult pairs the client record with its first secret.
type RegistrationResult struct {
	Client ClientRecord
	Secret SecretIssue
}

// AuthDecision reports which client generation authenticated.
type AuthDecision struct {
	TenantID   string
	ClientID   string
	Generation int
}

// OAuthClientRegistry owns tenants, dynamic clients and secret generations.
type OAuthClientRegistry struct {
	cfg ClientRegistryConfig
	now time.Time
	mu  sync.Mutex
}

// NewOAuthClientRegistry builds an empty registry with the given limits.
func NewOAuthClientRegistry(cfg ClientRegistryConfig) *OAuthClientRegistry {
	return &OAuthClientRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *OAuthClientRegistry) Config() ClientRegistryConfig {
	return r.cfg
}

// SetNow moves the module clock used for secret overlap decisions.
func (r *OAuthClientRegistry) SetNow(now time.Time) {
	r.now = now
}

// Register validates metadata and creates one active client with a first secret.
func (r *OAuthClientRegistry) Register(tenantID string, reg ClientRegistration) (RegistrationResult, error) {
	return RegistrationResult{}, errNotImplemented
}

// Get returns one client record without any secret material.
func (r *OAuthClientRegistry) Get(tenantID, clientID string) (ClientRecord, bool) {
	return ClientRecord{}, false
}

// Suspend moves an active client to the suspended state.
func (r *OAuthClientRegistry) Suspend(tenantID, clientID string) error {
	return errNotImplemented
}

// Resume moves a suspended client back to active.
func (r *OAuthClientRegistry) Resume(tenantID, clientID string) error {
	return errNotImplemented
}

// Retire moves a client to the terminal retired state.
func (r *OAuthClientRegistry) Retire(tenantID, clientID string) error {
	return errNotImplemented
}

// RotateSecret issues the next secret generation after a generation check.
func (r *OAuthClientRegistry) RotateSecret(tenantID, clientID string, expectedGeneration int) (SecretIssue, error) {
	return SecretIssue{}, errNotImplemented
}

// Authenticate checks a client secret against current and overlapping digests.
func (r *OAuthClientRegistry) Authenticate(tenantID, clientID, secret string) (AuthDecision, error) {
	return AuthDecision{}, errNotImplemented
}

// RedirectAllowed reports whether a redirect URI matches one registered value.
func (r *OAuthClientRegistry) RedirectAllowed(tenantID, clientID, redirectURI string) (bool, error) {
	return false, errNotImplemented
}

// TenantClientCount returns the number of non-retired clients of one tenant.
func (r *OAuthClientRegistry) TenantClientCount(tenantID string) int {
	return 0
}

// SweepSecrets drops expired previous secret digests.
func (r *OAuthClientRegistry) SweepSecrets() int {
	return 0
}

// Snapshot exports clients, normalized redirect URIs and secret digests.
func (r *OAuthClientRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *OAuthClientRegistry) Restore(data []byte) error {
	return errNotImplemented
}
