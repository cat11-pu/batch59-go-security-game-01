package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the tracing arbiter.
var (
	ErrInvalidPID      = errors.New("invalid process id")
	ErrProcessExists   = errors.New("process already registered")
	ErrProcessLimit    = errors.New("process limit reached")
	ErrProcessNotFound = errors.New("process not found")
	ErrParentUnknown   = errors.New("parent process not registered")
	ErrSelfParent      = errors.New("process cannot parent itself")
	ErrHasChildren     = errors.New("process still has children")
	ErrInvalidScope    = errors.New("invalid scope level")
	ErrScopeDenied     = errors.New("attach denied by scope")
	ErrNotDumpable     = errors.New("tracee is not dumpable")
	ErrSelfTrace       = errors.New("process cannot trace itself")
	ErrTraceCycle      = errors.New("trace would create a cycle")
	ErrAlreadyTraced   = errors.New("tracee already has a tracer")
	ErrNotAttached     = errors.New("tracee has no tracer")
	ErrNotTracer       = errors.New("process is not the current tracer")
	ErrTraceLimit      = errors.New("tracee limit reached for tracer")
	ErrTracedProcess   = errors.New("traced process cannot be unregistered")
	ErrHasTracees      = errors.New("tracer still has tracees")
	ErrBadSnapshot     = errors.New("malformed scope snapshot")
)

// ProcessState is the observable state of one registered process.
type ProcessState struct {
	PID             int
	ParentPID       int
	Dumpable        bool
	ImageGeneration int
	Generation      uint64
	TracedBy        int
	Tracees         []int
}

// ProcessSpec is the registration input for one process.
type ProcessSpec struct {
	PID       int
	ParentPID int
	Dumpable  bool
}

// AttachResult reports an accepted tracing relationship.
type AttachResult struct {
	TracerPID       int
	TraceePID       int
	Scope           int
	ImageGeneration int
}

// ExecResult reports what happened to a tracing relationship across exec.
type ExecResult struct {
	PID             int
	Detached        bool
	FormerTracer    int
	Dumpable        bool
	ImageGeneration int
}

// ScopeConfig carries the scope level and table limits.
type ScopeConfig struct {
	Scope        int
	MaxProcesses int
	MaxTracee    int
	MaxDepth     int
}

type procRecord struct {
	pid        int
	parentPID  int
	dumpable   bool
	imageGen   int
	generation uint64
}

// PtraceScopeArbiter owns the process table and tracing relationships.
type PtraceScopeArbiter struct {
	cfg ScopeConfig

	mu         sync.Mutex
	generation uint64
	processes  map[int]*procRecord
	tracedBy   map[int]int
	tracees    map[int]map[int]bool
}

// NewPtraceScopeArbiter builds an empty arbiter with the given scope.
func NewPtraceScopeArbiter(cfg ScopeConfig) *PtraceScopeArbiter {
	return &PtraceScopeArbiter{
		cfg:       cfg,
		processes: make(map[int]*procRecord),
		tracedBy:  make(map[int]int),
		tracees:   make(map[int]map[int]bool),
	}
}

// Config returns the scope and limits the arbiter was built with.
func (g *PtraceScopeArbiter) Config() ScopeConfig {
	return g.cfg
}

// Scope returns the configured scope level.
func (g *PtraceScopeArbiter) Scope() int {
	return g.cfg.Scope
}

// RegisterProcess adds one process with its parent and dumpable flag.
func (g *PtraceScopeArbiter) RegisterProcess(spec ProcessSpec) (ProcessState, error) {
	return ProcessState{}, errNotImplemented
}

// UnregisterProcess removes an idle process with no trace relationships.
func (g *PtraceScopeArbiter) UnregisterProcess(pid int) (bool, error) {
	return false, errNotImplemented
}

// SetDumpable changes the dumpable flag of one process.
func (g *PtraceScopeArbiter) SetDumpable(pid int, dumpable bool) error {
	return errNotImplemented
}

// Attach authorizes one tracer against one tracee under the scope rules.
func (g *PtraceScopeArbiter) Attach(tracerPID, traceePID int, privileged bool) (AttachResult, error) {
	return AttachResult{}, errNotImplemented
}

// Detach releases one tracing relationship.
func (g *PtraceScopeArbiter) Detach(tracerPID, traceePID int) error {
	return errNotImplemented
}

// Exec advances the image generation and drops any active tracing relationship.
func (g *PtraceScopeArbiter) Exec(pid int, setuid bool) (ExecResult, error) {
	return ExecResult{}, errNotImplemented
}

// Process returns one process state.
func (g *PtraceScopeArbiter) Process(pid int) (ProcessState, bool) {
	return ProcessState{}, false
}

// ProcessCount returns the number of registered processes.
func (g *PtraceScopeArbiter) ProcessCount() int {
	return 0
}

// TracerOf returns the current tracer of one process.
func (g *PtraceScopeArbiter) TracerOf(pid int) (int, bool) {
	return 0, false
}

// Tracees returns the tracees of one tracer ordered by pid.
func (g *PtraceScopeArbiter) Tracees(pid int) []int {
	return nil
}

// Snapshot exports the process table and active tracing relationships.
func (g *PtraceScopeArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (g *PtraceScopeArbiter) Restore(data []byte) error {
	return errNotImplemented
}

func (g *PtraceScopeArbiter) processLocked(pid int) (*procRecord, error) {
	if pid <= 0 {
		return nil, ErrInvalidPID
	}
	p, ok := g.processes[pid]
	if !ok {
		return nil, ErrProcessNotFound
	}
	return p, nil
}

func (g *PtraceScopeArbiter) isAncestorLocked(ancestor, descendant int) bool {
	if ancestor == descendant {
		return false
	}
	cur, ok := g.processes[descendant]
	if !ok {
		return false
	}
	steps := 0
	for cur.parentPID > 0 {
		if cur.parentPID == ancestor {
			return true
		}
		next, ok := g.processes[cur.parentPID]
		if !ok {
			return false
		}
		cur = next
		steps++
		if g.cfg.MaxDepth > 0 && steps > g.cfg.MaxDepth {
			return false
		}
	}
	return false
}

func (g *PtraceScopeArbiter) stateOf(p *procRecord) ProcessState {
	st := ProcessState{
		PID:             p.pid,
		ParentPID:       p.parentPID,
		Dumpable:        p.dumpable,
		ImageGeneration: p.imageGen,
		Generation:      p.generation,
	}
	if tracer, ok := g.tracedBy[p.pid]; ok {
		st.TracedBy = tracer
	}
	for tracee := range g.tracees[p.pid] {
		st.Tracees = append(st.Tracees, tracee)
	}
	sort.Ints(st.Tracees)
	return st
}

type snapshotProcess struct {
	PID             int    `json:"pid"`
	ParentPID       int    `json:"parent_pid"`
	Dumpable        bool   `json:"dumpable"`
	ImageGeneration int    `json:"image_generation"`
	Generation      uint64 `json:"generation"`
}

type snapshotTrace struct {
	Tracer int `json:"tracer"`
	Tracee int `json:"tracee"`
}

type scopeSnapshot struct {
	Version           int               `json:"version"`
	CurrentGeneration uint64            `json:"current_generation"`
	Processes         []snapshotProcess `json:"processes"`
	Traces            []snapshotTrace   `json:"traces"`
}

func marshalScopeSnapshot(g *PtraceScopeArbiter) ([]byte, error) {
	snap := scopeSnapshot{Version: 1, CurrentGeneration: g.generation}
	pids := make([]int, 0, len(g.processes))
	for pid := range g.processes {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		p := g.processes[pid]
		snap.Processes = append(snap.Processes, snapshotProcess{
			PID:             p.pid,
			ParentPID:       p.parentPID,
			Dumpable:        p.dumpable,
			ImageGeneration: p.imageGen,
			Generation:      p.generation,
		})
	}
	tracers := make([]int, 0, len(g.tracees))
	for tracer := range g.tracees {
		tracers = append(tracers, tracer)
	}
	sort.Ints(tracers)
	for _, tracer := range tracers {
		ids := make([]int, 0, len(g.tracees[tracer]))
		for tracee := range g.tracees[tracer] {
			ids = append(ids, tracee)
		}
		sort.Ints(ids)
		for _, tracee := range ids {
			snap.Traces = append(snap.Traces, snapshotTrace{Tracer: tracer, Tracee: tracee})
		}
	}
	return json.Marshal(snap)
}
