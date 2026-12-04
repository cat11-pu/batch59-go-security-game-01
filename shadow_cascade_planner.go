package task

import (
	"errors"
	"math"
	"sync"
)

// PlannerStateVersion is the snapshot format understood by this planner.
const PlannerStateVersion = 1

const (
	minCascadeCount = 1
	maxCascadeCount = 8
	minShadowMapRes = 256
	maxShadowMapRes = 4096
	minFovYDegrees  = 1.0
	maxFovYDegrees  = 179.0
)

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
//
// Every exported method is safe for concurrent use. A plan is built as a
// complete local generation and published with a single assignment under the
// mutex, so readers never observe a partially rebuilt cascade table.
type ShadowCascadePlanner struct {
	mu          sync.Mutex
	maxCascades int
	budget      int
	lightID     string
	direction   [3]float64
	lastFrame   uint64
	frameOpen   bool
	openFrame   uint64
	openCamera  CameraParams
	plan        CascadePlan
	stats       PlannerStats
}

// NewShadowCascadePlanner builds an empty planner with the given cascade limit.
// The initial budget equals maxCascades; the limit must be in [1, 8].
func NewShadowCascadePlanner(maxCascades int) (*ShadowCascadePlanner, error) {
	if maxCascades < minCascadeCount || maxCascades > maxCascadeCount {
		return nil, ErrInvalidBudget
	}
	return &ShadowCascadePlanner{
		maxCascades: maxCascades,
		budget:      maxCascades,
	}, nil
}

// ConfigureLight sets the directional light used by the next frame.
// It is only accepted while no frame is open and the direction must be non-zero.
func (p *ShadowCascadePlanner) ConfigureLight(lightID string, direction [3]float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.frameOpen {
		return ErrFrameOpen
	}
	if vecIsZero(direction) {
		return ErrInvalidLight
	}
	p.lightID = lightID
	p.direction = direction
	return nil
}

// BeginFrame validates the camera and opens one planning frame. Frame numbers
// must start at 1 and increase strictly across the planner lifetime.
func (p *ShadowCascadePlanner) BeginFrame(frame uint64, camera CameraParams) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.frameOpen {
		p.stats.Rejected++
		return ErrFrameOpen
	}
	if frame <= p.lastFrame {
		p.stats.Rejected++
		return ErrFrameOrder
	}
	if !validCamera(camera) {
		p.stats.Rejected++
		return ErrInvalidCamera
	}
	p.frameOpen = true
	p.openFrame = frame
	p.openCamera = camera
	p.lastFrame = frame
	return nil
}

// Plan rebuilds the cascade geometry for the open frame and publishes the whole
// plan as one immutable generation. After a successful call the frame closes
// and the published plan stays available for lookup.
func (p *ShadowCascadePlanner) Plan() (CascadePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.frameOpen {
		return CascadePlan{}, ErrNoFrame
	}
	if vecIsZero(p.direction) {
		return CascadePlan{}, ErrInvalidLight
	}

	cascades := buildCascades(p.openCamera, p.direction, p.budget)
	plan := CascadePlan{Frame: p.openFrame, Cascades: cascades}

	// A smaller generation replaces a wider one through adjacent merges; count
	// each merge operation that reduces the cascade count by one.
	previousCount := len(p.plan.Cascades)
	if len(cascades) < previousCount {
		p.stats.Merges += uint64(previousCount - len(cascades))
	}

	// Single-step rebuild + publish: the fresh slice is fully formed before the
	// published generation is swapped in.
	p.plan = plan
	p.stats.Rebuilds++
	p.stats.Cascades = len(cascades)

	p.frameOpen = false
	p.openFrame = 0
	p.openCamera = CameraParams{}

	return clonePlan(plan), nil
}

// CascadeAt returns one cascade from the published plan.
func (p *ShadowCascadePlanner) CascadeAt(index int) (Cascade, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if index < 0 || index >= len(p.plan.Cascades) {
		return Cascade{}, false
	}
	return p.plan.Cascades[index], true
}

// SetCascadeBudget changes the number of cascades used by the next frame.
// The budget stays within [1, maxCascades] and cannot change while a frame is
// open; the currently published plan is left untouched.
func (p *ShadowCascadePlanner) SetCascadeBudget(n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.frameOpen {
		return ErrFrameOpen
	}
	if n < minCascadeCount || n > p.maxCascades {
		return ErrInvalidBudget
	}
	p.budget = n
	return nil
}

// CascadeCount reports the number of cascades in the published plan.
func (p *ShadowCascadePlanner) CascadeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.plan.Cascades)
}

// Snapshot captures the light, budget, construction limit, last frame and the
// most recently published plan.
func (p *ShadowCascadePlanner) Snapshot() (PlannerState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PlannerState{
		Version:     PlannerStateVersion,
		LightID:     p.lightID,
		Direction:   p.direction,
		Budget:      p.budget,
		MaxCascades: p.maxCascades,
		LastFrame:   p.lastFrame,
		Plan:        clonePlan(p.plan),
	}, nil
}

// Restore replaces the whole planner state from a snapshot. The snapshot
// version must match; a restored planner continues frame numbering after
// State.LastFrame and keeps the snapshot's published plan.
func (p *ShadowCascadePlanner) Restore(state PlannerState) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if state.Version != PlannerStateVersion {
		return ErrSnapshotVersion
	}
	if state.MaxCascades < minCascadeCount || state.MaxCascades > maxCascadeCount ||
		state.Budget < minCascadeCount || state.Budget > state.MaxCascades {
		return ErrSnapshotVersion
	}

	p.maxCascades = state.MaxCascades
	p.budget = state.Budget
	p.lightID = state.LightID
	p.direction = state.Direction
	p.lastFrame = state.LastFrame
	p.plan = clonePlan(state.Plan)
	p.stats.Cascades = len(p.plan.Cascades)

	p.frameOpen = false
	p.openFrame = 0
	p.openCamera = CameraParams{}
	return nil
}

// Stats reports activity counters and the cascade count of the latest plan.
func (p *ShadowCascadePlanner) Stats() PlannerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PlannerStats{
		Rebuilds: p.stats.Rebuilds,
		Merges:   p.stats.Merges,
		Rejected: p.stats.Rejected,
		Cascades: len(p.plan.Cascades),
	}
}

// Reset clears the published plan and any open frame and restores the budget to
// the construction maximum. The configured light and frame sequence are kept.
func (p *ShadowCascadePlanner) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.plan = CascadePlan{}
	p.stats.Cascades = 0
	p.frameOpen = false
	p.openFrame = 0
	p.openCamera = CameraParams{}
	p.budget = p.maxCascades
}

// validCamera applies the camera parameter bounds from the specification.
// The comparisons are written so NaN values are rejected as well.
func validCamera(c CameraParams) bool {
	if !(c.Near > 0) {
		return false
	}
	if !(c.Far > c.Near) {
		return false
	}
	if c.FovY < minFovYDegrees || c.FovY > maxFovYDegrees || math.IsNaN(c.FovY) {
		return false
	}
	if !(c.Aspect > 0) {
		return false
	}
	if c.ShadowMapSize < minShadowMapRes || c.ShadowMapSize > maxShadowMapRes {
		return false
	}
	return true
}

// splitDistances subdivides [near, far] into n equal-width linear intervals.
// The first boundary is exactly near and the last exactly far. Equal widths
// keep every cascade strictly positive for any valid span and make a budget
// reduction by a factor of two (e.g. 4 -> 2) exactly merge adjacent pairs.
func splitDistances(near, far float64, n int) []float64 {
	bounds := make([]float64, n+1)
	bounds[0] = near
	bounds[n] = far
	span := far - near
	for i := 1; i < n; i++ {
		bounds[i] = near + span*(float64(i)/float64(n))
	}
	return bounds
}

// nextPowerOfTwoAtLeast returns the smallest power of two that is >= v.
func nextPowerOfTwoAtLeast(v int) int {
	power := 1
	for power < v {
		power <<= 1
	}
	return power
}

// buildCascades is the pure geometry pipeline: frustum splitting, cross-section
// texel sizing and light-space grid snapping. It depends only on the camera,
// light direction and budget, so identical inputs on different frame numbers
// produce bit-identical cascade geometry.
func buildCascades(camera CameraParams, direction [3]float64, budget int) []Cascade {
	bounds := splitDistances(camera.Near, camera.Far, budget)
	texelResolution := nextPowerOfTwoAtLeast(camera.ShadowMapSize)
	tanHalfFovY := math.Tan(camera.FovY * math.Pi / 180.0 / 2.0)

	lightRight, lightUp, lightForward := lightSpaceBasis(direction)

	cameraForward := [3]float64{0, 0, -1}
	if !vecIsZero(camera.Forward) {
		cameraForward = vecNormalize(camera.Forward)
	}

	cascades := make([]Cascade, budget)
	for i := 0; i < budget; i++ {
		nearDistance := bounds[i]
		farDistance := bounds[i+1]

		// World size of the frustum cross-section at the cascade far plane.
		// The square shadow map must cover the larger cross-section dimension.
		sectionHeight := 2 * farDistance * tanHalfFovY
		sectionWidth := sectionHeight * camera.Aspect
		worldSize := math.Max(sectionHeight, sectionWidth)
		texelSize := worldSize / float64(texelResolution)

		// Reference point at the middle of the cascade slice, expressed in the
		// light-space basis, then snapped down onto the texel grid.
		midDistance := (nearDistance + farDistance) * 0.5
		sliceCenter := vecAdd(camera.Position, vecScale(cameraForward, midDistance))

		origin := [3]float64{
			snapToTexel(vecDot(sliceCenter, lightRight), texelSize),
			snapToTexel(vecDot(sliceCenter, lightUp), texelSize),
			snapToTexel(vecDot(sliceCenter, lightForward), texelSize),
		}

		cascades[i] = Cascade{
			Index:     i,
			Near:      nearDistance,
			Far:       farDistance,
			Origin:    origin,
			TexelSize: texelSize,
		}
	}
	return cascades
}

// lightSpaceBasis builds an orthonormal light-space frame. forward points along
// the light travel direction; the up axis is derived from a stable world
// reference and the right axis completes the frame.
func lightSpaceBasis(direction [3]float64) (right, up, forward [3]float64) {
	forward = vecNormalize(direction)
	reference := [3]float64{0, 1, 0}
	if math.Abs(vecDot(forward, reference)) > 0.999 {
		reference = [3]float64{1, 0, 0}
	}
	referenceDot := vecDot(reference, forward)
	up = vecNormalize([3]float64{
		reference[0] - forward[0]*referenceDot,
		reference[1] - forward[1]*referenceDot,
		reference[2] - forward[2]*referenceDot,
	})
	right = vecNormalize(vecCross(forward, up))
	return right, up, forward
}

// snapToTexel rounds a light-space coordinate down to the nearest texel grid
// point, so every origin component is an integer multiple of texelSize.
func snapToTexel(value, texelSize float64) float64 {
	if texelSize <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return value
	}
	gridIndex := math.Floor(value / texelSize)
	return gridIndex * texelSize
}

func clonePlan(plan CascadePlan) CascadePlan {
	cloned := CascadePlan{Frame: plan.Frame}
	if len(plan.Cascades) > 0 {
		cloned.Cascades = append(make([]Cascade, 0, len(plan.Cascades)), plan.Cascades...)
	}
	return cloned
}

func vecIsZero(v [3]float64) bool {
	return v[0] == 0 && v[1] == 0 && v[2] == 0
}

func vecNormalize(v [3]float64) [3]float64 {
	length := math.Hypot(v[0], math.Hypot(v[1], v[2]))
	if length == 0 || math.IsNaN(length) {
		return [3]float64{0, 0, 1}
	}
	return [3]float64{v[0] / length, v[1] / length, v[2] / length}
}

func vecDot(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func vecCross(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func vecAdd(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] + b[0], a[1] + b[1], a[2] + b[2]}
}

func vecScale(v [3]float64, scale float64) [3]float64 {
	return [3]float64{v[0] * scale, v[1] * scale, v[2] * scale}
}
