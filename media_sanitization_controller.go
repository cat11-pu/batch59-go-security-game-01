package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the sanitization controller.
var (
	ErrInvalidAsset       = errors.New("invalid asset tag")
	ErrAssetExists        = errors.New("asset already registered")
	ErrAssetLimit         = errors.New("asset limit reached")
	ErrAssetRetired       = errors.New("asset tag is retired")
	ErrAssetNotFound      = errors.New("asset not found")
	ErrInvalidMedia       = errors.New("invalid media kind")
	ErrInvalidClass       = errors.New("invalid data class")
	ErrInvalidSize        = errors.New("invalid media size")
	ErrInvalidMethod      = errors.New("invalid sanitization method")
	ErrMethodInsufficient = errors.New("sanitization method insufficient")
	ErrMethodDowngrade    = errors.New("sanitization method downgrade")
	ErrInvalidState       = errors.New("asset in wrong state")
	ErrInvalidOperator    = errors.New("invalid operator")
	ErrInvalidReason      = errors.New("invalid failure reason")
	ErrInvalidWitness     = errors.New("verification witness required")
	ErrSampleBudget       = errors.New("verification sample budget exceeded")
	ErrResidualData       = errors.New("residual data detected")
	ErrAuditFull          = errors.New("audit event limit reached")
	ErrAuditBroken        = errors.New("audit chain broken")
	ErrBadSnapshot        = errors.New("malformed sanitization snapshot")
)

// Media kinds accepted by the controller.
const (
	MediaHDD  = "hdd"
	MediaSSD  = "ssd"
	MediaTape = "tape"
)

// Data classifications accepted by the controller.
const (
	ClassPublic   = "public"
	ClassInternal = "internal"
	ClassSecret   = "secret"
)

// Sanitization methods accepted by the controller.
const (
	MethodClear   = "clear"
	MethodPurge   = "purge"
	MethodDestroy = "destroy"
)

// Device states.
const (
	StateRegistered = "registered"
	StatePlanned    = "planned"
	StateSanitized  = "sanitized"
	StateVerified   = "verified"
	StateReleased   = "released"
	StateDestroyed  = "destroyed"
	StateFailed     = "failed"
)

// SanitizeConfig carries the controller limits.
type SanitizeConfig struct {
	MaxDevices        int
	MaxVerifyAttempts int
	MaxSampleBlocks   int
	MaxAuditEvents    int
}

// DeviceSpec is the registration input for one storage device.
type DeviceSpec struct {
	AssetTag string
	Media    string
	Class    string
	SizeGB   int
}

// DeviceState is the observable state of one device.
type DeviceState struct {
	AssetTag     string
	Media        string
	Class        string
	SizeGB       int
	State        string
	Method       string
	Operator     string
	Attempts     int
	SampleBlocks int
	Witness      string
}

// SampleResult is one verification readback.
type SampleResult struct {
	Witness    string
	BlocksRead int
	Residual   bool
}

// AuditEvent is one link of the tamper-evident audit chain.
type AuditEvent struct {
	Seq      int
	AssetTag string
	Action   string
	From     string
	To       string
	Detail   string
	PrevHash string
	Hash     string
}

type deviceRecord struct {
	tag          string
	media        string
	class        string
	sizeGB       int
	state        string
	method       string
	operator     string
	attempts     int
	sampleBlocks int
	witness      string
}

// MediaSanitizationController owns device sanitization state and its audit chain.
type MediaSanitizationController struct {
	cfg SanitizeConfig

	mu         sync.Mutex
	devices    map[string]*deviceRecord
	tombstones map[string]bool
	events     []AuditEvent
	lastHash   string
}

// NewMediaSanitizationController builds an empty controller with the given limits.
func NewMediaSanitizationController(cfg SanitizeConfig) *MediaSanitizationController {
	return &MediaSanitizationController{
		cfg:        cfg,
		devices:    make(map[string]*deviceRecord),
		tombstones: make(map[string]bool),
	}
}

// Config returns the limits the controller was built with.
func (c *MediaSanitizationController) Config() SanitizeConfig {
	return c.cfg
}

// RegisterDevice adds one storage device in registered state.
func (c *MediaSanitizationController) RegisterDevice(spec DeviceSpec) (DeviceState, error) {
	tag := strings.TrimSpace(spec.AssetTag)
	if tag == "" {
		return DeviceState{}, ErrInvalidAsset
	}
	if !validMedia(spec.Media) {
		return DeviceState{}, ErrInvalidMedia
	}
	if !validClass(spec.Class) {
		return DeviceState{}, ErrInvalidClass
	}
	if spec.SizeGB <= 0 {
		return DeviceState{}, ErrInvalidSize
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.tombstones[tag] {
		return DeviceState{}, ErrAssetRetired
	}
	if _, ok := c.devices[tag]; ok {
		return DeviceState{}, ErrAssetExists
	}
	if len(c.devices) >= c.cfg.MaxDevices {
		return DeviceState{}, ErrAssetLimit
	}

	record := &deviceRecord{
		tag:    tag,
		media:  spec.Media,
		class:  spec.Class,
		sizeGB: spec.SizeGB,
		state:  StateRegistered,
	}
	c.devices[tag] = record
	if err := c.appendEventLocked(tag, "register", "", StateRegistered, ""); err != nil {
		delete(c.devices, tag)
		return DeviceState{}, err
	}
	return record.view(), nil
}

// PlanSanitization assigns a method that is adequate for the class and media.
func (c *MediaSanitizationController) PlanSanitization(tag string, method string) (DeviceState, error) {
	if !validMethod(method) {
		return DeviceState{}, ErrInvalidMethod
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	record, err := c.deviceLocked(tag)
	if err != nil {
		return DeviceState{}, err
	}
	if record.state != StateRegistered && record.state != StateFailed {
		return DeviceState{}, ErrInvalidState
	}
	if !methodAdequate(record.media, record.class, method) {
		return DeviceState{}, ErrMethodInsufficient
	}
	if record.state == StateFailed && methodRank(method) < methodRank(record.method) {
		return DeviceState{}, ErrMethodDowngrade
	}

	from := record.state
	previousMethod := record.method
	previousOperator := record.operator
	previousWitness := record.witness
	record.state = StatePlanned
	record.method = method
	record.operator = ""
	record.witness = ""
	if err := c.appendEventLocked(record.tag, "plan", from, StatePlanned, method); err != nil {
		record.state = from
		record.method = previousMethod
		record.operator = previousOperator
		record.witness = previousWitness
		return DeviceState{}, err
	}
	return record.view(), nil
}

// ApplySanitization records the operator and moves a planned device to sanitized.
func (c *MediaSanitizationController) ApplySanitization(tag, operator string) (DeviceState, error) {
	if strings.TrimSpace(operator) == "" {
		return DeviceState{}, ErrInvalidOperator
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	record, err := c.deviceLocked(tag)
	if err != nil {
		return DeviceState{}, err
	}
	if record.state != StatePlanned {
		return DeviceState{}, ErrInvalidState
	}

	from := record.state
	record.state = StateSanitized
	record.operator = operator
	if err := c.appendEventLocked(record.tag, "apply", from, StateSanitized, operator); err != nil {
		record.state = from
		record.operator = ""
		return DeviceState{}, err
	}
	return record.view(), nil
}

// RecordVerification consumes one verification attempt and its sample result.
func (c *MediaSanitizationController) RecordVerification(tag string, sample SampleResult) (DeviceState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, err := c.deviceLocked(tag)
	if err != nil {
		return DeviceState{}, err
	}
	if record.state != StateSanitized {
		return DeviceState{}, ErrInvalidState
	}
	if record.attempts >= c.cfg.MaxVerifyAttempts {
		return DeviceState{}, ErrSampleBudget
	}

	if record.method == MethodDestroy {
		if strings.TrimSpace(sample.Witness) == "" {
			return DeviceState{}, ErrInvalidWitness
		}
	} else if sample.BlocksRead < 1 || sample.BlocksRead > c.cfg.MaxSampleBlocks {
		return DeviceState{}, ErrSampleBudget
	}

	previousAttempts := record.attempts
	previousSampleBlocks := record.sampleBlocks
	previousWitness := record.witness
	record.attempts++
	record.sampleBlocks = sample.BlocksRead

	from := record.state
	if sample.Residual {
		record.state = StateFailed
		if err := c.appendEventLocked(record.tag, "verify", from, StateFailed, "residual"); err != nil {
			record.state = from
			record.attempts = previousAttempts
			record.sampleBlocks = previousSampleBlocks
			return DeviceState{}, err
		}
		return record.view(), ErrResidualData
	}

	record.state = StateVerified
	record.witness = strings.TrimSpace(sample.Witness)
	if err := c.appendEventLocked(record.tag, "verify", from, StateVerified, ""); err != nil {
		record.state = from
		record.attempts = previousAttempts
		record.sampleBlocks = previousSampleBlocks
		record.witness = previousWitness
		return DeviceState{}, err
	}
	return record.view(), nil
}

// FailSanitization moves a planned or sanitized device to failed.
func (c *MediaSanitizationController) FailSanitization(tag, reason string) (DeviceState, error) {
	if strings.TrimSpace(reason) == "" {
		return DeviceState{}, ErrInvalidReason
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	record, err := c.deviceLocked(tag)
	if err != nil {
		return DeviceState{}, err
	}
	if record.state != StatePlanned && record.state != StateSanitized {
		return DeviceState{}, ErrInvalidState
	}

	from := record.state
	record.state = StateFailed
	if err := c.appendEventLocked(record.tag, "fail", from, StateFailed, reason); err != nil {
		record.state = from
		return DeviceState{}, err
	}
	return record.view(), nil
}

// ReleaseDevice retires a verified device to its destination.
func (c *MediaSanitizationController) ReleaseDevice(tag, destination string) (DeviceState, error) {
	if strings.TrimSpace(destination) == "" {
		return DeviceState{}, ErrInvalidState
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	record, err := c.deviceLocked(tag)
	if err != nil {
		return DeviceState{}, err
	}
	if record.state != StateVerified {
		return DeviceState{}, ErrInvalidState
	}

	target := StateReleased
	if record.method == MethodDestroy {
		target = StateDestroyed
	}

	from := record.state
	record.state = target
	if err := c.appendEventLocked(record.tag, "release", from, target, destination); err != nil {
		record.state = from
		return DeviceState{}, err
	}

	view := record.view()
	delete(c.devices, record.tag)
	c.tombstones[record.tag] = true
	return view, nil
}

// Device returns one device state.
func (c *MediaSanitizationController) Device(tag string) (DeviceState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.devices[strings.TrimSpace(tag)]
	if !ok {
		return DeviceState{}, false
	}
	return record.view(), true
}

// DeviceCount returns the number of live devices.
func (c *MediaSanitizationController) DeviceCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.devices)
}

// Events returns a copy of the audit chain.
func (c *MediaSanitizationController) Events() []AuditEvent {
	c.mu.Lock()
	defer c.mu.Unlock()

	events := make([]AuditEvent, len(c.events))
	copy(events, c.events)
	return events
}

// VerifyAudit recomputes the audit chain and returns its length.
func (c *MediaSanitizationController) VerifyAudit() (int, error) {
	c.mu.Lock()
	events := make([]AuditEvent, len(c.events))
	copy(events, c.events)
	c.mu.Unlock()

	if err := verifyAuditChain(events); err != nil {
		return 0, err
	}
	return len(events), nil
}

// Snapshot exports devices, tombstones and the audit chain.
func (c *MediaSanitizationController) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return marshalSanitizeSnapshot(c)
}

// Restore replaces the whole controller state from a snapshot.
func (c *MediaSanitizationController) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap sanitizeSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	devices := make(map[string]*deviceRecord, len(snap.Devices))
	tombstones := make(map[string]bool, len(snap.Tombstones))

	for _, state := range snap.Devices {
		tag := strings.TrimSpace(state.AssetTag)
		if tag == "" || tag != state.AssetTag {
			return ErrBadSnapshot
		}
		if !validMedia(state.Media) || !validClass(state.Class) || state.SizeGB <= 0 {
			return ErrBadSnapshot
		}
		switch state.State {
		case StateRegistered, StatePlanned, StateSanitized, StateVerified, StateFailed:
		default:
			return ErrBadSnapshot
		}
		if state.Attempts < 0 || state.SampleBlocks < 0 {
			return ErrBadSnapshot
		}
		switch state.State {
		case StateRegistered:
			if state.Method != "" || state.Operator != "" {
				return ErrBadSnapshot
			}
		case StatePlanned, StateSanitized, StateVerified, StateFailed:
			if !validMethod(state.Method) {
				return ErrBadSnapshot
			}
		}
		if _, exists := devices[tag]; exists {
			return ErrBadSnapshot
		}
		devices[tag] = &deviceRecord{
			tag:          tag,
			media:        state.Media,
			class:        state.Class,
			sizeGB:       state.SizeGB,
			state:        state.State,
			method:       state.Method,
			operator:     state.Operator,
			attempts:     state.Attempts,
			sampleBlocks: state.SampleBlocks,
			witness:      state.Witness,
		}
	}

	for _, tag := range snap.Tombstones {
		trimmed := strings.TrimSpace(tag)
		if trimmed == "" || trimmed != tag {
			return ErrBadSnapshot
		}
		if _, exists := devices[trimmed]; exists {
			return ErrBadSnapshot
		}
		tombstones[trimmed] = true
	}

	if len(snap.Events) > c.cfg.MaxAuditEvents {
		return ErrBadSnapshot
	}
	if err := verifyAuditChain(snap.Events); err != nil {
		return ErrBadSnapshot
	}
	lastHash := ""
	if len(snap.Events) > 0 {
		lastHash = snap.Events[len(snap.Events)-1].Hash
	}
	if snap.LastHash != lastHash {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.devices = devices
	c.tombstones = tombstones
	c.events = snap.Events
	c.lastHash = snap.LastHash
	return nil
}

func validMedia(media string) bool {
	return media == MediaHDD || media == MediaSSD || media == MediaTape
}

func validClass(class string) bool {
	return class == ClassPublic || class == ClassInternal || class == ClassSecret
}

func validMethod(method string) bool {
	return method == MethodClear || method == MethodPurge || method == MethodDestroy
}

func methodRank(method string) int {
	switch method {
	case MethodClear:
		return 1
	case MethodPurge:
		return 2
	case MethodDestroy:
		return 3
	}
	return 0
}

func methodAdequate(media, class, method string) bool {
	if media == MediaTape {
		return method == MethodDestroy
	}
	switch class {
	case ClassPublic:
		return validMethod(method)
	case ClassInternal:
		return method == MethodPurge || method == MethodDestroy
	case ClassSecret:
		return method == MethodDestroy
	}
	return false
}

func (c *MediaSanitizationController) deviceLocked(tag string) (*deviceRecord, error) {
	if strings.TrimSpace(tag) == "" {
		return nil, ErrInvalidAsset
	}
	d, ok := c.devices[tag]
	if !ok {
		if c.tombstones[tag] {
			return nil, ErrAssetRetired
		}
		return nil, ErrAssetNotFound
	}
	return d, nil
}

func (d *deviceRecord) view() DeviceState {
	return DeviceState{
		AssetTag:     d.tag,
		Media:        d.media,
		Class:        d.class,
		SizeGB:       d.sizeGB,
		State:        d.state,
		Method:       d.method,
		Operator:     d.operator,
		Attempts:     d.attempts,
		SampleBlocks: d.sampleBlocks,
		Witness:      d.witness,
	}
}

func auditHash(prev string, e AuditEvent) string {
	raw := fmt.Sprintf("%s|%d|%s|%s|%s|%s|%s", prev, e.Seq, e.AssetTag, e.Action, e.From, e.To, e.Detail)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (c *MediaSanitizationController) appendEventLocked(tag, action, from, to, detail string) error {
	if len(c.events) >= c.cfg.MaxAuditEvents {
		return ErrAuditFull
	}
	e := AuditEvent{
		Seq:      len(c.events) + 1,
		AssetTag: tag,
		Action:   action,
		From:     from,
		To:       to,
		Detail:   detail,
		PrevHash: c.lastHash,
	}
	e.Hash = auditHash(e.PrevHash, e)
	c.events = append(c.events, e)
	c.lastHash = e.Hash
	return nil
}

func verifyAuditChain(events []AuditEvent) error {
	prev := ""
	for i, e := range events {
		if e.Seq != i+1 || e.PrevHash != prev || e.Hash == "" {
			return ErrAuditBroken
		}
		if auditHash(e.PrevHash, e) != e.Hash {
			return ErrAuditBroken
		}
		prev = e.Hash
	}
	return nil
}

type sanitizeSnapshot struct {
	Version    int           `json:"version"`
	Devices    []DeviceState `json:"devices"`
	Tombstones []string      `json:"tombstones"`
	Events     []AuditEvent  `json:"events"`
	LastHash   string        `json:"last_hash"`
}

func marshalSanitizeSnapshot(c *MediaSanitizationController) ([]byte, error) {
	snap := sanitizeSnapshot{Version: 1, LastHash: c.lastHash}
	tags := make([]string, 0, len(c.devices))
	for tag := range c.devices {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for _, tag := range tags {
		snap.Devices = append(snap.Devices, c.devices[tag].view())
	}
	for tag := range c.tombstones {
		snap.Tombstones = append(snap.Tombstones, tag)
	}
	sort.Strings(snap.Tombstones)
	for _, e := range c.events {
		snap.Events = append(snap.Events, e)
	}
	return json.Marshal(snap)
}
