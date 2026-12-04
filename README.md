# batch59-go-safety-auth-09

模块路径 `gsb/batch59-go-safety-auth-09`，文件 `account_link_registry.go`，包名 `task`，核心类型 `AccountLinkRegistry`。

## 题面

两个租户的身份源里出现同一个外部主体，甲账号先完成绑定后，乙账号仍拿到可用的确认授权并在随后成功写入，导致一个外部身份同时挂在两个账号下；另一个账号把唯一身份解绑后再也登录不进来；逻辑时刻已经到达授权到期点，确认却仍被接受。需要在模块 `gsb/batch59-go-safety-auth-09` 的文件 `account_link_registry.go` 中实现包名 `task`、核心类型 `AccountLinkRegistry` 的身份绑定登记器，管理账号、外部身份、一次性授权与主身份。

公开接口：`NewAccountLinkRegistry(cfg AccountLinkConfig) *AccountLinkRegistry`、`Config() AccountLinkConfig`、`SetNow(now time.Time)`、`CreateAccount(accountID, tenantID string) error`、`StartLink(accountID string, id Identity, proof string) (LinkGrant, error)`、`ConfirmLink(grantID, proof string) (LinkRecord, error)`、`LinkGrantInfo(grantID string) (LinkGrant, bool)`、`Unlink(accountID string, id Identity) error`、`SetPrimary(accountID string, id Identity) error`、`Primary(accountID string) (Identity, bool)`、`AccountInfo(accountID string) (AccountInfo, bool)`、`SweepExpired() int`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`、`Reset()`。

行为与边界：
1. 身份上限、最大证明尝试次数与授权存活时长都必须为正，否则返回 ErrBadConfig。
2. 账号标识与租户标识去空白后非空，重复账号返回 ErrAccountExists，空值返回 ErrInvalidRequest。
3. 外部身份由提供方、主体与租户组成，提供方去空白并转小写，主体只去空白并区分大小写；空值返回 ErrInvalidRequest；身份租户必须与账号租户一致，否则返回 ErrTenantMismatch。
4. StartLink 只为已存在账号签发：账号未知返回 ErrUnknownAccount，证明为空返回 ErrInvalidRequest，身份已绑定到其他账号返回 ErrIdentityBound，已绑定本账号返回 ErrAlreadyLinked，账号达到身份上限返回 ErrIdentityBudget。
5. 同一账号对同一未到期身份重复发起时复用现有未使用授权并返回同一编号，不新增授权；授权到期时刻等于当前逻辑时刻加存活时长。
6. ConfirmLink 的检查顺序固定为授权不存在、已使用、已锁定、已到期、证明不符，分别返回 ErrGrantNotFound、ErrGrantUsed、ErrGrantLocked、ErrGrantExpired、ErrBadProof；到达到期时刻当刻即失效。
7. 证明不符只累计尝试次数，不消费授权；累计达到上限后授权锁定，此后即使出示正确证明也不再放行。
8. 确认成功必须在同一步检查身份归属与账号身份上限、写入绑定、消费授权并记录逻辑时刻；任何失败都不得改变绑定或授权。
9. 第一个绑定的身份自动成为主身份；解绑主身份返回 ErrPrimaryIdentity，必须先把另一已绑定身份设为主身份；解绑后仅剩一个身份返回 ErrLastIdentity；未绑定返回 ErrNotLinked。
10. AccountInfo 的身份列表按提供方与主体排序并返回副本，未知账号返回 false；Primary 对未知账号或未设置主身份返回 false。
11. SweepExpired 回收到期授权并返回条数，已使用授权在到期前保留用于拒绝重放；连续两次清扫第二次返回 0。
12. Snapshot 保留账号、租户、绑定、主身份、授权尝试次数、绝对到期时刻与当前逻辑时刻；损坏载荷返回 ErrBadSnapshot 且原状态不变；恢复后不得复活已过期授权；Reset 清空状态但保留配置。

硬约束：同一授权的并发确认只能有一个成功，其余必须按已使用拒绝；同一外部身份在两个账号并发确认时只能写入一个账号；快照恢复后逻辑时刻与到期时刻共同决定授权是否仍可用。

请交回同一外部身份在两个账号并发确认时的归属结果、唯一身份解绑被拒的原因码，以及快照恢复后待确认授权的到期判定。

## 运行

在题包根目录执行：

```bash
go test ./...
```

测试位于 `tests/test_account_link_registry_test.go`，只依赖标准库。
