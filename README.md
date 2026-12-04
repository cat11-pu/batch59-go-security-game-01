# batch59-go-game-dev-14

模块路径：`gsb/batch59-go-game-dev-14`
包名：`task`
实现文件：`race_checkpoint_warden.go`
用例目录：`tests/`

## 题面

玩家在第三个检查点前直接穿过终点，系统仍记了一圈有效成绩；网络重连后检查点帧号与上一帧相同，也没有被判无效；一段明显短于赛道下限的路线刷新了最佳圈。根因是单圈推进没有绑定检查点顺序与帧号单调，最佳成绩也没有按玩家和赛道分开保存。

范围是 gsb/batch59-go-game-dev-14 的 race_checkpoint_warden.go，包名 task，核心类型 RaceCheckpointWarden，负责赛道定义、起圈、检查点推进、冲线结算、放弃、最佳圈与榜单查询、状态快照。所有推进只使用调用方给出的帧号，不读取系统时钟。

公开接口：
NewRaceCheckpointWarden(cfg RaceConfig) *RaceCheckpointWarden
Config() RaceConfig
DefineTrack(trackID string, checkpoints int) error
Track(trackID string) (TrackSpec, bool)
TrackCount() int
StartLap(playerID, trackID string, tick int64) (LapState, error)
CrossCheckpoint(playerID string, checkpoint int, tick int64) (CrossResult, error)
FinishLap(playerID string, tick int64) (LapResult, error)
AbandonLap(playerID string) (LapState, error)
LapStatus(playerID string) (LapState, bool)
BestLap(playerID, trackID string) (LapRecord, bool)
Leaderboard(trackID string) []LapRecord
PlayerCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 检查点上限、赛道上限、最小圈速或历史条数非正时返回 ErrInvalidConfig；赛道标识为空、检查点少于一或多于上限返回 ErrInvalidRequest。
2. 重复定义赛道返回 ErrTrackExists；超过赛道名额返回 ErrTrackQuota。赛道检查点按一基顺序计数，定义成功后不可更改。
3. 起圈要求玩家标识非空、赛道已定义、帧号非负；同一玩家已有进行中的圈返回 ErrLapActive。起圈记录起始帧、最后帧，并把待通过检查点置为一。
4. 通过检查点必须等于下一个待通过序号；跳点或回头通过返回 ErrCheckpointOutOfOrder，当前圈立即置为无效并记录原因，之后可以重新起圈。
5. 检查点帧号必须严格大于该圈最后帧；相同或回退返回 ErrTickRegression，当前圈立即无效。无效圈不更新最佳成绩，也不进入完成记录。
6. 顺序通过全部检查点后待通过序号变为检查点数加一，圈仍在进行，必须再调用冲线结算；重复通过已过的检查点按顺序错误处理。
7. 提前冲线返回 ErrLapIncomplete 并把圈置为无效；冲线帧号不大于最后帧返回 ErrTickRegression。完成圈时长按冲线帧减起圈帧计算。
8. 完成圈时长达到最小圈速才算有效；恰好等于下限也有效。有效圈只在没有历史最佳或严格快于历史最佳时成为最佳，持平保留先完成的记录。
9. 最佳成绩按玩家与赛道分别保存，互不覆盖；完成记录按玩家保留上限条数，超出时丢弃最早完成的记录，但已保存的最佳成绩不受影响。
10. 放弃进行中的圈把圈置为无效并记录原因，不更新最佳；没有进行中的圈返回 ErrNoLap。放弃后可以立即开始新圈。
11. 榜单只取该赛道每名玩家的最佳成绩，按圈速升序排列；圈速相同时按完成帧号升序，再按玩家标识字典序升序，保证顺序确定。
12. 快照覆盖赛道、进行中的圈、最佳成绩与完成记录；恢复是整体替换，恢复后进行中的圈从下一个待通过检查点继续，已通过检查点不能重放，损坏或空载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：检查点与冲线按帧号顺序推进（确定性/帧序）；最小圈速、赛道数与完成记录条数都有上限（上限/预算）；同一玩家并发冲线只有一个有效结算（并发/原子）；快照保留绝对帧号与待通过位置（快照/恢复）。

交付时给出最小圈速边界圈的判定、同一玩家两条赛道的最佳成绩，以及活动中途快照恢复后的下一检查点结论。

## 运行方式

```bash
go test ./...
```
