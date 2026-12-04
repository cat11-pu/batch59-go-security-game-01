package task

import "errors"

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
	StepLocked     = "locked"
	StepAvailable  = "available"
	StepInProgress = "in_progress"
	StepCompleted  = "completed"
	StepSkipped    = "skipped"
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

type TutorialFlowGate struct {
	steps    map[string]*stepState
	order    []string
	active   string
	requests map[string]string
	stats    Stats
}

func NewTutorialFlowGate(steps []StepSpec) (*TutorialFlowGate, error) {
	return nil, ErrNotImplemented
}

func (g *TutorialFlowGate) Step(id string) (StepView, error) {
	return StepView{}, ErrNotImplemented
}

func (g *TutorialFlowGate) Start(stepID, requestID string) (StartResult, error) {
	return StartResult{}, ErrNotImplemented
}

func (g *TutorialFlowGate) Complete(stepID, requestID string) (CompleteResult, error) {
	return CompleteResult{}, ErrNotImplemented
}

func (g *TutorialFlowGate) Skip(stepID, requestID string) (SkipResult, error) {
	return SkipResult{}, ErrNotImplemented
}

func (g *TutorialFlowGate) Abandon(stepID, requestID string) error {
	return ErrNotImplemented
}

func (g *TutorialFlowGate) Available() []string {
	return nil
}

func (g *TutorialFlowGate) Progress() Progress {
	return Progress{}
}

func (g *TutorialFlowGate) Reset(requestID string) error {
	return ErrNotImplemented
}

func (g *TutorialFlowGate) Snapshot() Snapshot {
	return Snapshot{}
}

func (g *TutorialFlowGate) Restore(s Snapshot) error {
	return ErrNotImplemented
}

func (g *TutorialFlowGate) Stats() Stats {
	return Stats{}
}
