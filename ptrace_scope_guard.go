package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the process tracing guard.
var (
	ErrInvalidScope  = errors.New("invalid scope")
	ErrInvalidPID    = errors.New("invalid process id")
	ErrProcessExists = errors.New("process already registered")
	ErrNoSuchProcess = errors.New("process not found")
	ErrSelfAttach    = errors.New("cannot attach to self")
	ErrAlreadyTraced = errors.New("process already traced")
	ErrNotDumpable   = errors.New("process is not dumpable")
	ErrScopeDenied   = errors.New("attach denied by scope")
	ErrAttemptBudget = errors.New("attach attempt budget exhausted")
	ErrNotTracer     = errors.New("caller is not the tracer")
	ErrParentCycle   = errors.New("parent relationship would form a cycle")
	ErrBadSnapshot   = errors.New("malformed snapshot")
)

// AttachResult is the verdict of one attach request.
type AttachResult struct {
	Allowed bool
	Reason  string
	Tracer  int
	Tracee  int
}

// ProcessRecord is the read view of one registered process.
type ProcessRecord struct {
	PID      int
	Parent   int
	UID      int
	Dumpable bool
	Zombie   bool
}

// TraceLink is one active tracer to tracee relationship.
type TraceLink struct {
	Tracer int
	Tracee int
}

// ExceptionGrant allows a caller to bypass the ancestor rule of the scope.
type ExceptionGrant struct {
	Target    int
	Tracer    int
	ExpiresAt int64
}

// PtraceSnapshot is the complete restorable state of the guard.
type PtraceSnapshot struct {
	Scope         int
	AttemptBudget int
	Processes     []ProcessRecord
	Links         []TraceLink
	Grants        []ExceptionGrant
	Denials       map[int]int
	DenialTotal   int
	GrantTotal    int
}

// PtraceStats is the read-only aggregate view.
type PtraceStats struct {
	Processes int
	Traced    int
	Denials   int
	Grants    int
}

// PtraceScopeGuard owns process registration, scope policy, exception grants,
// tracing relationships and the denial budget.
type PtraceScopeGuard struct {
	mu sync.Mutex
}

// NewPtraceScopeGuard builds an empty guard with the given scope and denial budget.
func NewPtraceScopeGuard(scope, attemptBudget int) *PtraceScopeGuard {
	return &PtraceScopeGuard{}
}

// Register adds a process with its parent, owner and dumpable flag.
func (g *PtraceScopeGuard) Register(pid, parent, uid int, dumpable bool) error {
	return errNotImplemented
}

// SetParent changes the registered parent of one process.
func (g *PtraceScopeGuard) SetParent(pid, parent int) error {
	return errNotImplemented
}

// SetDumpable changes the dumpable flag of one process.
func (g *PtraceScopeGuard) SetDumpable(pid int, dumpable bool) error {
	return errNotImplemented
}

// SetScope changes the active scope policy.
func (g *PtraceScopeGuard) SetScope(scope int) error {
	return errNotImplemented
}

// GrantException records a time bounded scope exception for one target and tracer.
func (g *PtraceScopeGuard) GrantException(target, tracer int, expiresAt int64) error {
	return errNotImplemented
}

// Attach decides one attach request and records the tracing relationship.
func (g *PtraceScopeGuard) Attach(tracer, target int, privileged bool, now int64) (AttachResult, error) {
	return AttachResult{}, errNotImplemented
}

// Detach removes one tracing relationship.
func (g *PtraceScopeGuard) Detach(tracer, target int) error {
	return errNotImplemented
}

// OnExec handles a process image replacement.
func (g *PtraceScopeGuard) OnExec(pid int, privilegeChanged bool) error {
	return errNotImplemented
}

// OnExit removes a process and every relationship that mentions it.
func (g *PtraceScopeGuard) OnExit(pid int) error {
	return errNotImplemented
}

// TracerOf returns the tracer of one process, or zero when it is not traced.
func (g *PtraceScopeGuard) TracerOf(pid int) (int, error) {
	return 0, errNotImplemented
}

// Snapshot exports the complete guard state.
func (g *PtraceScopeGuard) Snapshot() (PtraceSnapshot, error) {
	return PtraceSnapshot{}, errNotImplemented
}

// Restore replaces the complete guard state with a snapshot.
func (g *PtraceScopeGuard) Restore(s PtraceSnapshot) error {
	return errNotImplemented
}

// Stats returns aggregate counts.
func (g *PtraceScopeGuard) Stats() (PtraceStats, error) {
	return PtraceStats{}, errNotImplemented
}
