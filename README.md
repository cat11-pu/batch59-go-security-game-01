# batch59-go-game-render-02

模块路径：`gsb/batch59-go-game-render-02`
包名：`task`
实现文件：`shadow_cascade_planner.go`
用例目录：`tests/`

## 题面

相机在场景里缓慢平移时，平行光阴影的边缘开始抖动，停下后边缘又稳定；把级联数从四档降到两档后，远处物体干脆丢掉了阴影，恢复四档时旧的原点又被短暂沿用。请在模块 gsb/batch59-go-game-render-02 的文件 shadow_cascade_planner.go 中实现包名 task、核心类型 ShadowCascadePlanner 的平行光阴影级联规划器，负责光源配置、视锥切分、纹素对齐、按帧发布计划与快照恢复。

公开接口：NewShadowCascadePlanner(maxCascades int) (*ShadowCascadePlanner, error)、ConfigureLight(lightID string, direction [3]float64) error、BeginFrame(frame uint64, camera CameraParams) error、Plan() (CascadePlan, error)、CascadeAt(index int) (Cascade, bool)、SetCascadeBudget(n int) error、CascadeCount() int、Snapshot() (PlannerState, error)、Restore(state PlannerState) error、Stats() PlannerStats、Reset()。CameraParams 至少包含 Near、Far、Position、Forward、Up、Right、FovY、Aspect 与 ShadowMapSize；Cascade 至少包含索引、近远距离、光源空间原点与纹素尺寸。

行为与边界：
1. 构造时最大级联数必须在 1 到 8 之间，越界返回 ErrInvalidBudget；初始预算等于该最大值，以后只能在这个范围内调整。
2. 光源方向不能是零向量，光源配置只允许在没有打开帧时进行；帧已打开时配置返回 ErrFrameOpen。
3. BeginFrame 的帧号从 1 起严格递增，重复或倒退返回 ErrFrameOrder；相机近平面必须为正，远平面必须大于近平面，FovY 在 1 到 179 度之间，Aspect 为正，ShadowMapSize 在 256 到 4096 之间，否则返回 ErrInvalidCamera。
4. 同一帧在 Plan 之前再次 BeginFrame 返回 ErrFrameOpen；没有打开帧就调用 Plan 返回 ErrNoFrame；Plan 成功后帧关闭，已发布计划只读且保持可查询。
5. 级联按相机近远平面切分，第一级近端等于相机近平面，最后一级远端等于相机远平面；级联数等于当前预算，各级距离严格递增且每级宽度为正；即使远平面只比近平面大极小值，也必须产生预算数量的正宽度级联。
6. 每级按该级远平面的视锥截面估算世界尺寸，除以不小于 ShadowMapSize 的最小 2 的幂得到纹素尺寸；光源空间原点向下对齐到纹素网格，原点各分量都是纹素尺寸的整数倍；ShadowMapSize 不是 2 的幂时按不小于它的最小 2 的幂计算纹素。
7. 同一光源与相机参数在不同合法帧号下生成的级联几何完全一致，只有计划帧号不同；计划发布后不得因后续查询改变。
8. 预算下调只允许合并相邻级联，合并后仍覆盖整个近远区间且级联数等于新预算；预算上调不得超过构造时的最大级联数，越界返回 ErrInvalidBudget；预算先下调再上调时，合并过的级联不得沿用旧的原点缓存。
9. 预算变更只在下一帧生效，当前已发布计划不变；帧已打开时调用 SetCascadeBudget 返回 ErrFrameOpen。
10. CascadeAt 只查询已发布计划，索引越界或计划尚未发布返回 false；CascadeCount 返回已发布计划的级联数，尚未发布时返回 0。
11. Snapshot 保存光源、预算、最后帧号与最近计划，Restore 校验版本并整体替换；恢复后下一次 BeginFrame 的帧号必须大于快照中的最后帧号，版本不符返回 ErrSnapshotVersion。
12. 统计给出重建次数、合并次数、被拒绝的帧数与最近计划的级联数；Reset 清空计划并把预算恢复到构造时的最大值。

硬约束：级联重建与计划发布必须在同一步内完成，查询只能看到完整的一代计划（并发/原子）；帧号严格递增，同一组相机参数在不同帧上必须得到相同几何（确定性/帧序）；级联数受构造上限与当前预算双重约束，单次重建不得超过预算（上限/预算）；快照恢复保留最后帧号与已发布计划（快照/恢复）。

验收：交回降档前后的级联覆盖区间、同一相机参数在相邻两帧的级联原点对照，以及快照恢复后继续推进的帧号；现有检查必须全部通过，不得改检查或按固定输入写死，只使用标准库并在本地完成。

## 运行方式

```bash
go test ./...
```
