package task

import "errors"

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
type EarlyDataAdmission struct {
	cfg Config
}

// NewEarlyDataAdmission 创建一个早期数据准入服务。
func NewEarlyDataAdmission(cfg Config) *EarlyDataAdmission {
	return &EarlyDataAdmission{cfg: cfg}
}

// IssueGrant 签发一份早期数据凭据。
func (a *EarlyDataAdmission) IssueGrant(id, subject string, issuedAt, maxEarlyData, epoch int64) error {
	return ErrNotImplemented
}

// Evaluate 评估一个早期数据请求。
func (a *EarlyDataAdmission) Evaluate(req EarlyRequest, now int64) (Verdict, error) {
	return Verdict{}, ErrNotImplemented
}

// RevokeGrant 撤销一份早期数据凭据。
func (a *EarlyDataAdmission) RevokeGrant(id string) error {
	return ErrNotImplemented
}

// AdvanceEpoch 推进到新的纪元并清空纪元字节账。
func (a *EarlyDataAdmission) AdvanceEpoch(newEpoch int64) error {
	return ErrNotImplemented
}

// Grant 查询一份早期数据凭据。
func (a *EarlyDataAdmission) Grant(id string) (GrantInfo, bool) {
	return GrantInfo{}, false
}

// Prune 清理已经超过保留期的凭据并返回数量。
func (a *EarlyDataAdmission) Prune(now int64) int {
	return 0
}

// SetAllowedMethods 替换早期数据允许的方法集合。
func (a *EarlyDataAdmission) SetAllowedMethods(methods []string) error {
	return ErrNotImplemented
}

// Snapshot 导出当前状态。
func (a *EarlyDataAdmission) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore 从快照恢复状态。
func (a *EarlyDataAdmission) Restore(s Snapshot) error {
	return ErrNotImplemented
}

// Stats 返回累计计数。
func (a *EarlyDataAdmission) Stats() Stats {
	return Stats{}
}

// Epoch 返回当前纪元。
func (a *EarlyDataAdmission) Epoch() int64 {
	return 0
}
