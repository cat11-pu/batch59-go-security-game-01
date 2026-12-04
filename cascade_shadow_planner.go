package task

import "errors"

import "math"

var (
	ErrNotImplemented  = errors.New("cascade_shadow_planner: not implemented")
	ErrInvalidConfig   = errors.New("cascade_shadow_planner: invalid config")
	ErrInvalidCamera   = errors.New("cascade_shadow_planner: invalid camera")
	ErrFrameOrder      = errors.New("cascade_shadow_planner: frame must increase")
	ErrInvalidSnapshot = errors.New("cascade_shadow_planner: invalid snapshot")
)

// Config 是级联阴影的固定参数。
type Config struct {
	CascadeCount     int
	SplitLambda      float64
	FadeRatio        float64
	ShadowResolution int
}

// Camera 描述一帧的近远平面与光空间关注点。
type Camera struct {
	Near   float64
	Far    float64
	FocusU float64
	FocusV float64
}

// Cascade 是一级阴影的切分与稳定取整结果。
type Cascade struct {
	Index      int
	Start      float64
	End        float64
	FadeStart  float64
	TexelWorld float64
	SnapU      float64
	SnapV      float64
}

// Plan 是一帧已经提交的阴影计划。
type Plan struct {
	Frame    int64
	Camera   Camera
	Cascades []Cascade
}

// Stats 汇总计划提交与拒绝次数。
type Stats struct {
	Plans    int
	Rejected int
	Resets   int
}

// Snapshot 是级联阴影计划的可恢复状态。
type Snapshot struct {
	Config    Config
	LastFrame int64
	HasPlan   bool
	Plan      Plan
	Stats     Stats
}

// CascadeShadowPlanner 生成并稳定化每帧的级联阴影边界。
type CascadeShadowPlanner struct {
	cfg       Config
	hasPlan   bool
	seenFrame bool
	lastFrame int64
	last      Plan
	plans     int
	rejected  int
	resets    int
}

// NewCascadeShadowPlanner 创建一个级联阴影计划器。
func NewCascadeShadowPlanner(cfg Config) *CascadeShadowPlanner {
	if cfg.CascadeCount < 1 {
		cfg.CascadeCount = 1
	} else if cfg.CascadeCount > 4 {
		cfg.CascadeCount = 4
	}
	cfg.SplitLambda = clampUnit(cfg.SplitLambda)
	cfg.FadeRatio = clampFade(cfg.FadeRatio)
	if cfg.ShadowResolution <= 0 {
		cfg.ShadowResolution = 1024
	}
	return &CascadeShadowPlanner{cfg: cfg}
}

// Plan 为给定帧和相机生成一份级联阴影计划。
func (p *CascadeShadowPlanner) Plan(frame int64, cam Camera) (Plan, error) {
	if !validCamera(cam) {
		p.rejected++
		return Plan{}, ErrInvalidCamera
	}
	if p.seenFrame && frame <= p.lastFrame {
		p.rejected++
		return Plan{}, ErrFrameOrder
	}
	plan, err := p.buildPlan(frame, cam)
	if err != nil {
		p.rejected++
		return Plan{}, err
	}
	p.last = clonePlan(plan)
	p.hasPlan = true
	p.seenFrame = true
	p.lastFrame = frame
	p.plans++
	return plan, nil
}

// LastPlan 返回最近一次成功提交的计划。
func (p *CascadeShadowPlanner) LastPlan() (Plan, bool) {
	if !p.hasPlan {
		return Plan{}, false
	}
	return clonePlan(p.last), true
}

// CascadeAt 返回给定视深度所属的级联下标。
func (p *CascadeShadowPlanner) CascadeAt(depth float64) (int, bool) {
	if !p.hasPlan || !isFinite(depth) {
		return 0, false
	}
	if depth < p.last.Camera.Near || depth > p.last.Camera.Far {
		return 0, false
	}
	for i, c := range p.last.Cascades {
		if depth <= c.End {
			return i, true
		}
	}
	return 0, false
}

// FadeWeight 返回某级在给定深度处的淡出权重。
func (p *CascadeShadowPlanner) FadeWeight(cascade int, depth float64) float64 {
	if !p.hasPlan || cascade < 0 || cascade >= len(p.last.Cascades) || !isFinite(depth) {
		return 0
	}
	c := p.last.Cascades[cascade]
	if depth < c.Start || depth > c.End {
		return 0
	}
	if depth >= c.End {
		return 0
	}
	if depth <= c.FadeStart {
		return 1
	}
	fadeSpan := c.End - c.FadeStart
	if fadeSpan <= 0 {
		return 1
	}
	return (c.End - depth) / fadeSpan
}

// SetCascadeCount 调整级联级数。
func (p *CascadeShadowPlanner) SetCascadeCount(n int) error {
	if n < 1 || n > 4 {
		return ErrInvalidConfig
	}
	if n == p.cfg.CascadeCount {
		return nil
	}
	p.cfg.CascadeCount = n
	p.invalidate()
	return nil
}

// SetSplitLambda 调整均匀与对数切分的混合系数。
func (p *CascadeShadowPlanner) SetSplitLambda(v float64) error {
	if !isFinite(v) || v < 0 || v > 1 {
		return ErrInvalidConfig
	}
	if v == p.cfg.SplitLambda {
		return nil
	}
	p.cfg.SplitLambda = v
	p.invalidate()
	return nil
}

// SetFadeRatio 调整每级末段的淡出比例。
func (p *CascadeShadowPlanner) SetFadeRatio(v float64) error {
	if !isFinite(v) || v < 0 || v > 0.5 {
		return ErrInvalidConfig
	}
	if v == p.cfg.FadeRatio {
		return nil
	}
	p.cfg.FadeRatio = v
	p.invalidate()
	return nil
}

// Snapshot 导出当前状态。
func (p *CascadeShadowPlanner) Snapshot() Snapshot {
	s := Snapshot{
		Config:    p.cfg,
		LastFrame: p.lastFrame,
		HasPlan:   p.hasPlan,
		Stats: Stats{
			Plans:    p.plans,
			Rejected: p.rejected,
			Resets:   p.resets,
		},
	}
	if p.hasPlan {
		s.Plan = clonePlan(p.last)
	}
	return s
}

// Restore 从快照恢复状态。
func (p *CascadeShadowPlanner) Restore(s Snapshot) error {
	if !validConfig(s.Config) {
		return ErrInvalidSnapshot
	}
	var plan Plan
	hasPlan := false
	if s.HasPlan {
		if len(s.Plan.Cascades) == 0 || len(s.Plan.Cascades) != s.Config.CascadeCount {
			return ErrInvalidSnapshot
		}
		if s.Plan.Frame != s.LastFrame {
			return ErrInvalidSnapshot
		}
		if !validCamera(s.Plan.Camera) {
			return ErrInvalidSnapshot
		}
		if err := validateCascades(s.Plan); err != nil {
			return err
		}
		plan = clonePlan(s.Plan)
		hasPlan = true
	}
	p.cfg = s.Config
	p.hasPlan = hasPlan
	p.last = plan
	p.lastFrame = s.LastFrame
	p.seenFrame = hasPlan || s.LastFrame != 0
	p.plans = s.Stats.Plans
	p.rejected = s.Stats.Rejected
	p.resets = s.Stats.Resets
	return nil
}

// Stats 返回累计计数。
func (p *CascadeShadowPlanner) Stats() Stats {
	return Stats{Plans: p.plans, Rejected: p.rejected, Resets: p.resets}
}

// Reset 清空最近计划并释放稳定化状态。
func (p *CascadeShadowPlanner) Reset() {
	p.hasPlan = false
	p.seenFrame = false
	p.lastFrame = 0
	p.last = Plan{}
	p.resets++
}

func (p *CascadeShadowPlanner) invalidate() {
	p.hasPlan = false
	p.last = Plan{}
}

func (p *CascadeShadowPlanner) buildPlan(frame int64, cam Camera) (Plan, error) {
	n := p.cfg.CascadeCount
	bounds := make([]float64, n+1)
	bounds[0] = cam.Near
	bounds[n] = cam.Far
	if n > 1 {
		span := cam.Far - cam.Near
		logStep := math.Log(cam.Far / cam.Near)
		for i := 1; i < n; i++ {
			t := float64(i) / float64(n)
			uniform := cam.Near + span*t
			logarithmic := cam.Near * math.Exp(logStep*t)
			bounds[i] = p.cfg.SplitLambda*logarithmic + (1-p.cfg.SplitLambda)*uniform
		}
	}
	resolution := float64(p.cfg.ShadowResolution)
	cascades := make([]Cascade, n)
	for i := 0; i < n; i++ {
		start := bounds[i]
		end := bounds[i+1]
		if !isFinite(start) || !isFinite(end) || !(end > start) {
			return Plan{}, ErrInvalidCamera
		}
		width := end - start
		texel := width / resolution
		if !(texel > 0) {
			return Plan{}, ErrInvalidCamera
		}
		fadeStart := start + width*(1-p.cfg.FadeRatio)
		if !isFinite(fadeStart) {
			return Plan{}, ErrInvalidCamera
		}
		snapU := math.Round(cam.FocusU/texel) * texel
		snapV := math.Round(cam.FocusV/texel) * texel
		if !isFinite(snapU) || !isFinite(snapV) {
			return Plan{}, ErrInvalidCamera
		}
		cascades[i] = Cascade{
			Index:      i,
			Start:      start,
			End:        end,
			FadeStart:  fadeStart,
			TexelWorld: texel,
			SnapU:      snapU,
			SnapV:      snapV,
		}
	}
	return Plan{Frame: frame, Camera: cam, Cascades: cascades}, nil
}

func validateCascades(plan Plan) error {
	cascades := plan.Cascades
	for i, c := range cascades {
		if c.Index != i {
			return ErrInvalidSnapshot
		}
		if !isFinite(c.Start) || !isFinite(c.End) || !isFinite(c.FadeStart) ||
			!isFinite(c.TexelWorld) || !isFinite(c.SnapU) || !isFinite(c.SnapV) {
			return ErrInvalidSnapshot
		}
		if !(c.End > c.Start) || !(c.TexelWorld > 0) {
			return ErrInvalidSnapshot
		}
		if c.FadeStart < c.Start || c.FadeStart > c.End {
			return ErrInvalidSnapshot
		}
		if i == 0 {
			if c.Start != plan.Camera.Near {
				return ErrInvalidSnapshot
			}
		} else if c.Start != cascades[i-1].End {
			return ErrInvalidSnapshot
		}
	}
	if cascades[len(cascades)-1].End != plan.Camera.Far {
		return ErrInvalidSnapshot
	}
	return nil
}

func validConfig(cfg Config) bool {
	if cfg.CascadeCount < 1 || cfg.CascadeCount > 4 {
		return false
	}
	if !isFinite(cfg.SplitLambda) || cfg.SplitLambda < 0 || cfg.SplitLambda > 1 {
		return false
	}
	if !isFinite(cfg.FadeRatio) || cfg.FadeRatio < 0 || cfg.FadeRatio > 0.5 {
		return false
	}
	return cfg.ShadowResolution > 0
}

func validCamera(cam Camera) bool {
	if !isFinite(cam.Near) || !isFinite(cam.Far) || !isFinite(cam.FocusU) || !isFinite(cam.FocusV) {
		return false
	}
	return cam.Near > 0 && cam.Far > cam.Near
}

func clonePlan(plan Plan) Plan {
	if plan.Cascades == nil {
		return plan
	}
	clone := plan
	clone.Cascades = append([]Cascade(nil), plan.Cascades...)
	return clone
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clampUnit(v float64) float64 {
	if !isFinite(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampFade(v float64) float64 {
	if !isFinite(v) || v < 0 {
		return 0
	}
	if v > 0.5 {
		return 0.5
	}
	return v
}
