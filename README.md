# batch59-go-game-dev-06

游戏、图形与多媒体 / 游戏开发

## 题面

对局服务在高峰期出现一种很难复现的错配：同一个编队在同一轮推进里被写进两场对局，另一些已经取消的编队却仍被算进候选，导致开局人数不足。排查发现，撮合推进把“读候选、比较评分、写对局”拆成了多个步骤，评分带宽又按真实时间而不是逻辑帧放宽，慢速补帧时两个编队被重复选中。范围是 gsb/batch59-go-game-dev-06 的 match_pairing_arbiter.go，包名 task，核心类型 MatchPairingArbiter，负责维护待配编队、按逻辑帧放宽评分带宽、在每轮名额内成立对局，并给出可恢复的撮合记录。配置由 Config 提供，包含基础带宽、每帧放宽步长、带宽封顶、待配名额、每轮撮合名额与待配过期界限。

公开接口：NewMatchPairingArbiter(cfg Config) *MatchPairingArbiter；Enter(playerID string, mmr, squadSize int, roles RoleMask, tick int64) error；Cancel(playerID string) error；Advance(tick int64) ([]Match, error)；Waiting(playerID string) (Entry, bool)；WaitingCount() int；MatchByID(id string) (Match, bool)；Snapshot() Snapshot；Restore(s Snapshot) error；Stats() Stats；LastTick() int64；SetMaxWaitTicks(n int) error。

故障与边界：
1. 玩家标识为空、编队人数不在 1 到 4、职责位为空或含未知位时拒绝进入，待配集不变。
2. 同一玩家已在待配集时再次进入要返回已待配错误，不能生成第二个条目。
3. 待配名额按编队数计算，达到名额后新进入返回名额已满，且原有条目与计数不变。
4. 每轮推进的帧号必须严格大于上一轮，相同或回退都拒绝，且不成立任何对局。
5. 进入时评分带宽等于基础带宽，之后每经过一个逻辑帧增加一个步长，达到封顶后不再增加。
6. 两个编队人数之和不超过 6，且两边职责合起来覆盖前排、治疗与输出，才允许成立对局。
7. 同一轮内按入列帧升序、再按玩家标识升序扫描；每个编队只尝试与它后面第一个满足条件的编队配对。
8. 成立对局时两个编队同时移出待配集，对局标识按轮次内顺序单调生成，任一步失败都不能只移走一个。
9. 待配时长超过过期界限的编队在撮合前清退，清退数量计入统计，且不再参与本轮配对。
10. 取消只对仍在待配的编队生效；取消后重复取消返回未待配，未知玩家返回不存在，已成立对局的编队不可取消。
11. 每轮最多成立配置给定的对局数，达到名额后本轮剩余编队保持待配，留给后续帧。
12. 快照要包含待配条目、已成立对局、最近帧号、下一个对局序号与全部计数；恢复空对局列表或倒退序号要拒绝。

硬约束：同一轮配对是原子的，两个编队要么一起移出并写入对局，要么都不变；推进帧号与对局序号提供确定性顺序；待配名额、每轮名额和带宽封顶都是硬上限；快照恢复后查询结果与计数必须与导出时一致。

交付：交回撮合推进的确定性说明、名额与带宽边界的自测数据，以及在项目根目录运行全部测试的结果；不得修改测试、跳过测试或按固定输入写死，只做本地实现。

## 运行方式

在模块根目录执行：

```bash
go test ./...
```

- 模块路径：`gsb/batch59-go-game-dev-06`
- 根包：`package task`
- 核心类型：`MatchPairingArbiter`
- 源文件：`match_pairing_arbiter.go`
- 测试目录：`tests/`
