package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	ErrNotImplemented      = errors.New("not implemented")
	ErrInvalidCredential   = errors.New("invalid credential")
	ErrCredentialExists    = errors.New("credential exists")
	ErrCredentialNotFound  = errors.New("credential not found")
	ErrCredentialRetired   = errors.New("credential retired")
	ErrNoEvictionCandidate = errors.New("no eviction candidate")
	ErrSlotLimit           = errors.New("slot limit")
	ErrRequestConflict     = errors.New("request conflict")
	ErrTickOrder           = errors.New("tick order")
	ErrSnapshotVersion     = errors.New("snapshot version")
)

const (
	CredentialActive  = "active"
	CredentialEvicted = "evicted"
)

const snapshotVersion = 1

type RegisterRequest struct {
	CredentialID string
	UserID       string
	RequestID    string
	Tick         int64
}

type RegisterResult struct {
	CredentialID string
	UserID       string
	State        string
	EvictedID    string
	Replayed     bool
}

type CredentialView struct {
	CredentialID string
	UserID       string
	State        string
	Protected    bool
	LastUsedTick int64
	Uses         int
}

type Snapshot struct {
	Version     int
	SlotLimit   int
	Credentials []CredentialView
	Requests    []string
	Evicted     []string
	Stats       Stats

	registerRecords  []registerRecord
	activeOrder      []string
	tombstoneViews   map[string]CredentialView
	evictionRequests map[string]string
}

type Stats struct {
	Active          int
	Protected       int
	Evicted         int
	Registrations   int
	Evictions       int
	Authentications int
}

type credentialState struct {
	view          CredentialView
	requestForAdd string
}

type registerRecord struct {
	request RegisterRequest
	result  RegisterResult
}

type ResidentCredentialBook struct {
	mu               sync.Mutex
	slotLimit        int
	creds            map[string]*credentialState
	activeOrder      []string
	requests         map[string]registerRecord
	requestOrder     []string
	evicted          map[string]CredentialView
	evictedOrder     []string
	evictionRequests map[string]string
	stats            Stats
}

func NewResidentCredentialBook(slotLimit int) *ResidentCredentialBook {
	if slotLimit < 0 {
		slotLimit = 0
	}
	return &ResidentCredentialBook{
		slotLimit:        slotLimit,
		creds:            make(map[string]*credentialState),
		requests:         make(map[string]registerRecord),
		evicted:          make(map[string]CredentialView),
		evictionRequests: make(map[string]string),
	}
}

func validateRegisterRequest(req RegisterRequest) error {
	switch {
	case req.CredentialID == "":
		return fmt.Errorf("%w: credential id is empty", ErrInvalidCredential)
	case req.UserID == "":
		return fmt.Errorf("%w: user id is empty", ErrInvalidCredential)
	case req.RequestID == "":
		return fmt.Errorf("%w: request id is empty", ErrInvalidCredential)
	case req.Tick < 0:
		return fmt.Errorf("%w: tick must be non-negative", ErrInvalidCredential)
	default:
		return nil
	}
}

func appendUniqueString(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func removeString(values []string, target string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != target {
			result = append(result, value)
		}
	}
	return result
}

func (b *ResidentCredentialBook) protectedCountLocked() int {
	protected := 0
	for _, state := range b.creds {
		if state.view.Protected {
			protected++
		}
	}
	return protected
}

func (b *ResidentCredentialBook) selectEvictionCandidateLocked() string {
	candidateID := ""
	candidateTick := int64(0)

	for credentialID, state := range b.creds {
		view := state.view
		if view.Protected {
			continue
		}
		if candidateID == "" ||
			view.LastUsedTick < candidateTick ||
			(view.LastUsedTick == candidateTick && credentialID < candidateID) {
			candidateID = credentialID
			candidateTick = view.LastUsedTick
		}
	}

	return candidateID
}

func (b *ResidentCredentialBook) evictActiveLocked(credentialID string) CredentialView {
	state := b.creds[credentialID]
	tombstone := state.view
	tombstone.State = CredentialEvicted

	b.evicted[credentialID] = tombstone
	b.evictedOrder = append(b.evictedOrder, credentialID)
	delete(b.creds, credentialID)
	b.activeOrder = removeString(b.activeOrder, credentialID)

	b.stats.Active = len(b.creds)
	b.stats.Protected = b.protectedCountLocked()
	b.stats.Evicted = len(b.evicted)
	b.stats.Evictions++

	return tombstone
}

func (b *ResidentCredentialBook) Register(req RegisterRequest) (RegisterResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := validateRegisterRequest(req); err != nil {
		return RegisterResult{}, err
	}

	if record, ok := b.requests[req.RequestID]; ok {
		if record.request != req {
			return RegisterResult{}, fmt.Errorf("%w: request id %q was used with different content", ErrRequestConflict, req.RequestID)
		}
		replayed := record.result
		replayed.Replayed = true
		return replayed, nil
	}

	if state, ok := b.creds[req.CredentialID]; ok && state.view.State == CredentialActive {
		return RegisterResult{}, fmt.Errorf("%w: credential %q", ErrCredentialExists, req.CredentialID)
	}

	if _, retired := b.evicted[req.CredentialID]; retired {
		return RegisterResult{}, fmt.Errorf("%w: credential %q is permanently retired", ErrCredentialRetired, req.CredentialID)
	}

	evictedID := ""
	if len(b.creds) >= b.slotLimit {
		candidateID := b.selectEvictionCandidateLocked()
		if candidateID == "" {
			if b.slotLimit <= 0 {
				return RegisterResult{}, errors.Join(ErrSlotLimit, ErrNoEvictionCandidate)
			}
			return RegisterResult{}, fmt.Errorf("%w: all active credentials are protected", ErrNoEvictionCandidate)
		}
		evicted := b.evictActiveLocked(candidateID)
		evictedID = evicted.CredentialID
	}

	view := CredentialView{
		CredentialID: req.CredentialID,
		UserID:       req.UserID,
		State:        CredentialActive,
		Protected:    false,
		LastUsedTick: req.Tick,
		Uses:         0,
	}
	b.creds[req.CredentialID] = &credentialState{
		view:          view,
		requestForAdd: req.RequestID,
	}
	b.activeOrder = append(b.activeOrder, req.CredentialID)

	result := RegisterResult{
		CredentialID: req.CredentialID,
		UserID:       req.UserID,
		State:        CredentialActive,
		EvictedID:    evictedID,
		Replayed:     false,
	}
	b.requests[req.RequestID] = registerRecord{
		request: req,
		result:  result,
	}
	b.requestOrder = append(b.requestOrder, req.RequestID)

	b.stats.Registrations++
	b.stats.Active = len(b.creds)
	b.stats.Protected = b.protectedCountLocked()

	return result, nil
}

func (b *ResidentCredentialBook) Authenticate(credentialID string, tick int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, active := b.creds[credentialID]
	if !active {
		if _, retired := b.evicted[credentialID]; retired {
			return fmt.Errorf("%w: credential %q", ErrCredentialRetired, credentialID)
		}
		return fmt.Errorf("%w: credential %q", ErrCredentialNotFound, credentialID)
	}

	if tick < state.view.LastUsedTick {
		return fmt.Errorf("%w: credential %q last used tick %d, authentication tick %d", ErrTickOrder, credentialID, state.view.LastUsedTick, tick)
	}

	state.view.LastUsedTick = tick
	state.view.Uses++
	b.stats.Authentications++
	return nil
}

func (b *ResidentCredentialBook) Protect(credentialID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.creds[credentialID]
	if !ok {
		if _, retired := b.evicted[credentialID]; retired {
			return fmt.Errorf("%w: credential %q", ErrCredentialRetired, credentialID)
		}
		return fmt.Errorf("%w: credential %q", ErrCredentialNotFound, credentialID)
	}

	state.view.Protected = true
	b.stats.Protected = b.protectedCountLocked()
	return nil
}

func (b *ResidentCredentialBook) Unprotect(credentialID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.creds[credentialID]
	if !ok {
		if _, retired := b.evicted[credentialID]; retired {
			return fmt.Errorf("%w: credential %q", ErrCredentialRetired, credentialID)
		}
		return fmt.Errorf("%w: credential %q", ErrCredentialNotFound, credentialID)
	}

	state.view.Protected = false
	b.stats.Protected = b.protectedCountLocked()
	return nil
}

func (b *ResidentCredentialBook) Evict(credentialID, requestID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if requestID == "" {
		return fmt.Errorf("%w: eviction request id is empty", ErrInvalidCredential)
	}

	if previousCredentialID, ok := b.evictionRequests[requestID]; ok {
		if previousCredentialID == credentialID {
			return nil
		}
		return fmt.Errorf("%w: eviction request %q was used for credential %q", ErrRequestConflict, requestID, previousCredentialID)
	}

	if _, active := b.creds[credentialID]; active {
		b.evictActiveLocked(credentialID)
		b.evictionRequests[requestID] = credentialID
		return nil
	}

	if _, retired := b.evicted[credentialID]; retired {
		return fmt.Errorf("%w: credential %q", ErrCredentialRetired, credentialID)
	}

	return fmt.Errorf("%w: credential %q", ErrCredentialNotFound, credentialID)
}

func (b *ResidentCredentialBook) Credential(credentialID string) (CredentialView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if state, ok := b.creds[credentialID]; ok {
		return state.view, nil
	}
	if tombstone, ok := b.evicted[credentialID]; ok {
		return tombstone, nil
	}
	return CredentialView{}, fmt.Errorf("%w: credential %q", ErrCredentialNotFound, credentialID)
}

func (b *ResidentCredentialBook) List() []CredentialView {
	b.mu.Lock()
	defer b.mu.Unlock()

	views := make([]CredentialView, 0, len(b.activeOrder))
	for _, credentialID := range b.activeOrder {
		if state, ok := b.creds[credentialID]; ok {
			views = append(views, state.view)
		}
	}
	return views
}

func (b *ResidentCredentialBook) SetSlotLimit(limit int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if limit < 0 {
		return fmt.Errorf("%w: slot limit must be non-negative", ErrSlotLimit)
	}
	if limit < len(b.creds) {
		return fmt.Errorf("%w: active credentials %d exceed requested limit %d", ErrSlotLimit, len(b.creds), limit)
	}

	b.slotLimit = limit
	return nil
}

func (b *ResidentCredentialBook) Snapshot() Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()

	credentials := make([]CredentialView, 0, len(b.activeOrder))
	for _, credentialID := range b.activeOrder {
		if state, ok := b.creds[credentialID]; ok {
			credentials = append(credentials, state.view)
		}
	}

	requestIDs := append([]string(nil), b.requestOrder...)
	evictedIDs := append([]string(nil), b.evictedOrder...)
	activeOrder := append([]string(nil), b.activeOrder...)

	records := make([]registerRecord, 0, len(b.requestOrder))
	for _, requestID := range b.requestOrder {
		if record, ok := b.requests[requestID]; ok {
			records = append(records, record)
		}
	}

	tombstoneViews := make(map[string]CredentialView, len(b.evicted))
	for credentialID, view := range b.evicted {
		tombstoneViews[credentialID] = view
	}

	evictionRequests := make(map[string]string, len(b.evictionRequests))
	for requestID, credentialID := range b.evictionRequests {
		evictionRequests[requestID] = credentialID
	}

	return Snapshot{
		Version:          snapshotVersion,
		SlotLimit:        b.slotLimit,
		Credentials:      credentials,
		Requests:         requestIDs,
		Evicted:          evictedIDs,
		Stats:            b.stats,
		registerRecords:  records,
		activeOrder:      activeOrder,
		tombstoneViews:   tombstoneViews,
		evictionRequests: evictionRequests,
	}
}

func (b *ResidentCredentialBook) Restore(s Snapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if s.Version != snapshotVersion {
		return fmt.Errorf("%w: snapshot version %d does not match %d", ErrSnapshotVersion, s.Version, snapshotVersion)
	}

	slotLimit := s.SlotLimit
	if slotLimit < 0 {
		slotLimit = 0
	}

	creds := make(map[string]*credentialState, len(s.Credentials))
	activeOrder := make([]string, 0, len(s.Credentials))
	for _, view := range s.Credentials {
		if view.CredentialID == "" || view.State == CredentialEvicted {
			continue
		}
		if view.State == "" {
			view.State = CredentialActive
		}
		if view.State != CredentialActive {
			continue
		}
		creds[view.CredentialID] = &credentialState{view: view}
		activeOrder = appendUniqueString(activeOrder, view.CredentialID)
	}

	tombstones := make(map[string]CredentialView, len(s.Evicted)+len(s.tombstoneViews))
	for credentialID, view := range s.tombstoneViews {
		if credentialID == "" {
			continue
		}
		view.CredentialID = credentialID
		if view.State == "" {
			view.State = CredentialEvicted
		}
		tombstones[credentialID] = view
	}

	tombstoneOrder := make([]string, 0, len(s.Evicted)+len(tombstones))
	for _, credentialID := range s.Evicted {
		if credentialID == "" {
			continue
		}
		if view, ok := tombstones[credentialID]; ok {
			view.CredentialID = credentialID
			view.State = CredentialEvicted
			tombstones[credentialID] = view
		} else {
			tombstones[credentialID] = CredentialView{
				CredentialID: credentialID,
				State:        CredentialEvicted,
			}
		}
		tombstoneOrder = appendUniqueString(tombstoneOrder, credentialID)
	}

	for _, view := range s.Credentials {
		if view.CredentialID == "" || view.State != CredentialEvicted {
			continue
		}
		if _, ok := tombstones[view.CredentialID]; !ok {
			tombstones[view.CredentialID] = view
			tombstoneOrder = appendUniqueString(tombstoneOrder, view.CredentialID)
		}
	}

	extraTombstones := make([]string, 0)
	for credentialID := range tombstones {
		if !containsString(tombstoneOrder, credentialID) {
			extraTombstones = append(extraTombstones, credentialID)
		}
	}
	sort.Strings(extraTombstones)
	tombstoneOrder = append(tombstoneOrder, extraTombstones...)

	for credentialID := range tombstones {
		if _, active := creds[credentialID]; active {
			delete(creds, credentialID)
			activeOrder = removeString(activeOrder, credentialID)
		}
	}

	requests := make(map[string]registerRecord, len(s.Requests)+len(s.registerRecords))
	requestOrder := make([]string, 0, len(s.Requests)+len(s.registerRecords))
	for _, record := range s.registerRecords {
		requestID := record.request.RequestID
		if requestID == "" {
			continue
		}
		record.request.RequestID = requestID
		requests[requestID] = record
		requestOrder = appendUniqueString(requestOrder, requestID)
	}
	for _, requestID := range s.Requests {
		if requestID == "" {
			continue
		}
		if _, ok := requests[requestID]; !ok {
			requests[requestID] = registerRecord{
				request: RegisterRequest{RequestID: requestID},
			}
		}
		requestOrder = appendUniqueString(requestOrder, requestID)
	}

	evictionRequests := make(map[string]string, len(s.evictionRequests))
	for requestID, credentialID := range s.evictionRequests {
		evictionRequests[requestID] = credentialID
	}

	b.slotLimit = slotLimit
	b.creds = creds
	b.activeOrder = activeOrder
	b.requests = requests
	b.requestOrder = requestOrder
	b.evicted = tombstones
	b.evictedOrder = tombstoneOrder
	b.evictionRequests = evictionRequests
	b.stats = s.Stats
	b.stats.Active = len(b.creds)
	b.stats.Protected = b.protectedCountLocked()
	b.stats.Evicted = len(b.evicted)

	return nil
}

func (b *ResidentCredentialBook) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := b.stats
	stats.Active = len(b.creds)
	stats.Protected = b.protectedCountLocked()
	stats.Evicted = len(b.evicted)
	return stats
}
