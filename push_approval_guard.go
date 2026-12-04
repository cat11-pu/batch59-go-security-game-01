package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
)

// Sentinel errors reported by the push approval guard.
var (
	ErrInvalidConfig       = errors.New("invalid push config")
	ErrInvalidRequest      = errors.New("invalid push request")
	ErrDeviceExists        = errors.New("device already registered")
	ErrDeviceOwned         = errors.New("device owned by another subject")
	ErrUnknownDevice       = errors.New("unknown device")
	ErrUnknownChallenge    = errors.New("unknown challenge")
	ErrChallengeSuperseded = errors.New("challenge superseded")
	ErrChallengeNotPending = errors.New("challenge not pending")
	ErrChallengeExpired    = errors.New("challenge expired")
	ErrDeviceMismatch      = errors.New("device mismatch")
	ErrNumberMismatch      = errors.New("number mismatch")
	ErrChallengeLocked     = errors.New("challenge locked")
	ErrChallengeUsed       = errors.New("challenge already approved")
	ErrChallengeDenied     = errors.New("challenge denied")
	ErrPendingBudget       = errors.New("pending challenge budget exhausted")
	ErrUnknownGrant        = errors.New("unknown grant")
	ErrGrantUsed           = errors.New("grant already used")
	ErrGrantExpired        = errors.New("grant expired")
	ErrBadSnapshot         = errors.New("malformed push snapshot")
)

// Challenge states.
const (
	statePending    = "pending"
	stateApproved   = "approved"
	stateDenied     = "denied"
	stateLocked     = "locked"
	stateSuperseded = "superseded"
	stateCancelled  = "cancelled"
)

const snapshotMagic = "push-approval-guard/v1"

// PushConfig carries challenge, grant, attempt and pending limits.
type PushConfig struct {
	ChallengeSeconds     int64
	GrantSeconds         int64
	MaxAttempts          int
	MaxPendingPerSubject int
}

// ChallengeView is the queryable summary of one challenge.
type ChallengeView struct {
	ChallengeID  string
	Subject      string
	DeviceID     string
	State        string
	ExpiresAt    int64
	AttemptsLeft int
	RequestID    string
}

// GrantView is the queryable summary of one one-time grant.
type GrantView struct {
	GrantID     string
	Subject     string
	DeviceID    string
	ChallengeID string
	ExpiresAt   int64
	Used        bool
}

// PushStats aggregates challenge, grant and consumption counters.
type PushStats struct {
	Challenges int
	Pending    int
	Approved   int
	Denied     int
	Locked     int
	Superseded int
	Cancelled  int
	Grants     int
	Consumed   int
}

type challenge struct {
	ID           string `json:"id"`
	Subject      string `json:"subject"`
	DeviceID     string `json:"deviceId"`
	RequestID    string `json:"requestId"`
	State        string `json:"state"`
	ExpiresAt    int64  `json:"expiresAt"`
	AttemptsLeft int    `json:"attemptsLeft"`
	Number       string `json:"number"`
}

type grant struct {
	ID          string `json:"id"`
	Subject     string `json:"subject"`
	DeviceID    string `json:"deviceId"`
	ChallengeID string `json:"challengeId"`
	ExpiresAt   int64  `json:"expiresAt"`
	Used        bool   `json:"used"`
}

type requestRecord struct {
	ChallengeID string        `json:"challengeId"`
	View        ChallengeView `json:"view"`
}

type snapshotDoc struct {
	Magic           string                   `json:"magic"`
	Config          PushConfig               `json:"config"`
	Seq             int64                    `json:"seq"`
	Devices         map[string]string        `json:"devices"`
	Challenges      map[string]*challenge    `json:"challenges"`
	Grants          map[string]*grant        `json:"grants"`
	Requests        map[string]requestRecord `json:"requests"`
	PendingByDevice map[string]string        `json:"pendingByDevice"`
	Stats           PushStats                `json:"stats"`
}

// PushApprovalGuard owns devices, challenges and one-time grants.
type PushApprovalGuard struct {
	mu              sync.Mutex
	cfg             PushConfig
	seq             int64
	devices         map[string]string // deviceID -> subject
	challenges      map[string]*challenge
	grants          map[string]*grant
	requests        map[string]requestRecord // subject+"\x00"+requestID -> settlement
	pendingByDevice map[string]string        // deviceID -> pending challengeID
	stats           PushStats
}

// NewPushApprovalGuard builds an empty guard with the given limits.
func NewPushApprovalGuard(cfg PushConfig) (*PushApprovalGuard, error) {
	if cfg.ChallengeSeconds <= 0 || cfg.GrantSeconds <= 0 ||
		cfg.MaxAttempts < 1 || cfg.MaxPendingPerSubject <= 0 {
		return nil, ErrInvalidConfig
	}
	return &PushApprovalGuard{
		cfg:             cfg,
		devices:         make(map[string]string),
		challenges:      make(map[string]*challenge),
		grants:          make(map[string]*grant),
		requests:        make(map[string]requestRecord),
		pendingByDevice: make(map[string]string),
	}, nil
}

// Config returns the limits the guard was built with.
func (g *PushApprovalGuard) Config() PushConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterDevice binds one device to a subject.
func (g *PushApprovalGuard) RegisterDevice(subject, deviceID string) error {
	if subject == "" || deviceID == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if owner, ok := g.devices[deviceID]; ok {
		if owner == subject {
			return ErrDeviceExists
		}
		return ErrDeviceOwned
	}
	g.devices[deviceID] = subject
	return nil
}

// RevokeDevice removes one device from a subject.
func (g *PushApprovalGuard) RevokeDevice(subject, deviceID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	owner, ok := g.devices[deviceID]
	if !ok || owner != subject {
		return ErrUnknownDevice
	}
	delete(g.devices, deviceID)
	return nil
}

func deriveNumber(challengeID string) string {
	h := fnv.New32a()
	h.Write([]byte(challengeID))
	return fmt.Sprintf("%02d", h.Sum32()%100)
}

func challengeView(c *challenge) ChallengeView {
	return ChallengeView{
		ChallengeID:  c.ID,
		Subject:      c.Subject,
		DeviceID:     c.DeviceID,
		State:        c.State,
		ExpiresAt:    c.ExpiresAt,
		AttemptsLeft: c.AttemptsLeft,
		RequestID:    c.RequestID,
	}
}

func grantView(gr *grant) GrantView {
	return GrantView{
		GrantID:     gr.ID,
		Subject:     gr.Subject,
		DeviceID:    gr.DeviceID,
		ChallengeID: gr.ChallengeID,
		ExpiresAt:   gr.ExpiresAt,
		Used:        gr.Used,
	}
}

// Start opens a new approval challenge for one device.
func (g *PushApprovalGuard) Start(subject, deviceID, requestID string, now int64) (ChallengeView, error) {
	if subject == "" || deviceID == "" || requestID == "" {
		return ChallengeView{}, ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if owner, ok := g.devices[deviceID]; !ok || owner != subject {
		return ChallengeView{}, ErrUnknownDevice
	}
	reqKey := subject + "\x00" + requestID
	if rec, ok := g.requests[reqKey]; ok {
		if c, ok := g.challenges[rec.ChallengeID]; ok {
			return challengeView(c), nil
		}
		return rec.View, nil
	}
	pending := 0
	for _, c := range g.challenges {
		if c.Subject == subject && c.State == statePending {
			pending++
		}
	}
	oldID, replacing := g.pendingByDevice[deviceID]
	effective := pending
	if !replacing {
		effective++
	}
	if effective > g.cfg.MaxPendingPerSubject {
		return ChallengeView{}, ErrPendingBudget
	}
	if replacing {
		if old, ok := g.challenges[oldID]; ok && old.State == statePending {
			old.State = stateSuperseded
			g.stats.Superseded++
			g.stats.Pending--
		}
		delete(g.pendingByDevice, deviceID)
	}
	g.seq++
	id := fmt.Sprintf("chal-%d", g.seq)
	c := &challenge{
		ID:           id,
		Subject:      subject,
		DeviceID:     deviceID,
		RequestID:    requestID,
		State:        statePending,
		ExpiresAt:    now + g.cfg.ChallengeSeconds,
		AttemptsLeft: g.cfg.MaxAttempts,
		Number:       deriveNumber(id),
	}
	g.challenges[id] = c
	g.pendingByDevice[deviceID] = id
	g.requests[reqKey] = requestRecord{ChallengeID: id, View: challengeView(c)}
	g.stats.Challenges++
	g.stats.Pending++
	return challengeView(c), nil
}

// Number returns the two-digit number bound to one challenge.
func (g *PushApprovalGuard) Number(challengeID string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.challenges[challengeID]
	if !ok {
		return "", ErrUnknownChallenge
	}
	return c.Number, nil
}

// Approve settles one challenge with the number shown to the user.
func (g *PushApprovalGuard) Approve(challengeID, deviceID, number string, now int64) (GrantView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.challenges[challengeID]
	if !ok {
		return GrantView{}, ErrUnknownChallenge
	}
	switch c.State {
	case stateSuperseded:
		return GrantView{}, ErrChallengeSuperseded
	case stateApproved:
		return GrantView{}, ErrChallengeUsed
	case stateDenied:
		return GrantView{}, ErrChallengeDenied
	case stateLocked:
		return GrantView{}, ErrChallengeLocked
	case stateCancelled:
		return GrantView{}, ErrChallengeNotPending
	}
	if now >= c.ExpiresAt {
		return GrantView{}, ErrChallengeExpired
	}
	if c.DeviceID != deviceID {
		return GrantView{}, ErrDeviceMismatch
	}
	if number != c.Number {
		c.AttemptsLeft--
		if c.AttemptsLeft <= 0 {
			c.AttemptsLeft = 0
			c.State = stateLocked
			g.stats.Locked++
			g.stats.Pending--
			delete(g.pendingByDevice, c.DeviceID)
		}
		return GrantView{}, ErrNumberMismatch
	}
	c.State = stateApproved
	g.stats.Approved++
	g.stats.Pending--
	delete(g.pendingByDevice, c.DeviceID)
	g.seq++
	gr := &grant{
		ID:          fmt.Sprintf("grant-%d", g.seq),
		Subject:     c.Subject,
		DeviceID:    c.DeviceID,
		ChallengeID: c.ID,
		ExpiresAt:   now + g.cfg.GrantSeconds,
	}
	g.grants[gr.ID] = gr
	g.stats.Grants++
	return grantView(gr), nil
}

// Deny rejects one pending challenge.
func (g *PushApprovalGuard) Deny(challengeID, deviceID string, now int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.challenges[challengeID]
	if !ok {
		return ErrUnknownChallenge
	}
	switch c.State {
	case stateSuperseded:
		return ErrChallengeSuperseded
	case stateDenied:
		return ErrChallengeDenied
	case statePending:
	default:
		return ErrChallengeNotPending
	}
	if now >= c.ExpiresAt {
		return ErrChallengeExpired
	}
	if c.DeviceID != deviceID {
		return ErrDeviceMismatch
	}
	c.State = stateDenied
	g.stats.Denied++
	g.stats.Pending--
	delete(g.pendingByDevice, c.DeviceID)
	return nil
}

// Consume uses one grant exactly once.
func (g *PushApprovalGuard) Consume(grantID string, now int64) (GrantView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	gr, ok := g.grants[grantID]
	if !ok {
		return GrantView{}, ErrUnknownGrant
	}
	if gr.Used {
		return GrantView{}, ErrGrantUsed
	}
	if now >= gr.ExpiresAt {
		return GrantView{}, ErrGrantExpired
	}
	gr.Used = true
	g.stats.Consumed++
	return grantView(gr), nil
}

// Inspect reads one challenge without changing it.
func (g *PushApprovalGuard) Inspect(challengeID string, now int64) (ChallengeView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.challenges[challengeID]
	if !ok {
		return ChallengeView{}, ErrUnknownChallenge
	}
	return challengeView(c), nil
}

// Cancel cancels one pending challenge.
func (g *PushApprovalGuard) Cancel(challengeID string, now int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.challenges[challengeID]
	if !ok {
		return ErrUnknownChallenge
	}
	if c.State == stateSuperseded {
		return ErrChallengeSuperseded
	}
	if c.State != statePending {
		return ErrChallengeNotPending
	}
	c.State = stateCancelled
	g.stats.Cancelled++
	g.stats.Pending--
	delete(g.pendingByDevice, c.DeviceID)
	return nil
}

// Sweep removes expired challenges and grants.
func (g *PushApprovalGuard) Sweep(now int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	removed := 0
	for id, c := range g.challenges {
		if now >= c.ExpiresAt {
			if c.State == statePending {
				g.stats.Pending--
			}
			if g.pendingByDevice[c.DeviceID] == id {
				delete(g.pendingByDevice, c.DeviceID)
			}
			delete(g.challenges, id)
			removed++
		}
	}
	for id, gr := range g.grants {
		if now >= gr.ExpiresAt {
			delete(g.grants, id)
			removed++
		}
	}
	return removed
}

// Stats reports challenge, grant and consumption counters.
func (g *PushApprovalGuard) Stats() PushStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot exports devices, challenges, grants and request settlements.
func (g *PushApprovalGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	doc := snapshotDoc{
		Magic:           snapshotMagic,
		Config:          g.cfg,
		Seq:             g.seq,
		Devices:         make(map[string]string, len(g.devices)),
		Challenges:      make(map[string]*challenge, len(g.challenges)),
		Grants:          make(map[string]*grant, len(g.grants)),
		Requests:        make(map[string]requestRecord, len(g.requests)),
		PendingByDevice: make(map[string]string, len(g.pendingByDevice)),
		Stats:           g.stats,
	}
	for k, v := range g.devices {
		doc.Devices[k] = v
	}
	for k, v := range g.challenges {
		cp := *v
		doc.Challenges[k] = &cp
	}
	for k, v := range g.grants {
		cp := *v
		doc.Grants[k] = &cp
	}
	for k, v := range g.requests {
		doc.Requests[k] = v
	}
	for k, v := range g.pendingByDevice {
		doc.PendingByDevice[k] = v
	}
	return json.Marshal(doc)
}

// Restore replaces the whole guard state from a snapshot.
func (g *PushApprovalGuard) Restore(data []byte) error {
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Devices == nil || doc.Challenges == nil ||
		doc.Grants == nil || doc.Requests == nil || doc.PendingByDevice == nil {
		return ErrBadSnapshot
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = doc.Config
	g.seq = doc.Seq
	g.devices = doc.Devices
	g.challenges = doc.Challenges
	g.grants = doc.Grants
	g.requests = doc.Requests
	g.pendingByDevice = doc.PendingByDevice
	g.stats = doc.Stats
	return nil
}
