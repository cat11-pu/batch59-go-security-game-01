package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while rotating and verifying caller secrets.
var (
	ErrInvalidConfig    = errors.New("invalid secret config")
	ErrInvalidCaller    = errors.New("invalid caller")
	ErrCallerExists     = errors.New("caller already registered")
	ErrCallerBudget     = errors.New("caller budget exhausted")
	ErrSecretInvalid    = errors.New("invalid secret")
	ErrSecretBudget     = errors.New("secret budget exhausted")
	ErrSecretExpired    = errors.New("secret expired")
	ErrSecretRevoked    = errors.New("secret revoked")
	ErrBadSecret        = errors.New("unknown secret")
	ErrRotationConflict = errors.New("rotation conflict")
	ErrRequestConflict  = errors.New("request id reused with another secret")
	ErrInvalidEpoch     = errors.New("unknown secret epoch")
	ErrBadSnapshot      = errors.New("malformed secret snapshot")
)

// Secret states kept for one caller.
const (
	SecretActive   = "active"
	SecretRetiring = "retiring"
	SecretRevoked  = "revoked"
)

const (
	maxCallerIDBytes = 64
	minSecretBytes   = 8
	maxSecretBytes   = 128

	snapshotMagic   = "CSR-ROTATOR-SNAPSHOT-1\n"
	snapshotVersion = 1
)

var (
	errInvalidTick    = errors.New("invalid logical tick")
	errEmptyRequestID = errors.New("empty request id")
)

// SecretConfig carries the caller and secret limits plus the overlap period.
type SecretConfig struct {
	MaxCallers          int
	MaxSecretsPerCaller int
	GraceTicks          int
}

// SecretRecord is one secret generation without the secret material.
type SecretRecord struct {
	Epoch       int
	State       string
	CreatedTick int
	RetireAt    int
}

// RotationResult reports one committed rotation.
type RotationResult struct {
	CallerID string
	Epoch    int
	Retired  []int
}

// VerifyResult reports the outcome of one secret check.
type VerifyResult struct {
	CallerID string
	Epoch    int
	State    string
	Valid    bool
}

// secretEntry pairs the exported generation record with the retained material.
type secretEntry struct {
	Record SecretRecord
	Secret string
}

// requestMemo remembers the first conclusion committed for one request id.
type requestMemo struct {
	Secret string
	Result RotationResult
}

// callerState is the full mutable state of one registered caller.
type callerState struct {
	ID             string
	NextEpoch      int
	LastRotateTick int
	HasRotation    bool
	Secrets        map[int]*secretEntry
	Requests       map[string]*requestMemo
}

// snapshotSecretWire is the on-disk representation of one generation.
type snapshotSecretWire struct {
	Epoch       int    `json:"epoch"`
	State       string `json:"state"`
	CreatedTick int    `json:"created_tick"`
	RetireAt    int    `json:"retire_at"`
	Secret      string `json:"secret"`
}

// snapshotRequestWire is the on-disk representation of one request memo.
type snapshotRequestWire struct {
	RequestID string         `json:"request_id"`
	Secret    string         `json:"secret"`
	Result    RotationResult `json:"result"`
}

// snapshotCallerWire groups one caller's records and request memory.
type snapshotCallerWire struct {
	ID             string                `json:"id"`
	NextEpoch      int                   `json:"next_epoch"`
	LastRotateTick int                   `json:"last_rotate_tick"`
	HasRotation    bool                  `json:"has_rotation"`
	Secrets        []snapshotSecretWire  `json:"secrets"`
	Requests       []snapshotRequestWire `json:"requests"`
}

// snapshotPayload is the checksummed JSON body of a snapshot.
type snapshotPayload struct {
	Magic   string               `json:"magic"`
	Version int                  `json:"version"`
	Config  SecretConfig         `json:"config"`
	Callers []snapshotCallerWire `json:"callers"`
}

// CallerSecretRotator owns caller registrations, secret generations and memo.
type CallerSecretRotator struct {
	cfg     SecretConfig
	cfgErr  error
	mu      sync.Mutex
	callers map[string]*callerState
}

// NewCallerSecretRotator builds an empty rotator with the given limits.
//
// The constructor signature cannot return an error; an invalid configuration
// is recorded and reported by every subsequent operation.
func NewCallerSecretRotator(cfg SecretConfig) *CallerSecretRotator {
	r := &CallerSecretRotator{
		cfg:     cfg,
		callers: make(map[string]*callerState),
	}
	if cfg.MaxCallers <= 0 || cfg.MaxSecretsPerCaller <= 0 || cfg.GraceTicks < 0 {
		r.cfgErr = ErrInvalidConfig
	}
	return r
}

// Config returns the limits the rotator was built with.
func (r *CallerSecretRotator) Config() SecretConfig {
	return r.cfg
}

// normalizeCallerID trims the identity and enforces the byte budget.
func normalizeCallerID(id string) (string, bool) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > maxCallerIDBytes {
		return "", false
	}
	return id, true
}

// normalizeSecretMaterial trims the secret and enforces its length range.
func normalizeSecretMaterial(secret string) (string, bool) {
	secret = strings.TrimSpace(secret)
	if len(secret) < minSecretBytes || len(secret) > maxSecretBytes {
		return "", false
	}
	return secret, true
}

// cloneRotationResult returns an independent copy so callers cannot mutate memo state.
func cloneRotationResult(in RotationResult) RotationResult {
	out := in
	out.Retired = append([]int{}, in.Retired...)
	if out.Retired == nil {
		out.Retired = []int{}
	}
	return out
}

func sortedEpochKeys(secrets map[int]*secretEntry) []int {
	epochs := make([]int, 0, len(secrets))
	for epoch := range secrets {
		epochs = append(epochs, epoch)
	}
	sort.Ints(epochs)
	return epochs
}

// RegisterCaller adds one caller with an empty secret history.
func (r *CallerSecretRotator) RegisterCaller(id string, tick int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfgErr != nil {
		return r.cfgErr
	}
	callerID, ok := normalizeCallerID(id)
	if !ok {
		return ErrInvalidCaller
	}
	if tick < 0 {
		return errInvalidTick
	}
	if _, exists := r.callers[callerID]; exists {
		return ErrCallerExists
	}
	if len(r.callers) >= r.cfg.MaxCallers {
		return ErrCallerBudget
	}

	r.callers[callerID] = &callerState{
		ID:        callerID,
		NextEpoch: 1,
		Secrets:   make(map[int]*secretEntry),
		Requests:  make(map[string]*requestMemo),
	}
	return nil
}

// Rotate adds one new active secret and retires every older usable secret.
func (r *CallerSecretRotator) Rotate(callerID, secret, requestID string, tick int) (RotationResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfgErr != nil {
		return RotationResult{}, r.cfgErr
	}
	caller, ok := normalizeCallerID(callerID)
	if !ok {
		return RotationResult{}, ErrInvalidCaller
	}
	if tick < 0 {
		return RotationResult{}, errInvalidTick
	}
	request := strings.TrimSpace(requestID)
	if request == "" {
		return RotationResult{}, errEmptyRequestID
	}
	material, ok := normalizeSecretMaterial(secret)
	if !ok {
		return RotationResult{}, ErrSecretInvalid
	}
	state := r.callers[caller]
	if state == nil {
		return RotationResult{}, ErrInvalidCaller
	}

	// Request identifiers are remembered per caller: a replay returns the
	// first committed conclusion without advancing anything.
	if memo, exists := state.Requests[request]; exists {
		if memo.Secret != material {
			return RotationResult{}, ErrRequestConflict
		}
		return cloneRotationResult(memo.Result), nil
	}

	// At most one new generation per caller per logical tick.
	if state.HasRotation && state.LastRotateTick == tick {
		return RotationResult{}, ErrRotationConflict
	}

	usable := 0
	for _, entry := range state.Secrets {
		if entry.Record.State == SecretActive || entry.Record.State == SecretRetiring {
			usable++
		}
	}
	if usable+1 > r.cfg.MaxSecretsPerCaller {
		return RotationResult{}, ErrSecretBudget
	}

	// Commit the generation advance, the retirement stamps and the request
	// memo in one critical section, so the composite change is atomic.
	epoch := state.NextEpoch
	state.NextEpoch = epoch + 1

	retired := make([]int, 0)
	for _, oldEpoch := range sortedEpochKeys(state.Secrets) {
		entry := state.Secrets[oldEpoch]
		if entry.Record.State == SecretRevoked {
			continue
		}
		entry.Record.State = SecretRetiring
		entry.Record.RetireAt = tick + r.cfg.GraceTicks
		retired = append(retired, oldEpoch)
	}

	state.Secrets[epoch] = &secretEntry{
		Record: SecretRecord{
			Epoch:       epoch,
			State:       SecretActive,
			CreatedTick: tick,
			RetireAt:    0,
		},
		Secret: material,
	}
	state.HasRotation = true
	state.LastRotateTick = tick

	result := RotationResult{CallerID: caller, Epoch: epoch, Retired: retired}
	state.Requests[request] = &requestMemo{Secret: material, Result: cloneRotationResult(result)}
	return cloneRotationResult(result), nil
}

// Verify checks one secret against the caller's active and retiring records.
func (r *CallerSecretRotator) Verify(callerID, secret string, tick int) (VerifyResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfgErr != nil {
		return VerifyResult{}, r.cfgErr
	}
	caller, ok := normalizeCallerID(callerID)
	if !ok {
		return VerifyResult{}, ErrInvalidCaller
	}
	state := r.callers[caller]
	if state == nil {
		return VerifyResult{}, ErrInvalidCaller
	}
	material, ok := normalizeSecretMaterial(secret)
	if !ok {
		return VerifyResult{}, ErrBadSecret
	}

	matches := make([]int, 0)
	for epoch, entry := range state.Secrets {
		if entry.Secret == material {
			matches = append(matches, epoch)
		}
	}
	if len(matches) == 0 {
		return VerifyResult{}, ErrBadSecret
	}
	sort.Ints(matches)
	epoch := matches[len(matches)-1]
	record := state.Secrets[epoch].Record

	switch record.State {
	case SecretActive:
		return VerifyResult{CallerID: caller, Epoch: epoch, State: SecretActive, Valid: true}, nil
	case SecretRevoked:
		return VerifyResult{}, ErrSecretRevoked
	case SecretRetiring:
		if tick < record.RetireAt {
			return VerifyResult{CallerID: caller, Epoch: epoch, State: SecretRetiring, Valid: true}, nil
		}
		return VerifyResult{}, ErrSecretExpired
	default:
		return VerifyResult{}, ErrBadSecret
	}
}

// Revoke marks one secret generation as revoked.
func (r *CallerSecretRotator) Revoke(callerID string, epoch int, tick int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfgErr != nil {
		return r.cfgErr
	}
	caller, ok := normalizeCallerID(callerID)
	if !ok {
		return ErrInvalidCaller
	}
	if tick < 0 {
		return errInvalidTick
	}
	state := r.callers[caller]
	if state == nil {
		return ErrInvalidCaller
	}
	entry := state.Secrets[epoch]
	if entry == nil {
		return ErrInvalidEpoch
	}
	if entry.Record.State == SecretRevoked {
		return nil
	}
	entry.Record.State = SecretRevoked
	return nil
}

// Prune removes revoked and expired retiring records and reports the count.
func (r *CallerSecretRotator) Prune(tick int) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfgErr != nil {
		return 0
	}
	removed := 0
	for _, state := range r.callers {
		for epoch, entry := range state.Secrets {
			record := entry.Record
			if record.State == SecretRevoked ||
				(record.State == SecretRetiring && tick >= record.RetireAt) {
				delete(state.Secrets, epoch)
				removed++
			}
		}
	}
	return removed
}

// ActiveEpochs returns the active and retiring epochs of one caller in order.
func (r *CallerSecretRotator) ActiveEpochs(callerID string) []int {
	r.mu.Lock()
	defer r.mu.Unlock()

	caller, ok := normalizeCallerID(callerID)
	if !ok {
		return []int{}
	}
	state := r.callers[caller]
	if state == nil {
		return []int{}
	}
	epochs := make([]int, 0, len(state.Secrets))
	for epoch, entry := range state.Secrets {
		if entry.Record.State == SecretActive || entry.Record.State == SecretRetiring {
			epochs = append(epochs, epoch)
		}
	}
	sort.Ints(epochs)
	return epochs
}

// SecretCount returns the number of retained records of one caller.
func (r *CallerSecretRotator) SecretCount(callerID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	caller, ok := normalizeCallerID(callerID)
	if !ok {
		return 0
	}
	state := r.callers[caller]
	if state == nil {
		return 0
	}
	return len(state.Secrets)
}

// Callers returns every registered caller identifier in sorted order.
func (r *CallerSecretRotator) Callers() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	callers := make([]string, 0, len(r.callers))
	for id := range r.callers {
		callers = append(callers, id)
	}
	sort.Strings(callers)
	return callers
}

// Snapshot exports callers, secret records, next epochs and request results.
func (r *CallerSecretRotator) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfgErr != nil {
		return nil, r.cfgErr
	}

	payload := snapshotPayload{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  r.cfg,
		Callers: make([]snapshotCallerWire, 0, len(r.callers)),
	}

	callerIDs := make([]string, 0, len(r.callers))
	for id := range r.callers {
		callerIDs = append(callerIDs, id)
	}
	sort.Strings(callerIDs)

	for _, id := range callerIDs {
		state := r.callers[id]
		wire := snapshotCallerWire{
			ID:             state.ID,
			NextEpoch:      state.NextEpoch,
			LastRotateTick: state.LastRotateTick,
			HasRotation:    state.HasRotation,
			Secrets:        make([]snapshotSecretWire, 0, len(state.Secrets)),
			Requests:       make([]snapshotRequestWire, 0, len(state.Requests)),
		}
		for _, epoch := range sortedEpochKeys(state.Secrets) {
			entry := state.Secrets[epoch]
			wire.Secrets = append(wire.Secrets, snapshotSecretWire{
				Epoch:       entry.Record.Epoch,
				State:       entry.Record.State,
				CreatedTick: entry.Record.CreatedTick,
				RetireAt:    entry.Record.RetireAt,
				Secret:      entry.Secret,
			})
		}
		requestIDs := make([]string, 0, len(state.Requests))
		for requestID := range state.Requests {
			requestIDs = append(requestIDs, requestID)
		}
		sort.Strings(requestIDs)
		for _, requestID := range requestIDs {
			memo := state.Requests[requestID]
			wire.Requests = append(wire.Requests, snapshotRequestWire{
				RequestID: requestID,
				Secret:    memo.Secret,
				Result:    cloneRotationResult(memo.Result),
			})
		}
		payload.Callers = append(payload.Callers, wire)
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	checksum := sha256.Sum256(raw)
	data := make([]byte, 0, len(snapshotMagic)+len(raw)+sha256.Size)
	data = append(data, snapshotMagic...)
	data = append(data, raw...)
	data = append(data, checksum[:]...)
	return data, nil
}

// Restore replaces the rotator state from a snapshot.
//
// The snapshot is fully decoded and validated before the live state is
// replaced, so any malformed or corrupted bytes leave the current state
// untouched and report ErrBadSnapshot.
func (r *CallerSecretRotator) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfgErr != nil {
		return r.cfgErr
	}
	if len(data) < len(snapshotMagic)+sha256.Size ||
		string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrBadSnapshot
	}

	payloadEnd := len(data) - sha256.Size
	payload := data[len(snapshotMagic):payloadEnd]
	checksum := data[payloadEnd:]
	actual := sha256.Sum256(payload)
	if !bytes.Equal(checksum, actual[:]) {
		return ErrBadSnapshot
	}

	var wire snapshotPayload
	if err := json.Unmarshal(payload, &wire); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if wire.Magic != snapshotMagic || wire.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored, err := buildCallerStates(&wire)
	if err != nil {
		return err
	}
	r.callers = restored
	return nil
}

// buildCallerStates decodes and validates a snapshot body into fresh state.
func buildCallerStates(wire *snapshotPayload) (map[string]*callerState, error) {
	states := make(map[string]*callerState, len(wire.Callers))
	for _, callerWire := range wire.Callers {
		callerID, ok := normalizeCallerID(callerWire.ID)
		if !ok || callerID != callerWire.ID {
			return nil, ErrBadSnapshot
		}
		if callerWire.NextEpoch < 1 || callerWire.LastRotateTick < 0 {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := states[callerID]; duplicate {
			return nil, ErrBadSnapshot
		}

		state := &callerState{
			ID:             callerID,
			NextEpoch:      callerWire.NextEpoch,
			LastRotateTick: callerWire.LastRotateTick,
			HasRotation:    callerWire.HasRotation,
			Secrets:        make(map[int]*secretEntry, len(callerWire.Secrets)),
			Requests:       make(map[string]*requestMemo, len(callerWire.Requests)),
		}

		maxEpoch := 0
		seenEpochs := make(map[int]bool, len(callerWire.Secrets))
		for _, secretWire := range callerWire.Secrets {
			if secretWire.Epoch <= 0 || seenEpochs[secretWire.Epoch] {
				return nil, ErrBadSnapshot
			}
			seenEpochs[secretWire.Epoch] = true
			if secretWire.Epoch > maxEpoch {
				maxEpoch = secretWire.Epoch
			}
			if secretWire.State != SecretActive &&
				secretWire.State != SecretRetiring &&
				secretWire.State != SecretRevoked {
				return nil, ErrBadSnapshot
			}
			if secretWire.CreatedTick < 0 || secretWire.RetireAt < 0 {
				return nil, ErrBadSnapshot
			}
			material, valid := normalizeSecretMaterial(secretWire.Secret)
			if !valid || material != secretWire.Secret {
				return nil, ErrBadSnapshot
			}
			state.Secrets[secretWire.Epoch] = &secretEntry{
				Record: SecretRecord{
					Epoch:       secretWire.Epoch,
					State:       secretWire.State,
					CreatedTick: secretWire.CreatedTick,
					RetireAt:    secretWire.RetireAt,
				},
				Secret: secretWire.Secret,
			}
		}
		if state.NextEpoch <= maxEpoch {
			return nil, ErrBadSnapshot
		}

		seenRequests := make(map[string]bool, len(callerWire.Requests))
		for _, requestWire := range callerWire.Requests {
			requestID := strings.TrimSpace(requestWire.RequestID)
			if requestID == "" || seenRequests[requestID] || requestID != requestWire.RequestID {
				return nil, ErrBadSnapshot
			}
			seenRequests[requestID] = true
			material, valid := normalizeSecretMaterial(requestWire.Secret)
			if !valid || material != requestWire.Secret {
				return nil, ErrBadSnapshot
			}
			result := requestWire.Result
			if result.CallerID != callerID || result.Epoch <= 0 {
				return nil, ErrBadSnapshot
			}
			previous := 0
			for _, epoch := range result.Retired {
				if epoch <= previous {
					return nil, ErrBadSnapshot
				}
				previous = epoch
			}
			state.Requests[requestID] = &requestMemo{
				Secret: requestWire.Secret,
				Result: RotationResult{
					CallerID: callerID,
					Epoch:    result.Epoch,
					Retired:  append([]int(nil), result.Retired...),
				},
			}
		}

		states[callerID] = state
	}
	return states, nil
}
