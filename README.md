# batch59-go-game-dev-16

模块路径：`gsb/batch59-go-game-dev-16`
包名：`task`
实现文件：`combo_chain_arbiter.go`
用例目录：`tests/`

## 题面

连招在训练场稳定，到了逐帧推进的对局里却时好时坏：同一帧的两个指令谁先被消费取决于到达顺序；取消窗口未打开时按下的下一段被直接丢弃，而不是留在输入缓冲里等待；上一段结束后的迟到指令仍被算进旧连段；输入缓冲没有上限，持续按键时占用增长。请在模块 `gsb/batch59-go-game-dev-16` 的文件 `combo_chain_arbiter.go` 中实现包名 `task`、核心类型 `ComboChainArbiter` 的连段裁决器：按逻辑帧推进，指令先进入有上限的缓冲，只有落在当前步骤取消窗口内且属于允许后续段才迁移，判定只依赖帧号、序号与登记顺序。

公开接口：
NewComboChainArbiter(cfg ComboConfig) (*ComboChainArbiter, error)
Config() ComboConfig
RegisterChain(spec ChainSpec) error
Begin(player, chainID string, frame int64) (ChainView, error)
Press(player, moveID string, frame int64, seq int64) (PressResult, error)
Advance(player string, frame int64) (AdvanceResult, error)
Current(player string) (ChainView, error)
Abort(player, reason string) error
Reset(player string)
ChainCount() int
Stats() ComboStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求缓冲条数、连段数与步骤数上限均为正，不满足返回 ErrInvalidConfig。
2. 每个步骤的起手、命中与收招帧数都不为负且三者之和为正，取消窗口偏移不小于零并小于总帧数；后续步骤标识必须在本连段内且位于当前步骤之后。
3. 连段标识非空且唯一，重复返回 ErrChainExists，达到上限返回 ErrChainBudget，非法返回 ErrInvalidChain；连段包含一至上限个步骤。
4. Begin 要求玩家标识非空，空值返回 ErrInvalidRequest；未知连段返回 ErrUnknownChain，该玩家已有进行中的连段返回 ErrChainActive；成功后第一步从该帧开始并返回步骤序号、窗口开启帧与结束帧。
5. Press 要求玩家有进行中的连段与指令属于本连段的步骤，没有连段返回 ErrNoActiveChain，未知指令返回 ErrUnknownMove；帧号不得小于上一次接受的帧号，否则返回 ErrFrameOrder。
6. 同一玩家同一帧内序号必须唯一，重复返回 ErrSequenceOrder；同帧指令按序号升序排列，与到达顺序无关。
7. 输入缓冲按条数封顶，满时返回 ErrBufferFull 且不丢弃已有条目；缓冲条目只在 Advance 处理到其帧号时才可能被消费或保留。
8. Advance 接受不小于上次推进的帧号，否则返回 ErrFrameOrder；先把缓冲中帧号不大于目标帧的条目按帧号、序号升序处理，再判定步骤时限。
9. 取消窗口按左闭右开判定；落在窗口开启前的条目留在缓冲中继续等待；落在窗口内且属于允许后续段的条目使连段前进一步，新步骤从该条目帧号开始并重算窗口与结束帧。
10. 落在窗口内但不属于允许后续段的条目被消费并记一次失误，连段不前进；迁移时早于新步骤开始帧的缓冲条目按过期移除且不计失误。
11. 步骤结束帧到达仍无条目完成迁移时，连段以步骤到期结束，只有一步的连段不会迁移；结束后到达的条目不再影响结果，Current 对已结束的玩家返回 ErrNoActiveChain。
12. Abort 立即结束进行中的连段并记录原因，重复中止或对已结束玩家返回 ErrNoActiveChain；Reset 清空连段、缓冲与失误计数且总是成功；快照覆盖连段登记、窗口帧、缓冲、失误与累计迁移数，损坏载荷返回 ErrBadSnapshot 且原状态不变。

硬约束：同一玩家的 Press 与 Advance 必须原子串行，同一帧同一序号的并发提交只有一个被接受（并发/原子）；处理顺序固定为帧号升序、同帧序号升序，与到达顺序无关（确定性/帧序）；输入缓冲条数、连段数与步骤数都有上限，满时拒绝新条目而不淘汰旧条目（上限/预算）；快照恢复后窗口帧与缓冲必须与保存时一致（快照/恢复）。

结果中要能对上同一帧两条指令的消费次序、取消窗口开启前后各一条指令的归属，以及缓冲满前后的接受计数。

## 运行方式

```bash
go test ./...
```
