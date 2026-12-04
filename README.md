# batch59-go-game-dev-08

对局服务器在一次高延迟对局里把已经躲在掩体后的目标判成命中，同一发子弹因为客户端重复上报被结算两次；射手用超出回看范围的历史帧仍然打中；目标被移除后同编号重新登记，旧历史姿势却继续参与判定。需要在模块 `gsb/batch59-go-game-dev-08` 的文件 `hit_rewind_arbiter.go` 中实现包名 `task`、核心类型 `HitRewindArbiter` 的命中回看裁决器，按服务端帧保存目标姿态，只在有限历史窗口内用客户端帧复现命中。

公开接口：
NewHitRewindArbiter(cfg RewindConfig) (*HitRewindArbiter, error)
Config() RewindConfig
RegisterTarget(spec TargetSpec) error
RemoveTarget(targetID string) error
TargetInfo(targetID string) (TargetInfo, bool)
RecordPose(pose Pose) error
AdvanceTick(tick uint64) (int, error)
CurrentTick() uint64
ResolveShot(shot Shot) (ShotResult, error)
ShotInfo(shotID string) (ShotResult, bool)
HistoryDepth(targetID string) int
Stats() RewindStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置中的最大回看帧数、历史帧数、目标数上限与每帧射击上限都必须为正，且历史帧数必须大于最大回看帧数，否则构造返回 ErrBadConfig。
2. RegisterTarget 要求目标标识非空且半径大于零，否则返回 ErrInvalidRequest；重复登记返回 ErrTargetExists；超过目标数上限返回 ErrTargetBudget。
3. RemoveTarget 删除目标及其全部历史姿态，未知目标返回 ErrUnknownTarget；删除后同编号可以重新登记，历史从空开始。
4. RecordPose 要求目标存在、帧号大于零且不大于当前帧，否则分别返回 ErrUnknownTarget、ErrInvalidRequest 或 ErrFutureTick；同一目标同一帧重复写入返回 ErrPoseExists。
5. 帧号早于当前帧减去历史帧数的姿态拒绝写入并返回 ErrPoseExpired；AdvanceTick 只接受不小于当前帧的帧号，倒退返回 ErrTickRegress。
6. AdvanceTick 清理早于保留下界的姿态并返回清理条数；清理后保留帧数由 HistoryDepth 反映，当前帧由 CurrentTick 返回。
7. ResolveShot 要求射击编号、射手标识与目标标识非空，目标存在，服务端帧等于当前帧，客户端帧不大于服务端帧，否则返回相应错误。
8. 服务端帧减去客户端帧超过最大回看帧数返回 ErrRewindBudget；同一服务端帧已经结算的射击数达到每帧上限返回 ErrShotBudget。
9. 相同射击编号与完全相同内容重复提交是幂等的，返回第一次结果且不重复计数；相同编号但任一字段不同返回 ErrShotConflict。
10. 按客户端帧精确查找目标姿态；找不到姿态返回 ErrNoHistory，不得回退到最新姿态或当前姿态。
11. 姿态存在时按距离判定：距离小于等于半径且姿态可见为 hit；姿态不可见为 miss 且原因为 occluded；距离超出半径为 miss 且原因为 distance。
12. 已结算射击编号进入终态，ShotInfo 返回副本；Stats 返回目标数、姿态数、已结算射击数、命中数、未命中数、清理数与拒绝数；快照要保留目标、姿态、射击结果、当前帧与统计，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一射击编号只能结算一次，命中判定与结果写入必须在同一步完成（并发/原子）；历史姿态按帧号有序保留并有固定上界，超过上界的旧姿态必须清理（确定性/帧序）；回看范围与每帧射击数都是硬上限，超限拒绝而不是延长窗口（上限/预算）；快照恢复后不得丢失已结算射击或把旧姿态带入新目标（快照/恢复）。

请交回一次边界回看的命中距离与结论、同一射击编号重复上报的结算次数，以及跨帧清理前后的历史帧数对照。

## 运行方式

```
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径：`gsb/batch59-go-game-dev-08`

包名：`task`
