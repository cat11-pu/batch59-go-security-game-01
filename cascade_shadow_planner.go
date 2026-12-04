package task

import "errors"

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
	cfg Config
}

// NewCascadeShadowPlanner 创建一个级联阴影计划器。
func NewCascadeShadowPlanner(cfg Config) *CascadeShadowPlanner {
	return &CascadeShadowPlanner{cfg: cfg}
}

// Plan 为给定帧和相机生成一份级联阴影计划。
func (p *CascadeShadowPlanner) Plan(frame int64, cam Camera) (Plan, error) {
	return Plan{}, ErrNotImplemented
}

// LastPlan 返回最近一次成功提交的计划。
func (p *CascadeShadowPlanner) LastPlan() (Plan, bool) {
	return Plan{}, false
}

// CascadeAt 返回给定视深度所属的级联下标。
func (p *CascadeShadowPlanner) CascadeAt(depth float64) (int, bool) {
	return 0, false
}

// FadeWeight 返回某级在给定深度处的淡出权重。
func (p *CascadeShadowPlanner) FadeWeight(cascade int, depth float64) float64 {
	return 0
}

// SetCascadeCount 调整级联级数。
func (p *CascadeShadowPlanner) SetCascadeCount(n int) error {
	return ErrNotImplemented
}

// SetSplitLambda 调整均匀与对数切分的混合系数。
func (p *CascadeShadowPlanner) SetSplitLambda(v float64) error {
	return ErrNotImplemented
}

// SetFadeRatio 调整每级末段的淡出比例。
func (p *CascadeShadowPlanner) SetFadeRatio(v float64) error {
	return ErrNotImplemented
}

// Snapshot 导出当前状态。
func (p *CascadeShadowPlanner) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore 从快照恢复状态。
func (p *CascadeShadowPlanner) Restore(s Snapshot) error {
	return ErrNotImplemented
}

// Stats 返回累计计数。
func (p *CascadeShadowPlanner) Stats() Stats {
	return Stats{}
}

// Reset 清空最近计划并释放稳定化状态。
func (p *CascadeShadowPlanner) Reset() {
}
