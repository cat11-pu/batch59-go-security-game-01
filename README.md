# batch59-go-game-dev-11

模块路径：`gsb/batch59-go-game-dev-11`
包名：`task`
实现文件：`cast_channel_arbiter.go`
用例目录：`tests/`

## 题面

副本战斗的施法记录出现三类偏差：同一施法者在引导未结束时再次提交施法会顶掉当前引导，被控制打断后冷却仍被启动，引导期间获得的增益又改写了已经锁定的伤害数值。范围是 gsb/batch59-go-game-dev-11 的 cast_channel_arbiter.go，包名 task，核心类型 CastChannelArbiter，负责技能定义、施法开始、前摇与引导段推进、打断裁决、位移与目标死亡处理、冷却记录、资源扣除与返还、快照恢复和统计。

公开接口：NewCastChannelArbiter() *CastChannelArbiter；RegisterAbility(spec CastSpec) error；SetResource(caster int, amount int64) error；ResourceOf(caster int) (int64, error)；SetPower(caster int, power int64) error；SetTargetAlive(target int, alive bool) error；BeginCast(caster, target int, ability string, tick int64) (CastState, error)；AdvanceTick(tick int64) ([]CastEvent, error)；Interrupt(caster int, strength int64, tick int64) (CastEvent, error)；NotifyMove(caster int, distance int, tick int64) error；Cancel(caster int, tick int64) error；StateOf(caster int) (CastState, error)；Snapshot() (CastSnapshot, error)；Restore(s CastSnapshot) error；Stats() (CastStats, error)。

行为与边界：
1. 技能登记要求名称非空，前摇段数、引导段数、消耗和冷却都不得为负；存在引导段时引导间隔必须为正；重复登记同一技能拒绝。
2. 施法开始时施法者不得已有进行中的施法，目标必须存活，技能必须已登记且冷却已到期；任一条件不满足整次拒绝。
3. 消耗在开始施法时立即从施法者资源中扣除，资源不足时拒绝；取消若发生在第一段引导之前则返还消耗，打断与完成都不返还。
4. 逻辑 tick 只能前进，不得回退；同一 tick 重复推进不重复产生事件，也不重复结算。
5. 前摇按 tick 推进，达到开始 tick 加前摇段数时结束；没有引导段的技能在此时直接完成并产生 completed 事件。
6. 引导段每隔固定 tick 数产生一次 channel 事件，最后一段产生后完成；一次推进跨过多段时按顺序补齐，不得跳过中间段。
7. 打断在强度为正时生效：可打断施法立即结束并产生 interrupted 事件；不可打断施法产生 resisted 事件且状态不变；没有进行中的施法时报错。
8. 位移距离大于 0 会打断可打断施法；目标死亡会打断所有以该目标为对象且可打断的施法；不可打断施法不受这两类影响。
9. 冷却只在施法完成后启动，打断和取消都不启动；冷却按施法者与技能分别记录，到期前再次开始该技能拒绝。
10. 开始施法时快照施法者的战力、目标与技能，引导事件的数值按快照战力计算，之后调用 SetPower 不改变当前施法。
11. Snapshot 导出当前 tick、进行中的施法、冷却、资源、目标存活与统计；Restore 整体替换，非法快照不改状态；恢复后进行中的施法与冷却继续有效。
12. 同一施法者的开始、推进、打断、取消与快照在同一临界区完成；同一 tick 内事件顺序固定为打断先于推进、引导事件先于完成事件；Stats 统计开始、完成、打断、取消与引导段数。

硬约束：确定性/帧序（同一输入与 tick 产生相同事件序列）；并发与原子（同一施法者只允许一个状态迁移成功）；快照与恢复（整体替换且失败不改状态）；上限与预算（消耗、资源与冷却共同约束施法）。

盲区提醒：快照战力在引导期间不随后续增益变化；同一 tick 内打断与完成同时发生时中断优先且不产生完成事件；完成事件一旦产生，目标随后死亡也不回溯改写。

验收：交回可构建的模块与测试，全部用例通过；不得修改用例、跳过或按固定输入写死；帧序事件、打断并发和快照恢复自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
