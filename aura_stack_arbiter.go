package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

const auraSnapshotVersion = 1

// Stacking modes supported by an effect definition.
const (
	StackModeStack   = "stack"
	StackModeRefresh = "refresh"
	StackModeReplace = "replace"
	StackModeUnique  = "unique"
)

// Effect categories used by dispel requests.
const (
	CategoryBuff   = "buff"
	CategoryDebuff = "debuff"
)

// Sentinel errors reported by the effect stack arbiter.
var (
	ErrInvalidAura    = errors.New("invalid effect definition")
	ErrAuraExists     = errors.New("effect definition conflict")
	ErrUnknownAura    = errors.New("unknown effect")
	ErrInvalidRequest = errors.New("invalid effect request")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrUnitAuraLimit  = errors.New("unit effect limit reached")
	ErrBadSnapshot    = errors.New("malformed effect snapshot")
)

// AuraConfig carries the hard limits of the arbiter.
type AuraConfig struct {
	MaxAurasPerUnit  int
	MaxStacksPerAura int
}

// AuraSpec is the immutable definition of one effect.
type AuraSpec struct {
	ID             string
	Category       string
	StackMode      string
	MaxStacks      int
	DurationFrames int
	Priority       int
	Dispellable    bool
}

// ApplyRequest applies one effect to one unit.
type ApplyRequest struct {
	UnitID   string
	AuraID   string
	SourceID string
	Frame    uint64
	Stacks   int
}

// AuraInstance is one live effect on one unit.
type AuraInstance struct {
	AuraID       string
	SourceID     string
	Stacks       int
	AppliedFrame uint64
	ExpiresFrame uint64
	Priority     int
}

// ApplyResult reports the outcome of one application.
type ApplyResult struct {
	Applied bool
	Stacks  int
	Reason  string
}

// DispelRequest removes eligible effects from one unit.
type DispelRequest struct {
	UnitID   string
	Category string
	Count    int
	Frame    uint64
}

// DispelResult lists the removed effects in removal order.
type DispelResult struct {
	Removed []AuraInstance
}

// AuraStats counts applications, expiries and dispels.
type AuraStats struct {
	Applied   int
	Refreshed int
	Rejected  int
	Expired   int
	Dispelled int
}

type applyOutcome int

const (
	applyCreated applyOutcome = iota
	applyRefreshed
	applyAlreadyPresent
)

type auraSnapshot struct {
	Version    int                       `json:"version"`
	Specs      map[string]AuraSpec       `json:"specs"`
	Instances  map[string][]AuraInstance `json:"instances"`
	UnitFrames map[string]uint64         `json:"unit_frames,omitempty"`
	LastFrame  uint64                    `json:"last_frame"`
	Stats      AuraStats                 `json:"stats"`
}

// AuraStackArbiter owns effect definitions and per-unit instances.
type AuraStackArbiter struct {
	cfg        AuraConfig
	specs      map[string]AuraSpec
	instances  map[string][]AuraInstance
	unitFrames map[string]uint64
	lastFrame  uint64
	stats      AuraStats
	mu         sync.Mutex
}

// NewAuraStackArbiter builds an empty arbiter with the given limits.
func NewAuraStackArbiter(cfg AuraConfig) *AuraStackArbiter {
	return &AuraStackArbiter{
		cfg:        cfg,
		specs:      make(map[string]AuraSpec),
		instances:  make(map[string][]AuraInstance),
		unitFrames: make(map[string]uint64),
	}
}

// Config returns the limits the arbiter was created with.
func (a *AuraStackArbiter) Config() AuraConfig {
	return a.cfg
}

func isValidAuraSpec(spec AuraSpec) bool {
	if spec.ID == "" || spec.Category == "" || spec.MaxStacks <= 0 || spec.DurationFrames <= 0 {
		return false
	}
	switch spec.StackMode {
	case StackModeStack, StackModeRefresh, StackModeReplace, StackModeUnique:
		return true
	default:
		return false
	}
}

func auraStackLimit(spec AuraSpec, cfg AuraConfig) int {
	limit := spec.MaxStacks
	if cfg.MaxStacksPerAura > 0 && cfg.MaxStacksPerAura < limit {
		limit = cfg.MaxStacksPerAura
	}
	return limit
}

func auraInstanceKey(auraID, sourceID string) string {
	return auraID + "\x00" + sourceID
}

func findAuraInstanceIndex(instances []AuraInstance, auraID, sourceID string) int {
	for index := range instances {
		if instances[index].AuraID == auraID && instances[index].SourceID == sourceID {
			return index
		}
	}
	return -1
}

func sumAuraStacks(instances []AuraInstance, auraID string) int {
	total := 0
	for _, instance := range instances {
		if instance.AuraID == auraID {
			total += instance.Stacks
		}
	}
	return total
}

func (a *AuraStackArbiter) hasUnitCapacity(currentCount int) bool {
	if a.cfg.MaxAurasPerUnit <= 0 {
		return true
	}
	return currentCount < a.cfg.MaxAurasPerUnit
}

func (a *AuraStackArbiter) expireUnitLocked(unitID string, frame uint64) int {
	instances := a.instances[unitID]
	if len(instances) == 0 {
		return 0
	}
	kept := make([]AuraInstance, 0, len(instances))
	expiredCount := 0
	for _, instance := range instances {
		if instance.ExpiresFrame <= frame {
			expiredCount++
		} else {
			kept = append(kept, instance)
		}
	}
	if len(kept) == 0 {
		delete(a.instances, unitID)
	} else {
		a.instances[unitID] = kept
	}
	return expiredCount
}

func (a *AuraStackArbiter) recordFrameLocked(frame uint64, unitID string) {
	if frame > a.lastFrame {
		a.lastFrame = frame
	}
	if a.unitFrames == nil {
		a.unitFrames = make(map[string]uint64)
	}
	if frame > a.unitFrames[unitID] {
		a.unitFrames[unitID] = frame
	}
}

// RegisterAura validates and stores one effect definition.
func (a *AuraStackArbiter) RegisterAura(spec AuraSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !isValidAuraSpec(spec) {
		return ErrInvalidAura
	}
	if existing, ok := a.specs[spec.ID]; ok {
		if existing == spec {
			return nil
		}
		return ErrAuraExists
	}
	a.specs[spec.ID] = spec
	return nil
}

// LookupAura returns one effect definition.
func (a *AuraStackArbiter) LookupAura(id string) (AuraSpec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	spec, ok := a.specs[id]
	return spec, ok
}

func (a *AuraStackArbiter) applyStackLocked(req ApplyRequest, spec AuraSpec) (ApplyResult, applyOutcome, error) {
	instances := a.instances[req.UnitID]
	limit := auraStackLimit(spec, a.cfg)
	totalStacks := sumAuraStacks(instances, req.AuraID)
	index := findAuraInstanceIndex(instances, req.AuraID, req.SourceID)

	if index >= 0 {
		remaining := limit - totalStacks
		if remaining < 0 {
			remaining = 0
		}
		addedStacks := req.Stacks
		if addedStacks > remaining {
			addedStacks = remaining
		}
		instances[index].Stacks += addedStacks
		instances[index].AppliedFrame = req.Frame
		instances[index].ExpiresFrame = req.Frame + uint64(spec.DurationFrames)
		a.instances[req.UnitID] = instances
		return ApplyResult{Applied: true, Stacks: instances[index].Stacks}, applyRefreshed, nil
	}

	if !a.hasUnitCapacity(len(instances)) {
		return ApplyResult{}, applyCreated, ErrUnitAuraLimit
	}

	remaining := limit - totalStacks
	if remaining < 0 {
		remaining = 0
	}
	initialStacks := req.Stacks
	if initialStacks > remaining {
		initialStacks = remaining
	}
	if initialStacks <= 0 {
		initialStacks = 0
	}
	instance := AuraInstance{
		AuraID:       req.AuraID,
		SourceID:     req.SourceID,
		Stacks:       initialStacks,
		AppliedFrame: req.Frame,
		ExpiresFrame: req.Frame + uint64(spec.DurationFrames),
		Priority:     spec.Priority,
	}
	a.instances[req.UnitID] = append(instances, instance)
	return ApplyResult{Applied: true, Stacks: initialStacks}, applyCreated, nil
}

func (a *AuraStackArbiter) applyRefreshLocked(req ApplyRequest, spec AuraSpec) (ApplyResult, applyOutcome, error) {
	instances := a.instances[req.UnitID]
	index := findAuraInstanceIndex(instances, req.AuraID, req.SourceID)
	if index >= 0 {
		instances[index].Stacks = 1
		instances[index].AppliedFrame = req.Frame
		instances[index].ExpiresFrame = req.Frame + uint64(spec.DurationFrames)
		a.instances[req.UnitID] = instances
		return ApplyResult{Applied: true, Stacks: 1}, applyRefreshed, nil
	}

	if !a.hasUnitCapacity(len(instances)) {
		return ApplyResult{}, applyCreated, ErrUnitAuraLimit
	}
	instance := AuraInstance{
		AuraID:       req.AuraID,
		SourceID:     req.SourceID,
		Stacks:       1,
		AppliedFrame: req.Frame,
		ExpiresFrame: req.Frame + uint64(spec.DurationFrames),
		Priority:     spec.Priority,
	}
	a.instances[req.UnitID] = append(instances, instance)
	return ApplyResult{Applied: true, Stacks: 1}, applyCreated, nil
}

func (a *AuraStackArbiter) applyReplaceLocked(req ApplyRequest, spec AuraSpec) (ApplyResult, applyOutcome, error) {
	instances := a.instances[req.UnitID]
	exactIndex := findAuraInstanceIndex(instances, req.AuraID, req.SourceID)
	sameAuraCount := 0
	for _, instance := range instances {
		if instance.AuraID == req.AuraID {
			sameAuraCount++
		}
	}

	if sameAuraCount == 0 && !a.hasUnitCapacity(len(instances)) {
		return ApplyResult{}, applyCreated, ErrUnitAuraLimit
	}

	kept := make([]AuraInstance, 0, len(instances))
	for _, instance := range instances {
		if instance.AuraID != req.AuraID {
			kept = append(kept, instance)
		}
	}
	replacement := AuraInstance{
		AuraID:       req.AuraID,
		SourceID:     req.SourceID,
		Stacks:       1,
		AppliedFrame: req.Frame,
		ExpiresFrame: req.Frame + uint64(spec.DurationFrames),
		Priority:     spec.Priority,
	}
	kept = append(kept, replacement)
	a.instances[req.UnitID] = kept

	outcome := applyCreated
	if exactIndex >= 0 {
		outcome = applyRefreshed
	}
	return ApplyResult{Applied: true, Stacks: 1}, outcome, nil
}

func (a *AuraStackArbiter) applyUniqueLocked(req ApplyRequest, spec AuraSpec) (ApplyResult, applyOutcome, error) {
	instances := a.instances[req.UnitID]
	holderIndex := -1
	for index := range instances {
		if instances[index].AuraID == req.AuraID {
			holderIndex = index
			break
		}
	}

	if holderIndex >= 0 {
		holder := instances[holderIndex]
		if holder.SourceID == req.SourceID {
			instances[holderIndex].AppliedFrame = req.Frame
			instances[holderIndex].ExpiresFrame = req.Frame + uint64(spec.DurationFrames)
			a.instances[req.UnitID] = instances
			return ApplyResult{Applied: true, Stacks: holder.Stacks}, applyRefreshed, nil
		}
		return ApplyResult{Applied: false, Stacks: holder.Stacks, Reason: "already-present"}, applyAlreadyPresent, nil
	}

	if !a.hasUnitCapacity(len(instances)) {
		return ApplyResult{}, applyCreated, ErrUnitAuraLimit
	}

	stackLimit := auraStackLimit(spec, a.cfg)
	initialStacks := req.Stacks
	if initialStacks > stackLimit {
		initialStacks = stackLimit
	}
	instance := AuraInstance{
		AuraID:       req.AuraID,
		SourceID:     req.SourceID,
		Stacks:       initialStacks,
		AppliedFrame: req.Frame,
		ExpiresFrame: req.Frame + uint64(spec.DurationFrames),
		Priority:     spec.Priority,
	}
	a.instances[req.UnitID] = append(instances, instance)
	return ApplyResult{Applied: true, Stacks: initialStacks}, applyCreated, nil
}

// Apply applies one effect to one unit at a logical frame.
func (a *AuraStackArbiter) Apply(req ApplyRequest) (ApplyResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.UnitID == "" || req.AuraID == "" || req.SourceID == "" || req.Frame == 0 || req.Stacks <= 0 {
		a.stats.Rejected++
		return ApplyResult{}, ErrInvalidRequest
	}

	spec, ok := a.specs[req.AuraID]
	if !ok {
		a.stats.Rejected++
		return ApplyResult{}, ErrUnknownAura
	}

	if req.Frame < a.unitFrames[req.UnitID] {
		a.stats.Rejected++
		return ApplyResult{}, ErrFrameOrder
	}

	a.stats.Expired += a.expireUnitLocked(req.UnitID, req.Frame)

	var result ApplyResult
	var outcome applyOutcome
	var err error
	switch spec.StackMode {
	case StackModeStack:
		result, outcome, err = a.applyStackLocked(req, spec)
	case StackModeRefresh:
		result, outcome, err = a.applyRefreshLocked(req, spec)
	case StackModeReplace:
		result, outcome, err = a.applyReplaceLocked(req, spec)
	case StackModeUnique:
		result, outcome, err = a.applyUniqueLocked(req, spec)
	default:
		a.stats.Rejected++
		return ApplyResult{}, ErrInvalidAura
	}

	if err != nil {
		a.stats.Rejected++
		return result, err
	}

	switch outcome {
	case applyCreated:
		a.stats.Applied++
	case applyRefreshed:
		a.stats.Refreshed++
	case applyAlreadyPresent:
		a.stats.Rejected++
	}
	if outcome != applyAlreadyPresent {
		a.recordFrameLocked(req.Frame, req.UnitID)
	}
	return result, nil
}

// Remove deletes one exact effect instance.
func (a *AuraStackArbiter) Remove(unitID, auraID, sourceID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	instances := a.instances[unitID]
	index := findAuraInstanceIndex(instances, auraID, sourceID)
	if index < 0 {
		return false
	}

	kept := make([]AuraInstance, 0, len(instances)-1)
	kept = append(kept, instances[:index]...)
	kept = append(kept, instances[index+1:]...)
	if len(kept) == 0 {
		delete(a.instances, unitID)
	} else {
		a.instances[unitID] = kept
	}
	return true
}

// Dispel removes eligible effects in deterministic priority order.
func (a *AuraStackArbiter) Dispel(req DispelRequest) (DispelResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	removed := make([]AuraInstance, 0)
	if req.Count <= 0 {
		return DispelResult{Removed: removed}, nil
	}

	instances := a.instances[req.UnitID]
	candidates := make([]AuraInstance, 0, len(instances))
	for _, instance := range instances {
		spec, ok := a.specs[instance.AuraID]
		if !ok || spec.Category != req.Category || !spec.Dispellable {
			continue
		}
		candidates = append(candidates, instance)
	}

	sort.Slice(candidates, func(i, j int) bool {
		left := candidates[i]
		right := candidates[j]
		if left.Priority != right.Priority {
			return left.Priority < right.Priority
		}
		if left.ExpiresFrame != right.ExpiresFrame {
			return left.ExpiresFrame < right.ExpiresFrame
		}
		if left.AuraID != right.AuraID {
			return left.AuraID < right.AuraID
		}
		return left.SourceID < right.SourceID
	})

	if req.Count < len(candidates) {
		candidates = candidates[:req.Count]
	}
	if len(candidates) == 0 {
		return DispelResult{Removed: removed}, nil
	}

	removedKeys := make(map[string]struct{}, len(candidates))
	for _, instance := range candidates {
		removedKeys[auraInstanceKey(instance.AuraID, instance.SourceID)] = struct{}{}
	}

	kept := make([]AuraInstance, 0, len(instances)-len(candidates))
	for _, instance := range instances {
		key := auraInstanceKey(instance.AuraID, instance.SourceID)
		if _, ok := removedKeys[key]; ok {
			continue
		}
		kept = append(kept, instance)
	}

	if len(kept) == 0 {
		delete(a.instances, req.UnitID)
	} else {
		a.instances[req.UnitID] = kept
	}
	a.stats.Dispelled += len(candidates)
	return DispelResult{Removed: candidates}, nil
}

// Tick expires every effect whose expiry frame has been reached.
func (a *AuraStackArbiter) Tick(frame uint64) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame > a.lastFrame {
		a.lastFrame = frame
	}
	for unitID, lastFrame := range a.unitFrames {
		if frame > lastFrame {
			a.unitFrames[unitID] = frame
		}
	}

	expiredCount := 0
	for unitID := range a.instances {
		expiredCount += a.expireUnitLocked(unitID, frame)
	}
	a.stats.Expired += expiredCount
	return expiredCount
}

// Auras returns the live effects of one unit in stable order.
func (a *AuraStackArbiter) Auras(unitID string) []AuraInstance {
	a.mu.Lock()
	defer a.mu.Unlock()

	instances := a.instances[unitID]
	result := make([]AuraInstance, 0, len(instances))
	result = append(result, instances...)
	sort.Slice(result, func(i, j int) bool {
		left := result[i]
		right := result[j]
		if left.Priority != right.Priority {
			return left.Priority > right.Priority
		}
		if left.AuraID != right.AuraID {
			return left.AuraID < right.AuraID
		}
		return left.SourceID < right.SourceID
	})
	return result
}

// StackCount returns the total stacks of one effect on one unit.
func (a *AuraStackArbiter) StackCount(unitID, auraID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return sumAuraStacks(a.instances[unitID], auraID)
}

// ClearUnit removes every effect from one unit.
func (a *AuraStackArbiter) ClearUnit(unitID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := len(a.instances[unitID])
	delete(a.instances, unitID)
	return count
}

// UnitCount returns the number of units that currently have effects.
func (a *AuraStackArbiter) UnitCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for _, instances := range a.instances {
		if len(instances) > 0 {
			count++
		}
	}
	return count
}

// Stats returns the counters of the arbiter.
func (a *AuraStackArbiter) Stats() AuraStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

func validateAuraSnapshot(snapshot auraSnapshot) error {
	if snapshot.Version != auraSnapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if snapshot.Specs == nil || snapshot.Instances == nil {
		return errors.New("missing snapshot maps")
	}
	if snapshot.Stats.Applied < 0 || snapshot.Stats.Refreshed < 0 || snapshot.Stats.Rejected < 0 ||
		snapshot.Stats.Expired < 0 || snapshot.Stats.Dispelled < 0 {
		return errors.New("negative snapshot counters")
	}

	for id, spec := range snapshot.Specs {
		if id != spec.ID || !isValidAuraSpec(spec) {
			return fmt.Errorf("invalid registered aura %q", id)
		}
	}

	for unitID, instances := range snapshot.Instances {
		if unitID == "" {
			return errors.New("snapshot contains an empty unit id")
		}
		seenKeys := make(map[string]struct{})
		totalStacks := make(map[string]int)
		for _, instance := range instances {
			if instance.AuraID == "" || instance.SourceID == "" {
				return errors.New("snapshot contains an empty instance identity")
			}
			spec, ok := snapshot.Specs[instance.AuraID]
			if !ok {
				return fmt.Errorf("snapshot instance references unknown aura %q", instance.AuraID)
			}
			key := auraInstanceKey(instance.AuraID, instance.SourceID)
			if _, exists := seenKeys[key]; exists {
				return errors.New("snapshot contains a duplicate instance triple")
			}
			seenKeys[key] = struct{}{}
			if instance.Stacks <= 0 || instance.AppliedFrame == 0 || instance.ExpiresFrame <= instance.AppliedFrame {
				return errors.New("snapshot contains invalid instance frames or stacks")
			}
			expectedExpiry := instance.AppliedFrame + uint64(spec.DurationFrames)
			if instance.ExpiresFrame != expectedExpiry || instance.Priority != spec.Priority {
				return errors.New("snapshot instance does not match its definition")
			}
			totalStacks[instance.AuraID] += instance.Stacks
		}
		for auraID, total := range totalStacks {
			if total > snapshot.Specs[auraID].MaxStacks {
				return fmt.Errorf("snapshot aura %q exceeds its definition cap", auraID)
			}
		}
	}

	for unitID := range snapshot.UnitFrames {
		if unitID == "" {
			return errors.New("snapshot contains an empty frame unit id")
		}
	}
	return nil
}

// Snapshot exports definitions, instances, frame state and counters.
func (a *AuraStackArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := auraSnapshot{
		Version:    auraSnapshotVersion,
		Specs:      a.specs,
		Instances:  a.instances,
		UnitFrames: a.unitFrames,
		LastFrame:  a.lastFrame,
		Stats:      a.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *AuraStackArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snapshot auraSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateAuraSnapshot(snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	a.specs = snapshot.Specs
	a.instances = snapshot.Instances
	if snapshot.UnitFrames != nil {
		a.unitFrames = snapshot.UnitFrames
	} else {
		a.unitFrames = make(map[string]uint64)
	}
	a.lastFrame = snapshot.LastFrame
	a.stats = snapshot.Stats
	return nil
}
