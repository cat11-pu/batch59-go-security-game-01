# batch59-go-game-dev-03

模块路径：`gsb/batch59-go-game-dev-03`
包名：`task`
实现文件：`interest_grid_arbiter.go`
用例目录：`tests/`

## 题面

视野边缘的实体在相邻两帧反复进入和离开，表现层不断创建和销毁同一个对象；事件高峰时一帧要发的进出消息远超预算，部分实体被永久漏掉，另一些顺序颠倒。范围是 `gsb/batch59-go-game-dev-03` 的 `interest_grid_arbiter.go`，包名 `task`，核心类型 `InterestGridArbiter`，负责观察者与实体的位置、可见关系、迟滞判定以及按帧分发的进出事件。公开接口：
NewInterestGridArbiter(cfg GridConfig) *InterestGridArbiter
Config() GridConfig
AddObserver(id string, x, y float64) error
MoveObserver(id string, x, y float64) error
RemoveObserver(id string) error
AddEntity(id string, x, y float64) error
MoveEntity(id string, x, y float64) error
RemoveEntity(id string) error
AdvanceFrame(frame uint64) ([]InterestEvent, error)
Visible(observerID string) ([]string, error)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() GridStats

需要落地的行为：
1. AddObserver 与 AddEntity 要求编号非空、坐标有限且编号在各自集合内唯一，重复登记返回 ErrObserverExists 或 ErrEntityExists，空编号或非有限坐标返回 ErrInvalidObserver 或 ErrInvalidEntity。
2. MoveObserver 与 MoveEntity 只作用于已登记编号，未知编号返回 ErrObserverNotFound 或 ErrEntityNotFound；移动到原坐标视为成功且不产生事件；RemoveObserver 与 RemoveEntity 对未知编号同样返回对应错误。
3. 观察者与实体距离小于等于 ViewRadius 时建立可见关系并产生进入事件；距离大于 ViewRadius 时即使还在迟滞区间内也不产生进入事件。
4. 已可见关系在距离大于 ViewRadius 加 Hysteresis 时才产生离开事件；距离恰好等于两者之和时保持可见；迟滞区间内来回移动不得产生任何事件。
5. AdvanceFrame 的帧号必须严格大于上次成功推进的帧号，否则返回 ErrFrameOrder；并发推进同一帧号只能有一个调用成功，其余返回 ErrFrameOrder。
6. 每帧新计算的进入与离开事件按观察者编号升序、同一观察者内按实体编号升序排列，同一观察者与实体在同一帧最多一个事件。
7. 每帧最多发出 MaxEventsPerFrame 条事件；先清空已有待发事件，再计算新差异；超出预算的事件按原顺序保留到后续帧，预算为零或负数时推进返回 ErrInvalidConfig。
8. 待发事件记录的是决定时的帧号与方向，除编号被移除外，后续移动或坐标变化不得修改或取消已经暂存的事件；待发事件全部清空后才重新计算差异。
9. RemoveObserver 为当前可见的每个实体暂存离开事件、作废该观察者尚未发出的进入事件，并立即清空其可见集；RemoveEntity 为当前可见的每个观察者暂存离开事件并作废该实体尚未发出的进入事件；同一对观察者与实体的待发离开事件只保留一条；被移除的编号在待发移除事件清空前不得重新登记，否则返回 ErrPendingRemoval。
10. Visible 返回该观察者当前可见实体编号的升序副本，未登记的观察者返回 ErrObserverNotFound；调用方修改返回值不得影响内部状态。
11. 快照覆盖观察者与实体坐标、可见集合、待发事件及其帧号、上次推进帧号与统计；恢复是整体替换，恢复后的帧号必须保持，后续帧号仍需大于它；损坏载荷返回 ErrBadSnapshot 且原状态不变。

硬约束：事件按帧号推进且顺序确定，同一帧不接受第二次推进；每帧事件受上限约束，超出部分跨帧保序；移除与可见集更新原子完成；快照恢复后待发事件与帧号一致。结果按四项核对：半径边界与迟滞边界的进出结论、超过预算后连续两帧的事件与可见集、移除后重新登记被拒的错误码、快照恢复后待发事件的补发顺序；并报告并发推进同一帧号的成功次数。

## 运行方式

```bash
go test ./...
```
