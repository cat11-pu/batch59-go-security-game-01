# batch59-go-game-render-05

模块路径：`gsb/batch59-go-game-render-05`
包名：`task`
实现文件：`dynamic_resolution_governor.go`
用例目录：`tests/`

## 题面

镜头切换和过场播放期间动态分辨率出现连续抖动：一帧超过渲染预算就缩小，下一帧回到预算内又放大，画面在同一段场景里反复跳变；连续多帧超预算却只缩小一步，帧时间继续恶化；冻结期间仍在改缩放；历史记录无限增长，回放时无法解释某帧为什么切换。范围是 `gsb/batch59-go-game-render-05` 的 `dynamic_resolution_governor.go`，包名 `task`，核心类型 `DynamicResolutionGovernor`，负责按逻辑帧采样、缩放步进、滞回窗口、冻结与历史记录。公开接口：
NewDynamicResolutionGovernor(cfg ResolutionConfig) (*DynamicResolutionGovernor, error)
Config() ResolutionConfig
Submit(sample FrameSample) (Adjustment, error)
Current() ResolutionState
EffectiveSize(width, height int) (int, int, error)
Freeze(frame uint64) error
Resume(frame uint64) error
SetBudget(micros int64) error
Reset(frame uint64) error
History() []Adjustment
WindowUsage() int
FrameCount() int
Stats() ResolutionStats
Snapshot() ([]byte, error)
Restore(data []byte) error
需要落地的行为：
1. 最小与最大缩放百分比、步长、帧预算、升降所需连续帧数、滚动窗口、窗口内变更次数与历史上限必须自洽：最小小于最大、最大不超过 100、步长为正且能整除区间、预算与连续帧数为正，否则构造失败返回 ErrInvalidConfig。
2. Submit 要求帧号为正、渲染耗时为非负，否则 ErrInvalidSample；帧号必须严格大于上一帧，重复或回退返回 ErrFrameOrder 且不推进任何状态。
3. 缩放从最大百分比开始，只允许落在最小到最大之间、按步长递进的取值上；每次实际变更只走一步，到达边界后保持在边界。
4. 渲染耗时超过预算连续达到下调帧数才下调一步，未达连续帧数的单帧只记录；出现既不过预算也不满足宽松条件的样本会同时清空升降连续计数。
5. 渲染耗时不超过预算四分之三连续达到上调帧数才上调一步；升降不能在同一帧同时发生，上调后连续计数清零，避免下一帧继续上跳。
6. 单帧渲染耗时超过预算两倍时走紧急路径，直接落到最小百分比；该路径不受普通连续帧数约束，但仍占用窗口变更额度。
7. 滚动窗口按帧号计算：窗口内实际变更次数达到上限后不再变更，返回原因为 window-budget，未变更时不得清空已积累的连续计数。
8. Freeze 之后提交的样本只累计冻结帧数并返回 frozen，不改变缩放与连续计数；Resume 要求当前处于冻结态，解冻后升降连续计数从零重算；未冻结时 Resume 返回 ErrNotFrozen。
9. SetBudget 只能下调或保持，上调返回 ErrBudgetIncrease，非正预算返回 ErrInvalidConfig；预算变化只影响后续帧。
10. EffectiveSize 按百分比对宽高向下取整且至少为 1，宽高非正返回 ErrInvalidSize；Reset 把缩放恢复到最大、清空连续计数、窗口与历史并推进帧号。
11. 历史只保留最近若干次实际变更，超过上限时丢弃最旧记录；快照覆盖缩放、最后帧号、冻结态、连续计数、窗口内变更帧、历史、当前预算与计数器，损坏载荷返回 ErrBadSnapshot 且状态不变；并发提交同一帧只能有一个成功。
必须同时满足：帧号严格递增、升降结果确定（确定性/帧序）；窗口变更次数与历史条数都有硬上限（上限/预算）；快照恢复保留预算与历史（快照/恢复）；并发提交同一帧原子完成（并发/原子）。交回一次连续超预算后的缩放步进、一次窗口额度用尽的返回原因和一次冻结前后的变更次数；测试文件保持原样。

## 运行方式

```bash
go test ./...
```
