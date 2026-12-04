# batch59-go-game-render-09

模块路径：`gsb/batch59-go-game-render-09`
包名：`task`
实现文件：`transient_alias_planner.go`
用例目录：`tests/`

## 题面

渲染帧的瞬态附件在别名复用后开始串帧：上一帧的阴影图还没被读完就交给了新的后处理目标，画面边缘出现上一帧的残影；同一批声明换一个提交顺序，槽位编号就整体漂移，回放时无法复现；槽位或单槽字节不够时，上一份可用方案还会被清空，整帧直接黑屏。请实现模块 `gsb/batch59-go-game-render-09` 中文件 `transient_alias_planner.go` 的包 `task`、核心类型 `TransientAliasPlanner`：按显式帧号收集渲染通道与瞬态附件，在固定槽位和单槽字节上限内生成稳定、可复现的别名方案。

公开接口：
NewTransientAliasPlanner(cfg Config) *TransientAliasPlanner
Config() Config
BeginFrame(frame uint64) error
Frame() uint64
DeclarePass(passID string, order int) error
DeclareAttachment(attID string, bytes int, firstPass, lastPass string) error
Build() (PlanSummary, error)
Assignment(attID string) (SlotAssignment, bool)
Aliases(slot int) []string
Slots() []SlotView
Stats() PlannerStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含槽位上限与单槽字节上限；任一上限非正时，帧推进、声明与构建返回 ErrInvalidConfig，且不留下半成品状态。初始帧号为 0，帧号只在显式推进时变化。
2. BeginFrame 只接受更大的帧号，回退返回 ErrFrameOrder；新帧清空上一帧的通道、附件与指派。相同帧号再次调用是无操作，既不清空已声明内容也不重置已构建标记。
3. 通道标识非空且序号非负，空标识或负序号返回 ErrInvalidPass，重复标识返回 ErrPassExists；声明顺序不决定最终优先级。
4. 附件标识非空、字节数非负且不超过单槽上限、首尾通道都已声明、首通道序号不大于尾通道序号；违反分别返回 ErrInvalidAttachment、ErrSlotBytes、ErrPassNotFound、ErrPassRange。
5. 附件标识在当前帧内唯一，重复声明返回 ErrAttachmentExists；构建完成后再声明通道或附件返回 ErrFrameSealed，必须进入新帧才能继续。
6. 构建按首通道序号升序、字节数降序、附件标识升序处理附件；每个附件放入编号最小且与槽内已有附件的通道区间都不相交的槽位，区间按首尾包含计算重叠。
7. 两个通道序号相同时，按通道标识字典序确定先后；跨这两个通道的附件视为与两者都重叠。该定序只影响重叠判断，不改变对外返回的通道标识。
8. 槽位用尽返回 ErrSlotBudget；单槽字节在声明阶段就拒绝。构建失败是原子的：上一次成功构建的指派继续可读，不得被清空或部分覆盖，失败次数照常累计。
9. 同一帧重复调用 Build 返回与首次完全相同的摘要，不重新计算，也不重复累计构建次数；摘要包含附件数、使用槽位数、被别名复用数与全部槽位峰值之和。
10. 每个槽位的峰值字节取该槽内所有附件字节数的最大值；Aliases 按首通道序号、附件标识升序返回，Slots 只返回已使用槽位并按编号升序。
11. 统计包含已推进帧数、成功构建次数、失败次数、当前帧附件数与别名复用数；帧推进、构建成功与失败的分界必须与返回结果一致。
12. 快照覆盖当前帧、通道、附件、指派、构建标记与统计；恢复为整体替换，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：相同声明集合无论提交顺序如何，都必须得到相同的槽位指派与摘要；构建失败必须整体回退并保留上一份成功方案；槽位与单槽字节两个上限都不能被绕过；快照恢复后的构建结论必须与恢复前一致。

验收：交回一份两帧的槽位指派对照，列出每个附件的首尾通道、占用槽位与槽位峰值，并说明一次预算不足后的旧方案保留情况；模块自带用例在本地须全数通过，不能改断言、跳过或写死固定输入，全部实现仅用标准库。

## 运行

在题包根目录执行：

```bash
go test ./...
```

模块路径为 `gsb/batch59-go-game-render-09`，根包名为 `task`。

