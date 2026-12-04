# batch59-go-safety-auth-07

安全 / 身份认证

## 题面

单点登录的会话在长时间停留后被继续放行，安全审计发现请求里的最长认证时效没有生效；另一些请求同时带了静默与强制登录两个提示，服务却仍然给出了放行结论。并发场景下，同一个会话一次过期会生成多个重新认证挑战，完成其中一个后其余挑战仍可完成。范围是 gsb/batch59-go-safety-auth-07 的 reauth_freshness_arbiter.go，包名 task，核心类型 ReauthFreshnessArbiter，负责保存每个会话的认证时刻与认证保证级别，按请求的最长时效、提示位和所需保证级别给出放行、重新认证或完整登录的裁决。会话代次用于区分重新认证前后的状态。

公开接口：NewReauthFreshnessArbiter(cfg Config) *ReauthFreshnessArbiter；Authenticate(sessionID string, authTime int64, acr string) error；Begin(sessionID, requestID string, maxAge int64, hasMaxAge bool, prompts PromptMask, requiredACR string, now int64) (Decision, error)；Complete(sessionID, challengeID string, authTime int64, acr string, now int64) error；Session(sessionID string) (SessionInfo, bool)；Pending(sessionID string) (PendingInfo, bool)；Invalidate(sessionID string) error；Expire(now int64) int；Snapshot() Snapshot；Restore(s Snapshot) error；Stats() Stats；Generation(sessionID string) int64。

故障与边界：
1. 会话标识为空、认证时刻为负、认证保证级别不在配置表中时拒绝登记；同一会话重复登记返回已存在。
2. 未知会话一律要求完整登录，不生成重新认证挑战。
3. 请求没有最长时效时视为新鲜；带最长时效时，当前时刻减去认证时刻不超过该值才视为新鲜。
4. 认证时刻略晚于当前时刻但在允许偏差内时按当前时刻计算新鲜度；超过偏差返回时钟偏差错误。
5. 提示位同时包含静默与强制登录时返回无效请求，不改变任何会话状态。
6. 强制登录提示即使会话新鲜也要进入重新认证；静默提示遇到过期会话只能要求完整登录，且不留下待完成挑战。
7. 需要重新认证时，同一会话只保留一个挑战；重复请求返回同一挑战标识与原请求标识。
8. 待完成挑战数量达到全局上限后，新会话的重新认证请求返回上限错误，已有挑战不受影响。
9. 完成挑战要匹配会话与挑战标识；认证时刻早于会话当前时刻时拒绝，且原挑战仍可继续完成。
10. 完成挑战时给出的认证保证级别低于挑战要求时拒绝；满足后推进会话代次、更新认证时刻并关闭挑战。
11. 会话失效立即清除认证状态与待完成挑战；失效后的完成请求与查询都按不存在处理。
12. 快照包含会话、待完成挑战、下一个挑战序号与统计；恢复时挑战必须指向存在的会话，序号不能小于已发出的挑战，否则拒绝。

硬约束：同一会话的挑战创建是原子的，并发请求只能观察到一个挑战；认证时刻只增不减，完成操作按挑战标识幂等收口；待完成挑战总数是硬上限；快照恢复后会话、挑战与计数必须与导出时一致；失效会话不能借旧挑战复活。

交付：交回最长时效未生效与重复挑战的定位说明、静默和强制提示的分支数据，以及在项目根目录运行全部测试的结果；不得修改测试、跳过测试或按固定输入写死，只做本地实现。

## 运行方式

在模块根目录执行：

```bash
go test ./...
```

- 模块路径：`gsb/batch59-go-safety-auth-07`
- 根包：`package task`
- 核心类型：`ReauthFreshnessArbiter`
- 源文件：`reauth_freshness_arbiter.go`
- 测试目录：`tests/`
