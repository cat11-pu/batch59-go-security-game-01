package task

import (
	"errors"
	"sort"
)

var (
	ErrNotImplemented  = errors.New("not implemented")
	ErrDecalExists     = errors.New("decal exists")
	ErrDecalNotFound   = errors.New("decal not found")
	ErrDecalRetired    = errors.New("decal retired")
	ErrInvalidDecal    = errors.New("invalid decal")
	ErrTickOrder       = errors.New("tick order")
	ErrBudgetInvalid   = errors.New("budget invalid")
	ErrRequestConflict = errors.New("request conflict")
	ErrSnapshotVersion = errors.New("snapshot version mismatch")
)

const decalSnapshotVersion = 1

type DecalState string

const (
	DecalPending DecalState = "pending"
	DecalActive  DecalState = "active"
	DecalFading  DecalState = "fading"
	DecalRetired DecalState = "retired"
)

type DecalRequest struct {
	ID         string
	ReceiverID string
	Layer      int
	Priority   int
	BornTick   int64
	LifeTicks  int64
	FadeTicks  int64
}

type DecalView struct {
	ID           string
	ReceiverID   string
	Layer        int
	Priority     int
	State        DecalState
	BornTick     int64
	LifeTicks    int64
	FadeTicks    int64
	FadeStart    int64
	RetireTick   int64
	RemoveTicket string
}

type DecalRef struct {
	ID       string
	Layer    int
	Priority int
	Fading   bool
}

type FramePlan struct {
	Tick    int64
	Decals  []DecalRef
	Skipped int
	Budget  int
}

type Snapshot struct {
	Version        int
	LastTick       int64
	PerReceiverCap int
	FrameBudget    int
	Decals         []DecalView
}

type Stats struct {
	Tracked  int
	Active   int
	Fading   int
	Retired  int
	Frames   int
	Rejected int
}

type decalState struct {
	view    DecalView
	removed map[string]bool
}

type DecalProjectionBudget struct {
	perReceiverCap int
	frameBudget    int
	lastTick       int64
	hasFrame       bool
	decals         map[string]*decalState
	order          []string
	plan           map[string][]DecalRef
	stats          Stats
}

func NewDecalProjectionBudget(perReceiverCap, frameBudget int) *DecalProjectionBudget {
	return &DecalProjectionBudget{
		perReceiverCap: perReceiverCap,
		frameBudget:    frameBudget,
		decals:         make(map[string]*decalState),
		plan:           make(map[string][]DecalRef),
	}
}

func (d *DecalProjectionBudget) Submit(req DecalRequest) (string, error) {
	if req.ReceiverID == "" ||
		req.Layer < 0 || req.Layer > 3 ||
		req.Priority < 0 ||
		req.LifeTicks <= 0 ||
		req.FadeTicks < 0 {
		d.stats.Rejected++
		return "", ErrInvalidDecal
	}
	if _, exists := d.decals[req.ID]; exists {
		d.stats.Rejected++
		return "", ErrDecalExists
	}

	view := DecalView{
		ID:         req.ID,
		ReceiverID: req.ReceiverID,
		Layer:      req.Layer,
		Priority:   req.Priority,
		State:      DecalPending,
		BornTick:   req.BornTick,
		LifeTicks:  req.LifeTicks,
		FadeTicks:  req.FadeTicks,
	}
	d.decals[req.ID] = &decalState{
		view:    view,
		removed: make(map[string]bool),
	}
	d.order = append(d.order, req.ID)
	return req.ID, nil
}

func (d *DecalProjectionBudget) Remove(id, requestID string) error {
	if requestID == "" {
		return ErrRequestConflict
	}
	decal, ok := d.decals[id]
	if !ok {
		return ErrDecalNotFound
	}
	if decal.removed == nil {
		decal.removed = make(map[string]bool)
	}

	if decal.removed[requestID] {
		return nil
	}
	if decal.view.State == DecalRetired {
		return ErrDecalRetired
	}

	decal.removed[requestID] = true
	decal.view.State = DecalRetired
	decal.view.RemoveTicket = requestID
	return nil
}

func (d *DecalProjectionBudget) BeginFrame(tick int64) (FramePlan, error) {
	if d.hasFrame && tick <= d.lastTick {
		return FramePlan{}, ErrTickOrder
	}

	d.hasFrame = true
	d.lastTick = tick
	d.stats.Frames++

	d.advanceLifecycle(tick)
	return d.buildPlan(tick), nil
}

func (d *DecalProjectionBudget) advanceLifecycle(tick int64) {
	for _, id := range d.order {
		decal := d.decals[id]
		view := &decal.view
		if view.State == DecalRetired {
			continue
		}

		fadeStart := view.BornTick + view.LifeTicks
		retireAt := fadeStart + view.FadeTicks

		switch {
		case tick < view.BornTick:
			view.State = DecalPending
		case tick >= retireAt:
			view.State = DecalRetired
			view.FadeStart = fadeStart
			view.RetireTick = retireAt
		case tick >= fadeStart:
			if view.State != DecalFading {
				view.State = DecalFading
				view.FadeStart = fadeStart
			}
		default:
			view.State = DecalActive
		}
	}
}

func (d *DecalProjectionBudget) buildPlan(tick int64) FramePlan {
	byReceiver := make(map[string][]DecalRef)
	seenReceiver := make(map[string]struct{})
	receivers := make([]string, 0)

	for _, id := range d.order {
		decal := d.decals[id]
		view := &decal.view
		if view.State != DecalActive && view.State != DecalFading {
			continue
		}
		if _, seen := seenReceiver[view.ReceiverID]; !seen {
			seenReceiver[view.ReceiverID] = struct{}{}
			receivers = append(receivers, view.ReceiverID)
		}
		byReceiver[view.ReceiverID] = append(byReceiver[view.ReceiverID], DecalRef{
			ID:       view.ID,
			Layer:    view.Layer,
			Priority: view.Priority,
			Fading:   view.State == DecalFading,
		})
	}
	sort.Strings(receivers)

	d.plan = make(map[string][]DecalRef)
	planDecals := make([]DecalRef, 0)
	skipped := 0

	budgetLeft := d.frameBudget
	if budgetLeft < 0 {
		budgetLeft = 0
	}
	capPerReceiver := d.perReceiverCap
	if capPerReceiver < 0 {
		capPerReceiver = 0
	}

	for _, receiverID := range receivers {
		candidates := byReceiver[receiverID]
		sort.Slice(candidates, func(i, j int) bool {
			left := candidates[i]
			right := candidates[j]
			if left.Layer != right.Layer {
				return left.Layer < right.Layer
			}
			if left.Priority != right.Priority {
				return left.Priority > right.Priority
			}
			return left.ID < right.ID
		})

		chosen := candidates
		if len(chosen) > capPerReceiver {
			chosen = chosen[:capPerReceiver]
		}
		take := len(chosen)
		if take > budgetLeft {
			take = budgetLeft
		}

		selected := make([]DecalRef, take)
		copy(selected, chosen[:take])
		d.plan[receiverID] = selected
		planDecals = append(planDecals, selected...)
		skipped += len(candidates) - take
		budgetLeft -= take
	}

	return FramePlan{
		Tick:    tick,
		Decals:  planDecals,
		Skipped: skipped,
		Budget:  d.frameBudget,
	}
}

func (d *DecalProjectionBudget) PlanFor(receiverID string) []DecalRef {
	return d.plan[receiverID]
}

func (d *DecalProjectionBudget) State(id string) (DecalState, error) {
	decal, ok := d.decals[id]
	if !ok {
		return "", ErrDecalNotFound
	}
	return decal.view.State, nil
}

func (d *DecalProjectionBudget) SetBudget(perReceiverCap, frameBudget int) error {
	if perReceiverCap < 0 || frameBudget < 0 {
		return ErrBudgetInvalid
	}
	d.perReceiverCap = perReceiverCap
	d.frameBudget = frameBudget
	return nil
}

func (d *DecalProjectionBudget) Tracked() int {
	return len(d.decals)
}

func (d *DecalProjectionBudget) Snapshot() Snapshot {
	decals := make([]DecalView, 0, len(d.order))
	for _, id := range d.order {
		decals = append(decals, d.decals[id].view)
	}
	return Snapshot{
		Version:        decalSnapshotVersion,
		LastTick:       d.lastTick,
		PerReceiverCap: d.perReceiverCap,
		FrameBudget:    d.frameBudget,
		Decals:         decals,
	}
}

func (d *DecalProjectionBudget) Restore(s Snapshot) error {
	if s.Version != decalSnapshotVersion {
		return ErrSnapshotVersion
	}

	d.perReceiverCap = s.PerReceiverCap
	d.frameBudget = s.FrameBudget
	d.lastTick = s.LastTick
	d.hasFrame = true

	decals := make(map[string]*decalState, len(s.Decals))
	order := make([]string, 0, len(s.Decals))
	for _, view := range s.Decals {
		if _, exists := decals[view.ID]; !exists {
			order = append(order, view.ID)
		}
		record := &decalState{
			view:    view,
			removed: make(map[string]bool),
		}
		if view.RemoveTicket != "" {
			record.removed[view.RemoveTicket] = true
		}
		decals[view.ID] = record
	}

	d.decals = decals
	d.order = order
	d.plan = make(map[string][]DecalRef)
	return nil
}

func (d *DecalProjectionBudget) Stats() Stats {
	result := Stats{
		Tracked:  len(d.decals),
		Frames:   d.stats.Frames,
		Rejected: d.stats.Rejected,
	}
	for _, decal := range d.decals {
		switch decal.view.State {
		case DecalActive:
			result.Active++
		case DecalFading:
			result.Fading++
		case DecalRetired:
			result.Retired++
		}
	}
	return result
}
