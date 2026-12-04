# batch59-go-safety-auth-14

模块路径：`gsb/batch59-go-safety-auth-14`
包名：`task`
实现文件：`push_approval_ledger.go`
用例目录：`tests/`

## 题面

同一账号连续两次登录时，前一条推送审批还停在待确认状态，后一条已经发出；两个确认入口几乎同时提交，两个会话都建立成功；匹配码输错多次后仍能继续尝试。根因是待审批推送没有按账号收口，批准也没有和会话建立绑成同一次原子裁决。

范围是 gsb/batch59-go-safety-auth-14 的 push_approval_ledger.go，包名 task，核心类型 PushApprovalLedger，负责设备登记、推送签发、批准与拒绝、过期清理和状态恢复。所有时间来自 SetNow，不读取系统时钟。

公开接口：
NewPushApprovalLedger(cfg ApprovalConfig) *PushApprovalLedger
Config() ApprovalConfig
SetNow(now time.Time)
EnrollDevice(accountID, deviceID string) (DeviceEnrollment, error)
RevokeDevice(accountID, deviceID string) (int, error)
ClearCompromise(accountID, deviceID string) error
Challenge(accountID, deviceID string) (PushChallenge, error)
Approve(challengeID, matchCode string) (ApprovalResult, error)
Deny(challengeID string, reportFraud bool) (ApprovalResult, error)
Status(challengeID string) (ChallengeStatus, bool)
ActiveChallenge(accountID string) (ChallengeStatus, bool)
DeviceState(accountID, deviceID string) (DeviceStatus, bool)
SweepExpired() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 每账号设备上限、挑战存活期或匹配尝试上限非正时返回 ErrInvalidConfig；账号或设备标识为空返回 ErrInvalidRequest，不得留下半条登记。
2. 设备首次登记为第一代活跃态；重复登记活跃设备返回 ErrDeviceEnrolled；已撤销设备可重新登记并让代际加一；活跃与标记态设备计入名额，撤销态不计入，超出名额返回 ErrDeviceQuota。
3. 只有活跃设备能签发推送；未登记返回 ErrDeviceNotFound，已撤销返回 ErrDeviceRevoked，已标记返回 ErrDeviceCompromised。每账号同时只保留一条未关闭推送，新推送把旧的置为已顶替，旧推送已消耗的匹配次数保留。
4. 推送返回两位匹配码、签发时刻和绝对到期时刻；到期时刻等于签发时刻加存活期。状态查询返回已用次数、剩余次数和状态，不回显任何密钥材料。
5. 批准时先定位推送：不存在返回 ErrChallengeNotFound，已关闭或已顶替返回 ErrChallengeClosed，到达到期时刻返回 ErrChallengeExpired 并把推送置为已过期。
6. 匹配码为空或不符返回 ErrMatchCodeMismatch 并消耗一次尝试；当次消耗后剩余次数为零时直接返回 ErrAttemptsExhausted 并把推送置为锁定态，之后即使提交正确匹配码也返回 ErrAttemptsExhausted，直到签发新推送。
7. 正确匹配码只允许成功一次，批准与建立会话在同一步完成；重复批准和并发批准中只有一个成功，其余返回 ErrChallengeClosed。
8. 拒绝不带异常上报时把待审批推送置为拒绝，设备保持活跃；对已关闭推送再次拒绝返回 ErrChallengeClosed。拒绝并上报异常时设备进入标记态，该设备未关闭的推送全部作废。
9. 已标记设备不能直接撤销或签发新推送；清除标记把设备置为已撤销，之后才能重新登记并得到新代际。撤销活跃设备会关闭其未关闭推送并返回关闭条数，重复撤销返回零。
10. 清理只把到达到期时刻的待审批或锁定推送置为已过期并返回条数；已批准、已拒绝、已顶替和已撤销的推送不参与，重复清理返回零。
11. 快照覆盖设备代际与状态、每条推送的匹配码摘要、已用次数、状态和绝对到期时刻；恢复是整体替换，恢复后被顶替和已拒绝的推送保持原终态，不能复活。
12. 快照损坏或为空返回 ErrBadSnapshot 且现有状态不变；推送编号与设备代际只增不减，恢复后不得回退或复用。

硬约束：批准与建立会话同一步完成（并发/原子）；设备名额与单条匹配尝试都有上限（上限/预算）；推送代际与终态不可回退（幂等/顺序）；快照按绝对到期时刻整体恢复（快照/恢复）。

交付时给出旧推送被顶替后的批准结论、同一推送并发批准的胜负，以及尝试预算耗尽前后正确匹配码的结论。

## 运行方式

```bash
go test ./...
```
