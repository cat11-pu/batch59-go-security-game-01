package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the resource limit guard.
var (
	ErrInvalidConfig      = errors.New("invalid rlimit config")
	ErrInvalidProcess     = errors.New("invalid process record")
	ErrInvalidLimit       = errors.New("invalid resource limit")
	ErrProcessNotFound    = errors.New("process not found")
	ErrProcessExists      = errors.New("process already registered")
	ErrProcessLimit       = errors.New("process limit reached")
	ErrCredentialMismatch = errors.New("uid mismatch")
	ErrHasChildren        = errors.New("process still has children")
	ErrHardIncrease       = errors.New("hard limit increase requires privilege")
	ErrRaiseBudget        = errors.New("privileged raise budget exhausted")
	ErrUIDBudget          = errors.New("aggregate uid budget exceeded")
	ErrBadSnapshot        = errors.New("malformed rlimit snapshot")
)

// RlimitConfig carries the system ceiling, defaults and aggregate budget.
type RlimitConfig struct {
	MaxProcesses int
	HardCeiling  uint64
	DefaultSoft  uint64
	DefaultHard  uint64
	MaxUIDHard   uint64
	MaxRaises    int
}

// ResourceLimit is one soft and hard limit pair.
type ResourceLimit struct {
	Soft uint64
	Hard uint64
}

// ProcessLimits is the public view of one process record.
type ProcessLimits struct {
	PID    int
	PPID   int
	UID    int
	Limits map[string]ResourceLimit
	Raises int
}

// RlimitStats counts registrations, limit writes and releases.
type RlimitStats struct {
	Processes int
	Spawned   int
	LimitsSet int
	Denied    int
	Released  int
}

type rlimitProcess struct {
	pid    int
	ppid   int
	uid    int
	limits map[string]ResourceLimit
	raises int
}

func (p *rlimitProcess) effective(resource string, cfg RlimitConfig) ResourceLimit {
	if limit, ok := p.limits[resource]; ok {
		return limit
	}
	return ResourceLimit{Soft: cfg.DefaultSoft, Hard: cfg.DefaultHard}
}

// RlimitBudgetGuard owns process limit records and UID aggregates.
type RlimitBudgetGuard struct {
	cfg       RlimitConfig
	processes map[int]*rlimitProcess
	children  map[int]int
	spawned   int
	limitsSet int
	denied    int
	released  int
	mu        sync.Mutex
}

// NewRlimitBudgetGuard validates the config and builds an empty guard.
func NewRlimitBudgetGuard(cfg RlimitConfig) (*RlimitBudgetGuard, error) {
	if cfg.MaxProcesses <= 0 ||
		cfg.HardCeiling == 0 ||
		cfg.DefaultSoft > cfg.DefaultHard ||
		cfg.DefaultHard > cfg.HardCeiling ||
		cfg.MaxUIDHard > cfg.HardCeiling ||
		cfg.MaxUIDHard < cfg.DefaultHard ||
		cfg.MaxRaises < 0 {
		return nil, ErrInvalidConfig
	}
	return &RlimitBudgetGuard{
		cfg:       cfg,
		processes: make(map[int]*rlimitProcess),
		children:  make(map[int]int),
	}, nil
}

// Config returns the limits the guard was created with.
func (g *RlimitBudgetGuard) Config() RlimitConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterRoot registers one root process with default limits.
func (g *RlimitBudgetGuard) RegisterRoot(pid, uid int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if pid <= 0 || uid < 0 {
		return ErrInvalidProcess
	}
	if _, ok := g.processes[pid]; ok {
		return ErrProcessExists
	}
	if len(g.processes) >= g.cfg.MaxProcesses {
		return ErrProcessLimit
	}
	g.processes[pid] = &rlimitProcess{
		pid:    pid,
		ppid:   0,
		uid:    uid,
		limits: make(map[string]ResourceLimit),
	}
	return nil
}

// Spawn registers a child process that inherits its parent's explicit limits.
func (g *RlimitBudgetGuard) Spawn(parentPID, childPID, uid int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	parent, ok := g.processes[parentPID]
	if !ok {
		return ErrProcessNotFound
	}
	if uid != parent.uid {
		return ErrCredentialMismatch
	}
	if childPID <= 0 {
		return ErrInvalidProcess
	}
	if _, ok := g.processes[childPID]; ok {
		return ErrProcessExists
	}
	if len(g.processes) >= g.cfg.MaxProcesses {
		return ErrProcessLimit
	}
	inherited := make(map[string]ResourceLimit, len(parent.limits))
	for resource, limit := range parent.limits {
		inherited[resource] = limit
	}
	child := &rlimitProcess{
		pid:    childPID,
		ppid:   parentPID,
		uid:    uid,
		limits: inherited,
	}
	if !g.fitsAggregate(child) {
		return ErrUIDBudget
	}
	g.processes[childPID] = child
	g.children[parentPID]++
	g.spawned++
	return nil
}

// fitsAggregate reports whether adding candidate keeps every per-uid resource
// total at or below MaxUIDHard. Default hard limits count toward the total.
func (g *RlimitBudgetGuard) fitsAggregate(candidate *rlimitProcess) bool {
	resources := make(map[string]struct{})
	for _, proc := range g.processes {
		if proc.uid != candidate.uid {
			continue
		}
		for resource := range proc.limits {
			resources[resource] = struct{}{}
		}
	}
	for resource := range candidate.limits {
		resources[resource] = struct{}{}
	}
	for resource := range resources {
		var total uint64
		for _, proc := range g.processes {
			if proc.uid == candidate.uid {
				total += proc.effective(resource, g.cfg).Hard
			}
		}
		total += candidate.effective(resource, g.cfg).Hard
		if total > g.cfg.MaxUIDHard {
			return false
		}
	}
	return true
}

// uidUsageWith computes the per-uid hard total for resource as if changed
// carried next instead of its current record.
func (g *RlimitBudgetGuard) uidUsageWith(uid int, resource string, changed *rlimitProcess, next ResourceLimit) uint64 {
	var total uint64
	for _, proc := range g.processes {
		if proc.uid != uid {
			continue
		}
		if proc == changed {
			total += next.Hard
			continue
		}
		total += proc.effective(resource, g.cfg).Hard
	}
	return total
}

// SetLimit writes one resource limit after privilege and aggregate checks.
func (g *RlimitBudgetGuard) SetLimit(pid int, resource string, soft, hard uint64, privileged bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	proc, ok := g.processes[pid]
	if !ok {
		g.denied++
		return ErrProcessNotFound
	}
	if resource == "" || soft > hard || hard > g.cfg.HardCeiling {
		g.denied++
		return ErrInvalidLimit
	}
	current := proc.effective(resource, g.cfg)
	raising := hard > current.Hard
	if raising && !privileged {
		g.denied++
		return ErrHardIncrease
	}
	if raising && proc.raises >= g.cfg.MaxRaises {
		g.denied++
		return ErrRaiseBudget
	}
	next := ResourceLimit{Soft: soft, Hard: hard}
	if g.uidUsageWith(proc.uid, resource, proc, next) > g.cfg.MaxUIDHard {
		g.denied++
		return ErrUIDBudget
	}
	proc.limits[resource] = next
	if raising {
		proc.raises++
	}
	g.limitsSet++
	return nil
}

// GetLimit returns the effective limit of one resource for one process.
func (g *RlimitBudgetGuard) GetLimit(pid int, resource string) (ResourceLimit, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	proc, ok := g.processes[pid]
	if !ok {
		return ResourceLimit{}, false
	}
	return proc.effective(resource, g.cfg), true
}

// Release removes one leaf process and frees its aggregate share.
func (g *RlimitBudgetGuard) Release(pid int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	proc, ok := g.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	if g.children[pid] > 0 {
		return ErrHasChildren
	}
	delete(g.processes, pid)
	if proc.ppid != 0 {
		g.children[proc.ppid]--
		if g.children[proc.ppid] == 0 {
			delete(g.children, proc.ppid)
		}
	}
	g.released++
	return nil
}

// UIDUsage returns the aggregate hard limit of one resource for one uid.
func (g *RlimitBudgetGuard) UIDUsage(uid int, resource string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	var total uint64
	for _, proc := range g.processes {
		if proc.uid == uid {
			total += proc.effective(resource, g.cfg).Hard
		}
	}
	return total
}

// ProcessCount returns the number of registered processes.
func (g *RlimitBudgetGuard) ProcessCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.processes)
}

// ChildCount returns the direct child count of one process.
func (g *RlimitBudgetGuard) ChildCount(pid int) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.children[pid]
}

// Stats returns the counters of the guard.
func (g *RlimitBudgetGuard) Stats() RlimitStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return RlimitStats{
		Processes: len(g.processes),
		Spawned:   g.spawned,
		LimitsSet: g.limitsSet,
		Denied:    g.denied,
		Released:  g.released,
	}
}

type rlimitSnapshotProcess struct {
	PID    int                      `json:"pid"`
	PPID   int                      `json:"ppid"`
	UID    int                      `json:"uid"`
	Limits map[string]ResourceLimit `json:"limits"`
	Raises int                      `json:"raises"`
}

type rlimitSnapshot struct {
	Processes []rlimitSnapshotProcess `json:"processes"`
	Spawned   int                     `json:"spawned"`
	LimitsSet int                     `json:"limits_set"`
	Denied    int                     `json:"denied"`
	Released  int                     `json:"released"`
}

// Snapshot exports process records, inheritance links and counters.
func (g *RlimitBudgetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	pids := make([]int, 0, len(g.processes))
	for pid := range g.processes {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	snap := rlimitSnapshot{
		Processes: make([]rlimitSnapshotProcess, 0, len(g.processes)),
		Spawned:   g.spawned,
		LimitsSet: g.limitsSet,
		Denied:    g.denied,
		Released:  g.released,
	}
	for _, pid := range pids {
		proc := g.processes[pid]
		limits := make(map[string]ResourceLimit, len(proc.limits))
		for resource, limit := range proc.limits {
			limits[resource] = limit
		}
		snap.Processes = append(snap.Processes, rlimitSnapshotProcess{
			PID:    proc.pid,
			PPID:   proc.ppid,
			UID:    proc.uid,
			Limits: limits,
			Raises: proc.raises,
		})
	}
	return json.Marshal(&snap)
}

// Restore replaces the whole guard state from a snapshot.
func (g *RlimitBudgetGuard) Restore(data []byte) error {
	var snap rlimitSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Spawned < 0 || snap.LimitsSet < 0 || snap.Denied < 0 || snap.Released < 0 {
		return ErrBadSnapshot
	}
	processes := make(map[int]*rlimitProcess, len(snap.Processes))
	for _, record := range snap.Processes {
		if record.PID <= 0 || record.UID < 0 || record.Raises < 0 {
			return ErrBadSnapshot
		}
		if _, exists := processes[record.PID]; exists {
			return ErrBadSnapshot
		}
		limits := make(map[string]ResourceLimit, len(record.Limits))
		for resource, limit := range record.Limits {
			if resource == "" || limit.Soft > limit.Hard || limit.Hard > g.cfg.HardCeiling {
				return ErrBadSnapshot
			}
			limits[resource] = limit
		}
		processes[record.PID] = &rlimitProcess{
			pid:    record.PID,
			ppid:   record.PPID,
			uid:    record.UID,
			limits: limits,
			raises: record.Raises,
		}
	}
	children := make(map[int]int)
	for _, proc := range processes {
		if proc.ppid == 0 {
			continue
		}
		parent, ok := processes[proc.ppid]
		if !ok || parent.uid != proc.uid {
			return ErrBadSnapshot
		}
		children[proc.ppid]++
	}
	g.mu.Lock()
	g.processes = processes
	g.children = children
	g.spawned = snap.Spawned
	g.limitsSet = snap.LimitsSet
	g.denied = snap.Denied
	g.released = snap.Released
	g.mu.Unlock()
	return nil
}
