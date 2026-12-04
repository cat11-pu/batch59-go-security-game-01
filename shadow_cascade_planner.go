package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the shadow cascade planner.
var (
	ErrInvalidBudget   = errors.New("invalid cascade budget")
	ErrInvalidLight    = errors.New("invalid light configuration")
	ErrInvalidCamera   = errors.New("invalid camera parameters")
	ErrFrameOrder      = errors.New("frame number must strictly increase")
	ErrFrameOpen       = errors.New("a frame is already open")
	ErrNoFrame         = errors.New("no frame is open")
	ErrSnapshotVersion = errors.New("unsupported planner state version")
)

// CameraParams describes the view used to derive shadow cascades.
type CameraParams struct {
	Near          float64
	Far           float64
	Position      [3]float64
	Forward       [3]float64
	Up            [3]float64
	Right         [3]float64
	FovY          float64
	Aspect        float64
	ShadowMapSize int
}

// Cascade is one shadow cascade in the published plan.
type Cascade struct {
	Index     int
	Near      float64
	Far       float64
	Origin    [3]float64
	TexelSize float64
}

// CascadePlan is the immutable result of one frame.
type CascadePlan struct {
	Frame    uint64
	Cascades []Cascade
}

// PlannerState is the serializable state of a planner.
type PlannerState struct {
	Version     int
	LightID     string
	Direction   [3]float64
	Budget      int
	MaxCascades int
	LastFrame   uint64
	Plan        CascadePlan
}

// PlannerStats is a read-only summary of planner activity.
type PlannerStats struct {
	Rebuilds uint64
	Merges   uint64
	Rejected uint64
	Cascades int
}

// ShadowCascadePlanner owns light configuration, cascade planning and snapshots.
type ShadowCascadePlanner struct {
	mu          sync.Mutex
	maxCascades int
	budget      int
	lightID     string
	direction   [3]float64
	lastFrame   uint64
	frameOpen   bool
	plan        CascadePlan
	stats       PlannerStats
}

// NewShadowCascadePlanner builds an empty planner with the given cascade limit.
func NewShadowCascadePlanner(maxCascades int) (*ShadowCascadePlanner, error) {
	return &ShadowCascadePlanner{maxCascades: maxCascades, budget: maxCascades}, nil
}

// ConfigureLight sets the directional light used by the next frame.
func (p *ShadowCascadePlanner) ConfigureLight(lightID string, direction [3]float64) error {
	return errNotImplemented
}

// BeginFrame validates the camera and opens one planning frame.
func (p *ShadowCascadePlanner) BeginFrame(frame uint64, camera CameraParams) error {
	return errNotImplemented
}

// Plan builds and publishes the cascade plan for the open frame.
func (p *ShadowCascadePlanner) Plan() (CascadePlan, error) {
	return CascadePlan{}, errNotImplemented
}

// CascadeAt returns one cascade from the published plan.
func (p *ShadowCascadePlanner) CascadeAt(index int) (Cascade, bool) {
	return Cascade{}, false
}

// SetCascadeBudget changes the number of cascades used by the next frame.
func (p *ShadowCascadePlanner) SetCascadeBudget(n int) error {
	return errNotImplemented
}

// CascadeCount reports the number of cascades in the published plan.
func (p *ShadowCascadePlanner) CascadeCount() int {
	return 0
}

// Snapshot captures the light, budget, last frame and published plan.
func (p *ShadowCascadePlanner) Snapshot() (PlannerState, error) {
	return PlannerState{}, errNotImplemented
}

// Restore replaces the planner state from a snapshot.
func (p *ShadowCascadePlanner) Restore(state PlannerState) error {
	return errNotImplemented
}

// Stats reports planner activity counters.
func (p *ShadowCascadePlanner) Stats() PlannerStats {
	return PlannerStats{}
}

// Reset clears the published plan and restores the construction budget.
func (p *ShadowCascadePlanner) Reset() {
}
