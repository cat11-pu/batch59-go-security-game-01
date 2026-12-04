# batch59-go-safety-auth-18

模块路径：`gsb/batch59-go-safety-auth-18`
包名：`task`
实现文件：`push_approval_guard.go`
用例目录：`tests/`

## 题面

登录确认推送到手机后，用户看到的两位数字与后台不一致，输错一次就再也无法确认；同一挑战被两个并发批准同时放行，签出两份一次性凭据；旧挑战没有因新登录失效，用户批准的是上一次操作；被拒绝的挑战在到期后又能被批准。请在模块 `gsb/batch59-go-safety-auth-18` 的文件 `push_approval_guard.go` 中实现包名 `task`、核心类型 `PushApprovalGuard` 的推送确认守卫：设备先登记到主体，每次认证开启一个带两位数字的挑战，用户核对后批准，批准结果换成一枚一次性授权凭据，尝试次数、挑战存活期与凭据存活期都用逻辑秒。

公开接口：
NewPushApprovalGuard(cfg PushConfig) (*PushApprovalGuard, error)
Config() PushConfig
RegisterDevice(subject, deviceID string) error
RevokeDevice(subject, deviceID string) error
Start(subject, deviceID, requestID string, now int64) (ChallengeView, error)
Number(challengeID string) (string, error)
Approve(challengeID, deviceID, number string, now int64) (GrantView, error)
Deny(challengeID, deviceID string, now int64) error
Consume(grantID string, now int64) (GrantView, error)
Inspect(challengeID string, now int64) (ChallengeView, error)
Cancel(challengeID string, now int64) error
Sweep(now int64) int
Stats() PushStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求挑战与凭据存活期、每主体待处理上限为正，尝试次数不小于一，不满足返回 ErrInvalidConfig；设备只属于一个主体。
2. RegisterDevice 要求主体与设备非空，空值返回 ErrInvalidRequest；重复登记返回 ErrDeviceExists，设备已属其他主体返回 ErrDeviceOwned；RevokeDevice 对未登记或不属于该主体的设备返回 ErrUnknownDevice。
3. Start 要求主体、设备与请求标识非空，设备须已登记到该主体，未登记返回 ErrUnknownDevice，空值返回 ErrInvalidRequest；同一请求标识重复提交返回首次挑战，不再新增待处理项。
4. 每主体待处理挑战达到上限返回 ErrPendingBudget；同一设备同时只保留一个待处理挑战，新挑战把旧挑战置为已被取代，旧挑战此后批准、拒绝或取消都返回 ErrChallengeSuperseded。
5. 挑战的两位数字由挑战标识稳定派生，Number 对同一挑战始终返回相同数字；挑战状态取 pending、approved、denied、locked、superseded 或 cancelled；未知挑战返回 ErrUnknownChallenge，已结束挑战仍可读到数字。
6. Approve 要求挑战未到期且处于待处理状态、设备与挑战绑定一致；到期判定在到达到期时刻即生效，到期返回 ErrChallengeExpired，状态不符返回 ErrChallengeNotPending，设备不符返回 ErrDeviceMismatch，已批准再次批准返回 ErrChallengeUsed。
7. 数字不符时消耗一次尝试并返回 ErrNumberMismatch；尝试用尽后挑战进入锁定，后续批准返回 ErrChallengeLocked，且不再接受正确数字。
8. 数字正确时挑战转为已批准并签发一枚授权凭据，凭据绑定主体、设备与挑战，到期时刻等于批准时刻加凭据存活期。
9. Deny 把待处理挑战置为已拒绝，对已拒绝挑战再次拒绝返回 ErrChallengeDenied，对已到期挑战返回 ErrChallengeExpired；拒绝后不能再批准。
10. Consume 要求凭据存在且未过期，返回凭据副本并把凭据置为已使用；未知凭据返回 ErrUnknownGrant，已使用返回 ErrGrantUsed，到期返回 ErrGrantExpired。
11. Cancel 只对待处理挑战生效并置为已取消，其他状态返回 ErrChallengeNotPending；取消不发凭据，也不退还已消耗的尝试次数。
12. Sweep 回收已到期的挑战与凭据并返回条数，被取代、已拒绝、已锁定与已批准的挑战到期前保留，重复清扫为零；快照覆盖设备归属、挑战状态与尝试次数、派生数字、凭据状态与到期、请求结算结果与统计计数，恢复整体替换，损坏载荷返回 ErrBadSnapshot 且原状态不变。

硬约束：批准时的状态迁移、尝试扣减与凭据签发必须原子完成，同一挑战的并发批准只有一个成功（并发/原子）；挑战按设备唯一、新挑战取代旧挑战，顺序不可颠倒（幂等/顺序）；尝试次数与待处理挑战数都有上限，达到后失败关闭（上限/预算）；快照恢复后尝试次数、挑战状态与凭据一次性结论必须与保存时一致（快照/恢复）。

请一并说明同一挑战并发批准的凭据数量、错误数字逐步耗尽尝试的返回序列，以及凭据二次使用与到期后的结果。

## 运行方式

```bash
go test ./...
```
