package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// PtraceAttachWarden decides process trace attachments.
type PtraceAttachWarden struct {
	mu  sync.Mutex
	cfg Config
}

// NewPtraceAttachWarden creates an empty warden.
func NewPtraceAttachWarden(cfg Config) *PtraceAttachWarden {
	return &PtraceAttachWarden{cfg: cfg}
}

// Config returns the configured limits.
func (w *PtraceAttachWarden) Config() Config {
	return w.cfg
}

// SetYamaScope changes the active trace scope.
func (w *PtraceAttachWarden) SetYamaScope(scope int) error {
	return errNotImplemented
}

// RegisterTarget adds one traceable process.
func (w *PtraceAttachWarden) RegisterTarget(target Target) error {
	return errNotImplemented
}

// UnregisterTarget removes one target and any trace relationship.
func (w *PtraceAttachWarden) UnregisterTarget(pid int) error {
	return errNotImplemented
}

// Target returns one registered target.
func (w *PtraceAttachWarden) Target(pid int) (Target, bool) {
	return Target{}, false
}

// Attach decides one tracer attachment.
func (w *PtraceAttachWarden) Attach(req AttachRequest) (AttachResult, error) {
	return AttachResult{}, errNotImplemented
}

// Detach removes one trace relationship.
func (w *PtraceAttachWarden) Detach(tracerPID, targetPID int, requestID string) error {
	return errNotImplemented
}

// Exec records one exec transition of a target.
func (w *PtraceAttachWarden) Exec(targetPID int, setuid bool, requestID string) error {
	return errNotImplemented
}

// TracedBy returns the current tracer of a target.
func (w *PtraceAttachWarden) TracedBy(targetPID int) (int, bool) {
	return 0, false
}

// Tracees returns the targets traced by one tracer.
func (w *PtraceAttachWarden) Tracees(tracerPID int) []int {
	return nil
}

// Events returns the retained audit events.
func (w *PtraceAttachWarden) Events() []AuditEvent {
	return nil
}

// Stats returns warden counters.
func (w *PtraceAttachWarden) Stats() WardenStats {
	return WardenStats{}
}

// Snapshot serializes the whole warden.
func (w *PtraceAttachWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden from a snapshot.
func (w *PtraceAttachWarden) Restore(data []byte) error {
	return errNotImplemented
}
