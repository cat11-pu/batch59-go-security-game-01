package task

import (
	"errors"
	"fmt"
	"sort"
)

var (
	ErrNotImplemented    = errors.New("not implemented")
	ErrInvalidDefinition = errors.New("invalid definition")
	ErrStepNotFound      = errors.New("step not found")
	ErrStepLocked        = errors.New("step locked")
	ErrStepActive        = errors.New("step active")
	ErrStepNotActive     = errors.New("step not active")
	ErrStepNotSkippable  = errors.New("step not skippable")
	ErrRequestConflict   = errors.New("request conflict")
	ErrSnapshotVersion   = errors.New("snapshot version")
)

const (
	StepLocked      = "locked"
	StepAvailable   = "available"
	StepInProgress  = "in_progress"
	StepCompleted   = "completed"
	StepSkipped     = "skipped"
	snapshotVersion = 1
)

type StepSpec struct {
	ID            string
	Prerequisites []string
	Optional      bool
	Skippable     bool
}

type StepView struct {
	ID            string
	State         string
	Prerequisites []string
	Optional      bool
	Skippable     bool
}

type StartResult struct {
	StepID    string
	RequestID string
	Replayed  bool
}

type CompleteResult struct {
	StepID   string
	Replayed bool
	Unlocked []string
}

type SkipResult struct {
	StepID    string
	RequestID string
	Replayed  bool
}

type Progress struct {
	Total      int
	Completed  int
	Skipped    int
	Available  int
	InProgress int
	Active     string
}

type Snapshot struct {
	Version  int
	States   []StepView
	Active   string
	Requests []string
	Stats    Stats
}

type Stats struct {
	Starts    int
	Completes int
	Skips     int
	Abandons  int
	Resets    int
}

type stepState struct {
	spec  StepSpec
	state string
}

type opKind string

const (
	opStart    opKind = "start"
	opComplete opKind = "complete"
	opSkip     opKind = "skip"
	opAbandon  opKind = "abandon"
	opReset    opKind = "reset"
	opRestored opKind = "restored"
)

type requestRecord struct {
	op       opKind
	stepID   string
	start    StartResult
	complete CompleteResult
	skip     SkipResult
}

type TutorialFlowGate struct {
	order        []string
	steps        map[string]*stepState
	active       string
	requests     map[string]*requestRecord
	requestOrder []string
	stats        Stats
}

var errEmptyRequest = errors.New("tutorial flow gate: empty request id")

// NewTutorialFlowGate freezes the step definition graph. Invalid definitions
// (empty or duplicate ids, missing prerequisites, self references or cycles)
// are rejected before any gate is returned.
func NewTutorialFlowGate(steps []StepSpec) (*TutorialFlowGate, error) {
	idSet := make(map[string]struct{}, len(steps))
	for _, spec := range steps {
		if spec.ID == "" {
			return nil, fmt.Errorf("%w: step id must not be empty", ErrInvalidDefinition)
		}
		if _, exists := idSet[spec.ID]; exists {
			return nil, fmt.Errorf("%w: duplicate step id %q", ErrInvalidDefinition, spec.ID)
		}
		idSet[spec.ID] = struct{}{}
	}

	for _, spec := range steps {
		for _, prerequisite := range spec.Prerequisites {
			if prerequisite == spec.ID {
				return nil, fmt.Errorf("%w: step %q references itself", ErrInvalidDefinition, spec.ID)
			}
			if _, exists := idSet[prerequisite]; !exists {
				return nil, fmt.Errorf("%w: step %q references unknown prerequisite %q", ErrInvalidDefinition, spec.ID, prerequisite)
			}
		}
	}

	indegree := make(map[string]int, len(steps))
	dependents := make(map[string][]string, len(steps))
	for _, spec := range steps {
		uniquePrereqs := uniqueStrings(spec.Prerequisites)
		indegree[spec.ID] = len(uniquePrereqs)
		for _, prerequisite := range uniquePrereqs {
			dependents[prerequisite] = append(dependents[prerequisite], spec.ID)
		}
	}

	queue := make([]string, 0, len(steps))
	for _, spec := range steps {
		if indegree[spec.ID] == 0 {
			queue = append(queue, spec.ID)
		}
	}
	processed := 0
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		processed++
		for _, dependent := range dependents[current] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				queue = append(queue, dependent)
			}
		}
	}
	if processed != len(steps) {
		return nil, fmt.Errorf("%w: prerequisite graph contains a cycle", ErrInvalidDefinition)
	}

	gate := &TutorialFlowGate{
		order:    make([]string, 0, len(steps)),
		steps:    make(map[string]*stepState, len(steps)),
		requests: make(map[string]*requestRecord),
	}
	for _, spec := range steps {
		frozen := StepSpec{
			ID:            spec.ID,
			Prerequisites: append([]string(nil), spec.Prerequisites...),
			Optional:      spec.Optional,
			Skippable:     spec.Skippable,
		}
		initialState := StepLocked
		if len(frozen.Prerequisites) == 0 {
			initialState = StepAvailable
		}
		gate.steps[frozen.ID] = &stepState{spec: frozen, state: initialState}
		gate.order = append(gate.order, frozen.ID)
	}
	return gate, nil
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	return unique
}

// Step returns a snapshot of one step's frozen definition and current state.
// The returned prerequisite slice is a copy and can be mutated by the caller.
func (g *TutorialFlowGate) Step(id string) (StepView, error) {
	step, ok := g.steps[id]
	if !ok {
		return StepView{}, fmt.Errorf("%w: %q", ErrStepNotFound, id)
	}
	return StepView{
		ID:            step.spec.ID,
		State:         step.state,
		Prerequisites: append([]string(nil), step.spec.Prerequisites...),
		Optional:      step.spec.Optional,
		Skippable:     step.spec.Skippable,
	}, nil
}

// Start moves an available step into progress. A repeated request id returns
// the original replay outcome without touching state or counters.
func (g *TutorialFlowGate) Start(stepID, requestID string) (StartResult, error) {
	if requestID == "" {
		return StartResult{}, errEmptyRequest
	}
	if record, ok := g.requests[requestID]; ok {
		if record.op == opRestored {
			return StartResult{StepID: stepID, RequestID: requestID, Replayed: true}, nil
		}
		if record.op == opStart && record.stepID == stepID {
			return record.start, nil
		}
		return StartResult{}, fmt.Errorf("%w: request id %q was reused for a different operation", ErrRequestConflict, requestID)
	}

	step, ok := g.steps[stepID]
	if !ok {
		return StartResult{}, fmt.Errorf("%w: %q", ErrStepNotFound, stepID)
	}
	if step.state == StepLocked {
		return StartResult{}, fmt.Errorf("%w: step %q has unmet prerequisites", ErrStepLocked, stepID)
	}
	if step.state == StepInProgress || g.active != "" {
		return StartResult{}, fmt.Errorf("%w: only one step may be in progress", ErrStepActive)
	}
	if step.state != StepAvailable {
		return StartResult{}, fmt.Errorf("%w: step %q already finished as %s", ErrStepLocked, stepID, step.state)
	}

	step.state = StepInProgress
	g.active = stepID
	g.stats.Starts++

	replay := StartResult{StepID: stepID, RequestID: requestID, Replayed: true}
	g.rememberRequest(requestID, &requestRecord{op: opStart, stepID: stepID, start: replay})
	return StartResult{StepID: stepID, RequestID: requestID, Replayed: false}, nil
}

// Complete finishes the active step and promotes every locked step whose
// prerequisites are all completed or skipped.
func (g *TutorialFlowGate) Complete(stepID, requestID string) (CompleteResult, error) {
	if requestID == "" {
		return CompleteResult{}, errEmptyRequest
	}
	if record, ok := g.requests[requestID]; ok {
		if record.op == opRestored {
			return CompleteResult{StepID: stepID, Replayed: true}, nil
		}
		if record.op == opComplete && record.stepID == stepID {
			return record.complete, nil
		}
		return CompleteResult{}, fmt.Errorf("%w: request id %q was reused for a different operation", ErrRequestConflict, requestID)
	}

	step, ok := g.steps[stepID]
	if !ok {
		return CompleteResult{}, fmt.Errorf("%w: %q", ErrStepNotFound, stepID)
	}
	if step.state != StepInProgress || g.active != stepID {
		return CompleteResult{}, fmt.Errorf("%w: step %q", ErrStepNotActive, stepID)
	}

	step.state = StepCompleted
	g.active = ""
	g.stats.Completes++
	unlocked := g.refreshAvailability()

	replay := CompleteResult{StepID: stepID, Replayed: true, Unlocked: unlocked}
	g.rememberRequest(requestID, &requestRecord{op: opComplete, stepID: stepID, complete: replay})
	return CompleteResult{StepID: stepID, Replayed: false, Unlocked: unlocked}, nil
}

// Skip marks an available optional-and-skippable step as skipped. A skipped
// step satisfies its dependents' prerequisites but can never start or complete.
func (g *TutorialFlowGate) Skip(stepID, requestID string) (SkipResult, error) {
	if requestID == "" {
		return SkipResult{}, errEmptyRequest
	}
	if record, ok := g.requests[requestID]; ok {
		if record.op == opRestored {
			return SkipResult{StepID: stepID, RequestID: requestID, Replayed: true}, nil
		}
		if record.op == opSkip && record.stepID == stepID {
			return record.skip, nil
		}
		return SkipResult{}, fmt.Errorf("%w: request id %q was reused for a different operation", ErrRequestConflict, requestID)
	}

	step, ok := g.steps[stepID]
	if !ok {
		return SkipResult{}, fmt.Errorf("%w: %q", ErrStepNotFound, stepID)
	}
	if !step.spec.Optional || !step.spec.Skippable {
		return SkipResult{}, fmt.Errorf("%w: step %q is not optional and skippable", ErrStepNotSkippable, stepID)
	}
	if step.state == StepLocked {
		return SkipResult{}, fmt.Errorf("%w: step %q has unmet prerequisites", ErrStepLocked, stepID)
	}
	if step.state == StepInProgress {
		return SkipResult{}, fmt.Errorf("%w: step %q is in progress", ErrStepActive, stepID)
	}
	if step.state != StepAvailable {
		return SkipResult{}, fmt.Errorf("%w: step %q already finished as %s", ErrStepLocked, stepID, step.state)
	}

	step.state = StepSkipped
	g.stats.Skips++
	g.refreshAvailability()

	replay := SkipResult{StepID: stepID, RequestID: requestID, Replayed: true}
	g.rememberRequest(requestID, &requestRecord{op: opSkip, stepID: stepID, skip: replay})
	return SkipResult{StepID: stepID, RequestID: requestID, Replayed: false}, nil
}

// Abandon returns the active step to the available set without keeping any
// partial progress. Repeating the same abandon request is a no-op.
func (g *TutorialFlowGate) Abandon(stepID, requestID string) error {
	if requestID == "" {
		return errEmptyRequest
	}
	if record, ok := g.requests[requestID]; ok {
		if record.op == opRestored || (record.op == opAbandon && record.stepID == stepID) {
			return nil
		}
		return fmt.Errorf("%w: request id %q was reused for a different operation", ErrRequestConflict, requestID)
	}

	step, ok := g.steps[stepID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrStepNotFound, stepID)
	}
	if step.state != StepInProgress {
		return fmt.Errorf("%w: step %q", ErrStepNotActive, stepID)
	}

	step.state = StepAvailable
	if g.active == stepID {
		g.active = ""
	}
	g.stats.Abandons++
	g.rememberRequest(requestID, &requestRecord{op: opAbandon, stepID: stepID})
	return nil
}

// Available returns all currently available step ids sorted ascending.
func (g *TutorialFlowGate) Available() []string {
	available := make([]string, 0)
	for _, id := range g.order {
		if g.steps[id].state == StepAvailable {
			available = append(available, id)
		}
	}
	sort.Strings(available)
	return available
}

// Progress reports the aggregated counters and the unique active step.
func (g *TutorialFlowGate) Progress() Progress {
	progress := Progress{Total: len(g.order), Active: g.active}
	for _, id := range g.order {
		switch g.steps[id].state {
		case StepCompleted:
			progress.Completed++
		case StepSkipped:
			progress.Skipped++
		case StepAvailable:
			progress.Available++
		case StepInProgress:
			progress.InProgress++
		}
	}
	return progress
}

// Reset restores the initial graph state and wipes every recorded request id.
// The reset request itself is remembered so duplicate reset submissions are
// idempotent no-ops. Cumulative statistics are audit counters and are kept.
func (g *TutorialFlowGate) Reset(requestID string) error {
	if requestID == "" {
		return errEmptyRequest
	}
	if record, ok := g.requests[requestID]; ok {
		if record.op == opRestored || record.op == opReset {
			return nil
		}
		return fmt.Errorf("%w: request id %q was reused for a different operation", ErrRequestConflict, requestID)
	}

	g.resetToInitial()
	g.stats.Resets++
	g.rememberRequest(requestID, &requestRecord{op: opReset})
	return nil
}

// Snapshot captures every step view, the active step, the request ledger order
// and the statistics counters.
func (g *TutorialFlowGate) Snapshot() Snapshot {
	snapshot := Snapshot{
		Version:  snapshotVersion,
		Active:   g.active,
		Requests: append([]string(nil), g.requestOrder...),
		Stats:    g.stats,
	}
	snapshot.States = make([]StepView, 0, len(g.order))
	for _, id := range g.order {
		step := g.steps[id]
		snapshot.States = append(snapshot.States, StepView{
			ID:            step.spec.ID,
			State:         step.state,
			Prerequisites: append([]string(nil), step.spec.Prerequisites...),
			Optional:      step.spec.Optional,
			Skippable:     step.spec.Skippable,
		})
	}
	return snapshot
}

// Restore replaces the runtime state with a previously taken snapshot. Only
// the current snapshot version is accepted; the gate's frozen definitions are
// never changed.
func (g *TutorialFlowGate) Restore(snapshot Snapshot) error {
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrSnapshotVersion, snapshot.Version)
	}

	restoredStates := make(map[string]string, len(snapshot.States))
	for _, view := range snapshot.States {
		if _, ok := g.steps[view.ID]; !ok {
			return fmt.Errorf("snapshot: unknown step id %q", view.ID)
		}
		if !isKnownState(view.State) {
			return fmt.Errorf("snapshot: unknown step state %q for step %q", view.State, view.ID)
		}
		restoredStates[view.ID] = view.State
	}
	if snapshot.Active != "" {
		if _, ok := g.steps[snapshot.Active]; !ok {
			return fmt.Errorf("snapshot: unknown active step id %q", snapshot.Active)
		}
	}

	for id, step := range g.steps {
		if state, ok := restoredStates[id]; ok {
			step.state = state
			continue
		}
		if len(step.spec.Prerequisites) == 0 {
			step.state = StepAvailable
		} else {
			step.state = StepLocked
		}
	}

	g.active = snapshot.Active
	g.stats = snapshot.Stats
	g.requests = make(map[string]*requestRecord, len(snapshot.Requests))
	g.requestOrder = make([]string, 0, len(snapshot.Requests))
	seenRequests := make(map[string]struct{}, len(snapshot.Requests))
	for _, requestID := range snapshot.Requests {
		if requestID == "" {
			continue
		}
		if _, duplicate := seenRequests[requestID]; duplicate {
			continue
		}
		seenRequests[requestID] = struct{}{}
		g.requestOrder = append(g.requestOrder, requestID)
		g.requests[requestID] = &requestRecord{op: opRestored}
	}
	return nil
}

// Stats returns a copy of the cumulative operation counters.
func (g *TutorialFlowGate) Stats() Stats {
	return g.stats
}

// refreshAvailability promotes locked steps whose prerequisites are all
// satisfied. It returns the newly unlocked ids in ascending order.
func (g *TutorialFlowGate) refreshAvailability() []string {
	unlocked := make([]string, 0)
	for _, id := range g.order {
		step := g.steps[id]
		if step.state != StepLocked {
			continue
		}
		if g.prerequisitesSatisfied(step.spec.Prerequisites) {
			step.state = StepAvailable
			unlocked = append(unlocked, id)
		}
	}
	sort.Strings(unlocked)
	return unlocked
}

func (g *TutorialFlowGate) prerequisitesSatisfied(prerequisites []string) bool {
	for _, prerequisite := range prerequisites {
		prerequisiteStep := g.steps[prerequisite]
		if prerequisiteStep.state != StepCompleted && prerequisiteStep.state != StepSkipped {
			return false
		}
	}
	return true
}

func (g *TutorialFlowGate) resetToInitial() {
	for _, id := range g.order {
		step := g.steps[id]
		if len(step.spec.Prerequisites) == 0 {
			step.state = StepAvailable
		} else {
			step.state = StepLocked
		}
	}
	g.active = ""
	g.requests = make(map[string]*requestRecord)
	g.requestOrder = nil
}

func (g *TutorialFlowGate) rememberRequest(requestID string, record *requestRecord) {
	if _, exists := g.requests[requestID]; !exists {
		g.requestOrder = append(g.requestOrder, requestID)
	}
	g.requests[requestID] = record
}

func isKnownState(state string) bool {
	switch state {
	case StepLocked, StepAvailable, StepInProgress, StepCompleted, StepSkipped:
		return true
	default:
		return false
	}
}
