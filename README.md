# batch59-go-game-dev-01

- 领域：游戏、图形与多媒体
- 子方向：游戏开发
- 模块路径：gsb/batch59-go-game-dev-01
- 根包：task
- 题面文件：farm_plot_warden.go

## 题面

同一块农地在连续两次推进之间出现了状态错位：已经到期的地块在照料次数不足时仍然跳到了下一阶段，补做照料后又重复触发阶段事件；收获请求在断线重连后被重放，产出却再次增加。范围是 gsb/batch59-go-game-dev-01 的 farm_plot_warden.go，包名 task，核心类型 FarmPlotWarden，职责是地块名额、作物阶段、照料计数、收获幂等与快照恢复。

公开接口：NewFarmPlotWarden(plotLimit int, crops []CropSpec) *FarmPlotWarden；Plant(plotID, cropKey string, tick int64, requestID string) (PlantResult, error)；Care(plotID, careKey string, tick int64) (CareResult, error)；Advance(tick int64) ([]StageEvent, error)；Harvest(plotID string, tick int64, requestID string) (HarvestResult, error)；Clear(plotID string, tick int64) error；Plot(plotID string) (PlotView, error)；SetPlotLimit(limit int) error；Snapshot() Snapshot；Restore(s Snapshot) error。

作物定义包含阶段名称、阶段时长、照料要求、枯萎期限、基础产量与照料加成；地块编号、作物键与请求号都由调用方给出，模块只做本地校验，不读取外部配置。阶段事件同时给出地块编号、原阶段、目标阶段、事件 tick 与是否枯萎，调用方据此更新表现层，模块自身不产生异步回调。

行为与边界：
1. 地块名额按当前非空地块计数，空地不占名额，空地记录可以保留但不再计入；名额已满时新地块播种拒绝。
2. 每个地块同一时刻只允许一种作物；生长、成熟、枯萎状态拒绝再次播种。
3. 作物阶段按播种 tick 与各阶段时长推进；一次推进对每个地块最多前进一个阶段，落后多个阶段的在后续调用继续推进，事件按地块编号升序返回。
4. 阶段到期但照料次数不足时停在原阶段，补齐照料后下一次推进才前进，不能跳过照料要求；照料计数只影响当前阶段门槛，不改变阶段时长。
5. 同一阶段同一种照料只计一次，重复照料为无操作；阶段推进清零当前阶段计数，但全程照料累计保留用于产量。
6. 成熟后超过枯萎期限仍未收获，地块转为枯萎；枯萎不能收获，只能清空，枯萎后再次推进不再产生事件。
7. 收获只在成熟态允许；产量为基础产量加全程有效照料乘以单次照料加成，照料加成只在收获时结算。
8. 收获请求号幂等；重复请求返回原结果并标记为重放，不重复产出。
9. 清空只允许空地和枯萎地块；生长与成熟地块必须先收获。
10. 地块名额下调只在当前非空数不超过新上限时成功，否则拒绝且名额不变；上调立即生效。
11. 快照包含阶段、照料计数、全程累计、收获请求记录与统计；恢复时校验版本，版本不符拒绝，恢复后行为与恢复前一致。
12. 所有推进与结算只依赖传入 tick，不使用系统时钟，事件 tick 使用调用方传入值；相同输入序列必须得到相同事件与产量。

硬约束：并发与原子（播种、名额与请求记录一步完成）；幂等与顺序（请求号去重、地块编号定序）；上限与预算（地块名额）；快照与恢复（阶段、照料与请求记录）。

验收：交回 FarmPlotWarden 的阶段事件序列、收获结果和快照恢复对照，产出与枯萎判定要能只凭快照和输入序列复现，随题测试全部通过；不得修改测试或按固定输入写死，只做本地实现并只使用标准库。

## 运行

```bash
cd batch59-go-game-dev-01
go test ./...
```

测试目录为 tests，包名 task，通过 impl 别名导入模块路径。只使用标准库。
