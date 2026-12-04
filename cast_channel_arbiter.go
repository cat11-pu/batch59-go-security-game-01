package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Sentinel errors reported by the cast and channel arbiter.
var (
	ErrInvalidAbility    = errors.New("invalid ability name")
	ErrAbilityExists     = errors.New("ability already registered")
	ErrInvalidSpec       = errors.New("invalid ability specification")
	ErrUnknownAbility    = errors.New("unknown ability")
	ErrCastActive        = errors.New("caster already has an active cast")
	ErrNoCast            = errors.New("caster has no active cast")
	ErrNotEnoughResource = errors.New("not enough resource")
	ErrCooldown          = errors.New("ability is on cooldown")
	ErrInvalidTick       = errors.New("tick must not move backwards")
	ErrTargetDead        = errors.New("target is dead")
	ErrInvalidStrength   = errors.New("interrupt strength must be positive")
	ErrInvalidAmount     = errors.New("amount must not be negative")
	ErrBadSnapshot       = errors.New("malformed cast snapshot")
)

const (
	phaseWinding    = "winding"
	phaseChanneling = "channeling"

	eventChannel     = "channel"
	eventCompleted   = "completed"
	eventInterrupted = "interrupted"
	eventResisted    = "resisted"
)

// CastSpec is the static definition of one ability.
type CastSpec struct {
	Ability         string
	WindupTicks     int64
	ChannelTicks    int64
	ChannelInterval int64
	Cost            int64
	CooldownTicks   int64
	Interruptible   bool
}

// CastState is the live view of one caster's current cast.
type CastState struct {
	CastID        string
	Caster        int
	Target        int
	Ability       string
	Phase         string
	StartTick     int64
	WindupDone    int64
	ChannelDone   int64
	SnapshotPower int64
}

// CastEvent is one deterministic event produced by tick advancement or interruption.
type CastEvent struct {
	Tick   int64
	CastID string
	Caster int
	Target int
	Kind   string
	Amount int64
}

// CastStats is the aggregate view of the arbiter.
type CastStats struct {
	Started      int
	Completed    int
	Interrupted  int
	Cancelled    int
	ChannelTicks int
}

// CastSnapshot is the complete restorable state of the arbiter.
type CastSnapshot struct {
	Now      int64
	NextID   int
	States   []CastState
	ReadyAt  map[int]map[string]int64
	Resource map[int]int64
	Alive    map[int]bool
	Stats    CastStats
}

type activeCast struct {
	state CastState
	spec  CastSpec
}

// CastChannelArbiter owns ability definitions, active casts, channel ticks,
// interruption verdicts, cooldowns and caster resources.
type CastChannelArbiter struct {
	mu sync.Mutex

	abilities map[string]CastSpec
	active    map[int]*activeCast
	readyAt   map[int]map[string]int64
	resource  map[int]int64
	alive     map[int]bool
	power     map[int]int64

	now    int64
	nextID int
	stats  CastStats
}

// NewCastChannelArbiter builds an empty arbiter.
func NewCastChannelArbiter() *CastChannelArbiter {
	return &CastChannelArbiter{
		abilities: make(map[string]CastSpec),
		active:    make(map[int]*activeCast),
		readyAt:   make(map[int]map[string]int64),
		resource:  make(map[int]int64),
		alive:     make(map[int]bool),
		power:     make(map[int]int64),
		nextID:    1,
	}
}

// RegisterAbility installs one ability definition.
func (a *CastChannelArbiter) RegisterAbility(spec CastSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if spec.Ability == "" {
		return ErrInvalidAbility
	}
	if spec.WindupTicks < 0 ||
		spec.ChannelTicks < 0 ||
		spec.Cost < 0 ||
		spec.CooldownTicks < 0 ||
		(spec.ChannelTicks > 0 && spec.ChannelInterval <= 0) {
		return ErrInvalidSpec
	}
	if _, exists := a.abilities[spec.Ability]; exists {
		return ErrAbilityExists
	}
	a.abilities[spec.Ability] = spec
	return nil
}

// SetResource sets the available resource of one caster.
func (a *CastChannelArbiter) SetResource(caster int, amount int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if amount < 0 {
		return ErrInvalidAmount
	}
	a.resource[caster] = amount
	return nil
}

// ResourceOf returns the available resource of one caster.
func (a *CastChannelArbiter) ResourceOf(caster int) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.resource[caster], nil
}

// SetPower records the current power of one caster.
func (a *CastChannelArbiter) SetPower(caster int, power int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if power < 0 {
		return ErrInvalidAmount
	}
	a.power[caster] = power
	return nil
}

// SetTargetAlive marks one target as alive or dead.
func (a *CastChannelArbiter) SetTargetAlive(target int, alive bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.alive[target] = alive
	if alive {
		return nil
	}
	for caster, cast := range a.active {
		if cast.state.Target == target && cast.spec.Interruptible {
			delete(a.active, caster)
			a.stats.Interrupted++
		}
	}
	return nil
}

// BeginCast starts one cast after checking ability, resource, cooldown and target.
func (a *CastChannelArbiter) BeginCast(caster, target int, ability string, tick int64) (CastState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.now {
		return CastState{}, ErrInvalidTick
	}
	if _, exists := a.active[caster]; exists {
		return CastState{}, ErrCastActive
	}
	spec, exists := a.abilities[ability]
	if !exists {
		return CastState{}, ErrUnknownAbility
	}
	if dead, known := a.alive[target]; known && !dead {
		return CastState{}, ErrTargetDead
	}
	if ready, exists := a.readyAt[caster]; exists {
		if readyAt, known := ready[ability]; known && tick < readyAt {
			return CastState{}, ErrCooldown
		}
	}
	if a.resource[caster] < spec.Cost {
		return CastState{}, ErrNotEnoughResource
	}

	if _, known := a.alive[target]; !known {
		a.alive[target] = true
	}
	a.resource[caster] -= spec.Cost
	cast := &activeCast{
		state: CastState{
			CastID:        a.uniqueCastIDLocked(),
			Caster:        caster,
			Target:        target,
			Ability:       ability,
			Phase:         phaseWinding,
			StartTick:     tick,
			SnapshotPower: a.power[caster],
		},
		spec: spec,
	}
	a.active[caster] = cast
	a.now = tick
	a.stats.Started++
	return cast.state, nil
}

// AdvanceTick advances all active casts to the given logical tick.
func (a *CastChannelArbiter) AdvanceTick(tick int64) ([]CastEvent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.now {
		return nil, ErrInvalidTick
	}

	casts := a.sortedActiveLocked()
	var events []CastEvent
	for _, cast := range casts {
		castEvents, finished := a.advanceCastLocked(cast, tick)
		events = append(events, castEvents...)
		if finished {
			delete(a.active, cast.state.Caster)
		}
	}

	a.now = tick
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].Tick != events[j].Tick {
			return events[i].Tick < events[j].Tick
		}
		pi, pj := eventPriority(events[i].Kind), eventPriority(events[j].Kind)
		if pi != pj {
			return pi < pj
		}
		if events[i].Caster != events[j].Caster {
			return events[i].Caster < events[j].Caster
		}
		return events[i].CastID < events[j].CastID
	})
	return events, nil
}

// Interrupt applies one interrupt attempt to a caster's active cast.
func (a *CastChannelArbiter) Interrupt(caster int, strength int64, tick int64) (CastEvent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.now {
		return CastEvent{}, ErrInvalidTick
	}
	cast, exists := a.active[caster]
	if !exists {
		return CastEvent{}, ErrNoCast
	}
	if strength <= 0 {
		return CastEvent{}, ErrInvalidStrength
	}

	event := CastEvent{
		Tick:   tick,
		CastID: cast.state.CastID,
		Caster: cast.state.Caster,
		Target: cast.state.Target,
		Amount: strength,
	}
	if cast.spec.Interruptible {
		event.Kind = eventInterrupted
		delete(a.active, caster)
		a.stats.Interrupted++
	} else {
		event.Kind = eventResisted
	}
	a.now = tick
	return event, nil
}

// NotifyMove reports movement of one caster.
func (a *CastChannelArbiter) NotifyMove(caster int, distance int, tick int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.now {
		return ErrInvalidTick
	}
	if distance < 0 {
		return ErrInvalidAmount
	}

	if cast, exists := a.active[caster]; exists && cast.spec.Interruptible && distance > 0 {
		delete(a.active, caster)
		a.stats.Interrupted++
	}
	a.now = tick
	return nil
}

// Cancel stops one active cast and applies the cancel refund rule.
func (a *CastChannelArbiter) Cancel(caster int, tick int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.now {
		return ErrInvalidTick
	}
	cast, exists := a.active[caster]
	if !exists {
		return ErrNoCast
	}

	if cast.state.ChannelDone == 0 {
		a.resource[caster] = addAmount(a.resource[caster], cast.spec.Cost)
	}
	delete(a.active, caster)
	a.stats.Cancelled++
	a.now = tick
	return nil
}

// StateOf returns the active cast of one caster.
func (a *CastChannelArbiter) StateOf(caster int) (CastState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	cast, exists := a.active[caster]
	if !exists {
		return CastState{}, ErrNoCast
	}
	return cast.state, nil
}

// Snapshot exports the complete arbiter state.
func (a *CastChannelArbiter) Snapshot() (CastSnapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	states := make([]CastState, 0, len(a.active))
	for _, cast := range a.sortedActiveLocked() {
		states = append(states, cast.state)
	}

	ready := make(map[int]map[string]int64, len(a.readyAt))
	for caster, abilities := range a.readyAt {
		copied := make(map[string]int64, len(abilities))
		for ability, tick := range abilities {
			copied[ability] = tick
		}
		ready[caster] = copied
	}

	resource := make(map[int]int64, len(a.resource))
	for caster, amount := range a.resource {
		resource[caster] = amount
	}
	alive := make(map[int]bool, len(a.alive))
	for target, value := range a.alive {
		alive[target] = value
	}

	return CastSnapshot{
		Now:      a.now,
		NextID:   a.nextID,
		States:   states,
		ReadyAt:  ready,
		Resource: resource,
		Alive:    alive,
		Stats:    a.stats,
	}, nil
}

// Restore replaces the complete arbiter state with a snapshot.
func (a *CastChannelArbiter) Restore(s CastSnapshot) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	restored, err := a.validatedSnapshotLocked(s)
	if err != nil {
		return err
	}

	a.now = restored.now
	a.nextID = restored.nextID
	a.active = restored.active
	a.readyAt = restored.readyAt
	a.resource = restored.resource
	a.alive = restored.alive
	a.stats = restored.stats
	return nil
}

// Stats returns aggregate counts.
func (a *CastChannelArbiter) Stats() (CastStats, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.stats, nil
}

func (a *CastChannelArbiter) advanceCastLocked(cast *activeCast, target int64) ([]CastEvent, bool) {
	var events []CastEvent
	windupDue := addTick(cast.state.StartTick, cast.spec.WindupTicks)

	if cast.state.Phase == phaseWinding {
		if windupDue > target {
			cast.state.WindupDone = elapsedWindup(cast.state.StartTick, target, cast.spec.WindupTicks)
			return events, false
		}

		cast.state.WindupDone = cast.spec.WindupTicks
		if cast.spec.ChannelTicks == 0 {
			event := CastEvent{
				Tick:   windupDue,
				CastID: cast.state.CastID,
				Caster: cast.state.Caster,
				Target: cast.state.Target,
				Kind:   eventCompleted,
			}
			cast.state.Phase = eventCompleted
			a.stats.Completed++
			a.startCooldownLocked(cast.state.Caster, cast.state.Ability, windupDue, cast.spec.CooldownTicks)
			return append(events, event), true
		}
		cast.state.Phase = phaseChanneling
	}

	for cast.state.ChannelDone < cast.spec.ChannelTicks {
		due := addTick(windupDue, multiplyTick(cast.state.ChannelDone, cast.spec.ChannelInterval))
		if due > target {
			break
		}
		cast.state.ChannelDone++
		events = append(events, CastEvent{
			Tick:   due,
			CastID: cast.state.CastID,
			Caster: cast.state.Caster,
			Target: cast.state.Target,
			Kind:   eventChannel,
			Amount: cast.state.SnapshotPower,
		})
		a.stats.ChannelTicks++

		if cast.state.ChannelDone == cast.spec.ChannelTicks {
			events = append(events, CastEvent{
				Tick:   due,
				CastID: cast.state.CastID,
				Caster: cast.state.Caster,
				Target: cast.state.Target,
				Kind:   eventCompleted,
			})
			cast.state.Phase = eventCompleted
			a.stats.Completed++
			a.startCooldownLocked(cast.state.Caster, cast.state.Ability, due, cast.spec.CooldownTicks)
			return events, true
		}
	}
	return events, false
}

func (a *CastChannelArbiter) startCooldownLocked(caster int, ability string, completionTick, cooldown int64) {
	abilities := a.readyAt[caster]
	if abilities == nil {
		abilities = make(map[string]int64)
		a.readyAt[caster] = abilities
	}
	abilities[ability] = addTick(completionTick, cooldown)
}

func (a *CastChannelArbiter) sortedActiveLocked() []*activeCast {
	casts := make([]*activeCast, 0, len(a.active))
	for _, cast := range a.active {
		casts = append(casts, cast)
	}
	sort.Slice(casts, func(i, j int) bool {
		if casts[i].state.Caster != casts[j].state.Caster {
			return casts[i].state.Caster < casts[j].state.Caster
		}
		return casts[i].state.CastID < casts[j].state.CastID
	})
	return casts
}

func (a *CastChannelArbiter) uniqueCastIDLocked() string {
	for {
		id := fmt.Sprintf("cast-%d", a.nextID)
		a.nextID++
		if _, exists := a.activeByIDLocked(id); !exists {
			return id
		}
	}
}

func (a *CastChannelArbiter) activeByIDLocked(id string) (*activeCast, bool) {
	for _, cast := range a.active {
		if cast.state.CastID == id {
			return cast, true
		}
	}
	return nil, false
}

func eventPriority(kind string) int {
	switch kind {
	case eventInterrupted, eventResisted:
		return 0
	case eventChannel:
		return 1
	case eventCompleted:
		return 2
	default:
		return 3
	}
}

type restoredState struct {
	now      int64
	nextID   int
	active   map[int]*activeCast
	readyAt  map[int]map[string]int64
	resource map[int]int64
	alive    map[int]bool
	stats    CastStats
}

func (a *CastChannelArbiter) validatedSnapshotLocked(s CastSnapshot) (restoredState, error) {
	if s.Now < 0 || s.NextID < 0 {
		return restoredState{}, ErrBadSnapshot
	}
	if s.Stats.Started < 0 || s.Stats.Completed < 0 || s.Stats.Interrupted < 0 ||
		s.Stats.Cancelled < 0 || s.Stats.ChannelTicks < 0 {
		return restoredState{}, ErrBadSnapshot
	}

	resource := make(map[int]int64, len(s.Resource))
	for caster, amount := range s.Resource {
		if amount < 0 {
			return restoredState{}, ErrBadSnapshot
		}
		resource[caster] = amount
	}

	alive := make(map[int]bool, len(s.Alive))
	for target, value := range s.Alive {
		alive[target] = value
	}

	readyAt := make(map[int]map[string]int64, len(s.ReadyAt))
	for caster, abilities := range s.ReadyAt {
		copied := make(map[string]int64, len(abilities))
		for ability, tick := range abilities {
			if _, exists := a.abilities[ability]; !exists {
				return restoredState{}, ErrBadSnapshot
			}
			copied[ability] = tick
		}
		readyAt[caster] = copied
	}

	active := make(map[int]*activeCast, len(s.States))
	seenIDs := make(map[string]struct{}, len(s.States))
	for _, state := range s.States {
		if _, exists := active[state.Caster]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		if state.CastID == "" || state.StartTick < 0 || state.StartTick > s.Now {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := seenIDs[state.CastID]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		if state.SnapshotPower < 0 {
			return restoredState{}, ErrBadSnapshot
		}
		spec, exists := a.abilities[state.Ability]
		if !exists {
			return restoredState{}, ErrBadSnapshot
		}
		if state.WindupDone < 0 || state.WindupDone > spec.WindupTicks ||
			state.ChannelDone < 0 || state.ChannelDone > spec.ChannelTicks {
			return restoredState{}, ErrBadSnapshot
		}

		switch state.Phase {
		case phaseWinding:
			if state.ChannelDone != 0 {
				return restoredState{}, ErrBadSnapshot
			}
		case phaseChanneling:
			if spec.ChannelTicks == 0 ||
				state.WindupDone != spec.WindupTicks ||
				state.ChannelDone >= spec.ChannelTicks {
				return restoredState{}, ErrBadSnapshot
			}
		default:
			return restoredState{}, ErrBadSnapshot
		}
		if spec.Interruptible && !targetIsAlive(state.Target, alive) {
			return restoredState{}, ErrBadSnapshot
		}

		seenIDs[state.CastID] = struct{}{}
		active[state.Caster] = &activeCast{state: state, spec: spec}
	}

	return restoredState{
		now:      s.Now,
		nextID:   s.NextID,
		active:   active,
		readyAt:  readyAt,
		resource: resource,
		alive:    alive,
		stats:    s.Stats,
	}, nil
}

func targetIsAlive(target int, alive map[int]bool) bool {
	v, known := alive[target]
	return !known || v
}

func elapsedWindup(start, target, windup int64) int64 {
	if target <= start {
		return 0
	}
	elapsed := target - start
	if elapsed > windup {
		return windup
	}
	return elapsed
}

func addTick(a, b int64) int64 {
	const maxInt64 = int64(^uint64(0) >> 1)
	if b > maxInt64-a {
		return maxInt64
	}
	return a + b
}

func multiplyTick(a, b int64) int64 {
	const maxInt64 = int64(^uint64(0) >> 1)
	if a == 0 || b == 0 {
		return 0
	}
	if a > maxInt64/b {
		return maxInt64
	}
	return a * b
}

func addAmount(a, b int64) int64 {
	const maxInt64 = int64(^uint64(0) >> 1)
	if b > maxInt64-a {
		return maxInt64
	}
	return a + b
}
