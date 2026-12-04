package task

import (
	"errors"
	"sort"
	"sync"
)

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

type processState struct {
	record  ProcessRecord
	denials int
}

type grantKey struct {
	target int
	tracer int
}

// PtraceScopeGuard owns process registration, scope policy, exception grants,
// tracing relationships and the denial budget.
type PtraceScopeGuard struct {
	mu sync.Mutex

	scope         int
	attemptBudget int
	processes     map[int]*processState
	links         map[int]int // tracee -> tracer
	grants        map[grantKey]int64
	denialTotal   int
	grantTotal    int
}

// NewPtraceScopeGuard builds an empty guard with the given scope and denial budget.
func NewPtraceScopeGuard(scope, attemptBudget int) *PtraceScopeGuard {
	return &PtraceScopeGuard{
		scope:         scope,
		attemptBudget: attemptBudget,
		processes:     make(map[int]*processState),
		links:         make(map[int]int),
		grants:        make(map[grantKey]int64),
	}
}

// Register adds a process with its parent, owner and dumpable flag.
func (g *PtraceScopeGuard) Register(pid, parent, uid int, dumpable bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 || parent < 0 {
		return ErrInvalidPID
	}
	if _, exists := g.processes[pid]; exists {
		return ErrProcessExists
	}
	if parent != 0 {
		if _, exists := g.processes[parent]; !exists {
			return ErrNoSuchProcess
		}
	}

	g.processes[pid] = &processState{record: ProcessRecord{
		PID:      pid,
		Parent:   parent,
		UID:      uid,
		Dumpable: dumpable,
	}}
	return nil
}

// SetParent changes the registered parent of one process.
func (g *PtraceScopeGuard) SetParent(pid, parent int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 || parent < 0 {
		return ErrInvalidPID
	}
	if _, exists := g.processes[pid]; !exists {
		return ErrNoSuchProcess
	}
	if parent != 0 {
		if _, exists := g.processes[parent]; !exists {
			return ErrNoSuchProcess
		}
	}
	if hasParentCycle(g.processes, pid, parent) {
		return ErrParentCycle
	}

	g.processes[pid].record.Parent = parent
	return nil
}

// SetDumpable changes the dumpable flag of one process.
func (g *PtraceScopeGuard) SetDumpable(pid int, dumpable bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	proc, exists := g.processes[pid]
	if !exists {
		return ErrNoSuchProcess
	}
	proc.record.Dumpable = dumpable
	return nil
}

// SetScope changes the active scope policy.
func (g *PtraceScopeGuard) SetScope(scope int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validScope(scope) {
		return ErrInvalidScope
	}
	g.scope = scope
	return nil
}

// GrantException records a time bounded scope exception for one target and tracer.
func (g *PtraceScopeGuard) GrantException(target, tracer int, expiresAt int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if target <= 0 || tracer <= 0 {
		return ErrInvalidPID
	}
	if _, exists := g.processes[target]; !exists {
		return ErrNoSuchProcess
	}
	if _, exists := g.processes[tracer]; !exists {
		return ErrNoSuchProcess
	}

	key := grantKey{target: target, tracer: tracer}
	if previous, exists := g.grants[key]; !exists || expiresAt > previous {
		g.grants[key] = expiresAt
	}
	g.grantTotal++
	return nil
}

// Attach decides one attach request and records the tracing relationship.
func (g *PtraceScopeGuard) Attach(tracer, target int, privileged bool, now int64) (AttachResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := AttachResult{Tracer: tracer, Tracee: target}
	if tracer <= 0 || target <= 0 {
		return deny(result, ErrInvalidPID)
	}
	tracerProc, tracerExists := g.processes[tracer]
	targetProc, targetExists := g.processes[target]
	if !tracerExists || !targetExists {
		return deny(result, ErrNoSuchProcess)
	}
	if tracer == target {
		return g.denyAttach(targetProc, result, ErrSelfAttach)
	}
	if !validScope(g.scope) {
		return deny(result, ErrInvalidScope)
	}
	if targetProc.denials >= g.attemptBudget {
		return g.denyAttach(targetProc, result, ErrAttemptBudget)
	}
	if _, exists := g.links[target]; exists {
		return g.denyAttach(targetProc, result, ErrAlreadyTraced)
	}

	grantAllowed := g.activeGrant(target, tracer, now)
	sameUser := tracerProc.record.UID == targetProc.record.UID

	switch g.scope {
	case 0:
		if !sameUser {
			return g.denyAttach(targetProc, result, ErrScopeDenied)
		}
	case 1:
		if !sameUser {
			return g.denyAttach(targetProc, result, ErrScopeDenied)
		}
	case 2:
		if !privileged && !grantAllowed {
			if !targetProc.record.Dumpable {
				return g.denyAttach(targetProc, result, ErrNotDumpable)
			}
			return g.denyAttach(targetProc, result, ErrScopeDenied)
		}
	}

	if !targetProc.record.Dumpable && !privileged {
		return g.denyAttach(targetProc, result, ErrNotDumpable)
	}
	if g.scope == 1 && !privileged && !grantAllowed &&
		!isAncestor(g.processes, tracer, target) {
		return g.denyAttach(targetProc, result, ErrScopeDenied)
	}

	g.links[target] = tracer
	if grantAllowed {
		delete(g.grants, grantKey{target: target, tracer: tracer})
	}
	result.Allowed = true
	return result, nil
}

// Detach removes one tracing relationship.
func (g *PtraceScopeGuard) Detach(tracer, target int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if tracer <= 0 || target <= 0 {
		return ErrInvalidPID
	}
	if _, exists := g.processes[tracer]; !exists {
		return ErrNoSuchProcess
	}
	if _, exists := g.processes[target]; !exists {
		return ErrNoSuchProcess
	}
	current, exists := g.links[target]
	if !exists || current != tracer {
		return ErrNotTracer
	}
	delete(g.links, target)
	return nil
}

// OnExec handles a process image replacement.
func (g *PtraceScopeGuard) OnExec(pid int, privilegeChanged bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	proc, exists := g.processes[pid]
	if !exists {
		return ErrNoSuchProcess
	}
	if privilegeChanged {
		delete(g.links, pid)
		proc.record.Dumpable = false
	}
	return nil
}

// OnExit removes a process and every relationship that mentions it.
func (g *PtraceScopeGuard) OnExit(pid int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	if _, exists := g.processes[pid]; !exists {
		return ErrNoSuchProcess
	}

	for target, tracer := range g.links {
		if target == pid || tracer == pid {
			delete(g.links, target)
		}
	}
	for key := range g.grants {
		if key.target == pid || key.tracer == pid {
			delete(g.grants, key)
		}
	}
	for _, proc := range g.processes {
		if proc.record.Parent == pid {
			proc.record.Parent = 0
		}
	}
	delete(g.processes, pid)
	return nil
}

// TracerOf returns the tracer of one process, or zero when it is not traced.
func (g *PtraceScopeGuard) TracerOf(pid int) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 {
		return 0, ErrInvalidPID
	}
	if _, exists := g.processes[pid]; !exists {
		return 0, ErrNoSuchProcess
	}
	return g.links[pid], nil
}

// Snapshot exports the complete guard state.
func (g *PtraceScopeGuard) Snapshot() (PtraceSnapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	processIDs := make([]int, 0, len(g.processes))
	for pid := range g.processes {
		processIDs = append(processIDs, pid)
	}
	sort.Ints(processIDs)

	snapshot := PtraceSnapshot{
		Scope:         g.scope,
		AttemptBudget: g.attemptBudget,
		Processes:     make([]ProcessRecord, 0, len(processIDs)),
		Links:         make([]TraceLink, 0, len(g.links)),
		Grants:        make([]ExceptionGrant, 0, len(g.grants)),
		Denials:       make(map[int]int, len(g.processes)),
		DenialTotal:   g.denialTotal,
		GrantTotal:    g.grantTotal,
	}
	for _, pid := range processIDs {
		proc := g.processes[pid]
		snapshot.Processes = append(snapshot.Processes, proc.record)
		if proc.denials != 0 {
			snapshot.Denials[pid] = proc.denials
		}
	}

	targets := make([]int, 0, len(g.links))
	for target := range g.links {
		targets = append(targets, target)
	}
	sort.Ints(targets)
	for _, target := range targets {
		snapshot.Links = append(snapshot.Links, TraceLink{Tracer: g.links[target], Tracee: target})
	}

	keys := make([]grantKey, 0, len(g.grants))
	for key := range g.grants {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].target != keys[j].target {
			return keys[i].target < keys[j].target
		}
		return keys[i].tracer < keys[j].tracer
	})
	for _, key := range keys {
		snapshot.Grants = append(snapshot.Grants, ExceptionGrant{
			Target:    key.target,
			Tracer:    key.tracer,
			ExpiresAt: g.grants[key],
		})
	}
	return snapshot, nil
}

// Restore replaces the complete guard state with a snapshot.
func (g *PtraceScopeGuard) Restore(s PtraceSnapshot) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	processes, links, grants, err := validateSnapshot(s)
	if err != nil {
		return err
	}

	g.scope = s.Scope
	g.attemptBudget = s.AttemptBudget
	g.processes = processes
	g.links = links
	g.grants = grants
	g.denialTotal = s.DenialTotal
	g.grantTotal = s.GrantTotal
	return nil
}

// Stats returns aggregate counts.
func (g *PtraceScopeGuard) Stats() (PtraceStats, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	return PtraceStats{
		Processes: len(g.processes),
		Traced:    len(g.links),
		Denials:   g.denialTotal,
		Grants:    g.grantTotal,
	}, nil
}

func validScope(scope int) bool {
	return scope >= 0 && scope <= 2
}

func deny(result AttachResult, err error) (AttachResult, error) {
	result.Allowed = false
	result.Reason = err.Error()
	return result, err
}

func (g *PtraceScopeGuard) denyAttach(proc *processState, result AttachResult, err error) (AttachResult, error) {
	proc.denials++
	g.denialTotal++
	return deny(result, err)
}

func (g *PtraceScopeGuard) activeGrant(target, tracer int, now int64) bool {
	key := grantKey{target: target, tracer: tracer}
	expiresAt, exists := g.grants[key]
	return exists && expiresAt > now
}

func isAncestor(processes map[int]*processState, ancestor, pid int) bool {
	for current := pid; current != 0; {
		proc, exists := processes[current]
		if !exists {
			return false
		}
		parent := proc.record.Parent
		if parent == ancestor {
			return true
		}
		current = parent
	}
	return false
}

func hasParentCycle(processes map[int]*processState, pid, parent int) bool {
	for current := parent; current != 0; {
		if current == pid {
			return true
		}
		proc, exists := processes[current]
		if !exists {
			return false
		}
		current = proc.record.Parent
	}
	return false
}

func validateSnapshot(s PtraceSnapshot) (map[int]*processState, map[int]int, map[grantKey]int64, error) {
	if !validScope(s.Scope) || s.AttemptBudget < 0 || s.DenialTotal < 0 || s.GrantTotal < 0 {
		return nil, nil, nil, ErrBadSnapshot
	}

	processes := make(map[int]*processState, len(s.Processes))
	for _, record := range s.Processes {
		if record.PID <= 0 || record.Parent < 0 || record.Zombie {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := processes[record.PID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		processes[record.PID] = &processState{record: record}
	}

	for _, record := range s.Processes {
		if record.Parent == 0 {
			continue
		}
		if _, exists := processes[record.Parent]; !exists {
			return nil, nil, nil, ErrBadSnapshot
		}
	}
	for _, record := range s.Processes {
		current := record.PID
		steps := 0
		for current != 0 {
			proc, exists := processes[current]
			if !exists {
				return nil, nil, nil, ErrBadSnapshot
			}
			current = proc.record.Parent
			steps++
			if steps > len(processes) {
				return nil, nil, nil, ErrBadSnapshot
			}
		}
	}

	links := make(map[int]int, len(s.Links))
	for _, link := range s.Links {
		if link.Tracer <= 0 || link.Tracee <= 0 || link.Tracer == link.Tracee {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := processes[link.Tracer]; !exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := processes[link.Tracee]; !exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := links[link.Tracee]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		links[link.Tracee] = link.Tracer
	}

	grants := make(map[grantKey]int64, len(s.Grants))
	for _, grant := range s.Grants {
		if grant.Target <= 0 || grant.Tracer <= 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := processes[grant.Target]; !exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := processes[grant.Tracer]; !exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		key := grantKey{target: grant.Target, tracer: grant.Tracer}
		if _, exists := grants[key]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		grants[key] = grant.ExpiresAt
	}

	denialSum := 0
	for pid, denials := range s.Denials {
		if pid <= 0 || denials < 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		proc, exists := processes[pid]
		if !exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		proc.denials = denials
		denialSum += denials
	}
	if s.DenialTotal < denialSum || s.GrantTotal < len(grants) {
		return nil, nil, nil, ErrBadSnapshot
	}
	return processes, links, grants, nil
}
