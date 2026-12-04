package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the attach warden.
var (
	ErrInvalidConfig     = errors.New("invalid warden config")
	ErrInvalidRequest    = errors.New("invalid attach request")
	ErrTargetExists      = errors.New("target already registered")
	ErrTargetLimit       = errors.New("target limit reached")
	ErrTargetNotFound    = errors.New("target not found")
	ErrAlreadyTraced     = errors.New("target already traced by another tracer")
	ErrNotTraced         = errors.New("target is not traced")
	ErrNotTracer         = errors.New("caller is not the current tracer")
	ErrYamaDenied        = errors.New("yama scope denied attach")
	ErrUIDMismatch       = errors.New("tracer uid mismatch")
	ErrNamespaceMismatch = errors.New("user namespace mismatch")
	ErrNotDumpable       = errors.New("target is not dumpable")
	ErrTracerQuota       = errors.New("per-tracer trace quota reached")
	ErrGlobalQuota       = errors.New("global trace quota reached")
	ErrRequestConflict   = errors.New("request id reused for different payload")
	ErrBadSnapshot       = errors.New("malformed warden snapshot")
)

// Config carries the hard limits of one warden.
type Config struct {
	MaxTargets   int
	MaxTracees   int
	MaxPerTracer int
	MaxEvents    int
	YamaScope    int
}

// Target is one traceable process record.
type Target struct {
	PID       int
	UID       int
	ParentPID int
	Dumpable  bool
	UserNS    string
}

// AttachRequest asks to attach one tracer to one target.
type AttachRequest struct {
	RequestID    string
	TracerPID    int
	TracerUID    int
	TargetPID    int
	CapSysPtrace bool
	SameUserNS   bool
}

// AttachResult is the verdict of one attach request.
type AttachResult struct {
	Allowed     bool
	TracerPID   int
	TargetPID   int
	Reason      string
	Duplicate   bool
	TraceeCount int
}

// AuditEvent is one append-only decision record.
type AuditEvent struct {
	Seq       uint64
	Kind      string
	TracerPID int
	TargetPID int
	Allowed   bool
	Reason    string
}

// WardenStats summarizes attach decisions.
type WardenStats struct {
	Targets     int
	Traced      int
	Attachments int
	Denials     int
	Detaches    int
	Execs       int
}

type attachRecord struct {
	Request AttachRequest
	Result  AttachResult
}

type detachRecord struct {
	TracerPID int
	TargetPID int
}

type execRecord struct {
	TargetPID int
	Setuid    bool
}

// PtraceAttachWarden decides process trace attachments.
type PtraceAttachWarden struct {
	mu sync.Mutex

	cfg     Config
	targets map[int]Target

	// relations maps one target to its single tracer.
	relations map[int]int
	// traceesByTracer is the reverse index used for quotas and Tracees.
	traceesByTracer map[int]map[int]struct{}

	attachRequests map[string]attachRecord
	detachRequests map[string]detachRecord
	execRequests   map[string]execRecord

	events  []AuditEvent
	nextSeq uint64
	stats   WardenStats
}

// NewPtraceAttachWarden creates an empty warden.
func NewPtraceAttachWarden(cfg Config) *PtraceAttachWarden {
	return &PtraceAttachWarden{
		cfg:             cfg,
		targets:         make(map[int]Target),
		relations:       make(map[int]int),
		traceesByTracer: make(map[int]map[int]struct{}),
		attachRequests:  make(map[string]attachRecord),
		detachRequests:  make(map[string]detachRecord),
		execRequests:    make(map[string]execRecord),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxTargets > 0 &&
		cfg.MaxTracees > 0 &&
		cfg.MaxPerTracer > 0 &&
		cfg.MaxEvents > 0 &&
		cfg.YamaScope >= 0 && cfg.YamaScope <= 3
}

func validTarget(target Target) bool {
	return target.PID > 0 &&
		target.ParentPID > 0 &&
		target.UID >= 0 &&
		target.UserNS != ""
}

func sameAttachPayload(a, b AttachRequest) bool {
	return a.TracerPID == b.TracerPID &&
		a.TracerUID == b.TracerUID &&
		a.TargetPID == b.TargetPID &&
		a.CapSysPtrace == b.CapSysPtrace &&
		a.SameUserNS == b.SameUserNS
}

// Config returns the configured limits.
func (w *PtraceAttachWarden) Config() Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// SetYamaScope changes the active trace scope.
func (w *PtraceAttachWarden) SetYamaScope(scope int) error {
	if scope < 0 || scope > 3 {
		return ErrInvalidRequest
	}
	w.mu.Lock()
	w.cfg.YamaScope = scope
	w.mu.Unlock()
	return nil
}

// RegisterTarget adds one traceable process.
func (w *PtraceAttachWarden) RegisterTarget(target Target) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validConfig(w.cfg) {
		return ErrInvalidConfig
	}
	if !validTarget(target) {
		return ErrInvalidRequest
	}
	if _, ok := w.targets[target.PID]; ok {
		return ErrTargetExists
	}
	if len(w.targets) >= w.cfg.MaxTargets {
		return ErrTargetLimit
	}
	w.targets[target.PID] = target
	return nil
}

// UnregisterTarget removes one target and any trace relationship.
func (w *PtraceAttachWarden) UnregisterTarget(pid int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	_, ok := w.targets[pid]
	if !ok {
		return ErrTargetNotFound
	}
	delete(w.targets, pid)

	tracerPID := 0
	if tracer, traced := w.relations[pid]; traced {
		tracerPID = tracer
		w.removeRelationLocked(pid, tracer)
		w.stats.Detaches++
	}
	w.appendEventLocked("detach", tracerPID, pid, true, "unregister")
	return nil
}

// Target returns one registered target.
func (w *PtraceAttachWarden) Target(pid int) (Target, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	target, ok := w.targets[pid]
	return target, ok
}

// Attach decides one tracer attachment.
func (w *PtraceAttachWarden) Attach(req AttachRequest) (AttachResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validConfig(w.cfg) {
		return AttachResult{}, ErrInvalidConfig
	}
	if req.RequestID == "" || req.TracerPID <= 0 || req.TargetPID <= 0 {
		return w.rejectAttachLocked(req, ErrInvalidRequest)
	}

	if rec, ok := w.attachRequests[req.RequestID]; ok {
		if !sameAttachPayload(rec.Request, req) {
			return w.rejectAttachLocked(req, ErrRequestConflict)
		}
		result := rec.Result
		result.Duplicate = true
		return result, nil
	}

	target, ok := w.targets[req.TargetPID]
	if !ok {
		return w.rejectAttachLocked(req, ErrTargetNotFound)
	}

	if tracer, traced := w.relations[req.TargetPID]; traced {
		if tracer != req.TracerPID {
			return w.rejectAttachLocked(req, ErrAlreadyTraced)
		}
		result := AttachResult{
			Allowed:     true,
			TracerPID:   req.TracerPID,
			TargetPID:   req.TargetPID,
			Reason:      "already traced",
			Duplicate:   true,
			TraceeCount: len(w.traceesByTracer[tracer]),
		}
		w.attachRequests[req.RequestID] = attachRecord{Request: req, Result: result}
		return result, nil
	}

	if err := w.policyErrorLocked(req, target); err != nil {
		return w.rejectAttachLocked(req, err)
	}

	if len(w.traceesByTracer[req.TracerPID]) >= w.cfg.MaxPerTracer {
		return w.rejectAttachLocked(req, ErrTracerQuota)
	}
	if len(w.relations) >= w.cfg.MaxTracees {
		return w.rejectAttachLocked(req, ErrGlobalQuota)
	}

	w.relations[req.TargetPID] = req.TracerPID
	tracees := w.traceesByTracer[req.TracerPID]
	if tracees == nil {
		tracees = make(map[int]struct{})
		w.traceesByTracer[req.TracerPID] = tracees
	}
	tracees[req.TargetPID] = struct{}{}
	w.stats.Attachments++

	result := AttachResult{
		Allowed:     true,
		TracerPID:   req.TracerPID,
		TargetPID:   req.TargetPID,
		Reason:      "attached",
		TraceeCount: len(tracees),
	}
	w.attachRequests[req.RequestID] = attachRecord{Request: req, Result: result}
	w.appendEventLocked("attach", req.TracerPID, req.TargetPID, true, result.Reason)
	return result, nil
}

func (w *PtraceAttachWarden) policyErrorLocked(req AttachRequest, target Target) error {
	switch w.cfg.YamaScope {
	case 3:
		return ErrYamaDenied
	case 2:
		if !req.CapSysPtrace {
			return ErrYamaDenied
		}
	case 1:
		if !req.CapSysPtrace && req.TracerPID != target.ParentPID {
			return ErrYamaDenied
		}
	}

	if !req.CapSysPtrace {
		if req.TracerUID != target.UID {
			return ErrUIDMismatch
		}
		if !req.SameUserNS {
			return ErrNamespaceMismatch
		}
		if !target.Dumpable {
			return ErrNotDumpable
		}
	}
	return nil
}

func (w *PtraceAttachWarden) rejectAttachLocked(req AttachRequest, err error) (AttachResult, error) {
	w.stats.Denials++
	w.appendEventLocked("attach", req.TracerPID, req.TargetPID, false, err.Error())
	return AttachResult{
		TracerPID: req.TracerPID,
		TargetPID: req.TargetPID,
		Reason:    err.Error(),
	}, err
}

// Detach removes one trace relationship.
func (w *PtraceAttachWarden) Detach(tracerPID, targetPID int, requestID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if requestID == "" || tracerPID <= 0 || targetPID <= 0 {
		return ErrInvalidRequest
	}
	if rec, ok := w.detachRequests[requestID]; ok {
		if rec.TracerPID != tracerPID || rec.TargetPID != targetPID {
			return ErrRequestConflict
		}
		return nil
	}

	tracer, ok := w.relations[targetPID]
	if !ok {
		return ErrNotTraced
	}
	if tracer != tracerPID {
		return ErrNotTracer
	}

	w.removeRelationLocked(targetPID, tracer)
	w.stats.Detaches++
	w.detachRequests[requestID] = detachRecord{TracerPID: tracerPID, TargetPID: targetPID}
	w.appendEventLocked("detach", tracerPID, targetPID, true, "detach")
	return nil
}

// Exec records one exec transition of a target.
func (w *PtraceAttachWarden) Exec(targetPID int, setuid bool, requestID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validConfig(w.cfg) {
		return ErrInvalidConfig
	}
	if requestID == "" || targetPID <= 0 {
		return ErrInvalidRequest
	}
	if rec, ok := w.execRequests[requestID]; ok {
		if rec.TargetPID != targetPID || rec.Setuid != setuid {
			return ErrRequestConflict
		}
		return nil
	}

	target, ok := w.targets[targetPID]
	if !ok {
		return ErrTargetNotFound
	}

	tracerPID := 0
	if tracer, traced := w.relations[targetPID]; traced {
		tracerPID = tracer
		if setuid {
			w.removeRelationLocked(targetPID, tracer)
			w.stats.Detaches++
		}
	}
	if setuid {
		target.Dumpable = false
		w.targets[targetPID] = target
	}

	w.stats.Execs++
	w.execRequests[requestID] = execRecord{TargetPID: targetPID, Setuid: setuid}
	reason := "exec"
	if setuid {
		reason = "setuid-exec"
	}
	w.appendEventLocked("exec", tracerPID, targetPID, true, reason)
	return nil
}

func (w *PtraceAttachWarden) removeRelationLocked(targetPID, tracerPID int) {
	delete(w.relations, targetPID)
	tracees := w.traceesByTracer[tracerPID]
	delete(tracees, targetPID)
	if len(tracees) == 0 {
		delete(w.traceesByTracer, tracerPID)
	}
}

func (w *PtraceAttachWarden) appendEventLocked(kind string, tracerPID, targetPID int, allowed bool, reason string) {
	if w.cfg.MaxEvents <= 0 {
		return
	}
	w.nextSeq++
	event := AuditEvent{
		Seq:       w.nextSeq,
		Kind:      kind,
		TracerPID: tracerPID,
		TargetPID: targetPID,
		Allowed:   allowed,
		Reason:    reason,
	}
	w.events = append(w.events, event)
	if len(w.events) > w.cfg.MaxEvents {
		drop := len(w.events) - w.cfg.MaxEvents
		copy(w.events, w.events[drop:])
		w.events = w.events[:w.cfg.MaxEvents]
	}
}

// TracedBy returns the current tracer of a target.
func (w *PtraceAttachWarden) TracedBy(targetPID int) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	tracer, ok := w.relations[targetPID]
	return tracer, ok
}

// Tracees returns the targets traced by one tracer.
func (w *PtraceAttachWarden) Tracees(tracerPID int) []int {
	w.mu.Lock()
	defer w.mu.Unlock()

	tracees := make([]int, 0, len(w.traceesByTracer[tracerPID]))
	for targetPID := range w.traceesByTracer[tracerPID] {
		tracees = append(tracees, targetPID)
	}
	sort.Ints(tracees)
	return tracees
}

// Events returns the retained audit events.
func (w *PtraceAttachWarden) Events() []AuditEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	events := make([]AuditEvent, len(w.events))
	copy(events, w.events)
	return events
}

// Stats returns warden counters.
func (w *PtraceAttachWarden) Stats() WardenStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	stats := w.stats
	stats.Targets = len(w.targets)
	stats.Traced = len(w.relations)
	return stats
}

type relationSnapshot struct {
	TargetPID int `json:"target_pid"`
	TracerPID int `json:"tracer_pid"`
}

type attachRequestSnapshot struct {
	RequestID string        `json:"request_id"`
	Request   AttachRequest `json:"request"`
	Result    AttachResult  `json:"result"`
}

type detachRequestSnapshot struct {
	RequestID string `json:"request_id"`
	TracerPID int    `json:"tracer_pid"`
	TargetPID int    `json:"target_pid"`
}

type execRequestSnapshot struct {
	RequestID string `json:"request_id"`
	TargetPID int    `json:"target_pid"`
	Setuid    bool   `json:"setuid"`
}

type wardenSnapshot struct {
	Version        int                     `json:"version"`
	Config         Config                  `json:"config"`
	Targets        []Target                `json:"targets"`
	Relations      []relationSnapshot      `json:"relations"`
	AttachRequests []attachRequestSnapshot `json:"attach_requests"`
	DetachRequests []detachRequestSnapshot `json:"detach_requests"`
	ExecRequests   []execRequestSnapshot   `json:"exec_requests"`
	Events         []AuditEvent            `json:"events"`
	NextSeq        uint64                  `json:"next_seq"`
	Stats          WardenStats             `json:"stats"`
}

const snapshotVersion = 1

// Snapshot serializes the whole warden.
func (w *PtraceAttachWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	snap := wardenSnapshot{
		Version: snapshotVersion,
		Config:  w.cfg,
		Events:  append([]AuditEvent(nil), w.events...),
		NextSeq: w.nextSeq,
		Stats:   w.stats,
	}
	snap.Stats.Targets = len(w.targets)
	snap.Stats.Traced = len(w.relations)

	for _, target := range w.targets {
		snap.Targets = append(snap.Targets, target)
	}
	sort.Slice(snap.Targets, func(i, j int) bool {
		return snap.Targets[i].PID < snap.Targets[j].PID
	})

	for targetPID, tracerPID := range w.relations {
		snap.Relations = append(snap.Relations, relationSnapshot{
			TargetPID: targetPID,
			TracerPID: tracerPID,
		})
	}
	sort.Slice(snap.Relations, func(i, j int) bool {
		return snap.Relations[i].TargetPID < snap.Relations[j].TargetPID
	})

	for requestID, rec := range w.attachRequests {
		snap.AttachRequests = append(snap.AttachRequests, attachRequestSnapshot{
			RequestID: requestID,
			Request:   rec.Request,
			Result:    rec.Result,
		})
	}
	sort.Slice(snap.AttachRequests, func(i, j int) bool {
		return snap.AttachRequests[i].RequestID < snap.AttachRequests[j].RequestID
	})

	for requestID, rec := range w.detachRequests {
		snap.DetachRequests = append(snap.DetachRequests, detachRequestSnapshot{
			RequestID: requestID,
			TracerPID: rec.TracerPID,
			TargetPID: rec.TargetPID,
		})
	}
	sort.Slice(snap.DetachRequests, func(i, j int) bool {
		return snap.DetachRequests[i].RequestID < snap.DetachRequests[j].RequestID
	})

	for requestID, rec := range w.execRequests {
		snap.ExecRequests = append(snap.ExecRequests, execRequestSnapshot{
			RequestID: requestID,
			TargetPID: rec.TargetPID,
			Setuid:    rec.Setuid,
		})
	}
	sort.Slice(snap.ExecRequests, func(i, j int) bool {
		return snap.ExecRequests[i].RequestID < snap.ExecRequests[j].RequestID
	})

	return json.Marshal(snap)
}

// Restore replaces the whole warden from a snapshot.
func (w *PtraceAttachWarden) Restore(data []byte) error {
	var snap wardenSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(&snap) {
		return ErrBadSnapshot
	}

	targets := make(map[int]Target, len(snap.Targets))
	for _, target := range snap.Targets {
		targets[target.PID] = target
	}

	relations := make(map[int]int, len(snap.Relations))
	traceesByTracer := make(map[int]map[int]struct{})
	for _, relation := range snap.Relations {
		relations[relation.TargetPID] = relation.TracerPID
		tracees := traceesByTracer[relation.TracerPID]
		if tracees == nil {
			tracees = make(map[int]struct{})
			traceesByTracer[relation.TracerPID] = tracees
		}
		tracees[relation.TargetPID] = struct{}{}
	}

	attachRequests := make(map[string]attachRecord, len(snap.AttachRequests))
	for _, rec := range snap.AttachRequests {
		attachRequests[rec.RequestID] = attachRecord{Request: rec.Request, Result: rec.Result}
	}
	detachRequests := make(map[string]detachRecord, len(snap.DetachRequests))
	for _, rec := range snap.DetachRequests {
		detachRequests[rec.RequestID] = detachRecord{TracerPID: rec.TracerPID, TargetPID: rec.TargetPID}
	}
	execRequests := make(map[string]execRecord, len(snap.ExecRequests))
	for _, rec := range snap.ExecRequests {
		execRequests[rec.RequestID] = execRecord{TargetPID: rec.TargetPID, Setuid: rec.Setuid}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = snap.Config
	w.targets = targets
	w.relations = relations
	w.traceesByTracer = traceesByTracer
	w.attachRequests = attachRequests
	w.detachRequests = detachRequests
	w.execRequests = execRequests
	w.events = append([]AuditEvent(nil), snap.Events...)
	w.nextSeq = snap.NextSeq
	w.stats = snap.Stats
	return nil
}

func validSnapshot(snap *wardenSnapshot) bool {
	if snap.Version != snapshotVersion {
		return false
	}

	targets := make(map[int]struct{}, len(snap.Targets))
	for _, target := range snap.Targets {
		if !validTarget(target) {
			return false
		}
		if _, ok := targets[target.PID]; ok {
			return false
		}
		targets[target.PID] = struct{}{}
	}

	relations := make(map[int]int, len(snap.Relations))
	perTracer := make(map[int]int)
	for _, relation := range snap.Relations {
		if relation.TracerPID <= 0 || relation.TargetPID <= 0 {
			return false
		}
		if _, ok := targets[relation.TargetPID]; !ok {
			return false
		}
		if _, ok := relations[relation.TargetPID]; ok {
			return false
		}
		relations[relation.TargetPID] = relation.TracerPID
		perTracer[relation.TracerPID]++
	}

	if snap.Config.MaxTargets > 0 && len(targets) > snap.Config.MaxTargets {
		return false
	}
	if snap.Config.MaxTracees > 0 && len(relations) > snap.Config.MaxTracees {
		return false
	}
	if snap.Config.MaxPerTracer > 0 {
		for _, count := range perTracer {
			if count > snap.Config.MaxPerTracer {
				return false
			}
		}
	}

	attachRequests := make(map[string]struct{}, len(snap.AttachRequests))
	for _, rec := range snap.AttachRequests {
		if rec.RequestID == "" || rec.Request.RequestID != rec.RequestID {
			return false
		}
		if !rec.Result.Allowed {
			return false
		}
		if rec.Result.TracerPID != rec.Request.TracerPID || rec.Result.TargetPID != rec.Request.TargetPID {
			return false
		}
		if _, ok := attachRequests[rec.RequestID]; ok {
			return false
		}
		attachRequests[rec.RequestID] = struct{}{}
	}

	detachRequests := make(map[string]struct{}, len(snap.DetachRequests))
	for _, rec := range snap.DetachRequests {
		if rec.RequestID == "" || rec.TracerPID <= 0 || rec.TargetPID <= 0 {
			return false
		}
		if _, ok := detachRequests[rec.RequestID]; ok {
			return false
		}
		detachRequests[rec.RequestID] = struct{}{}
	}

	execRequests := make(map[string]struct{}, len(snap.ExecRequests))
	for _, rec := range snap.ExecRequests {
		if rec.RequestID == "" || rec.TargetPID <= 0 {
			return false
		}
		if _, ok := execRequests[rec.RequestID]; ok {
			return false
		}
		execRequests[rec.RequestID] = struct{}{}
	}

	if !validConfig(snap.Config) {
		if len(targets) != 0 || len(relations) != 0 || len(attachRequests) != 0 ||
			len(detachRequests) != 0 || len(execRequests) != 0 || len(snap.Events) != 0 ||
			snap.NextSeq != 0 || snap.Stats.Attachments != 0 || snap.Stats.Denials != 0 ||
			snap.Stats.Detaches != 0 || snap.Stats.Execs != 0 {
			return false
		}
	}

	if snap.Config.MaxEvents > 0 && len(snap.Events) > snap.Config.MaxEvents {
		return false
	}
	if len(snap.Events) > 0 {
		prev := uint64(0)
		for i, event := range snap.Events {
			if event.Seq == 0 {
				return false
			}
			if i > 0 && event.Seq != prev+1 {
				return false
			}
			prev = event.Seq
		}
		if snap.NextSeq != prev {
			return false
		}
	} else if snap.NextSeq != 0 {
		return false
	}

	if snap.Stats.Targets != len(targets) || snap.Stats.Traced != len(relations) {
		return false
	}
	if snap.Stats.Attachments < 0 || snap.Stats.Denials < 0 ||
		snap.Stats.Detaches < 0 || snap.Stats.Execs < 0 {
		return false
	}
	return true
}
