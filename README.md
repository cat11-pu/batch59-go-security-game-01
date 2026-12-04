# batch59-go-safety-auth-10

模块路径：`gsb/batch59-go-safety-auth-10`
包名：`task`
实现文件：`resident_credential_registry.go`
用例目录：`tests/`

## 题面

常驻凭据的登记开始出现偏差：同一账号在同一认证器上反复登记，旧凭据没有被回收，很快占满常驻槽位；被列入排除名单的凭据标识仍能重新登记；并发提交同一个登记请求时，槽位被占用两次，而真正的用户句柄却查不到可用凭据。请实现模块 `gsb/batch59-go-safety-auth-10` 中文件 `resident_credential_registry.go` 的包 `task`、核心类型 `ResidentCredentialRegistry`：按认证器维护常驻槽位，裁决凭据登记、替换、断言、撤销与排除，并在并发与快照下保持计数一致。

公开接口：
NewResidentCredentialRegistry(cfg Config) *ResidentCredentialRegistry
Config() Config
Register(req RegisterRequest) (RegisterResult, error)
Authenticate(req AssertionRequest) (AssertionResult, error)
Remove(rpID, userHandle string) error
Revoke(credentialID string) error
AddExclusion(credentialID string) error
RemoveExclusion(credentialID string) error
Excluded(credentialID string) bool
Discoverable(rpID string) []Credential
SlotsUsed(authenticatorID string) int
Lookup(credentialID string) (Credential, bool)
Stats() RegistryStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含每个认证器的常驻槽位上限与是否强制用户验证；槽位上限非正时，登记与断言返回 ErrInvalidConfig，且不建立任何凭据。
2. 登记要求请求标识、认证器标识、依赖方标识、用户句柄和凭据标识都非空；任一为空返回 ErrInvalidRequest，不占用槽位。
3. 凭据标识在所有认证器和所有依赖方之间全局唯一；已属于其它认证器或其它用户句柄时返回 ErrCredentialExists，原凭据保持不变。
4. 同一认证器、同一依赖方、同一用户句柄再次登记视为替换：新凭据沿用原槽位，旧凭据标识立即失效，代号加一，槽位占用数不变。
5. 槽位按认证器独立计算；新用户句柄在槽位已满时返回 ErrSlotBudget，不做淘汰。满槽位下替换已有用户句柄仍然允许，因为复用的是原槽位。
6. 排除名单按凭据标识生效；登记被排除的标识返回 ErrExcluded。AddExclusion 重复加入是幂等成功，RemoveExclusion 对不存在的条目是无操作成功；解除排除后同一标识可以重新登记。
7. 强制用户验证开启时，登记和断言都要求用户验证标记为真，否则返回 ErrUVRequired；关闭时该标记只记录不拦截。
8. 登记请求标识只记住成功结果：相同请求标识与相同载荷重复提交返回首次结果并标记 Duplicate，不新增凭据；相同请求标识携带不同载荷返回 ErrRequestConflict。
9. 断言要求凭据存在、依赖方标识与用户句柄逐字节一致，并满足用户验证要求；成功后使用计数加一。依赖方或用户句柄不一致返回 ErrCredentialMismatch，未知凭据返回 ErrCredentialNotFound。
10. 断言请求标识同样只记住成功结果；相同请求重复提交返回首次结果并标记 Duplicate，使用计数不再增加。
11. Remove 按依赖方与用户句柄删除该用户在所有认证器上的凭据，Revoke 按凭据标识删除单个凭据；两者都释放槽位。删除不存在的凭据返回 ErrCredentialNotFound，统计计数不变。
12. 可发现列表只返回指定依赖方的活动凭据，按认证器标识、用户句柄、凭据标识升序排列。快照覆盖凭据、排除名单、请求结果、代号与统计；恢复为整体替换，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一认证器并发登记不能突破槽位上限，替换与删除共用同一临界区；成功请求标识的重复提交必须幂等，使用计数不能被重复累加；槽位上限和用户验证策略都不能被单条请求绕过；快照恢复后的槽位占用与可发现列表必须与恢复前一致。

验收：交回一份认证器槽位对照，列出登记、替换、撤销前后的占用数、凭据代号与可发现列表，并说明满槽位替换和解除排除后的重新登记结果；请保证模块自带用例本地全过，不得改动断言、跳过或以固定输入代替真实逻辑，接口只使用标准库。

## 运行

在题包根目录执行：

```bash
go test ./...
```

模块路径为 `gsb/batch59-go-safety-auth-10`，根包名为 `task`。

