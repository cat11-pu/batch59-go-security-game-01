# batch59-go-safety-auth-13

模块路径：`gsb/batch59-go-safety-auth-13`
包名：`task`
实现文件：`identity_link_book.go`
用例目录：`tests/`

## 题面

一名用户的外部登录身份先绑定到甲账号，之后又能被乙账号重复绑定；待确认的绑定已经过期，确认时仍然生效；账号只剩一条外部身份且本地口令已停用时，解除绑定把账号变成无法登录；同一个确认凭据被并发提交两次，两条绑定记录同时出现。需要在模块 `gsb/batch59-go-safety-auth-13` 的文件 `identity_link_book.go` 中实现包名 `task`、核心类型 `IdentityLinkBook` 的外部身份认证绑定登记：每个签发方与主体的组合全局只归属一个账号，绑定先进入待确认态，再由确认凭据激活，并保护账号的最后一条绑定。

公开接口：
NewIdentityLinkBook(cfg LinkConfig) *IdentityLinkBook
Config() LinkConfig
SetNow(now time.Time)
RegisterAccount(accountID string, hasLocalCredential bool) error
AccountInfo(accountID string) (AccountInfo, bool)
BeginLink(accountID, issuer, subject, proof string) (PendingLink, error)
CompleteLink(pendingID, proof string) (LinkedIdentity, error)
CancelLink(pendingID string) error
Unlink(accountID, issuer, subject string) error
Resolve(issuer, subject string) (string, bool)
Links(accountID string) []LinkedIdentity
SweepExpired() int
Stats() LinkStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 账号标识非空且唯一；重复注册返回 ErrAccountExists，空值返回 ErrInvalidRequest；hasLocalCredential 决定该账号在解除绑定时是否受最后一条绑定保护。配置中的绑定上限、待确认上限、待确认存活期与尝试次数都必须为正，非法配置在发起绑定时返回 ErrInvalidConfig。
2. BeginLink 要求账号存在，否则返回 ErrUnknownAccount；签发方与主体都不能为空，空值返回 ErrInvalidRequest；签发方按小写归一化，主体保留原始大小写。
3. 已激活或被待确认绑定占用的外部身份全局唯一；被其他账号占用时返回 ErrIdentityTaken，同一账号重复发起同一身份也返回 ErrIdentityTaken，不占用新的待确认名额。
4. 每个账号的待确认绑定数量有上限，超过返回 ErrPendingLimit；每个账号的已激活绑定数量有上限，完成绑定时超过返回 ErrLinkLimit 且待确认绑定保持原状。
5. BeginLink 返回带序号、绝对到期时刻与剩余尝试次数的待确认绑定；确认凭据只与本次待确认绑定比对。
6. CompleteLink 的确认凭据不匹配时返回 ErrProofMismatch 并消耗一次尝试额度；额度用尽时该待确认绑定立即作废、释放外部身份并返回 ErrAttemptsExhausted。
7. 待确认绑定在到达绝对到期时刻时失效；确认已失效的绑定返回 ErrPendingExpired，同时释放外部身份并移除该待确认记录。
8. CompleteLink 成功时在同一步校验身份仍未被占用、账号绑定数未超限，写入已激活绑定并移除待确认记录；并发确认同一待确认绑定只有一个成功，其余返回 ErrUnknownPending。
9. CancelLink 移除待确认绑定并释放外部身份；未知或已失效的待确认标识返回 ErrUnknownPending。
10. Unlink 只能解除已激活绑定，未知绑定返回 ErrLinkNotFound；账号没有本地口令且只剩这一条绑定时返回 ErrLastLink，绑定保持不变。
11. Resolve 只对已激活绑定返回账号；Links 返回已激活绑定的拷贝并按签发方、主体升序排列；AccountInfo 给出是否具备本地口令、已激活数与待确认数。
12. 快照覆盖账号、已激活绑定、待确认绑定的绝对到期时刻与剩余尝试次数以及累计计数，但不包含配置与注入时钟；恢复为整体替换，损坏载荷返回 ErrBadSnapshot 且保留现有内容。

硬约束：外部身份的全局占用、账号绑定上限校验与待确认记录移除必须在同一步完成，同一确认凭据的并发提交只有一个成功（并发/原子）；待确认数量、绑定数量与尝试次数都是硬上限（上限/预算）；到期只由注入时钟判定，快照恢复后不得复活已失效的待确认绑定（快照/恢复）；同一账号重复发起同一身份按已有待确认处理（幂等/顺序）。

请交回同一外部身份在两个账号间的归属结果、错误凭据耗尽的待确认状态，以及只剩一条绑定时解除被拒的账号状态。

## 运行方式

```bash
go test ./...
```
