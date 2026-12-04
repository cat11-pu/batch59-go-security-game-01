# batch59-go-game-render-03

模块路径：`gsb/batch59-go-game-render-03`
包名：`task`
实现文件：`transient_target_pool.go`
用例目录：`tests/`

## 题面

帧内显存超限时，渲染结果仍写入了部分通道：预算检查发生在占用之后，失败帧留下半套目标；另一个事故是两个存活期重叠的通道拿到同一块缓冲，后一通道覆盖了前一通道的数据。范围是 `gsb/batch59-go-game-render-03` 的 `transient_target_pool.go`，包名 `task`，核心类型 `TransientTargetPool`，负责通道声明、目标存活期、物理槽复用与整帧字节预算。公开接口：
NewTransientTargetPool(budgetBytes int) *TransientTargetPool
BudgetBytes() int
BeginFrame(frame uint64) error
DeclarePass(name string, writes []TargetSpec, reads []string) error
PlanFrame() (FramePlan, error)
Acquire(passName, label string) (TargetLease, error)
Release(lease TargetLease) error
EndFrame() error
AbortFrame() error
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() PoolStats

需要落地的行为：
1. BeginFrame 在没有活动帧时开帧，帧号必须严格大于上次完成的帧号，否则返回 ErrFrameOrder；已有活动帧时再次开帧返回 ErrFrameActive。
2. DeclarePass 只能在活动帧内调用，通道名非空且在本帧唯一；写入目标的编号非空、字节数大于零、格式非空、采样数大于零，否则返回 ErrInvalidSpec；同一目标编号跨通道重复返回 ErrDuplicateTarget，通道名重复返回 ErrDuplicatePass。
3. 读取列表只能引用更早通道写入的目标，引用未知目标或本通道刚写入的目标返回 ErrUnknownTarget；读取列表中的重复项按一次计算。
4. 目标存活期从写入通道开始，到最后一次读取它的通道结束；从未被读取的目标在写入通道结束后的下一通道才可复用；存活期重叠的目标不得共用物理槽。
5. PlanFrame 按通道声明顺序放置目标；字节数、格式、采样数完全相同的空闲槽可以复用，选择槽号最小的一个；没有可用槽时新建槽。结果包含每个写入的通道、编号、槽号、字节数、格式、采样数与是否复用。
6. 每帧同时存活的字节数峰值为 PeakBytes，复用次数为 Reused；相同声明重复计算必须得到相同的槽号与放置顺序。
7. 新建槽会超过字节预算时，先按槽号从大到小淘汰本次计划中已空闲的槽；仍不足则返回 ErrBudgetExceeded，计划失败时槽表保持本次计划前的状态，不得留下半个占用。
8. 每帧只能成功计划一次，重复调用返回 ErrPlanAlreadyBuilt；没有活动帧时调用返回 ErrNoActiveFrame；没有通道的空计划也是合法结果。
9. Acquire 只为已计划通道的写入目标生成租约，租约包含租约编号、通道、目标编号、槽号与代次；同一通道同一目标重复获取返回 ErrLeaseExists，未知目标或错误通道返回 ErrUnknownTarget。
10. Release 只接受尚未释放的租约，重复释放或未知租约返回 ErrStaleLease；EndFrame 在仍有未释放租约时返回 ErrOutstandingLease，且不改变帧状态。
11. EndFrame 需要本帧已有成功计划，完成后所有物理槽回到空闲、帧计数加一；AbortFrame 在活动帧内放弃本帧且不计入完成数，两者都清空本帧声明。
12. 快照只能在两帧之间调用，活动帧内调用返回 ErrFrameActive；快照覆盖上次完成帧号、物理槽表与统计，恢复是整体替换，损坏载荷返回 ErrBadSnapshot 且原状态不变；恢复后的帧号必须延续，后续帧号仍需大于它。

硬约束：通道顺序与槽号选择确定，相同声明得到相同计划；整帧占用受字节预算约束，失败必须原子；租约与完成帧的推进必须线性化，并发开帧只能有一个成功；快照恢复后槽表、帧号与统计一致。随实现给出四组数据：两个存活期不重叠目标的槽号、两个重叠目标的槽号、预算不足后的槽表与统计、快照恢复前后的帧号与槽表；同时报告并发开帧的成功次数。

## 运行方式

```bash
go test ./...
```
