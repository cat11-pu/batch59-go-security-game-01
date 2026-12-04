# batch59-go-game-dev-18

模块路径：`gsb/batch59-go-game-dev-18`
包名：`task`
实现文件：`combo_command_sequencer.go`
用例目录：`tests/`

## 题面

连招训练场回放里，同一段“左、右”输入在相邻两个帧边界都被判成同一连招，结算脚本因此重复记录了一次连招完成；另有玩家的三段快连招被拆成两个短连招分别结算，长连招始终不出现。范围是模块 `gsb/batch59-go-game-dev-18` 的文件 `combo_command_sequencer.go`，包名 `task`，核心类型 `ComboCommandSequencer`，负责连招定义登记、玩家输入令牌收集、帧推进、帧边界匹配和按请求号消费。

公开接口：
NewComboCommandSequencer(cfg SequencerConfig) *ComboCommandSequencer
Config() SequencerConfig
RegisterCombo(def ComboDef) error
ComboCount() int
Submit(playerID string, frame uint64, token string) error
AdvanceTo(frame uint64) error
Frame() uint64
Match(playerID string) (ComboMatch, bool)
Consume(playerID, requestID string) (ConsumeResult, error)
ResetPlayer(playerID string)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() SequencerStats

需要落地的行为：
1. 连招标识非空，令牌序列至少两枚且每枚非空，最大帧间隔大于零且不超过配置的帧间隔上限；违反任一条件返回 ErrInvalidCombo，同一连招标识重复返回 ErrComboExists，登记总数达到上限返回 ErrComboLimit。
2. 提交要求玩家与令牌非空；帧号早于当前帧返回 ErrStaleInput 且不写入；允许提前提交当前帧之后的令牌，但在推进到对应帧之前不参与匹配。
3. 推进目标帧小于当前帧返回 ErrFrameRegression 且状态不变；等于当前帧不重新匹配；只有严格推进才重算所有玩家的就绪结果。
4. 每个玩家只保留有界令牌序列，超过上限时丢弃帧号最小、同帧下写入序号最小的令牌；统计返回的缓冲令牌数等于实际保留数。
5. 匹配只看已经到达的令牌，且连招必须落在令牌序列末尾；相邻令牌的帧差不得超过该连招的最大帧间隔，间隔恰好等于上限仍算命中。
6. 多个连招同时命中时取令牌数最多的一个；令牌数相同时按连招标识字典序取最小，不能受定义写入顺序或遍历顺序影响。
7. 就绪结果包含玩家、连招标识、每枚令牌的帧号、写入序号和评估帧；查询返回副本，外部改写不会影响后续消费。
8. 消费要求玩家与请求号非空，否则返回 ErrBadRequest；没有就绪连招返回 ErrNotReady；成功后移除构成该连招的令牌并清空就绪结果。
9. 请求号在全局消费记录中唯一；同一请求号重复提交返回原结果并标记 Duplicate，不再次移除令牌，也不增加已消费计数。
10. 消费记录达到上限后，新请求号返回 ErrConsumeBudget；已记录请求号的重放仍返回原结果，不能用淘汰旧记录的方式腾出位置。
11. 重置玩家清除该玩家的令牌与就绪连招，但不删除全局消费记录；统计中的玩家数、缓冲令牌数和已消费数按当前保留内容返回。
12. 快照包含当前帧、写入序号、连招定义、各玩家令牌与就绪结果、全局消费记录；恢复后继续推进的结果与未中断一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：帧号与写入序号决定唯一匹配顺序（确定性/帧序）；消费时的就绪判定、令牌移除和记录写入必须在同一步完成，并发消费同一连招只能有一个成功（并发/原子）；连招数、玩家令牌数、消费记录数都有上限（上限/预算）；快照按绝对帧号整体恢复（快照/恢复）。

请交回同一段输入跨两个帧边界的就绪对照、最长后缀与同长并列时的选择，以及并发消费后的剩余令牌数。

## 运行方式

```bash
go test ./...
```
