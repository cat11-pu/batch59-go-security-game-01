# batch59-go-game-dev-20

模块路径：`gsb/batch59-go-game-dev-20`
包名：`task`
实现文件：`interest_replication_board.go`
用例目录：`tests/`

## 题面

大世界同步里，实体在进入半径与保留半径之间来回移动时，接收端同一帧收到进入又收到离开，画面反复闪烁；另一个区域单帧需要提交的进入事件超过预算后，剩余事件被直接丢弃，下一帧再也不补。范围是模块 `gsb/batch59-go-game-dev-20` 的文件 `interest_replication_board.go`，包名 `task`，核心类型 `InterestReplicationBoard`，负责观察者与实体登记、迟滞可见集合、逐帧事件定序和预算提交。

公开接口：
NewInterestReplicationBoard(cfg InterestConfig) *InterestReplicationBoard
Config() InterestConfig
AddObserver(observer InterestObserver) error
RemoveObserver(observerID string) error
MoveObserver(observerID string, pos Vec2) error
Observer(observerID string) (InterestObserver, bool)
AddEntity(entity InterestEntity) error
RemoveEntity(entityID string) error
MoveEntity(entityID string, pos Vec2) error
Entity(entityID string) (InterestEntity, bool)
CommitFrame(frame uint64) ([]InterestEvent, error)
Visible(observerID string) []string
Stats() InterestStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 观察者标识非空；重复返回 ErrObserverExists，总数达到上限返回 ErrObserverLimit；查询返回副本，外部改写坐标不影响内部记录。
2. 移除观察者立即丢弃其已提交可见集合且不产生离开事件；移动未知观察者或移除未知观察者都返回 ErrObserverNotFound。
3. 实体标识非空；重复返回 ErrEntityExists，总数达到上限返回 ErrEntityLimit；查询返回副本，含活跃标记。
4. 移除实体只把记录置为非活跃并保留，未知标识返回 ErrEntityNotFound；移动未知实体同样返回 ErrEntityNotFound，非活跃实体不再产生进入转换。
5. 实体与观察者的平方距离不超过进入半径且当前不可见时产生进入转换，距离恰好等于进入半径仍算进入；已在可见集合中的实体不会重复进入。
6. 已可见实体在平方距离不超过保留半径时保持可见，只有超过保留半径才产生离开转换；保留半径必须不小于进入半径，迟滞带内移动不产生事件。
7. 离开后再次进入半径内可以重新产生进入转换；同一帧内先靠近再退到保留半径外，只按提交时的最终位置判定，不补发中间进入事件。
8. 事件在全部观察者之间按观察者标识升序、进入事件先于离开事件、优先级从高到低、平方距离从小到大、实体标识字典序升序排列。
9. 每帧只应用排序后的前若干条事件，其余转换不丢弃，下一帧按当时位置重新计算；预算为零时提交成功但不应用任何转换。
10. 提交帧小于上次提交帧返回 ErrFrameRegression 且状态不变；等于上次帧不重复结算也不产生事件；只有严格前进才生成新事件。
11. 移除实体后，仍把它放在可见集合中的观察者要收到离开事件；事件包含帧号、观察者、实体、类别、优先级和平方距离。
12. 快照包含观察者、实体、每个观察者的已提交可见集合、上次提交帧和累计事件数；恢复后继续提交与未中断一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变；并发提交同一帧只能有一个调用应用事件。

硬约束：进入与离开由双半径迟滞唯一决定，事件按固定全序提交（确定性/帧序）；每帧事件数和观察者、实体数都有上限，满时保留转换而不是丢弃（上限/预算）；同一帧的可见集合更新与事件计数原子完成（并发/原子）；快照保留已提交关系与上次帧号（快照/恢复）。

请交回迟滞带内移动两帧的事件数、四个进入事件在预算为二时的跨帧提交结果，以及移除实体后仍可见观察者的离开事件。

## 运行方式

```bash
go test ./...
```
