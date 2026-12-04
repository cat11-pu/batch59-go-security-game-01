# batch59-go-game-other-01

- 领域：游戏、图形与多媒体
- 子方向：其他
- 模块路径：gsb/batch59-go-game-other-01
- 根包：task
- 题面文件：tutorial_flow_gate.go

## 题面

新玩家在教学第一步完成后，第二步和第三步同时被点亮，其中一步还能在未完成前置的情况下直接开始；重置教学后旧的请求号仍被当成已完成，重新开始第一步没有任何效果。范围是 gsb/batch59-go-game-other-01 的 tutorial_flow_gate.go，包名 task，核心类型 TutorialFlowGate，职责是步骤前置图、进行中状态、跳过与放弃、重置和快照恢复。

公开接口：NewTutorialFlowGate(steps []StepSpec) (*TutorialFlowGate, error)；Step(id string) (StepView, error)；Start(stepID, requestID string) (StartResult, error)；Complete(stepID, requestID string) (CompleteResult, error)；Skip(stepID, requestID string) (SkipResult, error)；Abandon(stepID, requestID string) error；Available() []string；Progress() Progress；Reset(requestID string) error；Snapshot() Snapshot；Restore(s Snapshot) error。

步骤定义在构造时一次性冻结，运行期不能增删步骤；可选表示允许跳过，允许跳过表示该步可以不走完成路径。步骤状态只由开始、完成、跳过、放弃、重置五个入口改变，查询接口不改变状态；进行中步骤被放弃后不保留部分进度。

行为与边界：
1. 步骤编号唯一且非空，前置必须存在，前置图不得成环；前置列表允许为空但不得自引用，非法定义在构造时拒绝。
2. 初始只有无前置的步骤可用，其余锁定；初始可用集合只包含根步骤，可用列表按步骤编号升序返回。
3. 同一时刻最多一个进行中步骤；已有进行中步骤时开始另一步拒绝，进行中步骤未结束前不能开始下一步。
4. 开始只允许可用步骤；请求号为空拒绝，开始记录请求号，同一请求重复提交返回重放，不重复改变状态。
5. 完成只允许进行中步骤；完成后该步为已完成，满足前置的后继转为可用，后继可用只在其全部前置完成或跳过后成立。
6. 完成请求号幂等；重复完成返回重放，不重复解锁后继，重放不增加统计计数。
7. 跳过只允许可选且允许跳过的可用步骤；跳过后该步视为已满足前置，但自身不能再次开始或完成，也不触发完成类结果。
8. 放弃只允许进行中步骤，回到可用；同一放弃请求重复提交为无操作，放弃后可重新开始。
9. 重置清空所有步骤状态与请求记录，回到初始可用集合；同一重置请求重复提交为无操作，重置同时结束进行中步骤。
10. 快照包含各步状态、进行中步骤与请求记录；恢复时校验版本，版本不符拒绝，恢复后进度与可用集合必须一致。
11. 所有迁移只依赖调用顺序，不使用系统时钟；相同调用序列必须得到相同状态、可用列表与重放结论。

硬约束：幂等/顺序（请求号去重与前置图定序）；上限/预算（同一时刻只允许一个进行中步骤）；快照/恢复（状态与请求记录）。

验收：交回 TutorialFlowGate 的步骤状态迁移、可用列表和重置后请求记录对照，状态要能只凭调用序列复现，随题测试全部通过；不得修改测试或按固定输入写死，只做本地实现并只使用标准库。

## 运行

```bash
cd batch59-go-game-other-01
go test ./...
```

测试目录为 tests，包名 task，通过 impl 别名导入模块路径。只使用标准库。
