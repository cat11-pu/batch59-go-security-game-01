# batch59-go-game-dev-05

模块路径：`gsb/batch59-go-game-dev-05`
包名：`task`
实现文件：`aura_stack_arbiter.go`
用例目录：`tests/`

## 题面

团队副本里同一减益被两名玩家反复施加后层数超出定义上限；只允许唯一来源的增益被第二个来源刷新后改了归属；驱散按到达顺序而不是按强度移除，低强度效果反而留下；一次帧号回退的补发请求又把已经过期的效果复活，单位身上的效果顺序每次查询都不同。范围是 `gsb/batch59-go-game-dev-05` 的 `aura_stack_arbiter.go`，包名 `task`，核心类型 `AuraStackArbiter`，负责效果定义登记、按帧施加与叠加、到期结算、驱散排序和快照恢复。公开接口：
NewAuraStackArbiter(cfg AuraConfig) *AuraStackArbiter
Config() AuraConfig
RegisterAura(spec AuraSpec) error
LookupAura(id string) (AuraSpec, bool)
Apply(req ApplyRequest) (ApplyResult, error)
Remove(unitID, auraID, sourceID string) bool
Dispel(req DispelRequest) (DispelResult, error)
Tick(frame uint64) int
Auras(unitID string) []AuraInstance
StackCount(unitID, auraID string) int
ClearUnit(unitID string) int
UnitCount() int
Stats() AuraStats
Snapshot() ([]byte, error)
Restore(data []byte) error
需要落地的行为：
1. 效果标识、类别、叠加模式、层数上限与持续帧数必须有效，模式只能是 stack、refresh、replace、unique，否则 ErrInvalidAura；同一标识重复登记且内容完全相同时幂等成功，内容不同返回 ErrAuraExists 并保留原定义。
2. Apply 要求单位、效果与来源标识非空、帧号为正、层数为正，否则 ErrInvalidRequest；未知效果返回 ErrUnknownAura；同一单位出现比已记录帧更早的施加请求返回 ErrFrameOrder。
3. stack 模式按来源实例累加层数，总层数取效果定义上限与配置上限的较小值；已有实例再次施加会刷新到期帧，层数达到上限后不再增加但仍刷新；同一效果的多来源实例合计层数同样受该上限约束。
4. refresh 模式始终只有一层，同来源再次施加只刷新到期帧；replace 模式用新来源整体替换旧实例且层数固定为一；unique 模式由首个来源持有，同来源刷新，其他来源返回未施加且原因为 already-present。
5. 每个单位的效果实例数不得超过配置上限，新增实例超限返回 ErrUnitAuraLimit，刷新已有实例不受此限制；效果实例以单位、效果与来源三元组区分。
6. 到期帧等于施加帧加持续帧数；Tick 移除所有到期帧小于或等于当前帧的实例并返回条数，Apply 在业务判定前先按本次帧号清理该单位已到期实例。
7. Auras 返回副本，顺序为优先级从高到低、效果标识字典序、来源标识字典序；StackCount 汇总该单位该效果所有来源的层数。
8. Dispel 先按类别与可驱散标记过滤，再按优先级从低到高、到期帧从早到晚、效果标识与来源标识字典序移除，最多移除请求条数，返回移除顺序。
9. Remove 按三元组精确删除并返回是否存在，重复删除返回否；ClearUnit 移除单位全部实例并返回条数；UnitCount 只统计当前仍有实例的单位。
10. 快照覆盖效果定义、实例、最后帧号与计数器，恢复为整体替换；损坏载荷返回 ErrBadSnapshot 且现有状态不变；恢复后到期帧与层数保持原值。
11. 所有推进只使用传入帧号，不读系统时钟；并发施加同一单位同一效果时，层数不得超过上限，查询结果不得出现半更新状态；统计区分首次施加、刷新、拒绝、到期与驱散数量。
必须同时满足：帧号与实例状态按单调整理推进（确定性/帧序）；单位实例数、单效果层数与配置层数都有硬上限（上限/预算）；快照按绝对帧号恢复（快照/恢复）；并发施加同一实例原子完成（并发/原子）。交回一次 stack 封顶、一次 unique 拒绝和一次按优先级驱散的移除顺序；测试文件保持原样。

## 运行方式

```bash
go test ./...
```
