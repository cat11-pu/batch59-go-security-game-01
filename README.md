# batch59-go-safety-auth-04

<!--PROMPT-START-->
一次批量登出后，身份方认为三个服务方的会话都已结束，但其中一个服务方仍能用旧会话继续读取受保护数据；另一处问题是同一回执被重复投递时，第二次投递把已经撤销的会话再次计数，导致审计里的撤销数与实际会话数对不上。需要在模块 `gsb/batch59-go-safety-auth-04` 的文件 `saml_logout_propagator.go` 中实现包名 `task`、核心类型 `SamlLogoutPropagator` 的单点登出推进器，用会话索引把一次登出事务推进到可核对的终态。

公开接口：
NewSamlLogoutPropagator(cfg LogoutConfig) *SamlLogoutPropagator
Config() LogoutConfig
SetNow(now time.Time)
RegisterSession(session Session) error
BeginLogout(principal string) (LogoutTxn, error)
SubmitReceipt(txnID, serviceID, receipt string) (ReceiptResult, error)
Seal(txnID string) (LogoutTxn, error)
Txn(txnID string) (LogoutTxn, bool)
SessionInfo(sessionID string) (Session, bool)
PrincipalSessions(principal string) []Session
Stats() LogoutStats
SweepExpired() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记会话要求会话标识、主体、服务方与会话索引都非空；会话标识重复返回 ErrSessionExists，会话索引全局重复返回 ErrIndexReused。
2. 会话数量达到上限返回 ErrSessionBudget；登记时间取当前时刻，状态为活跃，会话信息查询返回副本。
3. BeginLogout 要求主体至少有一个活跃会话，否则返回 ErrNoSessions；同一主体同时只允许一个未封存事务，第二个返回 ErrLogoutInFlight。
4. 事务目标在开始时按服务方和会话标识排序固定；目标数超过单事务上限返回 ErrTargetBudget 且不创建事务；事务到期时刻等于当前时刻加登出期限。
5. 事务开始后新登记的会话不进入该事务；这些会话保持活跃，只有新事务才会纳入。
6. SubmitReceipt 要求事务存在、未封存、服务方属于目标、回执为成功或失败；未知事务、未知目标、非法回执分别返回 ErrUnknownTxn、ErrUnknownTarget、ErrInvalidReceipt。
7. 成功回执把对应会话置为已撤销并记录撤销时刻；同一服务方的其他会话按各自目标逐条处理，不按服务方合并。
8. 失败回执只把该目标记为失败，对应会话保持活跃；所有目标都有回执后事务自动封存，全部成功为全部撤销，否则为部分完成。
9. 同一目标重复提交相同回执是幂等的：不改变目标状态、不重复撤销，只返回重复标记并累计重复计数；提交不同回执返回 ErrReceiptConflict。
10. 事务封存后任何回执返回 ErrTxnClosed；回执到达时已超过期限，事务自动封存为已过期并返回 ErrTxnExpired，未回执会话保持活跃。
11. Seal 可把仍有待回执目标的事务封存为部分完成；已封存事务再次封存返回 ErrTxnClosed；SweepExpired 只封存已过期限的未封存事务并返回条数，重复清扫返回零。
12. 快照要保留会话索引、会话状态、事务目标与回执、重复计数；恢复后未封存事务仍可继续收口，损坏载荷返回 ErrBadSnapshot 且现有内容不变；快照不保存场景时钟，恢复后的到期判断以恢复后设置的时刻为准。

硬约束：主体开启事务、目标入列与同主体唯一未封存事务必须原子完成，并发开启只有一个成功（并发/原子）；回执按目标幂等，重复回执与冲突回执的处置顺序固定且可重复（确定性/幂等/顺序）；会话数、单事务目标数与未封存事务都有硬上限（上限/预算）；快照恢复不得丢失未封存事务或复活已撤销会话（快照/恢复）。

请交回一次部分失败登出后各服务方的会话状态、同一回执重复投递前后的撤销计数，以及快照恢复后继续收口的事务结果；不得改动随附验证、跳过或按固定输入写死，只做本地实现且仅依赖标准库。
<!--PROMPT-END-->

## 运行

模块路径：gsb/batch59-go-safety-auth-04
包名：task
核心类型：SamlLogoutPropagator
源文件：saml_logout_propagator.go

```bash
go test ./...
```
