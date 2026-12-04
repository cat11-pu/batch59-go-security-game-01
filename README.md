# batch59-go-safety-auth-12

模块路径：`gsb/batch59-go-safety-auth-12`
包名：`task`
实现文件：`login_transaction_binder.go`
用例目录：`tests/`

## 题面

统一回调端同时接入多家身份提供方后出现登录串线：A 家发起的 state 被 B 家的应答核销，已完成的回调还能再次换出会话，快照恢复后旧的 state 又能重新开始，审计记录里同一 state 出现两条互相矛盾的结论。范围是 gsb/batch59-go-safety-auth-12 的 login_transaction_binder.go，包名 task，核心类型 LoginTransactionBinder，负责登录事务开始、绑定字段保存、回调校验、身份提供方归属、一次性消费、会话签发、墓碑保留、快照恢复和统计。

公开接口：NewLoginTransactionBinder(maxPending int, lifetime int64, maxAuthAge int64) *LoginTransactionBinder；Begin(state, clientID, issuer, redirectURI, nonce string, scopes []string, now int64) (LoginBinding, error)；Inspect(state string, now int64) (LoginBinding, error)；VerifyResponse(state, issuer, clientID, redirectURI string, claims LoginClaims, now int64) (LoginSession, error)；Cancel(state string) error；PurgeExpired(now int64) (int, error)；ResolveSession(sessionID string) (LoginSession, error)；RevokeSession(sessionID string) error；SetMaxPending(n int) error；Snapshot() (BinderSnapshot, error)；Restore(s BinderSnapshot) error；Stats() (BinderStats, error)。

行为与边界：
1. Begin 要求 state、clientID、issuer、redirectURI、nonce 都非空；作用域先去重再按字典序保存；构造时的待处理上限、存活期和最大认证年龄都必须为正。
2. 同一 state 不得重复开始，无论它处于待处理、已完成、已烧毁还是已过期；达到待处理上限时先清理到期项，仍然满额则拒绝。
3. Inspect 只读返回绑定；未知 state 返回未知，已过期返回过期，已完成返回已消费，已烧毁返回已烧毁，且不改变状态。
4. VerifyResponse 先确认 state 存在；已消费、已烧毁和已过期分别返回对应错误；过期项要留下不可复活的墓碑。
5. 回调里的 issuer、clientID 与 redirectURI 必须和 Begin 时逐字一致；任一项不一致就把该 state 烧毁并拒绝，防止不同身份提供方之间串线。
6. claims 的 Issuer 必须等于绑定 issuer，Audience 必须等于 clientID，Nonce 必须等于绑定 nonce；任一项不一致都烧毁 state 并拒绝。
7. claims 的 AuthTime 不得晚于当前 tick，当前 tick 与 AuthTime 的差不得超过构造时的最大认证年龄；否则拒绝且不签发会话。
8. 成功验证在同一临界区完成消费与会话签发，会话编号单调递增；同一 state 的并发验证只能有一个成功，其余返回已消费。
9. 已完成的 state 重放返回已消费；Cancel 只能取消待处理 state，已完成返回已消费，未知返回未知。
10. PurgeExpired 把到期待处理项转为墓碑并返回数量；墓碑不占待处理上限，但同一 state 不能再被 Begin 使用。
11. ResolveSession 返回未撤销会话；RevokeSession 删除会话，重复撤销返回未知；SetMaxPending 只接受正数。
12. Snapshot 导出待处理、已消费、已烧毁、已过期墓碑、会话、编号与统计；Restore 整体替换，非法快照不改状态；恢复后墓碑仍阻止重放；待处理项、墓碑、会话与统计必须来自同一份状态，不得出现两套视图。

硬约束：并发与原子（消费与签发不可分割）；快照与恢复（整体替换且失败不改状态）；幂等与顺序（同一 state 只允许一次成功，重放稳定返回已消费）；上限与预算（待处理数量与会话编号都受约束）。

盲区提醒：过期项清理后留下的墓碑在快照恢复后仍阻止同名 state 重新开始；验证失败不推进会话编号也不产生会话；作用域按去重排序后的集合参与绑定，重复或乱序提交不影响绑定值。

验收：交回可构建的模块与测试，全部用例通过；不得修改用例、跳过或按固定输入写死；并发回调、身份提供方串线和快照恢复自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
