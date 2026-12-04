# batch59-go-game-dev-19

模块路径：`gsb/batch59-go-game-dev-19`
包名：`task`
实现文件：`area_effect_resolver.go`
用例目录：`tests/`

## 题面

范围技能结算里，同一施放编号因为接收端补发被扣了两次单帧施放预算，第二次还把已经移除的目标重新算进命中；另一次同优先级同距离的两个目标顺序随遍历变化，回放对不上。范围是模块 `gsb/batch59-go-game-dev-19` 的文件 `area_effect_resolver.go`，包名 `task`，核心类型 `AreaEffectResolver`，负责实体位置登记、圆形与旋转矩形筛选、目标定序截断、距离分阶衰减和按施放编号结算。

公开接口：
NewAreaEffectResolver(cfg AreaConfig) *AreaEffectResolver
Config() AreaConfig
AddEntity(entity AreaEntity) error
RemoveEntity(entityID string) error
MoveEntity(entityID string, pos Vec2) error
Entity(entityID string) (AreaEntity, bool)
AdvanceTick(tick uint64) error
Tick() uint64
ResolveCast(cast AreaCast) (CastResolution, error)
Resolution(castID string) (CastResolution, bool)
Stats() AreaStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 实体标识与阵营非空；重复标识返回 ErrEntityExists，实体总数达到上限返回 ErrEntityLimit；查询返回副本，外部改写坐标不影响内部记录。
2. 移除实体只把记录置为非活跃并保留，未知标识返回 ErrEntityNotFound；移动未知实体同样返回 ErrEntityNotFound，非活跃实体不再进入候选。
3. 施放编号、形状、目标阵营非空，目标上限不得为负；圆形半径必须大于零，旋转矩形长度、半宽与方向都必须有效，否则返回 ErrInvalidCast。
4. 施放刻度必须等于当前刻度，早于或晚于都返回 ErrCastTick；帧推进后退返回 ErrTickRegression，等于当前帧不重置帧内预算。
5. 圆形以整数平方距离判定，距离恰好等于半径仍算命中；阵营不符或非活跃实体一律排除，不进入候选计数。
6. 旋转矩形把目标投影到轴向与横向：前向投影必须落在零到长度之间，横向绝对值不得超过半宽，边界上的目标仍算命中，背后与越界目标排除。
7. 候选按优先级从高到低、平方距离从小到大、实体标识字典序从小到大排序；结果中的名次从一连续编号。
8. 有效目标上限取配置上限与本次施放上限中较小者；本次施放上限为零表示沿用配置上限；超过上限的候选不进入命中，但计入候选总数并标记截断。
9. 距离分阶以圆形半径或矩形长度为参照：平方距离不超过参照平方的四分之一按全额，不超过二分之一按半数，其余按四分之一，返回值用整数百分比表示。
10. 同一施放编号只按首次结果返回，重放标记 Duplicate，不重新筛选实体、不重新计算距离，也不再次占用帧内施放预算。
11. 结算记录达到上限后新编号返回 ErrCastLogBudget；已记录编号的重放仍返回原结果；统计返回实体数、当前帧已用施放数和记录数。
12. 快照包含实体表、当前刻度、帧内已用预算和全部结算记录；恢复后重放与继续施放结果一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变；并发提交同一施放编号只能有一个首次结算。

硬约束：目标顺序由优先级、平方距离与标识全序决定（确定性/顺序）；单帧施放数与结算记录数都有上限，满时失败关闭（上限/预算）；同一编号的结算与入账原子完成，并发的其余提交只得到重复结果（并发/原子）；快照按当前刻度整体恢复（快照/恢复）。

请交回圆形边界与旋转矩形边界各一组命中、五个目标截断到三个后的顺序，以及同一施放编号并发提交的首次结果。

## 运行方式

```bash
go test ./...
```
