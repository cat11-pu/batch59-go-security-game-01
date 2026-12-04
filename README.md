# batch59-go-safety-auth-15

模块路径：`gsb/batch59-go-safety-auth-15`
包名：`task`
实现文件：`oauth_client_registry.go`
用例目录：`tests/`

## 题面

新接入应用把带通配符的回调地址也注册成功，另一个应用在两个管理入口同时提交密钥轮换，两边都拿到新密钥；应用被暂停后仍能用旧密钥认证并换发下一代。根因是注册元数据没有归一与准入约束，密钥代际和暂停、退役状态各自独立变化。

范围是 gsb/batch59-go-safety-auth-15 的 oauth_client_registry.go，包名 task，核心类型 OAuthClientRegistry，负责应用注册、回调地址归一、密钥代际、认证裁决、暂停恢复退役和状态快照。所有时间来自 SetNow，不读取系统时钟。

公开接口：
NewOAuthClientRegistry(cfg ClientRegistryConfig) *OAuthClientRegistry
Config() ClientRegistryConfig
SetNow(now time.Time)
Register(tenantID string, reg ClientRegistration) (RegistrationResult, error)
Get(tenantID, clientID string) (ClientRecord, bool)
Suspend(tenantID, clientID string) error
Resume(tenantID, clientID string) error
Retire(tenantID, clientID string) error
RotateSecret(tenantID, clientID string, expectedGeneration int) (SecretIssue, error)
Authenticate(tenantID, clientID, secret string) (AuthDecision, error)
RedirectAllowed(tenantID, clientID, redirectURI string) (bool, error)
TenantClientCount(tenantID string) int
SweepSecrets() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 每租户应用上限、回调地址上限或密钥重叠期非正时返回 ErrInvalidConfig；租户或应用标识为空返回 ErrInvalidRequest，不得留下半条注册记录。
2. 注册名称为空、类型不是 web 或 native、授权类型为空或含未知值、重复授权类型，返回 ErrInvalidRequest；授权类型只接受授权码、服务凭据、刷新凭据三个值。
3. 含授权码类型时必须有一条到上限之间的回调地址；只含服务凭据时不得携带回调地址。回调地址必须是绝对地址，禁止用户信息、片段和通配符；web 类型只允许 https，native 类型只允许 https 或回环主机上的 http。
4. 回调地址按协议与主机小写、去掉默认端口、空路径补为斜杠后归一；归一后重复的地址返回 ErrInvalidRequest。注册返回的应用标识由租户与递增序号组成，同一租户内不复用。
5. 租户名额统计活跃与暂停状态，退役状态不占名额；超名额返回 ErrTenantQuota，退役后可以再注册新应用。
6. 注册成功返回活跃状态和第一代密钥，明文密钥只在注册结果中出现一次；查询只返回应用记录，不返回密钥材料。
7. 暂停把活跃应用置为暂停，重复暂停幂等；暂停状态下认证与回调地址匹配都返回 ErrClientSuspended；恢复把暂停应用置回活跃，重复恢复幂等。
8. 退役是终态：认证返回 ErrClientRetired，暂停、恢复和轮换都返回 ErrClientRetired；重复退役幂等，退役后释放租户名额。
9. 轮换只在活跃状态允许，调用方传入的期望代际必须等于当前代际，否则返回 ErrGenerationConflict 且不产生新密钥；成功后新代际严格加一，并返回下一代明文密钥。
10. 轮换后前代密钥在重叠截止前仍可认证，截止时刻起返回 ErrSecretExpired；同一时刻最多两代可用，再次轮换会让更老的一代立即失效。认证返回实际命中的代际。
11. 清理只删除已过重叠截止的前代摘要并返回条数，当前代际永不被清理；回调地址只对活跃应用做归一后的精确匹配，格式非法返回不匹配而不报错。
12. 快照覆盖应用状态、归一地址、密钥摘要、代际与绝对重叠截止；恢复是整体替换，恢复后编号水位不倒退、退役应用保持终态，损坏或空载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：注册与轮换各自一步完成（并发/原子）；租户名额、回调地址数与可用密钥代际都有上限（上限/预算）；退役终态和代际只增不减（幂等/顺序）；快照按绝对截止时刻整体恢复（快照/恢复）。

交付时给出暂停应用仍占名额的验证、重叠截止前后旧密钥的认证结论，以及同一期望代际并发轮换的胜负。

## 运行方式

```bash
go test ./...
```
