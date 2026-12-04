package task

import (
	"errors"
	"math"
)

var (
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
	cfg        Config
	splits     []float64
	configured bool

	hasFrame     bool
	lastFrame    uint64
	currentFrame uint64
	frameOpen    bool

	plan       Plan
	planLocked bool

	frameCount   int
	fittedPlans  int
	cascadeTotal int
}

// NewShadowCascadeFitter creates an unconfigured fitter.
func NewShadowCascadeFitter(cfg Config) *ShadowCascadeFitter {
	return &ShadowCascadeFitter{cfg: cfg}
}

// Configure validates and installs the cascade split ratios.
func (f *ShadowCascadeFitter) Configure(splits []float64) error {
	if err := validateConfiguration(f.cfg, splits, true); err != nil {
		return err
	}

	f.splits = append([]float64(nil), splits...)
	f.configured = true

	// A plan belongs to the configuration that produced it.  A successful
	// reconfiguration therefore invalidates the plan and closes the current
	// frame without allowing a second plan to be fitted in that frame.
	f.clearPlan()
	f.frameOpen = false
	f.currentFrame = 0
	return nil
}

// CascadeCount returns the number of configured cascades.
func (f *ShadowCascadeFitter) CascadeCount() int {
	if !f.configured {
		return 0
	}
	return len(f.splits)
}

// BeginFrame opens a strictly newer frame.
func (f *ShadowCascadeFitter) BeginFrame(frame uint64) error {
	if f.hasFrame && frame <= f.lastFrame {
		return ErrFrame
	}

	f.hasFrame = true
	f.lastFrame = frame
	f.currentFrame = frame
	f.frameOpen = true
	f.clearPlan()
	f.frameCount++
	return nil
}

// Fit locks and returns the cascade plan for the current frame.
func (f *ShadowCascadeFitter) Fit(view CameraView, lightDir Vector3) (Plan, error) {
	if !f.frameOpen {
		return Plan{}, ErrFrame
	}
	if !f.configured || len(f.splits) == 0 {
		return Plan{}, ErrInvalid
	}

	camera, err := makeCameraBasis(view)
	if err != nil {
		return Plan{}, err
	}
	light, err := makeLightBasis(lightDir, camera.up)
	if err != nil {
		return Plan{}, err
	}

	// The first successful fit is the frame's single source of truth.  A
	// repeated request, even with a different camera or light, is idempotent.
	if f.planLocked {
		return clonePlan(f.plan), nil
	}

	plan := Plan{
		Frame:    f.currentFrame,
		Cascades: make([]CascadeBounds, 0, len(f.splits)),
	}

	near := view.Near
	for i, split := range f.splits {
		// Reuse the previous far boundary as the next near boundary.  Only
		// the final split is rounded to the camera far plane, so every
		// cascade joins its neighbour exactly.
		far := view.Near + (view.Far-view.Near)*split
		if i == len(f.splits)-1 {
			far = view.Far
		}

		bounds, texelSize := fitCascade(camera, light, near, far, f.cfg.Resolution, f.cfg.Stabilize)
		if !validBounds(bounds) || math.IsNaN(texelSize) || math.IsInf(texelSize, 0) || texelSize < 0 {
			return Plan{}, ErrInvalid
		}
		plan.Cascades = append(plan.Cascades, CascadeBounds{
			Index:     i,
			Near:      near,
			Far:       far,
			Bounds:    bounds,
			TexelSize: texelSize,
		})
		near = far
	}

	f.plan = plan
	f.planLocked = true
	f.fittedPlans++
	f.cascadeTotal += len(plan.Cascades)
	return clonePlan(plan), nil
}

// Select returns the cascade index for a positive depth.
func (f *ShadowCascadeFitter) Select(depth float64) (int, error) {
	if !f.planLocked || len(f.plan.Cascades) == 0 {
		return 0, ErrNoPlan
	}
	if depth <= 0 || math.IsNaN(depth) {
		return 0, ErrInvalid
	}

	for i, cascade := range f.plan.Cascades {
		if cascade.Far >= depth {
			return i, nil
		}
	}
	return len(f.plan.Cascades) - 1, nil
}

// CascadeBounds returns one cascade from the locked plan.
func (f *ShadowCascadeFitter) CascadeBounds(index int) (Bounds, error) {
	if !f.planLocked || len(f.plan.Cascades) == 0 {
		return Bounds{}, ErrNoPlan
	}
	if index < 0 || index >= len(f.plan.Cascades) {
		return Bounds{}, ErrInvalid
	}
	return f.plan.Cascades[index].Bounds, nil
}

// SetStabilization toggles texel-grid center snapping.
func (f *ShadowCascadeFitter) SetStabilization(enabled bool) error {
	f.cfg.Stabilize = enabled
	f.clearPlan()
	f.frameOpen = false
	f.currentFrame = 0
	return nil
}

// SetTexelBudget changes the future configuration budget.
func (f *ShadowCascadeFitter) SetTexelBudget(budget int64) error {
	if budget < 0 {
		return ErrLimit
	}
	// This is deliberately only a configuration bound update.  The plan and
	// the currently accepted split ratios remain valid until Configure is
	// called again.
	f.cfg.TexelBudget = budget
	return nil
}

// Stats returns the current counters.
func (f *ShadowCascadeFitter) Stats() Stats {
	return Stats{
		Frames:   f.frameCount,
		Fits:     f.fittedPlans,
		Cascades: f.cascadeTotal,
	}
}

// Snapshot captures the complete state.
func (f *ShadowCascadeFitter) Snapshot() (State, error) {
	return State{
		Config:       f.cfg,
		Splits:       append([]float64(nil), f.splits...),
		Frame:        f.currentFrame,
		Current:      clonePlan(f.plan),
		PlanLocked:   f.planLocked,
		FrameCount:   f.frameCount,
		FitCount:     f.fittedPlans,
		CascadeTotal: f.cascadeTotal,
	}, nil
}

// Restore replaces the complete state.
func (f *ShadowCascadeFitter) Restore(state State) error {
	if err := validateState(state); err != nil {
		return err
	}

	// Restoring an old snapshot must never move the fitter backwards in
	// frame order.  A plan that is already locked for the current frame is
	// also immutable.
	if f.hasFrame && state.Frame < f.lastFrame && (state.Frame != 0 || state.PlanLocked || f.frameOpen || f.planLocked) {
		return ErrFrame
	}
	if f.planLocked && state.Frame == f.currentFrame {
		if !state.PlanLocked || !plansEqual(state.Current, f.plan) {
			return ErrFrame
		}
	}

	f.cfg = state.Config
	f.splits = append([]float64(nil), state.Splits...)
	f.configured = len(f.splits) > 0

	f.currentFrame = state.Frame
	f.frameOpen = state.PlanLocked || state.Frame != 0
	if f.frameOpen {
		f.hasFrame = true
		f.lastFrame = state.Frame
	} else if state.Frame == 0 {
		// Keep the existing frame-order watermark when restoring a closed
		// snapshot, so a later BeginFrame can never reuse an old frame.
		f.frameOpen = false
	}

	f.plan = clonePlan(state.Current)
	f.planLocked = state.PlanLocked
	f.frameCount = state.FrameCount
	f.fittedPlans = state.FitCount
	f.cascadeTotal = state.CascadeTotal
	return nil
}

// Reset clears the frame and plan while keeping the configuration.
func (f *ShadowCascadeFitter) Reset() {
	f.hasFrame = false
	f.lastFrame = 0
	f.currentFrame = 0
	f.frameOpen = false
	f.clearPlan()
	f.frameCount = 0
	f.fittedPlans = 0
	f.cascadeTotal = 0
}

func (f *ShadowCascadeFitter) clearPlan() {
	f.plan = Plan{}
	f.planLocked = false
}

func validateConfiguration(cfg Config, splits []float64, checkBudget bool) error {
	if cfg.Resolution < 256 || cfg.Resolution > 4096 || cfg.Resolution&(cfg.Resolution-1) != 0 {
		return ErrInvalid
	}
	if cfg.MaxCascades <= 0 || len(splits) == 0 || len(splits) > cfg.MaxCascades {
		return ErrInvalid
	}

	previous := 0.0
	for i, split := range splits {
		if math.IsNaN(split) || math.IsInf(split, 0) || split <= 0 || split <= previous {
			return ErrInvalid
		}
		if i == len(splits)-1 && split != 1 {
			return ErrInvalid
		}
		previous = split
	}

	if checkBudget {
		resolutionSquared := int64(cfg.Resolution) * int64(cfg.Resolution)
		if cfg.TexelBudget < resolutionSquared || int64(len(splits)) > cfg.TexelBudget/resolutionSquared {
			return ErrLimit
		}
	}
	return nil
}

func validateState(state State) error {
	if state.FrameCount < 0 || state.FitCount < 0 || state.CascadeTotal < 0 {
		return ErrInvalid
	}
	if state.FrameCount < state.FitCount {
		return ErrInvalid
	}

	configured := len(state.Splits) > 0
	if configured {
		// Do not reject the state merely because SetTexelBudget lowered the
		// future budget after the split ratios were accepted.
		if err := validateConfiguration(state.Config, state.Splits, false); err != nil {
			return err
		}
	}

	if state.PlanLocked {
		if !configured || len(state.Current.Cascades) != len(state.Splits) {
			return ErrInvalid
		}
		if state.Current.Frame != state.Frame || state.FrameCount == 0 || state.FitCount == 0 {
			return ErrInvalid
		}
		if state.CascadeTotal < len(state.Current.Cascades) {
			return ErrInvalid
		}
		for i, cascade := range state.Current.Cascades {
			if cascade.Index != i || !validBounds(cascade.Bounds) || !validCascadeRange(cascade.Near, cascade.Far) {
				return ErrInvalid
			}
			if math.IsNaN(cascade.TexelSize) || math.IsInf(cascade.TexelSize, 0) || cascade.TexelSize < 0 {
				return ErrInvalid
			}
		}
	} else if len(state.Current.Cascades) != 0 {
		return ErrInvalid
	}

	if state.Frame != 0 && state.FrameCount == 0 {
		return ErrInvalid
	}
	return nil
}

func validCascadeRange(near, far float64) bool {
	return !math.IsNaN(near) && !math.IsInf(near, 0) &&
		!math.IsNaN(far) && !math.IsInf(far, 0) && far > near
}

func validBounds(bounds Bounds) bool {
	if !finiteVector(bounds.Min) || !finiteVector(bounds.Max) {
		return false
	}
	return bounds.Min.X <= bounds.Max.X && bounds.Min.Y <= bounds.Max.Y && bounds.Min.Z <= bounds.Max.Z
}

type cameraBasis struct {
	position Vector3
	right    Vector3
	up       Vector3
	forward  Vector3
}

type lightBasis struct {
	right   Vector3
	up      Vector3
	forward Vector3
}

func makeCameraBasis(view CameraView) (cameraBasis, error) {
	if !finiteVector(view.Position) || !finiteVector(view.Forward) || !finiteVector(view.Up) || !finiteVector(view.Right) {
		return cameraBasis{}, ErrInvalid
	}
	if math.IsNaN(view.Near) || math.IsInf(view.Near, 0) || math.IsNaN(view.Far) || math.IsInf(view.Far, 0) {
		return cameraBasis{}, ErrInvalid
	}
	if view.Near < 0 || view.Far <= view.Near {
		return cameraBasis{}, ErrInvalid
	}

	length := vectorLength(view.Forward)
	if length == 0 || math.IsNaN(length) || math.IsInf(length, 0) {
		return cameraBasis{}, ErrInvalid
	}
	lightForward := scaleVector(view.Forward, 1/length)

	rightHint := normalizeVector(view.Right)
	upHint := normalizeVector(view.Up)
	if vectorLength(rightHint) == 0 && vectorLength(upHint) == 0 {
		return cameraBasis{}, ErrInvalid
	}

	// Only the directions matter; input basis vectors do not have to be
	// normalised.  The lateral vectors are projected into the plane normal
	// to the camera forward direction so degenerate inputs cannot leak
	// NaNs into a plan.
	right := rejectVector(rightHint, lightForward)
	if vectorLength(right) == 0 {
		right = crossVector(upHint, lightForward)
	}
	right = normalizeVector(right)
	if vectorLength(right) == 0 {
		return cameraBasis{}, ErrInvalid
	}

	up := rejectVector(upHint, lightForward)
	up = rejectVector(up, right)
	if vectorLength(up) == 0 {
		up = crossVector(lightForward, right)
	}
	up = normalizeVector(up)
	if vectorLength(up) == 0 {
		return cameraBasis{}, ErrInvalid
	}
	right = rejectVector(right, up)
	right = normalizeVector(right)

	return cameraBasis{
		position: view.Position,
		right:    right,
		up:       up,
		forward:  lightForward,
	}, nil
}

func makeLightBasis(lightDir, cameraUp Vector3) (lightBasis, error) {
	if !finiteVector(lightDir) {
		return lightBasis{}, ErrInvalid
	}
	length := vectorLength(lightDir)
	if length == 0 || math.IsNaN(length) || math.IsInf(length, 0) {
		return lightBasis{}, ErrInvalid
	}

	forward := scaleVector(lightDir, 1/length)
	upHint := normalizeVector(cameraUp)
	if vectorLength(upHint) == 0 {
		upHint = stablePerpendicularAxis(forward)
	}

	up := rejectVector(upHint, forward)
	if vectorLength(up) == 0 || math.Abs(dotVector(upHint, forward)) >= 1-1e-12 {
		up = stablePerpendicularAxis(forward)
	}
	up = normalizeVector(up)
	if vectorLength(up) == 0 {
		return lightBasis{}, ErrInvalid
	}

	right := normalizeVector(crossVector(up, forward))
	if vectorLength(right) == 0 {
		return lightBasis{}, ErrInvalid
	}
	up = normalizeVector(crossVector(forward, right))
	return lightBasis{right: right, up: up, forward: forward}, nil
}

func fitCascade(camera cameraBasis, light lightBasis, near, far float64, resolution int, stabilize bool) (Bounds, float64) {
	minimum := Vector3{X: math.Inf(1), Y: math.Inf(1), Z: math.Inf(1)}
	maximum := Vector3{X: math.Inf(-1), Y: math.Inf(-1), Z: math.Inf(-1)}

	for _, depth := range []float64{near, far} {
		center := addVector(camera.position, scaleVector(camera.forward, depth))
		for _, sx := range []float64{-1, 1} {
			for _, sy := range []float64{-1, 1} {
				point := addVector(center, addVector(scaleVector(camera.right, depth*sx), scaleVector(camera.up, depth*sy)))
				x := dotVector(point, light.right)
				y := dotVector(point, light.up)
				z := dotVector(point, light.forward)
				minimum.X = math.Min(minimum.X, x)
				minimum.Y = math.Min(minimum.Y, y)
				minimum.Z = math.Min(minimum.Z, z)
				maximum.X = math.Max(maximum.X, x)
				maximum.Y = math.Max(maximum.Y, y)
				maximum.Z = math.Max(maximum.Z, z)
			}
		}
	}

	width := maximum.X - minimum.X
	height := maximum.Y - minimum.Y
	texelSize := math.Max(width, height) / float64(resolution)

	if stabilize && texelSize > 0 {
		// Snap the centre, not the resource extents.  The half extents are
		// reused so stabilisation never changes the covered light-space size.
		halfWidth := width / 2
		halfHeight := height / 2
		centerX := (minimum.X + maximum.X) / 2
		centerY := (minimum.Y + maximum.Y) / 2
		centerX = math.Round(centerX/texelSize) * texelSize
		centerY = math.Round(centerY/texelSize) * texelSize
		minimum.X = centerX - halfWidth
		maximum.X = centerX + halfWidth
		minimum.Y = centerY - halfHeight
		maximum.Y = centerY + halfHeight
	}

	return Bounds{Min: minimum, Max: maximum}, texelSize
}

func clonePlan(plan Plan) Plan {
	cloned := Plan{Frame: plan.Frame}
	if len(plan.Cascades) != 0 {
		cloned.Cascades = append([]CascadeBounds(nil), plan.Cascades...)
	}
	return cloned
}

func plansEqual(a, b Plan) bool {
	if a.Frame != b.Frame || len(a.Cascades) != len(b.Cascades) {
		return false
	}
	for i := range a.Cascades {
		if a.Cascades[i] != b.Cascades[i] {
			return false
		}
	}
	return true
}

func stablePerpendicularAxis(axis Vector3) Vector3 {
	best := Vector3{X: 1}
	bestDot := math.Abs(axis.X)
	if value := math.Abs(axis.Y); value < bestDot {
		best = Vector3{Y: 1}
		bestDot = value
	}
	if value := math.Abs(axis.Z); value < bestDot {
		best = Vector3{Z: 1}
	}
	return rejectVector(best, axis)
}

func finiteVector(v Vector3) bool {
	return !math.IsNaN(v.X) && !math.IsNaN(v.Y) && !math.IsNaN(v.Z) &&
		!math.IsInf(v.X, 0) && !math.IsInf(v.Y, 0) && !math.IsInf(v.Z, 0)
}

func addVector(a, b Vector3) Vector3 {
	return Vector3{X: a.X + b.X, Y: a.Y + b.Y, Z: a.Z + b.Z}
}

func scaleVector(v Vector3, scale float64) Vector3 {
	return Vector3{X: v.X * scale, Y: v.Y * scale, Z: v.Z * scale}
}

func dotVector(a, b Vector3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func crossVector(a, b Vector3) Vector3 {
	return Vector3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func vectorLength(v Vector3) float64 {
	return math.Sqrt(dotVector(v, v))
}

func normalizeVector(v Vector3) Vector3 {
	length := vectorLength(v)
	if length == 0 {
		return Vector3{}
	}
	return scaleVector(v, 1/length)
}

func rejectVector(v, axis Vector3) Vector3 {
	return addVector(v, scaleVector(axis, -dotVector(v, axis)))
}
