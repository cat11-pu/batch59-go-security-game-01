# batch59-go-safety-auth-16

模块路径：`gsb/batch59-go-safety-auth-16`
包名：`task`
实现文件：`session_renewal_registry.go`
用例目录：`tests/`

## 题面

连续操作中的会话在第十几分钟突然失效，另一些长时间无人操作的会话却一直可用；把空闲窗口往后推的续期，连带把绝对存活期也推后；同一个续期请求因为重复投递，续期次数被扣了两次；从快照恢复后，剩余续期次数与到期时刻对不上。请在模块 `gsb/batch59-go-safety-auth-16` 的文件 `session_renewal_registry.go` 中实现包名 `task`、核心类型 `SessionRenewalRegistry` 的会话续期记录：每个会话同时受空闲窗口、绝对存活期与续期次数预算约束，续期只延长空闲窗口，续期请求按标识幂等，全部状态可整体保存与恢复，时间一律用调用方传入的逻辑秒推进。

公开接口：
NewSessionRenewalRegistry(policy RenewalPolicy) (*SessionRenewalRegistry, error)
Policy() RenewalPolicy
Open(sessionID, subject string, now int64) (SessionView, error)
Renew(sessionID, requestID string, now int64) (SessionView, error)
Inspect(sessionID string, now int64) (SessionView, error)
Close(sessionID, reason string, now int64) error
ListBySubject(subject string, now int64) []SessionView
Sweep(now int64) int
Stats() RenewalStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 策略要求空闲窗口与绝对存活期都为正、续期次数预算不为负，不满足返回 ErrInvalidPolicy，空策略不能被接受。
2. Open 要求会话标识与主体非空，空值返回 ErrInvalidRequest，重复会话标识返回 ErrSessionExists；成功后空闲到期等于当前加空闲窗口，绝对到期等于当前加绝对存活期，剩余续期次数等于预算。
3. Renew 要求请求标识非空，空值返回 ErrInvalidRequest；会话标识不存在返回 ErrUnknownSession，已关闭返回 ErrSessionClosed，到期判定在到达空闲或绝对到期时刻即生效，已到期返回 ErrSessionExpired。
4. 续期把空闲到期改为当前加空闲窗口，但不得超过绝对到期；绝对到期从不因续期而变化。
5. 每次成功的续期消耗一次预算；预算为零时返回 ErrRenewalBudget，且不得改变任何到期时刻。
6. 同一会话内同一请求标识只结算一次：重复提交返回首次结果，不再消耗预算，也不重新计算到期；不同请求标识分别结算。
7. Inspect 只读取状态，不延长空闲到期、不消耗预算；对已到期会话返回 ErrSessionExpired，对已关闭会话返回 ErrSessionClosed，未知会话返回 ErrUnknownSession。
8. Close 要求关闭原因非空，空值返回 ErrInvalidRequest；第一次关闭生效并记录原因，同一原因重复关闭返回空错误，不同原因返回 ErrSessionClosed；关闭后不可续期。
9. Sweep 回收已过空闲或绝对到期的会话以及已关闭会话，返回回收条数；未到期会话不受影响，重复清扫返回零，被清扫的会话标识可以重新开启。
10. ListBySubject 只返回该主体当前可用的会话，按绝对到期升序、相同则按会话标识升序排列，结果与登记顺序无关。
11. Stats 返回当前会话数、按空闲到期回收数、按绝对到期回收数、已关闭数与累计成功续期数。
12. 快照覆盖所有会话的开启时刻、空闲到期、绝对到期、已用预算、关闭状态与请求结算结果；恢复整体替换现有状态，损坏载荷返回 ErrBadSnapshot 且原状态不变。

硬约束：续期时的到期计算、预算扣减与请求结算必须原子完成，同一请求标识的并发续期只消耗一次预算（并发/原子）；预算只减不增，已关闭会话不可复活（幂等/顺序）；快照恢复后剩余预算与绝对到期必须与保存时一致（快照/恢复）；列表与统计按固定次序输出（确定性/顺序）。

交付时写明同一请求并发续期的预算消耗数、临近绝对到期时续期后的到期时刻，以及快照恢复前后的剩余预算对照。

## 运行方式

```bash
go test ./...
```
