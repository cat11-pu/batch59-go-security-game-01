package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

// Sentinel errors reported by the process limit warden.
var (
	ErrInvalidPID    = errors.New("invalid process id")
	ErrInvalidLimits = errors.New("invalid resource limits")
	ErrProcessExists = errors.New("process already exists")
	ErrNoSuchProcess = errors.New("process not found")
	ErrProcessKilled = errors.New("process was terminated by its hard limit")
	ErrInvalidKind   = errors.New("unknown resource kind")
	ErrSoftAboveHard = errors.New("soft limit exceeds hard limit")
	ErrHardPinned    = errors.New("hard limit cannot be raised past its pinned floor")
	ErrHardCeiling   = errors.New("hard limit exceeds the global ceiling")
	ErrSoftLimit     = errors.New("soft limit reached")
	ErrHardLimit     = errors.New("hard limit reached")
	ErrGlobalBudget  = errors.New("global memory budget exhausted")
	ErrInvalidAmount = errors.New("amount must be positive")
	ErrHasChildren   = errors.New("process still has children")
	ErrBadSnapshot   = errors.New("malformed warden snapshot")
)

// LimitKind names one resource governed by the warden.
type LimitKind string

const (
	// LimitCPU is accumulated CPU milliseconds.
	LimitCPU LimitKind = "cpu_ms"
	// LimitMemory is allocated memory in bytes.
	LimitMemory LimitKind = "memory_bytes"
	// LimitFiles is the number of open files.
	LimitFiles LimitKind = "open_files"
)

// LimitPair is the soft and hard value of one resource.
type LimitPair struct {
	Soft int64
	Hard int64
}

// ProcessLimits is the read view of one process.
type ProcessLimits struct {
	PID        int
	Parent     int
	Limits     map[LimitKind]LimitPair
	CPUUsed    int64
	MemoryUsed int64
	FilesOpen  int64
	CPUWarned  bool
	Killed     bool
}

// WardenEvent is one warning or termination event.
type WardenEvent struct {
	PID      int
	Kind     string
	Resource LimitKind
	Value    int64
}

// WardenStats is the aggregate view of the warden.
type WardenStats struct {
	Processes   int
	Killed      int
	CPUWarnings int
	Denials     int
}

// WardenSnapshot is the complete restorable state of the warden.
type WardenSnapshot struct {
	GlobalMemory      int64
	PrivilegedCeiling int64
	GlobalUsed        int64
	Processes         []ProcessLimits
	HardFloors        map[int]map[LimitKind]int64
	Stats             WardenStats
}

type processState struct {
	pid        int
	parent     int
	limits     map[LimitKind]LimitPair
	cpuUsed    int64
	memoryUsed int64
	filesOpen  int64
	cpuWarned  bool
	killed     bool
}

// ProcessLimitWarden owns the process tree, three resource limits, the global
// memory budget, irreversible hard-limit lowering and snapshot state.
type ProcessLimitWarden struct {
	mu sync.Mutex

	globalMemory      int64
	privilegedCeiling int64
	globalUsed        int64

	processes  map[int]*processState
	hardFloors map[int]map[LimitKind]int64
	stats      WardenStats
}

// NewProcessLimitWarden builds an empty warden with global policy values.
func NewProcessLimitWarden(globalMemory, privilegedCeiling int64) *ProcessLimitWarden {
	return &ProcessLimitWarden{
		globalMemory:      globalMemory,
		privilegedCeiling: privilegedCeiling,
		processes:         make(map[int]*processState),
		hardFloors:        make(map[int]map[LimitKind]int64),
	}
}

// Create adds a root process with explicit limits.
func (w *ProcessLimitWarden) Create(pid int, limits map[LimitKind]LimitPair) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	if _, exists := w.processes[pid]; exists {
		return ErrProcessExists
	}
	if err := w.validateLimitsLocked(limits); err != nil {
		return err
	}

	w.processes[pid] = &processState{
		pid:    pid,
		limits: copyLimitMap(limits),
	}
	return nil
}

// Fork creates a child that inherits the parent's current limits and floors.
func (w *ProcessLimitWarden) Fork(parent, child int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if parent <= 0 || child <= 0 {
		return ErrInvalidPID
	}
	if _, exists := w.processes[child]; exists {
		return ErrProcessExists
	}
	parentState, exists := w.processes[parent]
	if !exists {
		return ErrNoSuchProcess
	}
	if parentState.killed {
		return ErrProcessKilled
	}

	w.processes[child] = &processState{
		pid:    child,
		parent: parent,
		limits: copyLimitMap(parentState.limits),
	}

	if parentFloors, ok := w.hardFloors[parent]; ok && len(parentFloors) > 0 {
		w.hardFloors[child] = copyFloorMap(parentFloors)
	}
	return nil
}

// Reap removes one process without children and releases its memory.
func (w *ProcessLimitWarden) Reap(pid int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	proc, exists := w.processes[pid]
	if !exists {
		return ErrNoSuchProcess
	}
	for _, candidate := range w.processes {
		if candidate.parent == pid {
			return ErrHasChildren
		}
	}

	if proc.memoryUsed <= w.globalUsed {
		w.globalUsed -= proc.memoryUsed
	} else {
		w.globalUsed = 0
	}
	delete(w.processes, pid)
	delete(w.hardFloors, pid)
	return nil
}

// LimitsOf returns the read view of one process.
func (w *ProcessLimitWarden) LimitsOf(pid int) (ProcessLimits, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return ProcessLimits{}, ErrInvalidPID
	}
	proc, exists := w.processes[pid]
	if !exists {
		return ProcessLimits{}, ErrNoSuchProcess
	}
	return processView(proc), nil
}

// SetSoft changes the soft value of one resource.
func (w *ProcessLimitWarden) SetSoft(pid int, kind LimitKind, value int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	if !validKind(kind) {
		return ErrInvalidKind
	}
	proc, exists := w.processes[pid]
	if !exists {
		return ErrNoSuchProcess
	}
	if proc.killed {
		return ErrProcessKilled
	}
	if value < 0 {
		return ErrInvalidAmount
	}
	pair := proc.limits[kind]
	if value > pair.Hard {
		return ErrSoftAboveHard
	}
	pair.Soft = value
	proc.limits[kind] = pair
	return nil
}

// SetHard changes the hard value of one resource and records irreversible lowering.
func (w *ProcessLimitWarden) SetHard(pid int, kind LimitKind, value int64, privileged bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	if !validKind(kind) {
		return ErrInvalidKind
	}
	proc, exists := w.processes[pid]
	if !exists {
		return ErrNoSuchProcess
	}
	if proc.killed {
		return ErrProcessKilled
	}
	if value < 0 {
		return ErrInvalidAmount
	}

	pair := proc.limits[kind]
	if value == pair.Hard {
		return nil
	}
	if value < pair.Hard {
		if pair.Soft > value {
			pair.Soft = value
		}
		pair.Hard = value
		proc.limits[kind] = pair

		floors := w.hardFloors[pid]
		if floors == nil {
			floors = make(map[LimitKind]int64)
			w.hardFloors[pid] = floors
		}
		if old, ok := floors[kind]; !ok || value < old {
			floors[kind] = value
		}
		return nil
	}

	if !privileged {
		return ErrHardPinned
	}
	if value > w.privilegedCeiling {
		return ErrHardCeiling
	}
	if floor, ok := w.hardFloors[pid][kind]; ok && value > floor {
		return ErrHardPinned
	}
	pair.Hard = value
	proc.limits[kind] = pair
	return nil
}

// ChargeCPU adds CPU milliseconds and reports warning or termination.
func (w *ProcessLimitWarden) ChargeCPU(pid int, millis int64) ([]WardenEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return nil, ErrInvalidPID
	}
	proc, exists := w.processes[pid]
	if !exists {
		return nil, ErrNoSuchProcess
	}
	if proc.killed {
		return nil, ErrProcessKilled
	}
	if millis <= 0 {
		return nil, ErrInvalidAmount
	}

	proc.cpuUsed = saturatingAdd(proc.cpuUsed, millis)
	pair := proc.limits[LimitCPU]
	if proc.cpuUsed > pair.Hard {
		proc.killed = true
		w.stats.Killed++
		return []WardenEvent{{
			PID:      pid,
			Kind:     "cpu_kill",
			Resource: LimitCPU,
			Value:    proc.cpuUsed,
		}}, nil
	}
	if proc.cpuUsed > pair.Soft && !proc.cpuWarned {
		proc.cpuWarned = true
		w.stats.CPUWarnings++
		return []WardenEvent{{
			PID:      pid,
			Kind:     "cpu_warning",
			Resource: LimitCPU,
			Value:    proc.cpuUsed,
		}}, nil
	}
	return nil, nil
}

// AllocateMemory reserves memory against process and global limits.
func (w *ProcessLimitWarden) AllocateMemory(pid int, bytes int64) ([]WardenEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return nil, ErrInvalidPID
	}
	proc, exists := w.processes[pid]
	if !exists {
		return nil, ErrNoSuchProcess
	}
	if proc.killed {
		return nil, ErrProcessKilled
	}
	if bytes <= 0 {
		return nil, ErrInvalidAmount
	}

	pair := proc.limits[LimitMemory]
	if bytes > pair.Hard-proc.memoryUsed {
		w.stats.Denials++
		return nil, ErrHardLimit
	}
	if bytes > pair.Soft-proc.memoryUsed {
		w.stats.Denials++
		return nil, ErrSoftLimit
	}
	if bytes > w.globalMemory-w.globalUsed {
		w.stats.Denials++
		return nil, ErrGlobalBudget
	}

	proc.memoryUsed += bytes
	w.globalUsed += bytes
	return nil, nil
}

// ReleaseMemory returns memory to the process and the global pool.
func (w *ProcessLimitWarden) ReleaseMemory(pid int, bytes int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	proc, exists := w.processes[pid]
	if !exists {
		return ErrNoSuchProcess
	}
	if bytes <= 0 {
		return ErrInvalidAmount
	}
	if bytes > proc.memoryUsed || bytes > w.globalUsed {
		return ErrInvalidAmount
	}

	proc.memoryUsed -= bytes
	w.globalUsed -= bytes
	return nil
}

// OpenFile adds one open file while the soft limit allows it.
func (w *ProcessLimitWarden) OpenFile(pid int) ([]WardenEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return nil, ErrInvalidPID
	}
	proc, exists := w.processes[pid]
	if !exists {
		return nil, ErrNoSuchProcess
	}
	if proc.killed {
		return nil, ErrProcessKilled
	}
	if proc.filesOpen >= proc.limits[LimitFiles].Soft {
		w.stats.Denials++
		return nil, ErrSoftLimit
	}

	proc.filesOpen++
	return nil, nil
}

// CloseFile removes one open file.
func (w *ProcessLimitWarden) CloseFile(pid int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if pid <= 0 {
		return ErrInvalidPID
	}
	proc, exists := w.processes[pid]
	if !exists {
		return ErrNoSuchProcess
	}
	if proc.filesOpen <= 0 {
		return ErrInvalidAmount
	}

	proc.filesOpen--
	return nil
}

// Snapshot exports the complete warden state.
func (w *ProcessLimitWarden) Snapshot() (WardenSnapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	processes := make([]ProcessLimits, 0, len(w.processes))
	for _, proc := range w.processes {
		processes = append(processes, processView(proc))
	}
	sort.Slice(processes, func(i, j int) bool { return processes[i].PID < processes[j].PID })

	return WardenSnapshot{
		GlobalMemory:      w.globalMemory,
		PrivilegedCeiling: w.privilegedCeiling,
		GlobalUsed:        w.globalUsed,
		Processes:         processes,
		HardFloors:        copyFloors(w.hardFloors),
		Stats:             w.currentStatsLocked(),
	}, nil
}

// Restore replaces the complete warden state with a snapshot.
func (w *ProcessLimitWarden) Restore(s WardenSnapshot) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if s.GlobalMemory < 0 || s.PrivilegedCeiling < 0 {
		return ErrBadSnapshot
	}
	if s.GlobalUsed < 0 || s.GlobalUsed > s.GlobalMemory {
		return ErrBadSnapshot
	}
	if s.Stats.Processes < 0 || s.Stats.Killed < 0 || s.Stats.CPUWarnings < 0 || s.Stats.Denials < 0 {
		return ErrBadSnapshot
	}

	processes := make(map[int]*processState, len(s.Processes))
	for _, view := range s.Processes {
		if view.PID <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := processes[view.PID]; exists {
			return ErrBadSnapshot
		}
		if err := validateLimitMap(view.Limits, s.PrivilegedCeiling); err != nil {
			return ErrBadSnapshot
		}
		if view.CPUUsed < 0 || view.MemoryUsed < 0 || view.FilesOpen < 0 {
			return ErrBadSnapshot
		}
		processes[view.PID] = &processState{
			pid:        view.PID,
			parent:     view.Parent,
			limits:     copyLimitMap(view.Limits),
			cpuUsed:    view.CPUUsed,
			memoryUsed: view.MemoryUsed,
			filesOpen:  view.FilesOpen,
			cpuWarned:  view.CPUWarned,
			killed:     view.Killed,
		}
	}

	for _, proc := range processes {
		if proc.parent < 0 {
			return ErrBadSnapshot
		}
		if proc.parent != 0 {
			if proc.parent == proc.pid {
				return ErrBadSnapshot
			}
			if _, exists := processes[proc.parent]; !exists {
				return ErrBadSnapshot
			}
		}
	}
	if hasParentCycle(processes) {
		return ErrBadSnapshot
	}

	var totalMemory int64
	for _, proc := range processes {
		if proc.memoryUsed > s.GlobalUsed-totalMemory {
			return ErrBadSnapshot
		}
		totalMemory += proc.memoryUsed
	}
	if totalMemory != s.GlobalUsed {
		return ErrBadSnapshot
	}

	floors := make(map[int]map[LimitKind]int64, len(s.HardFloors))
	for pid, kinds := range s.HardFloors {
		if _, exists := processes[pid]; !exists {
			return ErrBadSnapshot
		}
		floorMap := make(map[LimitKind]int64, len(kinds))
		for kind, value := range kinds {
			if !validKind(kind) || value < 0 || value > s.PrivilegedCeiling {
				return ErrBadSnapshot
			}
			floorMap[kind] = value
		}
		if len(floorMap) > 0 {
			floors[pid] = floorMap
		}
	}

	stats := s.Stats
	stats.Processes = len(processes)

	w.globalMemory = s.GlobalMemory
	w.privilegedCeiling = s.PrivilegedCeiling
	w.globalUsed = s.GlobalUsed
	w.processes = processes
	w.hardFloors = floors
	w.stats = stats
	return nil
}

// Stats returns aggregate counts.
func (w *ProcessLimitWarden) Stats() (WardenStats, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.currentStatsLocked(), nil
}

func (w *ProcessLimitWarden) validateLimitsLocked(limits map[LimitKind]LimitPair) error {
	return validateLimitMap(limits, w.privilegedCeiling)
}

func validateLimitMap(limits map[LimitKind]LimitPair, ceiling int64) error {
	if len(limits) != 3 {
		return ErrInvalidLimits
	}
	for _, kind := range []LimitKind{LimitCPU, LimitMemory, LimitFiles} {
		pair, exists := limits[kind]
		if !exists {
			return ErrInvalidLimits
		}
		if pair.Soft < 0 || pair.Soft > pair.Hard || pair.Hard > ceiling {
			return ErrInvalidLimits
		}
	}
	for kind := range limits {
		if !validKind(kind) {
			return ErrInvalidLimits
		}
	}
	return nil
}

func validKind(kind LimitKind) bool {
	switch kind {
	case LimitCPU, LimitMemory, LimitFiles:
		return true
	default:
		return false
	}
}

func copyLimitMap(limits map[LimitKind]LimitPair) map[LimitKind]LimitPair {
	result := make(map[LimitKind]LimitPair, len(limits))
	for kind, pair := range limits {
		result[kind] = pair
	}
	return result
}

func copyFloorMap(floors map[LimitKind]int64) map[LimitKind]int64 {
	result := make(map[LimitKind]int64, len(floors))
	for kind, value := range floors {
		result[kind] = value
	}
	return result
}

func copyFloors(floors map[int]map[LimitKind]int64) map[int]map[LimitKind]int64 {
	result := make(map[int]map[LimitKind]int64, len(floors))
	for pid, kinds := range floors {
		if len(kinds) == 0 {
			continue
		}
		result[pid] = copyFloorMap(kinds)
	}
	return result
}

func processView(proc *processState) ProcessLimits {
	return ProcessLimits{
		PID:        proc.pid,
		Parent:     proc.parent,
		Limits:     copyLimitMap(proc.limits),
		CPUUsed:    proc.cpuUsed,
		MemoryUsed: proc.memoryUsed,
		FilesOpen:  proc.filesOpen,
		CPUWarned:  proc.cpuWarned,
		Killed:     proc.killed,
	}
}

func (w *ProcessLimitWarden) currentStatsLocked() WardenStats {
	stats := w.stats
	stats.Processes = len(w.processes)
	return stats
}

func saturatingAdd(a, b int64) int64 {
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}

func hasParentCycle(processes map[int]*processState) bool {
	const (
		visiting = 1
		done     = 2
	)
	marks := make(map[int]int, len(processes))
	var visit func(int) bool
	visit = func(pid int) bool {
		switch marks[pid] {
		case visiting:
			return true
		case done:
			return false
		}
		marks[pid] = visiting
		proc := processes[pid]
		if proc.parent != 0 && visit(proc.parent) {
			return true
		}
		marks[pid] = done
		return false
	}
	for pid := range processes {
		if visit(pid) {
			return true
		}
	}
	return false
}
