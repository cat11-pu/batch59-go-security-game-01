# batch59-go-safety-auth-17

模块路径：`gsb/batch59-go-safety-auth-17`
包名：`task`
实现文件：`federated_account_provisioner.go`
用例目录：`tests/`

## 题面

首次通过外部身份源完成认证的员工本应自动得到账号，实际却出现同名账号重复创建；同一断言重复投递又占掉两个名额；邮箱域没有登记到租户时仍被放行；角色映射每次都按不同的组顺序生成不同结果。请在模块 `gsb/batch59-go-safety-auth-17` 的文件 `federated_account_provisioner.go` 中实现包名 `task`、核心类型 `FederatedAccountProvisioner` 的即时账号开通器：以租户、签发者与主体三元组识别账号，首次登录时占用名额并一次性写入，之后同一主体只返回已有账号；挂起、恢复与退役都必须显式调用，名额在失败路径上不得泄漏。

公开接口：
NewFederatedAccountProvisioner(cfg ProvisionConfig) (*FederatedAccountProvisioner, error)
Config() ProvisionConfig
TrustIssuer(issuer string) error
ClaimDomain(tenantID, domain string) error
SetGroupRole(tenantID, groupID, role string) error
Provision(tenantID string, assertion Assertion, requestID string) (AccountView, error)
Lookup(tenantID, issuer, subject string) (AccountView, bool)
Suspend(tenantID, accountID, reason string) error
Reinstate(tenantID, accountID string) error
Deprovision(tenantID, accountID string) error
SeatUsage(tenantID string) SeatUsage
ListByTenant(tenantID string) []AccountView
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求名额上限为正、默认角色非空，不满足返回 ErrInvalidConfig；TrustIssuer 要求签发者非空，空值返回 ErrInvalidRequest，重复登记返回 ErrIssuerExists。
2. ClaimDomain 要求租户与域名非空，域名统一转小写并去掉尾部点；同一域名只能归一个租户，跨租户冲突返回 ErrDomainClaimed，同租户重复返回 ErrDomainExists。
3. SetGroupRole 要求租户、组标识与角色非空，空值返回 ErrInvalidRequest；同组重复设置以最后一次为准。
4. Provision 要求租户与请求标识非空，断言含签发者、主体、邮箱且已验证，空字段返回 ErrInvalidRequest，未验证返回 ErrEmailUnverified，签发者未登记返回 ErrUnknownIssuer。
5. 邮箱必须含单个分隔符且域名属于该租户已登记的域，否则返回 ErrDomainNotClaimed。
6. 账号以租户、签发者与主体三元组唯一，账号标识按实例内单调计数从 1 开始生成并形如 acct-序号，状态取 active、suspended 或 retired；已存在且为活动状态时直接返回已有账号，不再占用名额，也不因断言的组集合变化改写角色，之后修改组角色表也不回溯改写已有账号。
7. 请求标识在同一租户内只结算一次：成功开通后重复投递返回首次结果，不新增账号；已存在账号与请求标识命中时都不得重复占用名额。
8. 新账号占用一个名额，名额用尽返回 ErrSeatBudget 且不写入任何账号；没有任何组命中时使用默认角色。
9. 角色由断言的组集合逐个查表得到，去重后按升序排列；未登记的组被忽略，结果与组顺序无关。
10. Suspend 要求原因非空，空值返回 ErrInvalidRequest；已挂起账号再次开通返回 ErrAccountSuspended，不得自动恢复；挂起不释放名额，恢复只把状态改回活动，对活动账号恢复返回 ErrAccountActive。
11. Suspend、Reinstate 与 Deprovision 对未知账号返回 ErrUnknownAccount；Deprovision 把活动或挂起账号置为退役并释放一个名额，重复退役或退役后再次开通返回 ErrAccountRetired，不得重复释放名额；Lookup 对退役账号返回视图与真值。
12. ListByTenant 只列该租户账号并按标识升序排列；快照覆盖签发者、域名归属、组角色表、账号状态与角色、已用名额、请求结算与账号编号计数，恢复整体替换，损坏载荷返回 ErrBadSnapshot 且原状态不变。

硬约束：账号写入与名额占用必须原子完成，同一三元组或同一请求标识的并发开通只允许一个成功，失败路径不得留下占位（并发/原子）；开通、挂起与退役的顺序必须显式，退役后的账号不得被重新开通（幂等/顺序）；角色输出按组标识排序去重，与断言顺序无关（确定性/顺序）；名额上限是硬上限，达到后只拒绝新增而不驱逐已有账号（上限/预算）；快照恢复后名额与退役记录必须一致（快照/恢复）。

请给出同一断言并发开通后的账号数与已用名额、组顺序打乱前后的角色列表，以及退役再开通的返回码。

## 运行方式

```bash
go test ./...
```
