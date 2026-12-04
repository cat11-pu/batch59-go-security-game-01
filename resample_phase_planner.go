package task

import (
	"errors"
	"math/big"
)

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
	srcRate       int
	dstRate       int
	channels      int
	maxOut        int
	phaseNum      int
	consumedTotal int64
	seq           int64
	hasSeq        bool
	state         State
	stats         Stats
}

// NewResamplePhasePlanner 创建一个重采样相位计划器。
func NewResamplePhasePlanner(srcRate, dstRate, channels, maxOut int) *ResamplePhasePlanner {
	return &ResamplePhasePlanner{
		srcRate:  srcRate,
		dstRate:  dstRate,
		channels: channels,
		maxOut:   maxOut,
		state:    StateRunning,
	}
}

func (p *ResamplePhasePlanner) validateConfig() error {
	if p.srcRate <= 0 || p.dstRate <= 0 {
		return ErrInvalidRate
	}
	if p.channels < 1 || p.channels > 8 {
		return ErrInvalidChannels
	}
	if p.maxOut <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

// PlanBlock 为一个可用源帧块计算输出帧数并推进相位。
func (p *ResamplePhasePlanner) PlanBlock(available int, seq int64) (BlockPlan, error) {
	if p.state == StateDrained {
		return BlockPlan{}, ErrDrained
	}
	if err := p.validateConfig(); err != nil {
		return BlockPlan{}, err
	}
	if available < 0 {
		return BlockPlan{}, ErrInvalidConfig
	}
	if p.hasSeq && seq <= p.seq {
		return BlockPlan{}, ErrBlockOrder
	}

	// The accumulator is measured in ticks of 1/dstRate source frames.  Each
	// consumed source frame adds dstRate ticks, while each produced output
	// sample costs srcRate ticks.  Keeping the arithmetic integral here is
	// what makes the block boundary sample-exact.
	ticks := new(big.Int).Mul(big.NewInt(int64(available)), big.NewInt(int64(p.dstRate)))
	phase := big.NewInt(int64(p.phaseNum))
	pending := new(big.Int).Sub(ticks, phase)

	out := new(big.Int)
	if pending.Sign() > 0 {
		src := big.NewInt(int64(p.srcRate))
		rem := new(big.Int)
		out.QuoRem(pending, src, rem)
		if rem.Sign() != 0 {
			out.Add(out, big.NewInt(1))
		}
	}

	if out.Cmp(big.NewInt(int64(p.maxOut))) > 0 {
		p.stats.Rejections++
		return BlockPlan{}, ErrBudget
	}

	outFrames := int(out.Int64())
	// endPhase = startPhase + outFrames*srcRate - available*dstRate, and is
	// always in [0, srcRate) for a valid block.
	phaseAdvance := new(big.Int).Mul(out, big.NewInt(int64(p.srcRate)))
	phaseAdvance.Sub(phaseAdvance, ticks)
	phaseAdvance.Add(phaseAdvance, phase)

	plan := BlockPlan{
		Seq:           seq,
		OutFrames:     outFrames,
		Consumed:      available,
		StartPhaseNum: p.phaseNum,
		EndPhaseNum:   int(phaseAdvance.Int64()),
	}

	p.phaseNum = plan.EndPhaseNum
	p.consumedTotal += int64(available)
	p.seq = seq
	p.hasSeq = true
	p.stats.Blocks++
	p.stats.Outputs += int64(outFrames)
	return plan, nil
}

// SetRatio 在相位归零的块边界切换采样率。
func (p *ResamplePhasePlanner) SetRatio(srcRate, dstRate int) error {
	if srcRate <= 0 || dstRate <= 0 {
		return ErrInvalidRate
	}
	if p.phaseNum != 0 {
		return ErrPhasePending
	}
	p.srcRate = srcRate
	p.dstRate = dstRate
	return nil
}

// SetChannels 调整声道的数量。
func (p *ResamplePhasePlanner) SetChannels(n int) error {
	if n < 1 || n > 8 {
		return ErrInvalidChannels
	}
	p.channels = n
	return nil
}

// Phase 返回当前块末相位的分子与分母。
func (p *ResamplePhasePlanner) Phase() (num, den int) {
	return p.phaseNum, p.dstRate
}

// Consumed 返回累计已经消耗的源帧数。
func (p *ResamplePhasePlanner) Consumed() int64 {
	return p.consumedTotal
}

// Drain 排空当前流。
func (p *ResamplePhasePlanner) Drain() error {
	p.state = StateDrained
	return nil
}

// Reset 清空进度并回到可运行状态。
func (p *ResamplePhasePlanner) Reset() {
	p.phaseNum = 0
	p.consumedTotal = 0
	p.seq = 0
	p.hasSeq = false
	p.state = StateRunning
}

// State 返回当前流状态。
func (p *ResamplePhasePlanner) State() State {
	return p.state
}

// Snapshot 导出当前状态。
func (p *ResamplePhasePlanner) Snapshot() Snapshot {
	return Snapshot{
		SrcRate:       p.srcRate,
		DstRate:       p.dstRate,
		Channels:      p.channels,
		MaxOut:        p.maxOut,
		PhaseNum:      p.phaseNum,
		ConsumedTotal: p.consumedTotal,
		Seq:           p.seq,
		HasSeq:        p.hasSeq,
		State:         p.state,
		Stats:         p.stats,
	}
}

// Restore 从快照恢复状态。
func (p *ResamplePhasePlanner) Restore(s Snapshot) error {
	if s.SrcRate <= 0 || s.DstRate <= 0 || s.Channels < 1 || s.Channels > 8 || s.MaxOut <= 0 {
		return ErrInvalidSnapshot
	}
	if s.PhaseNum < 0 || s.PhaseNum >= s.SrcRate {
		return ErrInvalidSnapshot
	}
	if s.ConsumedTotal < 0 || s.Stats.Blocks < 0 || s.Stats.Outputs < 0 || s.Stats.Rejections < 0 {
		return ErrInvalidSnapshot
	}
	if s.State != StateRunning && s.State != StateDrained {
		return ErrInvalidSnapshot
	}

	p.srcRate = s.SrcRate
	p.dstRate = s.DstRate
	p.channels = s.Channels
	p.maxOut = s.MaxOut
	p.phaseNum = s.PhaseNum
	p.consumedTotal = s.ConsumedTotal
	p.seq = s.Seq
	p.hasSeq = s.HasSeq
	p.state = s.State
	p.stats = s.Stats
	return nil
}

// Stats 返回累计计数。
func (p *ResamplePhasePlanner) Stats() Stats {
	return p.stats
}
