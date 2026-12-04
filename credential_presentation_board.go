package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"sync"
)

// Sentinel errors reported by the credential presentation board.
var (
	ErrInvalidIssuer         = errors.New("invalid issuer key")
	ErrIssuerExists          = errors.New("issuer key already registered")
	ErrIssuerLimit           = errors.New("issuer key limit reached")
	ErrIssuerUnknown         = errors.New("issuer key not found")
	ErrIssuerRevoked         = errors.New("issuer key revoked")
	ErrInvalidCredential     = errors.New("invalid credential")
	ErrCredentialExists      = errors.New("credential already registered")
	ErrCredentialLimit       = errors.New("credential limit reached")
	ErrCredentialNotFound    = errors.New("credential not found")
	ErrCredentialRevoked     = errors.New("credential revoked")
	ErrCredentialNotYetValid = errors.New("credential not yet valid")
	ErrCredentialExpired     = errors.New("credential expired")
	ErrInvalidStatusList     = errors.New("invalid status list")
	ErrStatusVersion         = errors.New("status list version not increasing")
	ErrStatusMissing         = errors.New("status list missing")
	ErrInvalidChallenge      = errors.New("invalid presentation challenge")
	ErrChallengeBudget       = errors.New("challenge record budget exhausted")
	ErrChallengeMissing      = errors.New("challenge not found")
	ErrChallengeUsed         = errors.New("challenge already used")
	ErrChallengeExpired      = errors.New("challenge expired")
	ErrChallengeMismatch     = errors.New("challenge binding mismatch")
	ErrSubjectMismatch       = errors.New("presentation subject mismatch")
	ErrInvalidPresentation   = errors.New("invalid presentation")
	ErrUnknownClaim          = errors.New("disclosed claim not present in credential")
	ErrClaimMissing          = errors.New("required claim not disclosed")
	ErrDisclosureBudget      = errors.New("disclosure budget exceeded")
	ErrPresentationBudget    = errors.New("presentation record budget exhausted")
	ErrTickRegression        = errors.New("tick regression")
	ErrBadSnapshot           = errors.New("malformed presentation snapshot")
)

const (
	snapshotMagic      = "CPB1"
	snapshotMagicSize  = 4
	snapshotHeaderSize = snapshotMagicSize + 8 + sha256.Size
)

// PresentationConfig carries the hard limits of the board.
type PresentationConfig struct {
	MaxIssuerKeys          int
	MaxCredentials         int
	MaxClaimsPerCredential int
	MaxDisclosedClaims     int
	MaxChallenges          int
	MaxPresentations       int
	MaxStatusEntries       int
}

// IssuerKey is one trusted issuer signing key and its validity window.
type IssuerKey struct {
	IssuerID   string
	KeyID      string
	ValidFrom  uint64
	ValidUntil uint64
	Revoked    bool
}

// Credential is one registered verifiable credential.
type Credential struct {
	CredentialID string
	IssuerID     string
	KeyID        string
	SubjectID    string
	Claims       map[string]string
	IssuedAt     uint64
	ExpiresAt    uint64
	StatusIndex  int
	Revoked      bool
}

// Challenge is one one-time holder binding challenge.
type Challenge struct {
	Nonce     string
	SubjectID string
	Audience  string
	ExpiresAt uint64
	Used      bool
}

// PresentationRequest is one selective disclosure request.
type PresentationRequest struct {
	PresentationID  string
	CredentialID    string
	SubjectID       string
	Audience        string
	Nonce           string
	DisclosedClaims []string
	RequiredClaims  []string
}

// PresentationResult is the stored outcome of one presentation.
type PresentationResult struct {
	PresentationID  string
	CredentialID    string
	SubjectID       string
	IssuerID        string
	KeyID           string
	Audience        string
	DisclosedClaims map[string]string
	VerifiedAt      uint64
	Duplicate       bool
}

// PresentationStats is a read-only summary of the board state.
type PresentationStats struct {
	Issuers            int
	Credentials        int
	Challenges         int
	UsedChallenges     int
	Presentations      int
	RevokedCredentials int
	RevokedIssuerKeys  int
}

type issuerKeyRef struct {
	issuerID string
	keyID    string
}

type statusListState struct {
	version        uint64
	revokedIndices []int
	revokedSet     map[int]struct{}
}

type boardState struct {
	tick          uint64
	issuers       map[issuerKeyRef]IssuerKey
	credentials   map[string]Credential
	statusLists   map[string]statusListState
	challenges    map[string]Challenge
	challengeSeq  uint64
	presentations map[string]PresentationResult
}

type statusListSnapshot struct {
	IssuerID       string `json:"issuer_id"`
	Version        uint64 `json:"version"`
	RevokedIndices []int  `json:"revoked_indices"`
}

type snapshotState struct {
	Tick          uint64               `json:"tick"`
	Issuers       []IssuerKey          `json:"issuers"`
	Credentials   []Credential         `json:"credentials"`
	StatusLists   []statusListSnapshot `json:"status_lists"`
	Challenges    []Challenge          `json:"challenges"`
	ChallengeSeq  uint64               `json:"challenge_seq"`
	Presentations []PresentationResult `json:"presentations"`
}

// CredentialPresentationBoard owns issuer keys, credentials, status lists,
// one-time challenges and presentation records.
type CredentialPresentationBoard struct {
	cfg PresentationConfig
	mu  sync.Mutex
	st  boardState
}

// NewCredentialPresentationBoard builds an empty board with the given limits.
func NewCredentialPresentationBoard(cfg PresentationConfig) *CredentialPresentationBoard {
	return &CredentialPresentationBoard{
		cfg: cfg,
		st: boardState{
			issuers:       make(map[issuerKeyRef]IssuerKey),
			credentials:   make(map[string]Credential),
			statusLists:   make(map[string]statusListState),
			challenges:    make(map[string]Challenge),
			presentations: make(map[string]PresentationResult),
		},
	}
}

// Config returns the limits the board was built with.
func (b *CredentialPresentationBoard) Config() PresentationConfig {
	return b.cfg
}

// AdvanceTo moves the logical tick forward.
func (b *CredentialPresentationBoard) AdvanceTo(tick uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if tick < b.st.tick {
		return ErrTickRegression
	}
	b.st.tick = tick
	return nil
}

// Tick returns the current logical tick.
func (b *CredentialPresentationBoard) Tick() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st.tick
}

// RegisterIssuer registers one trusted issuer signing key.
func (b *CredentialPresentationBoard) RegisterIssuer(issuerID, keyID string, validFrom, validUntil uint64) error {
	if issuerID == "" || keyID == "" || validFrom >= validUntil {
		return ErrInvalidIssuer
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	ref := issuerKeyRef{issuerID: issuerID, keyID: keyID}
	if _, exists := b.st.issuers[ref]; exists {
		return ErrIssuerExists
	}
	if len(b.st.issuers) >= b.cfg.MaxIssuerKeys {
		return ErrIssuerLimit
	}
	b.st.issuers[ref] = IssuerKey{
		IssuerID:   issuerID,
		KeyID:      keyID,
		ValidFrom:  validFrom,
		ValidUntil: validUntil,
	}
	return nil
}

// RevokeIssuerKey writes an irreversible issuer key tombstone.
func (b *CredentialPresentationBoard) RevokeIssuerKey(issuerID, keyID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	ref := issuerKeyRef{issuerID: issuerID, keyID: keyID}
	key, ok := b.st.issuers[ref]
	if !ok {
		return ErrIssuerUnknown
	}
	key.Revoked = true
	b.st.issuers[ref] = key
	return nil
}

// LookupIssuer returns one issuer key copy.
func (b *CredentialPresentationBoard) LookupIssuer(issuerID, keyID string) (IssuerKey, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	key, ok := b.st.issuers[issuerKeyRef{issuerID: issuerID, keyID: keyID}]
	return key, ok
}

// RegisterCredential registers one credential and its status index.
func (b *CredentialPresentationBoard) RegisterCredential(cred Credential) error {
	if cred.CredentialID == "" ||
		cred.IssuerID == "" ||
		cred.KeyID == "" ||
		cred.SubjectID == "" ||
		len(cred.Claims) == 0 ||
		len(cred.Claims) > b.cfg.MaxClaimsPerCredential ||
		cred.IssuedAt >= cred.ExpiresAt ||
		cred.StatusIndex < 0 {
		return ErrInvalidCredential
	}
	for claim := range cred.Claims {
		if claim == "" {
			return ErrInvalidCredential
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	key, ok := b.st.issuers[issuerKeyRef{issuerID: cred.IssuerID, keyID: cred.KeyID}]
	if !ok {
		return ErrIssuerUnknown
	}
	if key.Revoked {
		return ErrIssuerRevoked
	}
	if cred.IssuedAt < key.ValidFrom || cred.IssuedAt >= key.ValidUntil {
		return ErrInvalidCredential
	}
	if _, exists := b.st.credentials[cred.CredentialID]; exists {
		return ErrCredentialExists
	}
	if len(b.st.credentials) >= b.cfg.MaxCredentials {
		return ErrCredentialLimit
	}

	cred.Claims = copyClaims(cred.Claims)
	cred.Revoked = false
	b.st.credentials[cred.CredentialID] = cred
	return nil
}

// RevokeCredential writes an irreversible credential tombstone.
func (b *CredentialPresentationBoard) RevokeCredential(credentialID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	cred, ok := b.st.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	cred.Revoked = true
	b.st.credentials[credentialID] = cred
	return nil
}

// LookupCredential returns one credential copy.
func (b *CredentialPresentationBoard) LookupCredential(credentialID string) (Credential, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	cred, ok := b.st.credentials[credentialID]
	if !ok {
		return Credential{}, false
	}
	return copyCredential(cred), true
}

// PublishStatusList installs a monotonic status list snapshot for one issuer.
func (b *CredentialPresentationBoard) PublishStatusList(issuerID string, version uint64, revoked []int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.hasIssuerLocked(issuerID) {
		return ErrIssuerUnknown
	}
	if version == 0 {
		return ErrInvalidStatusList
	}
	if previous, ok := b.st.statusLists[issuerID]; ok && version <= previous.version {
		return ErrStatusVersion
	}
	if len(revoked) > b.cfg.MaxStatusEntries {
		return ErrInvalidStatusList
	}

	set := make(map[int]struct{}, len(revoked))
	sorted := append([]int(nil), revoked...)
	for _, index := range sorted {
		if index < 0 {
			return ErrInvalidStatusList
		}
		if _, exists := set[index]; exists {
			return ErrInvalidStatusList
		}
		set[index] = struct{}{}
	}
	sort.Ints(sorted)

	b.st.statusLists[issuerID] = statusListState{
		version:        version,
		revokedIndices: sorted,
		revokedSet:     set,
	}
	return nil
}

// StatusList returns the latest status list of one issuer.
func (b *CredentialPresentationBoard) StatusList(issuerID string) (uint64, []int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	status, ok := b.st.statusLists[issuerID]
	if !ok {
		return 0, nil, false
	}
	return status.version, append([]int(nil), status.revokedIndices...), true
}

// IssueChallenge creates one one-time holder binding challenge.
func (b *CredentialPresentationBoard) IssueChallenge(subjectID, audience string, expiresAt uint64) (Challenge, error) {
	if subjectID == "" || audience == "" {
		return Challenge{}, ErrInvalidChallenge
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if expiresAt <= b.st.tick {
		return Challenge{}, ErrInvalidChallenge
	}
	if len(b.st.challenges) >= b.cfg.MaxChallenges {
		return Challenge{}, ErrChallengeBudget
	}

	b.st.challengeSeq++
	nonce := "challenge-" + strconv.FormatUint(b.st.challengeSeq, 10)
	for {
		if _, exists := b.st.challenges[nonce]; !exists {
			break
		}
		b.st.challengeSeq++
		nonce = "challenge-" + strconv.FormatUint(b.st.challengeSeq, 10)
	}
	challenge := Challenge{
		Nonce:     nonce,
		SubjectID: subjectID,
		Audience:  audience,
		ExpiresAt: expiresAt,
	}
	b.st.challenges[nonce] = challenge
	return challenge, nil
}

// LookupChallenge returns one challenge copy.
func (b *CredentialPresentationBoard) LookupChallenge(nonce string) (Challenge, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	challenge, ok := b.st.challenges[nonce]
	return challenge, ok
}

// Present verifies one selective disclosure and consumes its challenge.
func (b *CredentialPresentationBoard) Present(req PresentationRequest) (PresentationResult, error) {
	if req.PresentationID == "" {
		return PresentationResult{}, ErrInvalidPresentation
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if existing, ok := b.st.presentations[req.PresentationID]; ok {
		result := copyPresentationResult(existing)
		result.Duplicate = true
		return result, nil
	}
	if req.CredentialID == "" || req.SubjectID == "" || req.Audience == "" || req.Nonce == "" {
		return PresentationResult{}, ErrInvalidPresentation
	}

	cred, ok := b.st.credentials[req.CredentialID]
	if !ok {
		return PresentationResult{}, ErrCredentialNotFound
	}
	if cred.Revoked {
		return PresentationResult{}, ErrCredentialRevoked
	}
	if cred.SubjectID != req.SubjectID {
		return PresentationResult{}, ErrSubjectMismatch
	}

	key, ok := b.st.issuers[issuerKeyRef{issuerID: cred.IssuerID, keyID: cred.KeyID}]
	if !ok {
		return PresentationResult{}, ErrIssuerUnknown
	}
	if key.Revoked {
		return PresentationResult{}, ErrIssuerRevoked
	}

	if b.st.tick < cred.IssuedAt {
		return PresentationResult{}, ErrCredentialNotYetValid
	}
	if b.st.tick >= cred.ExpiresAt {
		return PresentationResult{}, ErrCredentialExpired
	}

	status, ok := b.st.statusLists[cred.IssuerID]
	if !ok {
		return PresentationResult{}, ErrStatusMissing
	}
	if _, revoked := status.revokedSet[cred.StatusIndex]; revoked {
		return PresentationResult{}, ErrCredentialRevoked
	}

	challenge, ok := b.st.challenges[req.Nonce]
	if !ok {
		return PresentationResult{}, ErrChallengeMissing
	}
	if challenge.Used {
		return PresentationResult{}, ErrChallengeUsed
	}
	if challenge.SubjectID != req.SubjectID || challenge.Audience != req.Audience {
		return PresentationResult{}, ErrChallengeMismatch
	}
	if b.st.tick >= challenge.ExpiresAt {
		return PresentationResult{}, ErrChallengeExpired
	}

	disclosed, err := b.discloseClaimsLocked(cred.Claims, req.DisclosedClaims, req.RequiredClaims)
	if err != nil {
		return PresentationResult{}, err
	}
	if len(b.st.presentations) >= b.cfg.MaxPresentations {
		return PresentationResult{}, ErrPresentationBudget
	}

	challenge.Used = true
	b.st.challenges[req.Nonce] = challenge

	result := PresentationResult{
		PresentationID:  req.PresentationID,
		CredentialID:    cred.CredentialID,
		SubjectID:       cred.SubjectID,
		IssuerID:        cred.IssuerID,
		KeyID:           cred.KeyID,
		Audience:        req.Audience,
		DisclosedClaims: disclosed,
		VerifiedAt:      b.st.tick,
	}
	b.st.presentations[req.PresentationID] = copyPresentationResult(result)
	return result, nil
}

// LookupPresentation returns one stored presentation result.
func (b *CredentialPresentationBoard) LookupPresentation(presentationID string) (PresentationResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	result, ok := b.st.presentations[presentationID]
	if !ok {
		return PresentationResult{}, false
	}
	return copyPresentationResult(result), true
}

// Stats returns the current counters of the board.
func (b *CredentialPresentationBoard) Stats() PresentationStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := PresentationStats{
		Issuers:       len(b.st.issuers),
		Credentials:   len(b.st.credentials),
		Challenges:    len(b.st.challenges),
		Presentations: len(b.st.presentations),
	}
	for _, key := range b.st.issuers {
		if key.Revoked {
			stats.RevokedIssuerKeys++
		}
	}
	for _, cred := range b.st.credentials {
		if cred.Revoked {
			stats.RevokedCredentials++
		}
	}
	for _, challenge := range b.st.challenges {
		if challenge.Used {
			stats.UsedChallenges++
		}
	}
	return stats
}

// Snapshot exports the whole board state.
func (b *CredentialPresentationBoard) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := snapshotState{
		Tick:         b.st.tick,
		ChallengeSeq: b.st.challengeSeq,
	}
	for _, key := range b.st.issuers {
		snapshot.Issuers = append(snapshot.Issuers, key)
	}
	for _, cred := range b.st.credentials {
		snapshot.Credentials = append(snapshot.Credentials, copyCredential(cred))
	}
	for issuerID, status := range b.st.statusLists {
		snapshot.StatusLists = append(snapshot.StatusLists, statusListSnapshot{
			IssuerID:       issuerID,
			Version:        status.version,
			RevokedIndices: append([]int(nil), status.revokedIndices...),
		})
	}
	for _, challenge := range b.st.challenges {
		snapshot.Challenges = append(snapshot.Challenges, challenge)
	}
	for _, result := range b.st.presentations {
		snapshot.Presentations = append(snapshot.Presentations, copyPresentationResult(result))
	}

	sort.Slice(snapshot.Issuers, func(i, j int) bool {
		left, right := snapshot.Issuers[i], snapshot.Issuers[j]
		if left.IssuerID != right.IssuerID {
			return left.IssuerID < right.IssuerID
		}
		return left.KeyID < right.KeyID
	})
	sort.Slice(snapshot.Credentials, func(i, j int) bool {
		return snapshot.Credentials[i].CredentialID < snapshot.Credentials[j].CredentialID
	})
	sort.Slice(snapshot.StatusLists, func(i, j int) bool {
		return snapshot.StatusLists[i].IssuerID < snapshot.StatusLists[j].IssuerID
	})
	sort.Slice(snapshot.Challenges, func(i, j int) bool {
		return snapshot.Challenges[i].Nonce < snapshot.Challenges[j].Nonce
	})
	sort.Slice(snapshot.Presentations, func(i, j int) bool {
		return snapshot.Presentations[i].PresentationID < snapshot.Presentations[j].PresentationID
	})

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payload)

	data := make([]byte, snapshotHeaderSize+len(payload))
	copy(data[:snapshotMagicSize], snapshotMagic)
	binary.BigEndian.PutUint64(data[snapshotMagicSize:snapshotMagicSize+8], uint64(len(payload)))
	copy(data[snapshotMagicSize+8:snapshotHeaderSize], checksum[:])
	copy(data[snapshotHeaderSize:], payload)
	return data, nil
}

// Restore replaces the whole board state from a snapshot.
func (b *CredentialPresentationBoard) Restore(data []byte) error {
	state, err := decodeSnapshot(data, b.cfg)
	if err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.st = state
	return nil
}

func (b *CredentialPresentationBoard) hasIssuerLocked(issuerID string) bool {
	for ref := range b.st.issuers {
		if ref.issuerID == issuerID {
			return true
		}
	}
	return false
}

func (b *CredentialPresentationBoard) discloseClaimsLocked(claims map[string]string, disclosed, required []string) (map[string]string, error) {
	if len(disclosed) > b.cfg.MaxDisclosedClaims {
		return nil, ErrDisclosureBudget
	}

	requiredSet := make(map[string]struct{}, len(required))
	for _, claim := range required {
		requiredSet[claim] = struct{}{}
	}
	disclosedSet := make(map[string]struct{}, len(disclosed))
	output := make(map[string]string, len(disclosed))
	for _, claim := range disclosed {
		value, ok := claims[claim]
		if !ok {
			return nil, ErrUnknownClaim
		}
		disclosedSet[claim] = struct{}{}
		output[claim] = value
	}
	for claim := range requiredSet {
		if _, ok := disclosedSet[claim]; !ok {
			return nil, ErrClaimMissing
		}
	}
	return output, nil
}

func decodeSnapshot(data []byte, cfg PresentationConfig) (boardState, error) {
	if len(data) < snapshotHeaderSize || string(data[:snapshotMagicSize]) != snapshotMagic {
		return boardState{}, ErrBadSnapshot
	}
	payloadLength := binary.BigEndian.Uint64(data[snapshotMagicSize : snapshotMagicSize+8])
	if payloadLength != uint64(len(data)-snapshotHeaderSize) {
		return boardState{}, ErrBadSnapshot
	}
	payload := data[snapshotHeaderSize:]
	checksum := sha256.Sum256(payload)
	if string(data[snapshotMagicSize+8:snapshotHeaderSize]) != string(checksum[:]) {
		return boardState{}, ErrBadSnapshot
	}

	var snapshot snapshotState
	if err := json.Unmarshal(payload, &snapshot); err != nil {
		return boardState{}, ErrBadSnapshot
	}

	state := boardState{
		tick:          snapshot.Tick,
		issuers:       make(map[issuerKeyRef]IssuerKey, len(snapshot.Issuers)),
		credentials:   make(map[string]Credential, len(snapshot.Credentials)),
		statusLists:   make(map[string]statusListState, len(snapshot.StatusLists)),
		challenges:    make(map[string]Challenge, len(snapshot.Challenges)),
		challengeSeq:  snapshot.ChallengeSeq,
		presentations: make(map[string]PresentationResult, len(snapshot.Presentations)),
	}
	for _, key := range snapshot.Issuers {
		if key.IssuerID == "" || key.KeyID == "" || key.ValidFrom >= key.ValidUntil {
			return boardState{}, ErrBadSnapshot
		}
		ref := issuerKeyRef{issuerID: key.IssuerID, keyID: key.KeyID}
		if _, exists := state.issuers[ref]; exists {
			return boardState{}, ErrBadSnapshot
		}
		state.issuers[ref] = key
	}
	for _, cred := range snapshot.Credentials {
		if cred.CredentialID == "" ||
			cred.IssuerID == "" ||
			cred.KeyID == "" ||
			cred.SubjectID == "" ||
			len(cred.Claims) == 0 ||
			len(cred.Claims) > cfg.MaxClaimsPerCredential ||
			cred.IssuedAt >= cred.ExpiresAt ||
			cred.StatusIndex < 0 {
			return boardState{}, ErrBadSnapshot
		}
		if _, exists := state.credentials[cred.CredentialID]; exists {
			return boardState{}, ErrBadSnapshot
		}
		key, ok := state.issuers[issuerKeyRef{issuerID: cred.IssuerID, keyID: cred.KeyID}]
		if !ok || cred.IssuedAt < key.ValidFrom || cred.IssuedAt >= key.ValidUntil {
			return boardState{}, ErrBadSnapshot
		}
		for claim := range cred.Claims {
			if claim == "" {
				return boardState{}, ErrBadSnapshot
			}
		}
		state.credentials[cred.CredentialID] = copyCredential(cred)
	}
	for _, status := range snapshot.StatusLists {
		if status.IssuerID == "" || status.Version == 0 || len(status.RevokedIndices) > cfg.MaxStatusEntries {
			return boardState{}, ErrBadSnapshot
		}
		if _, exists := state.statusLists[status.IssuerID]; exists || !issuerExists(state, status.IssuerID) {
			return boardState{}, ErrBadSnapshot
		}
		set := make(map[int]struct{}, len(status.RevokedIndices))
		indices := append([]int(nil), status.RevokedIndices...)
		for _, index := range indices {
			if index < 0 {
				return boardState{}, ErrBadSnapshot
			}
			if _, exists := set[index]; exists {
				return boardState{}, ErrBadSnapshot
			}
			set[index] = struct{}{}
		}
		sort.Ints(indices)
		state.statusLists[status.IssuerID] = statusListState{
			version:        status.Version,
			revokedIndices: indices,
			revokedSet:     set,
		}
	}
	for _, challenge := range snapshot.Challenges {
		if challenge.Nonce == "" || challenge.SubjectID == "" || challenge.Audience == "" {
			return boardState{}, ErrBadSnapshot
		}
		if _, exists := state.challenges[challenge.Nonce]; exists {
			return boardState{}, ErrBadSnapshot
		}
		state.challenges[challenge.Nonce] = challenge
	}
	for _, result := range snapshot.Presentations {
		if result.PresentationID == "" || result.CredentialID == "" || result.SubjectID == "" ||
			result.IssuerID == "" || result.KeyID == "" || result.Audience == "" {
			return boardState{}, ErrBadSnapshot
		}
		if _, exists := state.presentations[result.PresentationID]; exists {
			return boardState{}, ErrBadSnapshot
		}
		state.presentations[result.PresentationID] = copyPresentationResult(result)
	}
	if len(state.issuers) > cfg.MaxIssuerKeys ||
		len(state.credentials) > cfg.MaxCredentials ||
		len(state.challenges) > cfg.MaxChallenges ||
		len(state.presentations) > cfg.MaxPresentations {
		return boardState{}, ErrBadSnapshot
	}
	return state, nil
}

func issuerExists(state boardState, issuerID string) bool {
	for ref := range state.issuers {
		if ref.issuerID == issuerID {
			return true
		}
	}
	return false
}

func copyClaims(claims map[string]string) map[string]string {
	copied := make(map[string]string, len(claims))
	for claim, value := range claims {
		copied[claim] = value
	}
	return copied
}

func copyCredential(cred Credential) Credential {
	cred.Claims = copyClaims(cred.Claims)
	return cred
}

func copyPresentationResult(result PresentationResult) PresentationResult {
	result.DisclosedClaims = copyClaims(result.DisclosedClaims)
	return result
}
