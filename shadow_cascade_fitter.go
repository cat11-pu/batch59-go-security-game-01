package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalid = errors.New("invalid argument")
	ErrFrame   = errors.New("frame order violation")
	ErrLimit   = errors.New("budget exceeded")
	ErrNoPlan  = errors.New("no plan available")
)

// Config bounds the shadow cascade fitter.
type Config struct {
	Resolution  int
	MaxCascades int
	TexelBudget int64
	Stabilize   bool
}

// Vector3 is a three-component vector.
type Vector3 struct {
	X float64
	Y float64
	Z float64
}

// CameraView is the camera state used for one fit.
type CameraView struct {
	Position Vector3
	Forward  Vector3
	Up       Vector3
	Right    Vector3
	Near     float64
	Far      float64
}

// Bounds is an axis-aligned box in light space.
type Bounds struct {
	Min Vector3
	Max Vector3
}

// CascadeBounds is one fitted cascade.
type CascadeBounds struct {
	Index     int
	Near      float64
	Far       float64
	Bounds    Bounds
	TexelSize float64
}

// Plan is the locked cascade plan for a frame.
type Plan struct {
	Frame    uint64
	Cascades []CascadeBounds
}

// Stats is a snapshot of fitter counters.
type Stats struct {
	Frames   int
	Fits     int
	Cascades int
}

// State is the complete restorable state of the fitter.
type State struct {
	Config       Config
	Splits       []float64
	Frame        uint64
	Current      Plan
	PlanLocked   bool
	FrameCount   int
	FitCount     int
	CascadeTotal int
}

// ShadowCascadeFitter fits directional shadow cascades deterministically.
type ShadowCascadeFitter struct {
	cfg Config
}

// NewShadowCascadeFitter creates an unconfigured fitter.
func NewShadowCascadeFitter(cfg Config) *ShadowCascadeFitter {
	return &ShadowCascadeFitter{cfg: cfg}
}

// Configure validates and installs the cascade split ratios.
func (f *ShadowCascadeFitter) Configure(splits []float64) error {
	return errNotImplemented
}

// CascadeCount returns the number of configured cascades.
func (f *ShadowCascadeFitter) CascadeCount() int {
	return 0
}

// BeginFrame opens a strictly newer frame.
func (f *ShadowCascadeFitter) BeginFrame(frame uint64) error {
	return errNotImplemented
}

// Fit locks and returns the cascade plan for the current frame.
func (f *ShadowCascadeFitter) Fit(view CameraView, lightDir Vector3) (Plan, error) {
	return Plan{}, errNotImplemented
}

// Select returns the cascade index for a positive depth.
func (f *ShadowCascadeFitter) Select(depth float64) (int, error) {
	return 0, errNotImplemented
}

// CascadeBounds returns one cascade from the locked plan.
func (f *ShadowCascadeFitter) CascadeBounds(index int) (Bounds, error) {
	return Bounds{}, errNotImplemented
}

// SetStabilization toggles texel-grid center snapping.
func (f *ShadowCascadeFitter) SetStabilization(enabled bool) error {
	return errNotImplemented
}

// SetTexelBudget changes the future configuration budget.
func (f *ShadowCascadeFitter) SetTexelBudget(budget int64) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (f *ShadowCascadeFitter) Stats() Stats {
	return Stats{}
}

// Snapshot captures the complete state.
func (f *ShadowCascadeFitter) Snapshot() (State, error) {
	return State{}, errNotImplemented
}

// Restore replaces the complete state.
func (f *ShadowCascadeFitter) Restore(state State) error {
	return errNotImplemented
}

// Reset clears the frame and plan while keeping the configuration.
func (f *ShadowCascadeFitter) Reset() {
}
