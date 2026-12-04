# batch59-go-safety-net-12

模块路径：`gsb/batch59-go-safety-net-12`
包名：`task`
实现文件：`caa_issuance_arbiter.go`
用例目录：`tests/`

## 题面

证书签发前置检查在父域策略存在时仍向上越过父域找到祖父域的放行记录，通配符申请用了 issue 而忽略 issuewild，同一请求号重放又拿到第二份放行凭据，已经拒绝的域名最终被签出证书。范围是 gsb/batch59-go-safety-net-12 的 caa_issuance_arbiter.go，包名 task，核心类型 CaaIssuanceArbiter，负责记录集缓存、别名跟随、逐级上溯、签发者匹配、通配符分支、一次性凭据、失败关闭、快照恢复和审计统计。

公开接口：NewCaaIssuanceArbiter(maxClimb int, grantLifetime int64, cacheLimit int) *CaaIssuanceArbiter；PutRecordSet(name string, records []CaaRecord, expiresAt int64) error；RemoveRecordSet(name string) error；SetAlias(name, target string) error；RemoveAlias(name string) error；Lookup(name string, now int64) (CaaRecordSet, error)；Evaluate(req IssuanceRequest, now int64) (IssuanceDecision, error)；ConsumeGrant(grantID, domain, issuer string, wildcard bool, now int64) error；Purge(now int64) (int, error)；Snapshot() (CaaSnapshot, error)；Restore(s CaaSnapshot) error；Stats() (CaaStats, error)。

行为与边界：
1. 名称统一转为小写并去掉末尾的点，空名或非法名段拒绝；记录集按规范化名称保存，同名写入整体替换。
2. PutRecordSet 要求到期时刻为正；缓存条数达到上限时先清到期项，仍然满额则拒绝新写入，拒绝不得改动旧记录；Lookup 只查精确名称，缺失或到期都报未找到。
3. 别名按登记关系逐跳跟随，最多跟随构造时的上溯上限；自指、成环或超过跳数都返回别名错误，最终名称才参与向上查找。
4. 查找从申请名称开始，每级去掉最左名段；一旦某一级存在记录集就停止，不论该级是否放行；达到上溯上限仍未找到就视为无策略并放行。
5. 记录集里未知且带关键标记的属性一律拒绝，并且先于签发者匹配；未知非关键属性忽略；iodef 只记录，不影响裁决。
6. issue 值为空、签发者域为空或与申请签发者不一致时都算不匹配；同一记录集内任一 issue 匹配即放行。
7. 非通配符申请只看 issue；通配符申请若存在 issuewild 记录就只看 issuewild，没有 issuewild 才回退 issue；issuewild 存在但都不匹配时拒绝。
8. 记录集存在但没有任何 issue 或 issuewild 属性时放行；记录集不存在或全部到期也放行。
9. 放行时签发一次性凭据，绑定请求号、规范化域名、签发者与通配符标记，并带绝对到期时刻；拒绝时不签发。
10. ConsumeGrant 依次校验凭据存在、未使用、未到期以及域名、签发者、通配符标记一致；成功即标记已用，重复使用拒绝。
11. 同一请求号重复评估返回原决定与原凭据，不生成第二份；原凭据到期后重复评估报到期错误；不同请求号互不影响。
12. Snapshot 导出记录集、别名、凭据、决定、到期时刻与统计；Restore 整体替换，非法快照不改状态；恢复后已用凭据仍不可用，缓存到期仍按到期处理。

硬约束：失败关闭（关键标记未知即拒绝）；幂等与顺序（同一请求号只产生一份凭据）；快照与恢复（整体替换且失败不改状态）；上限与预算（缓存条数、别名跳数与凭据存活期均为硬上限）。

盲区提醒：缓存达到上限时只清理已到期记录，写入被拒后旧记录仍必须可查；未知关键标记与签发者是否匹配无关，先拒绝；多跳别名只使用最终名称的记录集，原始名称上的记录不参与裁决。

验收：交回可构建的模块与测试，全部用例通过；不得修改用例、跳过或按固定输入写死；逐级上溯、通配符分支、别名成环与快照恢复自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
