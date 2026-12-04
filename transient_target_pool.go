package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported by the transient target pool.
var (
	ErrFrameActive      = errors.New("frame already active")
	ErrNoActiveFrame    = errors.New("no active frame")
	ErrFrameOrder       = errors.New("frame number is not increasing")
	ErrInvalidPass      = errors.New("invalid pass declaration")
	ErrDuplicatePass    = errors.New("pass already declared")
	ErrDuplicateTarget  = errors.New("target already declared")
	ErrUnknownTarget    = errors.New("unknown target")
	ErrInvalidSpec      = errors.New("invalid target spec")
	ErrBudgetExceeded   = errors.New("frame byte budget exceeded")
	ErrPlanAlreadyBuilt = errors.New("frame plan already built")
	ErrPlanMissing      = errors.New("frame plan missing")
	ErrLeaseExists      = errors.New("target lease already held")
	ErrStaleLease       = errors.New("stale target lease")
	ErrOutstandingLease = errors.New("outstanding target leases")
	ErrBadSnapshot      = errors.New("malformed pool snapshot")
)

// TargetSpec describes one transient render target.
type TargetSpec struct {
	Label   string
	Bytes   int
	Format  string
	Samples int
}

// TargetPlacement is one target placed into a physical slot.
type TargetPlacement struct {
	Pass    string
	Label   string
	Slot    int
	Bytes   int
	Format  string
	Samples int
	Reused  bool
}

// FramePlan is the deterministic placement result of one frame.
type FramePlan struct {
	Frame      uint64
	Placements []TargetPlacement
	PeakBytes  int
	Reused     int
}

// TargetLease is one outstanding use of a placed target.
type TargetLease struct {
	ID         uint64
	Pass       string
	Label      string
	Slot       int
	Generation uint64
}

// PoolStats summarises the pool counters.
type PoolStats struct {
	FramesCompleted uint64
	PeakBytes       int
	AllocatedBytes  int
	SlotCount       int
	ReuseCount      uint64
	PlanFailures    uint64
}

type poolSlot struct {
	ID         int    `json:"id"`
	Bytes      int    `json:"bytes"`
	Format     string `json:"format"`
	Samples    int    `json:"samples"`
	Generation uint64 `json:"generation"`
}

type frameTarget struct {
	label     string
	bytes     int
	format    string
	samples   int
	passIndex int
	lastRead  int
}

type declaredPass struct {
	name       string
	writes     []*frameTarget
	readLabels []string
}

type placementKey struct {
	pass  string
	label string
}

type placementInfo struct {
	placement  TargetPlacement
	generation uint64
}

type activeFrame struct {
	number      uint64
	passes      []declaredPass
	passNames   map[string]struct{}
	targets     map[string]*frameTarget
	planBuilt   bool
	plan        FramePlan
	placements  map[placementKey]placementInfo
	leases      map[uint64]TargetLease
	outstanding map[placementKey]uint64
}

type poolSnapshot struct {
	Version     int        `json:"version"`
	LastFrame   uint64     `json:"lastFrame"`
	NextSlotID  int        `json:"nextSlotId"`
	NextLeaseID uint64     `json:"nextLeaseId"`
	Slots       []poolSlot `json:"slots"`
	Stats       PoolStats  `json:"stats"`
}

const snapshotVersion = 1

// TransientTargetPool owns physical target slots and the frame-ordered
// placement plan of one renderer.
type TransientTargetPool struct {
	budget int
	mu     sync.Mutex

	slots       []poolSlot
	lastFrame   uint64
	nextSlotID  int
	nextLeaseID uint64
	stats       PoolStats
	active      *activeFrame
}

// NewTransientTargetPool builds an empty pool with the given byte budget.
func NewTransientTargetPool(budgetBytes int) *TransientTargetPool {
	return &TransientTargetPool{
		budget:      budgetBytes,
		nextSlotID:  1,
		nextLeaseID: 1,
	}
}

// BudgetBytes returns the byte budget the pool was built with.
func (p *TransientTargetPool) BudgetBytes() int {
	return p.budget
}

// BeginFrame opens one frame with a strictly increasing frame number.
func (p *TransientTargetPool) BeginFrame(frame uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active != nil {
		return ErrFrameActive
	}
	if frame <= p.lastFrame {
		return ErrFrameOrder
	}

	p.active = &activeFrame{
		number:      frame,
		passNames:   make(map[string]struct{}),
		targets:     make(map[string]*frameTarget),
		placements:  make(map[placementKey]placementInfo),
		leases:      make(map[uint64]TargetLease),
		outstanding: make(map[placementKey]uint64),
	}
	return nil
}

// DeclarePass appends one pass with its written targets and read labels.
func (p *TransientTargetPool) DeclarePass(name string, writes []TargetSpec, reads []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	active := p.active
	if active == nil {
		return ErrNoActiveFrame
	}
	if active.planBuilt {
		return ErrPlanAlreadyBuilt
	}
	if name == "" {
		return ErrInvalidPass
	}
	if _, exists := active.passNames[name]; exists {
		return ErrDuplicatePass
	}

	seenWrites := make(map[string]struct{}, len(writes))
	for _, spec := range writes {
		if !validSpec(spec) {
			return ErrInvalidSpec
		}
		if _, exists := active.targets[spec.Label]; exists {
			return ErrDuplicateTarget
		}
		if _, exists := seenWrites[spec.Label]; exists {
			return ErrDuplicateTarget
		}
		seenWrites[spec.Label] = struct{}{}
	}

	seenReads := make(map[string]struct{}, len(reads))
	readLabels := make([]string, 0, len(reads))
	for _, label := range reads {
		if _, seen := seenReads[label]; seen {
			continue
		}
		if _, exists := active.targets[label]; !exists {
			return ErrUnknownTarget
		}
		seenReads[label] = struct{}{}
		readLabels = append(readLabels, label)
	}

	passIndex := len(active.passes)
	passWrites := make([]*frameTarget, 0, len(writes))
	for _, spec := range writes {
		passWrites = append(passWrites, &frameTarget{
			label:     spec.Label,
			bytes:     spec.Bytes,
			format:    spec.Format,
			samples:   spec.Samples,
			passIndex: passIndex,
			lastRead:  passIndex,
		})
	}

	for _, label := range readLabels {
		active.targets[label].lastRead = passIndex
	}
	for _, target := range passWrites {
		active.targets[target.label] = target
	}
	active.passes = append(active.passes, declaredPass{
		name:       name,
		writes:     passWrites,
		readLabels: readLabels,
	})
	active.passNames[name] = struct{}{}
	return nil
}

func validSpec(spec TargetSpec) bool {
	return spec.Label != "" && spec.Bytes > 0 && spec.Format != "" && spec.Samples > 0
}

func sameSignature(slot poolSlot, target *frameTarget) bool {
	return slot.Bytes == target.bytes && slot.Format == target.format && slot.Samples == target.samples
}

func busyUntil(busy map[int]int, slotID int) int {
	if until, exists := busy[slotID]; exists {
		return until
	}
	return -1
}

// PlanFrame computes the deterministic slot placement of the active frame.
func (p *TransientTargetPool) PlanFrame() (FramePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	active := p.active
	if active == nil {
		return FramePlan{}, ErrNoActiveFrame
	}
	if active.planBuilt {
		return FramePlan{}, ErrPlanAlreadyBuilt
	}

	workingSlots := append([]poolSlot(nil), p.slots...)
	sort.Slice(workingSlots, func(i, j int) bool {
		return workingSlots[i].ID < workingSlots[j].ID
	})
	workingBytes := 0
	for _, slot := range workingSlots {
		workingBytes += slot.Bytes
	}
	nextSlotID := p.nextSlotID
	if nextSlotID < 1 {
		nextSlotID = 1
	}
	for _, slot := range workingSlots {
		if slot.ID >= nextSlotID {
			nextSlotID = slot.ID + 1
		}
	}

	busy := make(map[int]int)
	placements := make([]TargetPlacement, 0)
	placementInfos := make(map[placementKey]placementInfo)
	reusedCount := 0

	for passIndex, pass := range active.passes {
		for _, target := range pass.writes {
			reuseIndex := -1
			for index, slot := range workingSlots {
				if sameSignature(slot, target) && busyUntil(busy, slot.ID) < passIndex {
					reuseIndex = index
					break
				}
			}

			var placed poolSlot
			reused := reuseIndex >= 0
			if reused {
				slot := workingSlots[reuseIndex]
				slot.Generation++
				workingSlots[reuseIndex] = slot
				placed = slot
				reusedCount++
			} else {
				for workingBytes+target.bytes > p.budget {
					evictIndex := -1
					evictID := -1
					for index, slot := range workingSlots {
						if busyUntil(busy, slot.ID) < passIndex && slot.ID > evictID {
							evictIndex = index
							evictID = slot.ID
						}
					}
					if evictIndex < 0 {
						p.stats.PlanFailures++
						return FramePlan{}, ErrBudgetExceeded
					}
					workingBytes -= workingSlots[evictIndex].Bytes
					delete(busy, evictID)
					workingSlots = append(workingSlots[:evictIndex], workingSlots[evictIndex+1:]...)
				}

				placed = poolSlot{
					ID:         nextSlotID,
					Bytes:      target.bytes,
					Format:     target.format,
					Samples:    target.samples,
					Generation: 1,
				}
				nextSlotID++
				workingSlots = append(workingSlots, placed)
				workingBytes += target.bytes
			}

			busy[placed.ID] = target.lastRead
			placement := TargetPlacement{
				Pass:    pass.name,
				Label:   target.label,
				Slot:    placed.ID,
				Bytes:   target.bytes,
				Format:  target.format,
				Samples: target.samples,
				Reused:  reused,
			}
			placements = append(placements, placement)
			placementInfos[placementKey{pass: pass.name, label: target.label}] = placementInfo{
				placement:  placement,
				generation: placed.Generation,
			}
		}
	}

	peakBytes := peakLiveBytes(active.passes)
	plan := FramePlan{
		Frame:      active.number,
		Placements: append([]TargetPlacement(nil), placements...),
		PeakBytes:  peakBytes,
		Reused:     reusedCount,
	}

	p.slots = workingSlots
	p.nextSlotID = nextSlotID
	p.stats.AllocatedBytes = workingBytes
	p.stats.SlotCount = len(workingSlots)
	if peakBytes > p.stats.PeakBytes {
		p.stats.PeakBytes = peakBytes
	}
	p.stats.ReuseCount += uint64(reusedCount)

	active.planBuilt = true
	active.plan = plan
	active.placements = placementInfos
	return FramePlan{
		Frame:      plan.Frame,
		Placements: append([]TargetPlacement(nil), plan.Placements...),
		PeakBytes:  plan.PeakBytes,
		Reused:     plan.Reused,
	}, nil
}

func peakLiveBytes(passes []declaredPass) int {
	diff := make([]int, len(passes)+1)
	for _, pass := range passes {
		for _, target := range pass.writes {
			diff[target.passIndex] += target.bytes
			diff[target.lastRead+1] -= target.bytes
		}
	}

	current := 0
	peak := 0
	for _, delta := range diff {
		current += delta
		if current > peak {
			peak = current
		}
	}
	return peak
}

// Acquire returns one lease for a placed target of a declared pass.
func (p *TransientTargetPool) Acquire(passName, label string) (TargetLease, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	active := p.active
	if active == nil {
		return TargetLease{}, ErrNoActiveFrame
	}
	if !active.planBuilt {
		return TargetLease{}, ErrPlanMissing
	}

	key := placementKey{pass: passName, label: label}
	info, exists := active.placements[key]
	if !exists {
		return TargetLease{}, ErrUnknownTarget
	}
	if _, held := active.outstanding[key]; held {
		return TargetLease{}, ErrLeaseExists
	}

	id := p.nextLeaseID
	if id == 0 {
		id = 1
	}
	p.nextLeaseID = id + 1
	lease := TargetLease{
		ID:         id,
		Pass:       passName,
		Label:      label,
		Slot:       info.placement.Slot,
		Generation: info.generation,
	}
	active.leases[id] = lease
	active.outstanding[key] = id
	return lease, nil
}

// Release releases one outstanding target lease.
func (p *TransientTargetPool) Release(lease TargetLease) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	active := p.active
	if active == nil {
		return ErrStaleLease
	}
	key := placementKey{pass: lease.Pass, label: lease.Label}
	id, held := active.outstanding[key]
	if !held || id != lease.ID {
		return ErrStaleLease
	}
	stored, exists := active.leases[lease.ID]
	if !exists || stored != lease {
		return ErrStaleLease
	}

	delete(active.outstanding, key)
	delete(active.leases, lease.ID)
	return nil
}

// EndFrame closes the active frame after every lease is released.
func (p *TransientTargetPool) EndFrame() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	active := p.active
	if active == nil {
		return ErrNoActiveFrame
	}
	if !active.planBuilt {
		return ErrPlanMissing
	}
	if len(active.leases) != 0 {
		return ErrOutstandingLease
	}

	p.lastFrame = active.number
	p.stats.FramesCompleted++
	p.active = nil
	return nil
}

// AbortFrame closes the active frame without completing it.
func (p *TransientTargetPool) AbortFrame() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active == nil {
		return ErrNoActiveFrame
	}
	p.active = nil
	return nil
}

// Snapshot exports the slot table, last frame and counters between frames.
func (p *TransientTargetPool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active != nil {
		return nil, ErrFrameActive
	}
	snapshot := poolSnapshot{
		Version:     snapshotVersion,
		LastFrame:   p.lastFrame,
		NextSlotID:  p.nextSlotID,
		NextLeaseID: p.nextLeaseID,
		Slots:       append([]poolSlot(nil), p.slots...),
		Stats:       p.stats,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole pool state from a snapshot.
func (p *TransientTargetPool) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active != nil {
		return ErrFrameActive
	}

	var snapshot poolSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(snapshot, p.budget) {
		return ErrBadSnapshot
	}

	slots := append([]poolSlot(nil), snapshot.Slots...)
	sort.Slice(slots, func(i, j int) bool {
		return slots[i].ID < slots[j].ID
	})
	p.slots = slots
	p.lastFrame = snapshot.LastFrame
	p.nextSlotID = snapshot.NextSlotID
	p.nextLeaseID = snapshot.NextLeaseID
	p.stats = snapshot.Stats
	return nil
}

func validSnapshot(snapshot poolSnapshot, budget int) bool {
	if snapshot.Version != snapshotVersion || snapshot.NextSlotID < 1 || snapshot.NextLeaseID == 0 {
		return false
	}

	allocated := 0
	maxSlotID := 0
	seenIDs := make(map[int]struct{}, len(snapshot.Slots))
	for _, slot := range snapshot.Slots {
		if slot.ID < 1 || slot.ID >= snapshot.NextSlotID || slot.Bytes <= 0 || slot.Format == "" || slot.Samples <= 0 {
			return false
		}
		if _, duplicate := seenIDs[slot.ID]; duplicate {
			return false
		}
		seenIDs[slot.ID] = struct{}{}
		if slot.ID > maxSlotID {
			maxSlotID = slot.ID
		}
		allocated += slot.Bytes
	}
	if len(snapshot.Slots) > 0 && allocated > budget {
		return false
	}
	if len(snapshot.Slots) > 0 && snapshot.NextSlotID <= maxSlotID {
		return false
	}
	if snapshot.Stats.AllocatedBytes != allocated || snapshot.Stats.SlotCount != len(snapshot.Slots) {
		return false
	}
	if snapshot.Stats.PeakBytes < 0 {
		return false
	}
	if snapshot.LastFrame > 0 && snapshot.Stats.FramesCompleted == 0 {
		return false
	}
	return true
}

// Stats returns the current pool counters.
func (p *TransientTargetPool) Stats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}
