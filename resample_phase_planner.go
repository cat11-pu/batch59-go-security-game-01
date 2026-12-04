package task

import "errors"

var (
	ErrNotImplemented  = errors.New("resample_phase_planner: not implemented")
	ErrInvalidConfig   = errors.New("resample_phase_planner: invalid config")
	ErrInvalidRate     = errors.New("resample_phase_planner: invalid sample rate")
	ErrInvalidChannels = errors.New("resample_phase_planner: invalid channel count")
	ErrBudget          = errors.New("resample_phase_planner: block output budget exceeded")
	ErrPhasePending    = errors.New("resample_phase_planner: fractional phase still pending")
	ErrBlockOrder      = errors.New("resample_phase_planner: block sequence must increase")
	ErrDrained         = errors.New("resample_phase_planner: stream already drained")
	ErrInvalidSnapshot = errors.New("resample_phase_planner: invalid snapshot")
)

// State 表示重采样流是否还能继续接收块。
type State int

const (
	StateRunning State = iota
	StateDrained
)

// BlockPlan 是一个输入块对应的输出计划。
type BlockPlan struct {
	Seq           int64
	OutFrames     int
	Consumed      int
	StartPhaseNum int
	EndPhaseNum   int
}

// Stats 汇总累计块数与输出帧数。
type Stats struct {
	Blocks     int
	Outputs    int64
	Rejections int
}

// Snapshot 是重采样相位与配置的可恢复状态。
type Snapshot struct {
	SrcRate       int
	DstRate       int
	Channels      int
	MaxOut        int
	PhaseNum      int
	ConsumedTotal int64
	Seq           int64
	HasSeq        bool
	State         State
	Stats         Stats
}

// ResamplePhasePlanner 维护单流多声道的重采样相位。
type ResamplePhasePlanner struct {
	srcRate  int
	dstRate  int
	channels int
	maxOut   int
}

// NewResamplePhasePlanner 创建一个重采样相位计划器。
func NewResamplePhasePlanner(srcRate, dstRate, channels, maxOut int) *ResamplePhasePlanner {
	return &ResamplePhasePlanner{srcRate: srcRate, dstRate: dstRate, channels: channels, maxOut: maxOut}
}

// PlanBlock 为一个可用源帧块计算输出帧数并推进相位。
func (p *ResamplePhasePlanner) PlanBlock(available int, seq int64) (BlockPlan, error) {
	return BlockPlan{}, ErrNotImplemented
}

// SetRatio 在相位归零的块边界切换采样率。
func (p *ResamplePhasePlanner) SetRatio(srcRate, dstRate int) error {
	return ErrNotImplemented
}

// SetChannels 调整声道的数量。
func (p *ResamplePhasePlanner) SetChannels(n int) error {
	return ErrNotImplemented
}

// Phase 返回当前块末相位的分子与分母。
func (p *ResamplePhasePlanner) Phase() (num, den int) {
	return 0, 0
}

// Consumed 返回累计已经消耗的源帧数。
func (p *ResamplePhasePlanner) Consumed() int64 {
	return 0
}

// Drain 排空当前流。
func (p *ResamplePhasePlanner) Drain() error {
	return ErrNotImplemented
}

// Reset 清空进度并回到可运行状态。
func (p *ResamplePhasePlanner) Reset() {
}

// State 返回当前流状态。
func (p *ResamplePhasePlanner) State() State {
	return StateRunning
}

// Snapshot 导出当前状态。
func (p *ResamplePhasePlanner) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore 从快照恢复状态。
func (p *ResamplePhasePlanner) Restore(s Snapshot) error {
	return ErrNotImplemented
}

// Stats 返回累计计数。
func (p *ResamplePhasePlanner) Stats() Stats {
	return Stats{}
}
