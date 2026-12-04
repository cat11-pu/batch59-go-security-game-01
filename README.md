# batch59-go-game-render-01

- 领域：游戏、图形与多媒体
- 子方向：图形渲染
- 模块路径：gsb/batch59-go-game-render-01
- 根包：task
- 题面文件：decal_projection_budget.go

## 题面

一次镜头切换后，同一接收面上的贴花数量突然超出预期，已经进入淡出的贴花仍按新贴花继续占用绘制名额，导致后提交的高优先级贴花整帧没有出现；移除请求重发时又被当成一次新的移除，状态记录里出现两份退役结论。范围是 gsb/batch59-go-game-render-01 的 decal_projection_budget.go，包名 task，核心类型 DecalProjectionBudget，职责是贴花登记、帧计划、淡出退役、移除幂等与快照恢复。

公开接口：NewDecalProjectionBudget(perReceiverCap, frameBudget int) *DecalProjectionBudget；Submit(req DecalRequest) (string, error)；Remove(id, requestID string) error；BeginFrame(tick int64) (FramePlan, error)；PlanFor(receiverID string) []DecalRef；State(id string) (DecalState, error)；SetBudget(perReceiverCap, frameBudget int) error；Tracked() int；Snapshot() Snapshot；Restore(s Snapshot) error。

每条贴花只属于一个接收面，层号表示绘制先后，数值越小越先绘制，优先级只在同一层内比较。帧推进是唯一改变状态的入口，查询接口只返回当前结果，不触发迁移；同一帧内重复推进按帧号回退处理。贴花编号由调用方给出，模块不生成也不复用编号。

行为与边界：
1. 提交要求编号唯一、接收面编号非空、层号在零到三之间、优先级非负、存活期大于零、淡出期非负；不满足拒绝且不登记，层号或优先级超出范围走同一拒绝路径。
2. 贴花在出生帧之前保持待生效，不参与绘制；出生帧等于当前帧时当帧生效，到达出生帧的第一次帧推进才开始参与计划。
3. 帧号必须严格递增；回退或重复的帧号拒绝，当前帧计划保持不变，最后帧号也不更新。
4. 生效后在出生帧加存活期的帧转入淡出；淡出期间仍参与绘制并占用名额，淡出起点只记录一次。
5. 淡出期结束的帧转为退役，不再参与绘制，也不再占用名额；退役后查询仍返回退役状态。
6. 每个接收面每帧最多选 perReceiverCap 条；候选按层号升序、优先级降序、编号升序排列，同层同优先级再按编号升序。
7. 所有接收面共享 frameBudget，接收面按编号升序依次取用；额度用尽后其余接收面本帧为空，未入选数量计入 skipped，接收面的处理与查询顺序一致。
8. 已退役编号不能再次提交；同一编号重复提交拒绝，提交失败不占用任何名额。
9. 移除要求请求号；同一请求号重复移除为无操作；不同请求号移除已退役编号拒绝，请求号记录先于状态判定。
10. 预算调整只影响后续帧，不追溯已经生成的帧计划，也不改变已登记贴花的存活期。
11. 快照包含贴花状态、最后帧号、存活起点与淡出起点；恢复时校验版本，版本不符拒绝，恢复后不重放上一帧计划。
12. 帧计划只依赖传入帧号与登记顺序，不使用系统时钟，也不依赖真实图形设备；相同帧号序列必须得到相同计划与跳过数。

硬约束：确定性/帧序（严格递增帧号与固定排序键）；上限/预算（每接收面上限与全局帧预算）；幂等/顺序（移除请求号与退役判定）；快照/恢复（状态与帧号）。

验收：交回 DecalProjectionBudget 的逐帧计划、跳过计数和移除重放结果，计划要能只凭帧号序列与登记顺序复现，随题测试全部通过；不得修改测试或按固定输入写死，只做本地实现并只使用标准库。

## 运行

```bash
cd batch59-go-game-render-01
go test ./...
```

测试目录为 tests，包名 task，通过 impl 别名导入模块路径。只使用标准库。
