package task

import (
	"errors"
	"sync"
)

var (
	ErrNotImplemented  = errors.New("early_data_admission: not implemented")
	ErrInvalidConfig   = errors.New("early_data_admission: invalid config")
	ErrInvalidRequest  = errors.New("early_data_admission: invalid request")
	ErrInvalidGrant    = errors.New("early_data_admission: invalid grant")
	ErrGrantExists     = errors.New("early_data_admission: grant already exists")
	ErrGrantLimit      = errors.New("early_data_admission: grant limit reached")
	ErrGrantNotFound   = errors.New("early_data_admission: grant not found")
	ErrEpochOrder      = errors.New("early_data_admission: epoch must increase")
	ErrClockSkew       = errors.New("early_data_admission: issue time beyond skew")
	ErrInvalidSnapshot = errors.New("early_data_admission: invalid snapshot")
)

// 裁决原因：回落完整握手时在 Verdict.Reason 中给出对应类别。
const (
	ReasonUnknownGrant = "unknown_grant"
	ReasonRevoked      = "revoked"
	ReasonEpoch        = "epoch"
	ReasonExpired      = "expired"
	ReasonMethod       = "method"
	ReasonGrantBudget  = "grant_budget"
	ReasonEpochBudget  = "epoch_budget"
	ReasonReplayed     = "replayed"
	ReasonAccepted     = "accepted"
)

// Action 是早期数据请求的处置结果。
type Action int

const (
	ActionAccept Action = iota
	ActionFallback
)

// EarlyRequest 是一个希望走早期数据的请求。
type EarlyRequest struct {
	GrantID   string
	Method    string
	BodyBytes int64
}

// Verdict 是早期数据请求的裁决。
type Verdict struct {
	Action        Action
	Reason        string
	GrantID       string
	Subject       string
	AcceptedBytes int64
}

// GrantInfo 是一份早期数据凭据。
type GrantInfo struct {
	ID           string
	Subject      string
	IssuedAt     int64
	MaxEarlyData int64
	Epoch        int64
	Used         bool
	UsedAt       int64
	Revoked      bool
}

// Config 是早期数据准入的固定参数。
type Config struct {
	MaxTicketAge    int64
	MaxClockSkew    int64
	MaxEarlyBytes   int64
	ReplayRetention int64
	MaxGrants       int
	AllowedMethods  map[string]bool
}

// Stats 汇总凭据与请求计数。
type Stats struct {
	Issued   int
	Accepted int
	Fallback int
	Revoked  int
	Pruned   int
}

// Snapshot 是早期数据准入的可恢复状态。
type Snapshot struct {
	Config     Config
	Grants     []GrantInfo
	Epoch      int64
	EpochBytes int64
	Stats      Stats
}

// EarlyDataAdmission 裁决早期数据凭据的准入与核销。
//
// 所有可变状态都由 mu 保护：Evaluate 在同一个临界区内完成全部检查、
// 已用标记的判定与置位以及纪元字节记账，因此同一份凭据的核销对并发
// 请求是原子的，恰好一个请求接受。
type EarlyDataAdmission struct {
	mu         sync.Mutex
	cfg        Config
	grants     map[string]*GrantInfo
	order      []string
	epoch      int64
	epochBytes int64
	stats      Stats
}

// NewEarlyDataAdmission 创建一个早期数据准入服务。
//
// 纪元从正整数 1 开始：新签发的凭据必须绑定当前纪元，纪元只能经
// AdvanceEpoch 严格递增。
func NewEarlyDataAdmission(cfg Config) *EarlyDataAdmission {
	cfg.AllowedMethods = cloneMethodMap(cfg.AllowedMethods)
	return &EarlyDataAdmission{
		cfg:    cfg,
		grants: make(map[string]*GrantInfo),
		epoch:  1,
	}
}

func cloneMethodMap(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for method, allowed := range in {
		out[method] = allowed
	}
	return out
}

func fallbackVerdict(grant *GrantInfo, reason string) Verdict {
	return Verdict{
		Action:  ActionFallback,
		Reason:  reason,
		GrantID: grant.ID,
		Subject: grant.Subject,
	}
}

// IssueGrant 签发一份早期数据凭据。
func (a *EarlyDataAdmission) IssueGrant(id, subject string, issuedAt, maxEarlyData, epoch int64) error {
	if id == "" || subject == "" || maxEarlyData <= 0 {
		return ErrInvalidGrant
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if epoch != a.epoch {
		return ErrInvalidGrant
	}
	if _, exists := a.grants[id]; exists {
		return ErrGrantExists
	}
	if len(a.grants) >= a.cfg.MaxGrants {
		return ErrGrantLimit
	}

	a.grants[id] = &GrantInfo{
		ID:           id,
		Subject:      subject,
		IssuedAt:     issuedAt,
		MaxEarlyData: maxEarlyData,
		Epoch:        epoch,
	}
	a.order = append(a.order, id)
	a.stats.Issued++
	return nil
}

// Evaluate 评估一个早期数据请求。
//
// 检查顺序为：凭据存在 -> 已撤销 -> 纪元匹配 -> 时钟偏差 -> 年龄上限 ->
// 单次核销标记 -> 方法白名单 -> 单凭据字节上限 -> 纪元字节预算。全部通过
// 后才在临界区内原子核销并记账；任何回落都不改变凭据状态与字节账。
func (a *EarlyDataAdmission) Evaluate(req EarlyRequest, now int64) (Verdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	grant, ok := a.grants[req.GrantID]
	if !ok {
		a.stats.Fallback++
		return Verdict{
			Action:  ActionFallback,
			Reason:  ReasonUnknownGrant,
			GrantID: req.GrantID,
		}, nil
	}

	if grant.Revoked {
		a.stats.Fallback++
		return fallbackVerdict(grant, ReasonRevoked), nil
	}

	if grant.Epoch != a.epoch {
		a.stats.Fallback++
		return fallbackVerdict(grant, ReasonEpoch), nil
	}

	age := now - grant.IssuedAt
	if age < 0 {
		// 负年龄表示签发时刻在未来：偏差内按年龄 0 处理，超出偏差报错。
		if -age > a.cfg.MaxClockSkew {
			return Verdict{}, ErrClockSkew
		}
		age = 0
	}

	// 边界为严格超过：年龄恰好等于 MaxTicketAge 仍在有效期内。
	if age > a.cfg.MaxTicketAge {
		a.stats.Fallback++
		return fallbackVerdict(grant, ReasonExpired), nil
	}

	// 已核销凭据的重放：读到已用标记即回落，且不再计入接受量。
	if grant.Used {
		a.stats.Fallback++
		return fallbackVerdict(grant, ReasonReplayed), nil
	}

	if !a.cfg.AllowedMethods[req.Method] {
		a.stats.Fallback++
		return fallbackVerdict(grant, ReasonMethod), nil
	}

	if req.BodyBytes < 0 {
		return Verdict{}, ErrInvalidRequest
	}

	// 硬预算按“超过”裁决：BodyBytes == MaxEarlyData 仍放行。
	if req.BodyBytes > grant.MaxEarlyData {
		a.stats.Fallback++
		return fallbackVerdict(grant, ReasonGrantBudget), nil
	}

	// 纪元字节硬预算：合计恰好等于 MaxEarlyBytes 仍放行。
	if a.epochBytes+req.BodyBytes > a.cfg.MaxEarlyBytes {
		a.stats.Fallback++
		return fallbackVerdict(grant, ReasonEpochBudget), nil
	}

	// 所有检查通过：在同一临界区内完成 check-and-set，保证并发下唯一核销。
	grant.Used = true
	grant.UsedAt = now
	a.epochBytes += req.BodyBytes
	a.stats.Accepted++

	return Verdict{
		Action:        ActionAccept,
		Reason:        ReasonAccepted,
		GrantID:       grant.ID,
		Subject:       grant.Subject,
		AcceptedBytes: req.BodyBytes,
	}, nil
}

// RevokeGrant 撤销一份早期数据凭据；撤销是永久状态，重复调用幂等。
// 撤销已核销凭据只打撤销标记，不回滚已接受字节与计数。
func (a *EarlyDataAdmission) RevokeGrant(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	grant, ok := a.grants[id]
	if !ok {
		return ErrGrantNotFound
	}
	if !grant.Revoked {
		grant.Revoked = true
		a.stats.Revoked++
	}
	return nil
}

// AdvanceEpoch 推进纪元：newEpoch 必须严格大于当前纪元，推进后纪元字节账归零。
func (a *EarlyDataAdmission) AdvanceEpoch(newEpoch int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if newEpoch <= a.epoch {
		return ErrEpochOrder
	}
	a.epoch = newEpoch
	a.epochBytes = 0
	return nil
}

// Grant 查询一份早期数据凭据的副本。
func (a *EarlyDataAdmission) Grant(id string) (GrantInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	grant, ok := a.grants[id]
	if !ok {
		return GrantInfo{}, false
	}
	return *grant, true
}

// Prune 清理凭据并返回删除数量：
//   - 所有已撤销凭据；
//   - 已核销且核销时刻距今超过 ReplayRetention 的凭据；
//   - 未核销且签发年龄超过 MaxTicketAge+ReplayRetention 的凭据。
func (a *EarlyDataAdmission) Prune(now int64) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	removed := 0
	kept := make([]string, 0, len(a.order))
	for _, id := range a.order {
		grant := a.grants[id]
		shouldRemove := false

		switch {
		case grant.Revoked:
			shouldRemove = true
		case grant.Used:
			if now-grant.UsedAt > a.cfg.ReplayRetention {
				shouldRemove = true
			}
		default:
			if now-grant.IssuedAt > a.cfg.MaxTicketAge+a.cfg.ReplayRetention {
				shouldRemove = true
			}
		}

		if shouldRemove {
			delete(a.grants, id)
			removed++
			continue
		}
		kept = append(kept, id)
	}

	a.order = kept
	a.stats.Pruned += removed
	return removed
}

// SetAllowedMethods 整体替换方法白名单；白名单必须非空且不含空字符串。
// 校验失败时保留原白名单；替换只影响之后的评估，不改动已接受记录。
func (a *EarlyDataAdmission) SetAllowedMethods(methods []string) error {
	if len(methods) == 0 {
		return ErrInvalidRequest
	}
	next := make(map[string]bool, len(methods))
	for _, method := range methods {
		if method == "" {
			return ErrInvalidRequest
		}
		next[method] = true
	}

	a.mu.Lock()
	a.cfg.AllowedMethods = next
	a.mu.Unlock()
	return nil
}

// Snapshot 导出配置、全部凭据（按签发顺序）、当前纪元、纪元字节账与统计的深拷贝。
func (a *EarlyDataAdmission) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()

	grants := make([]GrantInfo, 0, len(a.order))
	for _, id := range a.order {
		grants = append(grants, *a.grants[id])
	}

	return Snapshot{
		Config: Config{
			MaxTicketAge:    a.cfg.MaxTicketAge,
			MaxClockSkew:    a.cfg.MaxClockSkew,
			MaxEarlyBytes:   a.cfg.MaxEarlyBytes,
			ReplayRetention: a.cfg.ReplayRetention,
			MaxGrants:       a.cfg.MaxGrants,
			AllowedMethods:  cloneMethodMap(a.cfg.AllowedMethods),
		},
		Grants:     grants,
		Epoch:      a.epoch,
		EpochBytes: a.epochBytes,
		Stats:      a.stats,
	}
}

// Restore 从快照完整恢复状态。纪元必须为正、凭据标识不能重复、字节账不能为负；
// 任一条件不满足返回 ErrInvalidSnapshot 且不改变当前状态。
func (a *EarlyDataAdmission) Restore(s Snapshot) error {
	if s.Epoch <= 0 {
		return ErrInvalidSnapshot
	}
	if s.EpochBytes < 0 {
		return ErrInvalidSnapshot
	}

	seen := make(map[string]struct{}, len(s.Grants))
	for _, grant := range s.Grants {
		if _, duplicate := seen[grant.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		seen[grant.ID] = struct{}{}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	grants := make(map[string]*GrantInfo, len(s.Grants))
	order := make([]string, 0, len(s.Grants))
	for i := range s.Grants {
		grant := s.Grants[i]
		grants[grant.ID] = &grant
		order = append(order, grant.ID)
	}

	a.cfg = Config{
		MaxTicketAge:    s.Config.MaxTicketAge,
		MaxClockSkew:    s.Config.MaxClockSkew,
		MaxEarlyBytes:   s.Config.MaxEarlyBytes,
		ReplayRetention: s.Config.ReplayRetention,
		MaxGrants:       s.Config.MaxGrants,
		AllowedMethods:  cloneMethodMap(s.Config.AllowedMethods),
	}
	a.grants = grants
	a.order = order
	a.epoch = s.Epoch
	a.epochBytes = s.EpochBytes
	a.stats = s.Stats
	return nil
}

// Stats 返回累计计数的副本。
func (a *EarlyDataAdmission) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Epoch 返回当前纪元。
func (a *EarlyDataAdmission) Epoch() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.epoch
}
