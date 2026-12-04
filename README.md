# batch59-go-safety-net-14

模块路径：`gsb/batch59-go-safety-net-14`
包名：`task`
实现文件：`bgp_origin_validator.go`
用例目录：`tests/`

## 题面

边界路由器上一条更具体的前缀公告，起源 AS 与覆盖它的授权不一致，却因存在覆盖记录被判为可用，流量被引向错误方向；另一条公告依赖的授权已经到期，仍被放行；两条前缀长度相同、起源 AS 不同的授权覆盖同一公告时，两次校验结论不同。根因是校验只看是否存在覆盖记录，没有按最具体前缀收敛，也没有排除到期记录与冲突结论，这类路由劫持攻击因此绕过了起源防护。

范围是 gsb/batch59-go-safety-net-14 的 bgp_origin_validator.go，包名 task，核心类型 BgpOriginValidator，负责授权表加载与撤销、公告起源校验、到期清理、批量校验和状态快照。所有时间来自 SetNow，不读取系统时钟，也不访问网络；结论用于本地路由策略与审计记录。

公开接口：
NewBgpOriginValidator(cfg ValidatorConfig) *BgpOriginValidator
Config() ValidatorConfig
SetNow(now time.Time)
LoadTable(roas []RouteOriginAuthorization) error
AddAuthorization(roa RouteOriginAuthorization) error
RevokeAuthorization(prefix string, maxLength int, originAS uint32) error
RevokeTable() (int, error)
TableStatus() TableStatus
Authorizations() []RouteOriginAuthorization
AuthorizationCount() int
Validate(announcement Announcement) (ValidationResult, error)
ValidateBatch(announcements []Announcement) ([]ValidationResult, error)
SweepExpired() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 名额上限非正返回 ErrInvalidConfig；前缀非法、起源 AS 为零或越界、maxLength 越出前缀长度与地址位宽、生效区间无效均返回 ErrInvalidRequest，且不留下半条记录；maxLength 为零表示只覆盖同长度公告。
2. LoadTable 整表替换进入已加载态，空表允许；归一后前缀、maxLength 与起源 AS 相同的记录重复返回 ErrAuthorizationExists，超名额返回 ErrAuthorizationQuota，任一记录非法返回 ErrInvalidRequest，失败时旧表与代际不变。
3. AddAuthorization 只允许已加载态；未加载返回 ErrTableNotLoaded，已撤销返回 ErrTableRevoked，重复返回 ErrAuthorizationExists，名额满返回 ErrAuthorizationQuota，命中已撤销键返回 ErrAuthorizationRevoked。
4. RevokeAuthorization 按归一后的前缀、maxLength 与起源 AS 精确匹配，不存在返回 ErrAuthorizationNotFound，成功后条数减一并记入已撤销键；再次新增或加载该键返回 ErrAuthorizationRevoked，单条撤销不可回退。
5. RevokeTable 只允许已加载态，未加载返回 ErrTableNotLoaded，置为撤销终态并返回被撤销条数；重复撤销及撤销态下的校验、加载、新增、单条撤销均返回 ErrTableRevoked；载入撤销前的快照也返回 ErrTableRevoked。
6. 生效区间左闭右开，恰好到达到期时刻的记录不参与覆盖；SweepExpired 只移除到期记录并返回条数，重复清理返回零；未清理的过期记录同样不得授权。
7. 覆盖要求授权前缀包含公告前缀、公告长度不超过 maxLength 且属于同一地址族；/0 前缀是合法授权，maxLength 恰好等于公告长度时仍在覆盖范围内，超过一位即不再覆盖。
8. 重叠 ROA 的覆盖记录中取授权前缀长度最大的一组：组内任一记录起源 AS 匹配判 valid 并返回命中记录；组内起源 AS 全不同且均不匹配判 invalid 并记为冲突；唯一起源 AS 不匹配判 invalid 并记为起源不匹配；更不具体的记录不能推翻该组。
9. 没有覆盖记录判 unknown，原因为无覆盖授权，并保留公告前缀与起源 AS；unknown 是失败关闭结论，不得当作 valid。
10. ValidateBatch 按入参顺序返回，数量与顺序一致；任一公告非法时整体返回 ErrInvalidRequest 且无部分结果；空输入返回空结果。
11. 快照覆盖状态、名额、代际、全部记录与已撤销键；恢复整体替换，撤销终态与已撤销键保持，区间按绝对时刻保留，损坏载荷返回 ErrBadSnapshot 且状态不变。查询返回当前记录副本、条数以及表状态、代际、已撤销数，代际在成功加载或整表撤销后递增。

硬约束：加载与撤销各自一步完成，校验只能看到旧表或新表（并发/原子）；撤销终态、已撤销键与代际只增不减（顺序/幂等）；授权条数与批量规模受上限约束（上限/预算）；快照按绝对到期时刻整体恢复（快照/恢复）。

交付时给出起源 AS 不匹配公告的结论与命中记录、到期记录在清理前后的校验结论，以及整表撤销后再次加载的返回。

## 运行方式

```bash
go test ./...
```
