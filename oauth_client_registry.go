package task

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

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

const (
	grantAuthorizationCode = "authorization_code"
	grantClientCredentials = "client_credentials"
	grantRefreshToken      = "refresh_token"

	clientSnapshotVersion = 1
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

type clientKey struct {
	tenantID string
	clientID string
}

type secretDigest struct {
	generation int
	digest     []byte
	validUntil *time.Time
}

type registryClient struct {
	tenantID     string
	clientID     string
	sequence     int
	name         string
	clientType   string
	grantTypes   []string
	redirectURIs []string
	state        string
	generation   int
	createdAt    time.Time
	secrets      []secretDigest
}

type snapshotPayload struct {
	Version       int              `json:"version"`
	Clients       []snapshotClient `json:"clients"`
	NextSequences map[string]int   `json:"next_sequences"`
}

type snapshotClient struct {
	TenantID     string           `json:"tenant_id"`
	ClientID     string           `json:"client_id"`
	Sequence     int              `json:"sequence"`
	Name         string           `json:"name"`
	ClientType   string           `json:"client_type"`
	GrantTypes   []string         `json:"grant_types"`
	RedirectURIs []string         `json:"redirect_uris"`
	State        string           `json:"state"`
	Generation   int              `json:"generation"`
	CreatedAt    time.Time        `json:"created_at"`
	Secrets      []snapshotSecret `json:"secrets"`
}

type snapshotSecret struct {
	Generation int        `json:"generation"`
	Digest     string     `json:"digest"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
}

// OAuthClientRegistry owns tenants, dynamic clients and secret generations.
type OAuthClientRegistry struct {
	cfg       ClientRegistryConfig
	now       time.Time
	mu        sync.Mutex
	clients   map[clientKey]*registryClient
	tenantSeq map[string]int
}

// NewOAuthClientRegistry builds an empty registry with the given limits.
func NewOAuthClientRegistry(cfg ClientRegistryConfig) *OAuthClientRegistry {
	return &OAuthClientRegistry{
		cfg:       cfg,
		clients:   make(map[clientKey]*registryClient),
		tenantSeq: make(map[string]int),
	}
}

// Config returns the limits the registry was built with.
func (r *OAuthClientRegistry) Config() ClientRegistryConfig {
	return r.cfg
}

// SetNow moves the module clock used for secret overlap decisions.
func (r *OAuthClientRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}

// Register validates metadata and creates one active client with a first secret.
func (r *OAuthClientRegistry) Register(tenantID string, reg ClientRegistration) (RegistrationResult, error) {
	if !validConfig(r.cfg) {
		return RegistrationResult{}, ErrInvalidConfig
	}
	if tenantID == "" {
		return RegistrationResult{}, ErrInvalidRequest
	}

	grantTypes, redirectURIs, err := validateRegistration(reg, r.cfg)
	if err != nil {
		return RegistrationResult{}, err
	}

	secret, digest, err := newSecret()
	if err != nil {
		return RegistrationResult{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if tenantClientCountLocked(r.clients, tenantID) >= r.cfg.MaxClientsPerTenant {
		return RegistrationResult{}, ErrTenantQuota
	}
	if r.clients == nil {
		r.clients = make(map[clientKey]*registryClient)
	}
	if r.tenantSeq == nil {
		r.tenantSeq = make(map[string]int)
	}

	sequence := r.tenantSeq[tenantID]
	if sequence < 1 {
		sequence = 1
	}
	clientID := makeClientID(tenantID, sequence)
	r.tenantSeq[tenantID] = sequence + 1

	client := &registryClient{
		tenantID:     tenantID,
		clientID:     clientID,
		sequence:     sequence,
		name:         reg.Name,
		clientType:   reg.ClientType,
		grantTypes:   grantTypes,
		redirectURIs: redirectURIs,
		state:        ClientActive,
		generation:   1,
		createdAt:    r.now,
		secrets: []secretDigest{{
			generation: 1,
			digest:     digest,
		}},
	}
	r.clients[clientKey{tenantID: tenantID, clientID: clientID}] = client

	issue := SecretIssue{
		TenantID:   tenantID,
		ClientID:   clientID,
		Secret:     secret,
		Generation: 1,
	}
	return RegistrationResult{
		Client: client.record(),
		Secret: issue,
	}, nil
}

// Get returns one client record without any secret material.
func (r *OAuthClientRegistry) Get(tenantID, clientID string) (ClientRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	client, ok := r.clients[clientKey{tenantID: tenantID, clientID: clientID}]
	if !ok {
		return ClientRecord{}, false
	}
	return client.record(), true
}

// Suspend moves an active client to the suspended state.
func (r *OAuthClientRegistry) Suspend(tenantID, clientID string) error {
	if tenantID == "" || clientID == "" {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	client, ok := r.clients[clientKey{tenantID: tenantID, clientID: clientID}]
	if !ok {
		return ErrClientNotFound
	}
	switch client.state {
	case ClientRetired:
		return ErrClientRetired
	case ClientSuspended:
		return nil
	case ClientActive:
		client.state = ClientSuspended
		return nil
	default:
		return ErrClientNotFound
	}
}

// Resume moves a suspended client back to active.
func (r *OAuthClientRegistry) Resume(tenantID, clientID string) error {
	if tenantID == "" || clientID == "" {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	client, ok := r.clients[clientKey{tenantID: tenantID, clientID: clientID}]
	if !ok {
		return ErrClientNotFound
	}
	switch client.state {
	case ClientRetired:
		return ErrClientRetired
	case ClientActive:
		return nil
	case ClientSuspended:
		client.state = ClientActive
		return nil
	default:
		return ErrClientNotFound
	}
}

// Retire moves a client to the terminal retired state.
func (r *OAuthClientRegistry) Retire(tenantID, clientID string) error {
	if tenantID == "" || clientID == "" {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	client, ok := r.clients[clientKey{tenantID: tenantID, clientID: clientID}]
	if !ok {
		return ErrClientNotFound
	}
	if client.state == ClientRetired {
		return nil
	}
	client.state = ClientRetired
	return nil
}

// RotateSecret issues the next secret generation after a generation check.
func (r *OAuthClientRegistry) RotateSecret(tenantID, clientID string, expectedGeneration int) (SecretIssue, error) {
	if !validConfig(r.cfg) {
		return SecretIssue{}, ErrInvalidConfig
	}
	if tenantID == "" || clientID == "" {
		return SecretIssue{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	client, ok := r.clients[clientKey{tenantID: tenantID, clientID: clientID}]
	if !ok {
		return SecretIssue{}, ErrClientNotFound
	}
	switch client.state {
	case ClientRetired:
		return SecretIssue{}, ErrClientRetired
	case ClientSuspended:
		return SecretIssue{}, ErrClientSuspended
	case ClientActive:
	default:
		return SecretIssue{}, ErrClientNotFound
	}
	if expectedGeneration != client.generation {
		return SecretIssue{}, ErrGenerationConflict
	}

	var secret string
	var digest []byte
	for {
		var err error
		secret, digest, err = newSecret()
		if err != nil {
			return SecretIssue{}, err
		}
		if !containsDigest(client.secrets, digest) {
			break
		}
	}

	previousValidUntil := r.now.Add(r.cfg.SecretOverlap)
	for i := range client.secrets {
		cutoff := r.now
		if client.secrets[i].generation == client.generation {
			cutoff = previousValidUntil
		} else if client.secrets[i].validUntil != nil && client.secrets[i].validUntil.Before(r.now) {
			cutoff = *client.secrets[i].validUntil
		}
		copyCutoff := cutoff
		client.secrets[i].validUntil = &copyCutoff
	}

	client.generation++
	client.secrets = append(client.secrets, secretDigest{
		generation: client.generation,
		digest:     digest,
	})

	return SecretIssue{
		TenantID:           tenantID,
		ClientID:           clientID,
		Secret:             secret,
		Generation:         client.generation,
		PreviousValidUntil: previousValidUntil,
	}, nil
}

// Authenticate checks a client secret against current and overlapping digests.
func (r *OAuthClientRegistry) Authenticate(tenantID, clientID, secret string) (AuthDecision, error) {
	if tenantID == "" || clientID == "" {
		return AuthDecision{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	client, ok := r.clients[clientKey{tenantID: tenantID, clientID: clientID}]
	if !ok {
		return AuthDecision{}, ErrSecretMismatch
	}
	switch client.state {
	case ClientRetired:
		return AuthDecision{}, ErrClientRetired
	case ClientSuspended:
		return AuthDecision{}, ErrClientSuspended
	case ClientActive:
	default:
		return AuthDecision{}, ErrSecretMismatch
	}
	if secret == "" {
		return AuthDecision{}, ErrSecretMismatch
	}

	digest := sha256.Sum256([]byte(secret))
	previousGeneration := 0
	for _, entry := range client.secrets {
		if entry.generation < client.generation && entry.generation > previousGeneration {
			previousGeneration = entry.generation
		}
	}
	for i := len(client.secrets) - 1; i >= 0; i-- {
		entry := &client.secrets[i]
		if !hmac.Equal(entry.digest, digest[:]) {
			continue
		}
		if entry.generation != client.generation && entry.generation != previousGeneration {
			return AuthDecision{}, ErrSecretExpired
		}
		if entry.validUntil != nil && !r.now.Before(*entry.validUntil) {
			return AuthDecision{}, ErrSecretExpired
		}
		return AuthDecision{
			TenantID:   tenantID,
			ClientID:   clientID,
			Generation: entry.generation,
		}, nil
	}
	return AuthDecision{}, ErrSecretMismatch
}

// RedirectAllowed reports whether a redirect URI matches one registered value.
func (r *OAuthClientRegistry) RedirectAllowed(tenantID, clientID, redirectURI string) (bool, error) {
	if tenantID == "" || clientID == "" {
		return false, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	client, ok := r.clients[clientKey{tenantID: tenantID, clientID: clientID}]
	if !ok {
		return false, ErrClientNotFound
	}
	switch client.state {
	case ClientRetired:
		return false, ErrClientRetired
	case ClientSuspended:
		return false, ErrClientSuspended
	case ClientActive:
	default:
		return false, ErrClientNotFound
	}

	normalized, err := normalizeRedirectURI(redirectURI, client.clientType)
	if err != nil {
		return false, nil
	}
	for _, registered := range client.redirectURIs {
		if normalized == registered {
			return true, nil
		}
	}
	return false, nil
}

// TenantClientCount returns the number of non-retired clients of one tenant.
func (r *OAuthClientRegistry) TenantClientCount(tenantID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return tenantClientCountLocked(r.clients, tenantID)
}

// SweepSecrets drops expired previous secret digests.
func (r *OAuthClientRegistry) SweepSecrets() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for _, client := range r.clients {
		kept := client.secrets[:0]
		for _, secret := range client.secrets {
			if secret.generation != client.generation &&
				secret.validUntil != nil &&
				!r.now.Before(*secret.validUntil) {
				removed++
				continue
			}
			kept = append(kept, secret)
		}
		client.secrets = kept
	}
	return removed
}

// Snapshot exports clients, normalized redirect URIs and secret digests.
func (r *OAuthClientRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	keys := make([]clientKey, 0, len(r.clients))
	for key := range r.clients {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].tenantID != keys[j].tenantID {
			return keys[i].tenantID < keys[j].tenantID
		}
		return keys[i].clientID < keys[j].clientID
	})

	payload := snapshotPayload{
		Version:       clientSnapshotVersion,
		Clients:       make([]snapshotClient, 0, len(keys)),
		NextSequences: make(map[string]int, len(r.tenantSeq)),
	}
	for tenantID, sequence := range r.tenantSeq {
		payload.NextSequences[tenantID] = sequence
	}
	for _, key := range keys {
		client := r.clients[key]
		secrets := make([]snapshotSecret, 0, len(client.secrets))
		for _, secret := range client.secrets {
			secrets = append(secrets, snapshotSecret{
				Generation: secret.generation,
				Digest:     hex.EncodeToString(secret.digest),
				ValidUntil: cloneTime(secret.validUntil),
			})
		}
		payload.Clients = append(payload.Clients, snapshotClient{
			TenantID:     client.tenantID,
			ClientID:     client.clientID,
			Sequence:     client.sequence,
			Name:         client.name,
			ClientType:   client.clientType,
			GrantTypes:   cloneStrings(client.grantTypes),
			RedirectURIs: cloneStrings(client.redirectURIs),
			State:        client.state,
			Generation:   client.generation,
			CreatedAt:    client.createdAt,
			Secrets:      secrets,
		})
	}
	return json.Marshal(payload)
}

// Restore replaces the whole registry state from a snapshot.
func (r *OAuthClientRegistry) Restore(data []byte) error {
	if !validConfig(r.cfg) {
		return ErrInvalidConfig
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	clients, sequences, err := buildSnapshotState(payload, r.cfg)
	if err != nil {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for key, current := range r.clients {
		if current.state != ClientRetired {
			continue
		}
		restored, exists := clients[key]
		if exists && restored.state == ClientRetired {
			if current.generation > restored.generation {
				clients[key] = current
			}
			continue
		}
		if exists && restored.generation > current.generation {
			restored.state = ClientRetired
			clients[key] = restored
			continue
		}
		clients[key] = current
	}
	for tenantID, sequence := range r.tenantSeq {
		if sequence > sequences[tenantID] {
			sequences[tenantID] = sequence
		}
	}
	for _, client := range clients {
		next := client.sequence + 1
		if next < 1 {
			next = 1
		}
		if next > sequences[client.tenantID] {
			sequences[client.tenantID] = next
		}
	}

	r.clients = clients
	r.tenantSeq = sequences
	return nil
}

func validConfig(cfg ClientRegistryConfig) bool {
	return cfg.MaxClientsPerTenant > 0 &&
		cfg.MaxRedirectURIs > 0 &&
		cfg.SecretOverlap > 0
}

func validateRegistration(reg ClientRegistration, cfg ClientRegistryConfig) ([]string, []string, error) {
	if strings.TrimSpace(reg.Name) == "" {
		return nil, nil, ErrInvalidRequest
	}
	if reg.ClientType != ClientTypeWeb && reg.ClientType != ClientTypeNative {
		return nil, nil, ErrInvalidRequest
	}
	if len(reg.GrantTypes) == 0 {
		return nil, nil, ErrInvalidRequest
	}

	grantTypes := cloneStrings(reg.GrantTypes)
	seenGrants := make(map[string]struct{}, len(grantTypes))
	hasAuthorizationCode := false
	hasClientCredentials := false
	for _, grant := range grantTypes {
		switch grant {
		case grantAuthorizationCode:
			hasAuthorizationCode = true
		case grantClientCredentials:
			hasClientCredentials = true
		case grantRefreshToken:
		default:
			return nil, nil, ErrInvalidRequest
		}
		if _, exists := seenGrants[grant]; exists {
			return nil, nil, ErrInvalidRequest
		}
		seenGrants[grant] = struct{}{}
	}
	if !hasAuthorizationCode && !hasClientCredentials && !hasRefreshTokenGrant(grantTypes) {
		return nil, nil, ErrInvalidRequest
	}

	if len(reg.RedirectURIs) > cfg.MaxRedirectURIs {
		return nil, nil, ErrInvalidRequest
	}
	if hasAuthorizationCode {
		if len(reg.RedirectURIs) == 0 {
			return nil, nil, ErrInvalidRequest
		}
	} else if hasClientCredentials && !hasRefreshTokenGrant(grantTypes) && len(reg.RedirectURIs) != 0 {
		return nil, nil, ErrInvalidRequest
	}

	redirectURIs := make([]string, 0, len(reg.RedirectURIs))
	seenRedirects := make(map[string]struct{}, len(reg.RedirectURIs))
	for _, raw := range reg.RedirectURIs {
		normalized, err := normalizeRedirectURI(raw, reg.ClientType)
		if err != nil {
			return nil, nil, ErrInvalidRequest
		}
		if _, exists := seenRedirects[normalized]; exists {
			return nil, nil, ErrInvalidRequest
		}
		seenRedirects[normalized] = struct{}{}
		redirectURIs = append(redirectURIs, normalized)
	}
	return grantTypes, redirectURIs, nil
}

func normalizeRedirectURI(raw, clientType string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.IndexByte(raw, '#') >= 0 || containsWildcard(raw) {
		return "", ErrInvalidRequest
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Opaque != "" {
		return "", ErrInvalidRequest
	}
	if parsed.User != nil || parsed.Fragment != "" || strings.HasSuffix(parsed.Host, ":") {
		return "", ErrInvalidRequest
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrInvalidRequest
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || containsWildcard(host) {
		return "", ErrInvalidRequest
	}
	if scheme == "http" {
		if clientType == ClientTypeWeb || !isLoopbackHost(host) {
			return "", ErrInvalidRequest
		}
	}

	port := parsed.Port()
	portNumber := 0
	if port != "" {
		portNumber, err = strconv.Atoi(port)
		if err != nil || portNumber < 1 || portNumber > 65535 {
			return "", ErrInvalidRequest
		}
	}

	authority := host
	if portNumber != 0 && portNumber != defaultPort(scheme) {
		authority = net.JoinHostPort(host, strconv.Itoa(portNumber))
	} else if strings.Contains(host, ":") {
		authority = "[" + host + "]"
	}

	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	}
	normalized := scheme + "://" + authority + path
	if parsed.RawQuery != "" || parsed.ForceQuery {
		normalized += "?" + parsed.RawQuery
	}
	return normalized, nil
}

func containsWildcard(raw string) bool {
	candidate := raw
	for i := 0; i < 3; i++ {
		if strings.Contains(candidate, "*") || strings.Contains(strings.ToLower(candidate), "%2a") {
			return true
		}
		decoded, err := url.PathUnescape(candidate)
		if err != nil || decoded == candidate {
			break
		}
		candidate = decoded
	}
	return false
}

func defaultPort(scheme string) int {
	if scheme == "http" {
		return 80
	}
	if scheme == "https" {
		return 443
	}
	return -1
}

func isLoopbackHost(host string) bool {
	host = strings.ToLower(host)
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hasRefreshTokenGrant(grantTypes []string) bool {
	for _, grant := range grantTypes {
		if grant == grantRefreshToken {
			return true
		}
	}
	return false
}

func makeClientID(tenantID string, sequence int) string {
	return tenantID + ":" + strconv.Itoa(sequence)
}

func newSecret() (string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256([]byte(secret))
	return secret, digest[:], nil
}

func containsDigest(secrets []secretDigest, digest []byte) bool {
	for _, secret := range secrets {
		if hmac.Equal(secret.digest, digest) {
			return true
		}
	}
	return false
}

func tenantClientCountLocked(clients map[clientKey]*registryClient, tenantID string) int {
	count := 0
	for _, client := range clients {
		if client.tenantID == tenantID && client.state != ClientRetired {
			count++
		}
	}
	return count
}

func (c *registryClient) record() ClientRecord {
	return ClientRecord{
		TenantID:         c.tenantID,
		ClientID:         c.clientID,
		Name:             c.name,
		ClientType:       c.clientType,
		GrantTypes:       cloneStrings(c.grantTypes),
		RedirectURIs:     cloneStrings(c.redirectURIs),
		State:            c.state,
		SecretGeneration: c.generation,
		CreatedAt:        c.createdAt,
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	copy(result, values)
	return result
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func buildSnapshotState(payload snapshotPayload, cfg ClientRegistryConfig) (map[clientKey]*registryClient, map[string]int, error) {
	if payload.Version != clientSnapshotVersion || payload.Clients == nil || payload.NextSequences == nil {
		return nil, nil, ErrBadSnapshot
	}

	clients := make(map[clientKey]*registryClient, len(payload.Clients))
	sequences := make(map[string]int, len(payload.NextSequences))
	for tenantID, sequence := range payload.NextSequences {
		if tenantID == "" || sequence < 1 {
			return nil, nil, ErrBadSnapshot
		}
		sequences[tenantID] = sequence
	}

	for _, snapshot := range payload.Clients {
		if snapshot.TenantID == "" || snapshot.ClientID == "" || snapshot.Sequence < 1 {
			return nil, nil, ErrBadSnapshot
		}
		if snapshot.ClientID != makeClientID(snapshot.TenantID, snapshot.Sequence) {
			return nil, nil, ErrBadSnapshot
		}
		key := clientKey{tenantID: snapshot.TenantID, clientID: snapshot.ClientID}
		if _, exists := clients[key]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if snapshot.State != ClientActive && snapshot.State != ClientSuspended && snapshot.State != ClientRetired {
			return nil, nil, ErrBadSnapshot
		}
		if snapshot.Generation < 1 {
			return nil, nil, ErrBadSnapshot
		}
		grants, redirects, err := validateRegistration(ClientRegistration{
			Name:         snapshot.Name,
			ClientType:   snapshot.ClientType,
			GrantTypes:   snapshot.GrantTypes,
			RedirectURIs: snapshot.RedirectURIs,
		}, cfg)
		if err != nil {
			return nil, nil, ErrBadSnapshot
		}
		for i, redirect := range redirects {
			if redirect != snapshot.RedirectURIs[i] {
				return nil, nil, ErrBadSnapshot
			}
		}

		if len(snapshot.Secrets) == 0 {
			return nil, nil, ErrBadSnapshot
		}
		secrets := make([]secretDigest, 0, len(snapshot.Secrets))
		seenGenerations := make(map[int]struct{}, len(snapshot.Secrets))
		hasCurrent := false
		for _, stored := range snapshot.Secrets {
			if stored.Generation < 1 || stored.Generation > snapshot.Generation {
				return nil, nil, ErrBadSnapshot
			}
			if _, exists := seenGenerations[stored.Generation]; exists {
				return nil, nil, ErrBadSnapshot
			}
			seenGenerations[stored.Generation] = struct{}{}
			digest, err := hex.DecodeString(stored.Digest)
			if err != nil || len(digest) != sha256.Size {
				return nil, nil, ErrBadSnapshot
			}
			if stored.Generation == snapshot.Generation {
				if stored.ValidUntil != nil || hasCurrent {
					return nil, nil, ErrBadSnapshot
				}
				hasCurrent = true
			} else if stored.ValidUntil == nil {
				return nil, nil, ErrBadSnapshot
			}
			secrets = append(secrets, secretDigest{
				generation: stored.Generation,
				digest:     digest,
				validUntil: cloneTime(stored.ValidUntil),
			})
		}
		if !hasCurrent {
			return nil, nil, ErrBadSnapshot
		}
		sort.Slice(secrets, func(i, j int) bool {
			return secrets[i].generation < secrets[j].generation
		})

		clients[key] = &registryClient{
			tenantID:     snapshot.TenantID,
			clientID:     snapshot.ClientID,
			sequence:     snapshot.Sequence,
			name:         snapshot.Name,
			clientType:   snapshot.ClientType,
			grantTypes:   grants,
			redirectURIs: redirects,
			state:        snapshot.State,
			generation:   snapshot.Generation,
			createdAt:    snapshot.CreatedAt,
			secrets:      secrets,
		}

		requiredSequence := snapshot.Sequence + 1
		if sequences[snapshot.TenantID] < requiredSequence {
			return nil, nil, ErrBadSnapshot
		}
	}
	return clients, sequences, nil
}
