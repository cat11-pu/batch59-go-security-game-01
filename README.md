# batch59-go-safety-auth-19

模块路径：`gsb/batch59-go-safety-auth-19`
包名：`task`
实现文件：`federation_trust_resolver.go`
用例目录：`tests/`

## 题面

联邦登录的排障回放里，叶实体的一条声明链已经绕过两级上级并被当成可信声明用来放行；另一个租户把上级策略里的允许值自行放宽后，下级声明仍然通过。范围是模块 `gsb/batch59-go-safety-auth-19` 的文件 `federation_trust_resolver.go`，包名 `task`，核心类型 `FederationTrustResolver`，负责实体声明登记、信任标记、逻辑刻度推进、链路解析、策略求交和撤销墓碑。

公开接口：
NewFederationTrustResolver(cfg FederationConfig) *FederationTrustResolver
Config() FederationConfig
AdvanceTo(tick uint64) error
Tick() uint64
PutStatement(st EntityStatement) error
PutTrustMark(mark TrustMark) error
Resolve(entity string) (TrustChain, error)
EffectivePolicy(entity string) (map[string]string, error)
TrustMarks(entity string) ([]TrustMark, error)
RevokeEntity(entity string) error
RevokeStatement(statementID string) error
LookupStatement(statementID string) (EntityStatement, bool)
Stats() FederationStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 声明编号、签发者、主体、密钥标识都非空，签发者与主体不能相同，签发刻度必须早于到期刻度，策略键非空且值为逗号分隔的非空取值；违反任一条件返回 ErrInvalidStatement。
2. 同一声明编号重复写入返回 ErrStatementExists 且不覆盖旧内容；声明总数达到上限返回 ErrStatementLimit；查询返回副本。
3. 刻度只能前进或停留；后退返回 ErrTickRegression 且状态不变；声明在签发刻度当刻生效，在到期刻度当刻失效。
4. 链路从叶实体沿上级声明逐跳向上，直到配置的信任锚；没有可用上级、声明过期或未生效都返回 ErrNoTrustPath；信任锚自身返回零条声明的有效链。
5. 链路声明条数超过深度上限即无效，恰好等于上限仍有效；同一实体在一条链中只能出现一次，环不得被展开成有效链。
6. 多条候选链同时到达信任锚时，先取声明条数最少的一条；条数相同按声明编号用竖线连接后的字典序取最小，结果不能受遍历顺序影响。
7. 各声明的策略逐级求交，只允许收窄；某键的交集为空时该链无效，全部候选都冲突返回 ErrPolicyConflict；有效策略的取值去重后按字典序用逗号连接。
8. 链路的到期刻度取链上所有声明到期刻度的最小值；已到期或尚未生效的声明不参与任何候选链，也不影响链路的深度计数。
9. 实体撤销墓碑与声明撤销墓碑都不可清除；链路上任一实体被撤销时返回 ErrRevoked，某条声明被撤销时该边不参与链路；对未知声明撤销返回 ErrStatementNotFound。
10. 信任标记只接受由信任锚签发的、未到期的记录；重复标记返回 ErrTrustMarkExists，标记总数达到上限返回 ErrTrustMarkLimit，查询结果按标记标识稳定排序。
11. 实体被撤销后查询其信任标记返回 ErrRevoked，而不是空列表；标记到期只影响标记本身，不改变实体或声明墓碑。
12. 快照包含当前刻度、全部声明、信任标记和两类撤销墓碑；恢复后解析与标记查询结果一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变；并发写入同一编号只能有一个成功。

硬约束：候选链按条数与声明编号全序选出唯一结果（确定性/顺序）；声明、标记、深度都有上限，满时失败关闭（上限/预算）；撤销墓碑与刻度随快照整体恢复（快照/恢复）；声明写入与解析在同一临界区完成（并发/原子）。

请交回一条三级链在深度上限前后的解析结论、两级策略求交后的允许值，以及撤销中间实体后叶实体的返回。

## 运行方式

```bash
go test ./...
```
