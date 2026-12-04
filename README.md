# batch59-go-game-render-04

角色沿直线行走时，远处阴影边缘持续抖动，停止后同一位置又出现一条亮缝；排查发现每帧都按相机位置重新计算级联包围盒，中心没有对齐到阴影贴图的纹素网格，级联之间的分割比例也被四舍五入到不同边界。另一个场景中，帧号没有前进却重复提交了拟合请求，系统用了新相机覆盖旧结果，导致同一帧内不同物体拿到两套级联。请在模块 `gsb/batch59-go-game-render-04` 的文件 `shadow_cascade_fitter.go` 中实现包名 `task`、核心类型 `ShadowCascadeFitter` 的级联拟合器，负责配置分割、逐帧锁定、按光源方向拟合包围盒、按深度选择级联、快照恢复与预算核算。

公开接口：NewShadowCascadeFitter(cfg Config) *ShadowCascadeFitter；Configure(splits []float64) error；CascadeCount() int；BeginFrame(frame uint64) error；Fit(view CameraView, lightDir Vector3) (Plan, error)；Select(depth float64) (int, error)；CascadeBounds(index int) (Bounds, error)；SetStabilization(enabled bool) error；SetTexelBudget(budget int64) error；Stats() Stats；Snapshot() (State, error)；Restore(state State) error；Reset()。

行为与边界：
1. 分割比例必须为升序且每项大于零，最后一项必须等于一；数量超过级联上限或分辨率不是 256 到 4096 之间的二的幂，返回 ErrInvalid。
2. 分辨率平方乘以级联数不得超过纹素预算；超过返回 ErrLimit，且保留上一次成功配置和当前计划。
3. 帧号必须严格递增；重复或回退的帧号返回 ErrFrame，且不得改变当前帧、计划或统计。
4. 拟合必须发生在已开启的帧内；未开启帧直接拟合返回 ErrFrame，空相机或零长度光源方向返回 ErrInvalid；光源方向与相机上方向平行时改用稳定的备用轴构造光空间。
5. 级联的近远边界按相机近平面、远平面和分割比例计算，后一级近边界等于前一级远边界，最后一级远边界等于相机远平面。
6. 每级包围盒在光空间中覆盖该级视锥的八个角点，包围盒最小值和最大值按分量取最小与最大，不得出现反向包围盒。
7. 稳定模式开启时，包围盒中心按该级纹素尺寸对齐；纹素尺寸由光空间跨度除以分辨率得到，对齐只移动中心，不改变覆盖范围。
8. 同一帧内第一次拟合锁定相机与光源输入，后续拟合返回同一计划；换相机或换光源也必须等下一帧，不得覆盖已锁定计划。
9. 深度选择返回第一个远边界大于等于给定深度的级联；深度超过最后一级远边界时返回最后一级，深度非正返回 ErrInvalid。
10. 每个级联的纹素尺寸和边界必须可由索引查询；索引越界返回 ErrInvalid，未拟合时查询返回 ErrNoPlan。
11. 调整纹素预算只影响后续配置，不回收当前计划；降低稳定开关或重置只清空帧与计划，不改变已接受的分割和分辨率。
12. 快照覆盖配置、分割、当前帧、锁定计划和统计；恢复是整体替换，帧号和计划不得回退；统计返回开启帧数、拟合次数和级联总数。

硬约束：同一帧只允许一个计划且帧号严格递增（确定性/帧序）；纹素预算与级联数量共同约束配置（上限/预算）；重复拟合必须返回同一结果（幂等/顺序）；快照恢复后帧号、计划和分割不得回退（快照/恢复）。

验收：本地跑测试目录中的用例时全部通过；不得修改测试，也不得针对固定输入写死；另需给出一次同帧重复拟合的计划一致性、一次纹素对齐后的边界数值，以及快照恢复后的帧号与计划对照；不引入外部依赖，本地即可复现。

## 运行方式

模块路径：`gsb/batch59-go-game-render-04`
包名：`task`
实现文件：`shadow_cascade_fitter.go`

在题包根目录执行：

```bash
go test ./...
```
