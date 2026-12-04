package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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
	g.mu.Lock()
	defer g.mu.Unlock()

	if spec.PID <= 0 {
		return ProcessState{}, ErrInvalidPID
	}
	if spec.ParentPID == spec.PID {
		return ProcessState{}, ErrSelfParent
	}
	if spec.ParentPID != 0 {
		if _, ok := g.processes[spec.ParentPID]; !ok {
			return ProcessState{}, ErrParentUnknown
		}
	}
	if _, exists := g.processes[spec.PID]; exists {
		return ProcessState{}, ErrProcessExists
	}
	if g.cfg.MaxProcesses > 0 && len(g.processes) >= g.cfg.MaxProcesses {
		return ProcessState{}, ErrProcessLimit
	}

	g.generation++
	rec := &procRecord{
		pid:        spec.PID,
		parentPID:  spec.ParentPID,
		dumpable:   spec.Dumpable,
		imageGen:   0,
		generation: g.generation,
	}
	g.processes[spec.PID] = rec
	return g.stateOf(rec), nil
}

// UnregisterProcess removes an idle process with no trace relationships.
func (g *PtraceScopeArbiter) UnregisterProcess(pid int) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.processes[pid]; !ok {
		return false, nil
	}
	if _, traced := g.tracedBy[pid]; traced {
		return false, ErrTracedProcess
	}
	if len(g.tracees[pid]) > 0 {
		return false, ErrHasTracees
	}
	for _, proc := range g.processes {
		if proc.parentPID == pid {
			return false, ErrHasChildren
		}
	}

	delete(g.processes, pid)
	delete(g.tracees, pid)
	return true, nil
}

// SetDumpable changes the dumpable flag of one process.
func (g *PtraceScopeArbiter) SetDumpable(pid int, dumpable bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	proc, err := g.processLocked(pid)
	if err != nil {
		return err
	}
	proc.dumpable = dumpable
	return nil
}

// Attach authorizes one tracer against one tracee under the scope rules.
func (g *PtraceScopeArbiter) Attach(tracerPID, traceePID int, privileged bool) (AttachResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfg.Scope < 0 || g.cfg.Scope > 3 {
		return AttachResult{}, ErrInvalidScope
	}
	if _, err := g.processLocked(tracerPID); err != nil {
		return AttachResult{}, err
	}
	tracee, err := g.processLocked(traceePID)
	if err != nil {
		return AttachResult{}, err
	}
	if tracerPID == traceePID {
		return AttachResult{}, ErrSelfTrace
	}
	if !tracee.dumpable {
		return AttachResult{}, ErrNotDumpable
	}

	switch g.cfg.Scope {
	case 0:
		// Scope 0 permits any pair of registered, dumpable processes.
	case 1:
		// Scope 1 permits only an ancestor tracing one of its descendants.
		if !g.isAncestorLocked(tracerPID, traceePID) {
			return AttachResult{}, ErrScopeDenied
		}
	case 2:
		// Scope 2 requires an administrative principal; dumpability was
		// enforced above and is the second mandatory condition.
		if !privileged {
			return AttachResult{}, ErrScopeDenied
		}
	case 3:
		// Scope 3 denies every attach.
		return AttachResult{}, ErrScopeDenied
	}

	// Tracing an ancestor would close the parent lineage into a cycle.
	if g.isAncestorLocked(traceePID, tracerPID) {
		return AttachResult{}, ErrTraceCycle
	}
	// Adding tracer -> tracee must not close a cycle in the trace graph.
	if g.traceReachesLocked(traceePID, tracerPID) {
		return AttachResult{}, ErrTraceCycle
	}

	if current, ok := g.tracedBy[traceePID]; ok {
		if current == tracerPID {
			return AttachResult{
				TracerPID:       tracerPID,
				TraceePID:       traceePID,
				Scope:           g.cfg.Scope,
				ImageGeneration: tracee.imageGen,
			}, nil
		}
		return AttachResult{}, ErrAlreadyTraced
	}

	if g.cfg.MaxTracee > 0 && len(g.tracees[tracerPID]) >= g.cfg.MaxTracee {
		return AttachResult{}, ErrTraceLimit
	}

	g.tracedBy[traceePID] = tracerPID
	if g.tracees[tracerPID] == nil {
		g.tracees[tracerPID] = make(map[int]bool)
	}
	g.tracees[tracerPID][traceePID] = true

	return AttachResult{
		TracerPID:       tracerPID,
		TraceePID:       traceePID,
		Scope:           g.cfg.Scope,
		ImageGeneration: tracee.imageGen,
	}, nil
}

// Detach releases one tracing relationship.
func (g *PtraceScopeArbiter) Detach(tracerPID, traceePID int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, err := g.processLocked(traceePID); err != nil {
		return err
	}
	if _, err := g.processLocked(tracerPID); err != nil {
		return err
	}
	current, ok := g.tracedBy[traceePID]
	if !ok {
		return ErrNotAttached
	}
	if current != tracerPID {
		return ErrNotTracer
	}

	delete(g.tracedBy, traceePID)
	if set := g.tracees[tracerPID]; set != nil {
		delete(set, traceePID)
		if len(set) == 0 {
			delete(g.tracees, tracerPID)
		}
	}
	return nil
}

// Exec advances the image generation and drops any active tracing relationship.
func (g *PtraceScopeArbiter) Exec(pid int, setuid bool) (ExecResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	proc, err := g.processLocked(pid)
	if err != nil {
		return ExecResult{}, err
	}

	proc.imageGen++
	if setuid {
		proc.dumpable = false
	}

	result := ExecResult{
		PID:             pid,
		Dumpable:        proc.dumpable,
		ImageGeneration: proc.imageGen,
	}
	if former, ok := g.tracedBy[pid]; ok {
		result.Detached = true
		result.FormerTracer = former
		delete(g.tracedBy, pid)
		if set := g.tracees[former]; set != nil {
			delete(set, pid)
			if len(set) == 0 {
				delete(g.tracees, former)
			}
		}
	}
	return result, nil
}

// Process returns one process state.
func (g *PtraceScopeArbiter) Process(pid int) (ProcessState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	proc, ok := g.processes[pid]
	if !ok {
		return ProcessState{}, false
	}
	return g.stateOf(proc), true
}

// ProcessCount returns the number of registered processes.
func (g *PtraceScopeArbiter) ProcessCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.processes)
}

// TracerOf returns the current tracer of one process.
func (g *PtraceScopeArbiter) TracerOf(pid int) (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	tracer, ok := g.tracedBy[pid]
	return tracer, ok
}

// Tracees returns the tracees of one tracer ordered by pid.
func (g *PtraceScopeArbiter) Tracees(pid int) []int {
	g.mu.Lock()
	defer g.mu.Unlock()
	set := g.tracees[pid]
	out := make([]int, 0, len(set))
	for tracee := range set {
		out = append(out, tracee)
	}
	sort.Ints(out)
	return out
}

// Snapshot exports the process table and active tracing relationships.
func (g *PtraceScopeArbiter) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return marshalScopeSnapshot(g)
}

// Restore replaces the whole arbiter state from a snapshot.
func (g *PtraceScopeArbiter) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snap scopeSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	procs := make(map[int]*procRecord, len(snap.Processes))
	for _, sp := range snap.Processes {
		if sp.PID <= 0 || sp.ParentPID < 0 {
			return ErrBadSnapshot
		}
		if _, dup := procs[sp.PID]; dup {
			return ErrBadSnapshot
		}
		if sp.ParentPID != 0 && sp.ParentPID == sp.PID {
			return ErrBadSnapshot
		}
		procs[sp.PID] = &procRecord{
			pid:        sp.PID,
			parentPID:  sp.ParentPID,
			dumpable:   sp.Dumpable,
			imageGen:   sp.ImageGeneration,
			generation: sp.Generation,
		}
	}
	if g.cfg.MaxProcesses > 0 && len(procs) > g.cfg.MaxProcesses {
		return ErrBadSnapshot
	}

	// Every parent reference must resolve and the parent forest must be
	// acyclic.
	for pid := range procs {
		seen := make(map[int]bool)
		cur := pid
		for cur != 0 {
			if seen[cur] {
				return ErrBadSnapshot
			}
			seen[cur] = true
			proc, ok := procs[cur]
			if !ok {
				return ErrBadSnapshot
			}
			cur = proc.parentPID
		}
	}

	tracedBy := make(map[int]int, len(snap.Traces))
	tracees := make(map[int]map[int]bool)
	for _, tr := range snap.Traces {
		if tr.Tracer <= 0 || tr.Tracee <= 0 || tr.Tracer == tr.Tracee {
			return ErrBadSnapshot
		}
		if _, ok := procs[tr.Tracer]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := procs[tr.Tracee]; !ok {
			return ErrBadSnapshot
		}
		if _, dup := tracedBy[tr.Tracee]; dup {
			return ErrBadSnapshot
		}
		tracedBy[tr.Tracee] = tr.Tracer
		if tracees[tr.Tracer] == nil {
			tracees[tr.Tracer] = make(map[int]bool)
		}
		tracees[tr.Tracer][tr.Tracee] = true
	}
	if g.cfg.MaxTracee > 0 {
		for _, set := range tracees {
			if len(set) > g.cfg.MaxTracee {
				return ErrBadSnapshot
			}
		}
	}
	if traceGraphHasCycle(tracees) {
		return ErrBadSnapshot
	}

	newGeneration := snap.CurrentGeneration
	for _, proc := range procs {
		if proc.generation > newGeneration {
			newGeneration = proc.generation
		}
	}

	// All validation passed: swap the whole table atomically. Any failure
	// above returns before this point and leaves the live state untouched.
	g.processes = procs
	g.tracedBy = tracedBy
	g.tracees = tracees
	g.generation = newGeneration
	return nil
}

// traceReachesLocked reports whether following active trace edges from
// start reaches target. Trace edges are stored tracer -> tracee.
func (g *PtraceScopeArbiter) traceReachesLocked(start, target int) bool {
	visited := make(map[int]bool)
	stack := []int{start}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		for next := range g.tracees[cur] {
			if next == target {
				return true
			}
			if !visited[next] {
				stack = append(stack, next)
			}
		}
	}
	return false
}

// traceGraphHasCycle reports whether the tracer -> tracee edge graph contains
// a directed cycle.
func traceGraphHasCycle(edges map[int]map[int]bool) bool {
	const (
		unvisited = iota
		visiting
		visited
	)
	color := make(map[int]int)
	var visit func(int) bool
	visit = func(node int) bool {
		color[node] = visiting
		for next := range edges[node] {
			switch color[next] {
			case visiting:
				return true
			case unvisited:
				if visit(next) {
					return true
				}
			}
		}
		color[node] = visited
		return false
	}
	for node := range edges {
		if color[node] == unvisited && visit(node) {
			return true
		}
	}
	return false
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

const snapshotVersion = 1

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
