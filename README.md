# batch59-go-safety-auth-08

可发现凭据在同一台认证器上写入第三枚时，前两枚刚登记不到一分钟的凭据被静默清掉；把单凭据提供方名额调小后，接口先返回失败，但再次查询发现部分凭据已经被删除；从快照恢复后又出现同一用户句柄对应两个凭据编号。需要在模块 `gsb/batch59-go-safety-auth-08` 的文件 `resident_credential_vault.go` 中实现包名 `task`、核心类型 `ResidentCredentialVault` 的可发现凭据保管库，为每个依赖方保存用户句柄、凭据编号、最近使用时刻与可备份标记，并在分区名额和全局名额内完成原子写入。

公开接口：
NewResidentCredentialVault(cfg VaultConfig) (*ResidentCredentialVault, error)
Config() VaultConfig
SetNow(now time.Time)
Register(req CredentialRequest) (Credential, error)
Lookup(rpID, userHandle string) (Credential, bool)
CredentialInfo(credentialID string) (Credential, bool)
List(rpID string) []Credential
Touch(credentialID string) error
Remove(credentialID string) error
SetLimits(perRP, global int) error
Stats() VaultStats
SweepUnused(before time.Time) int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置中的单依赖方名额、全局名额与保留窗口都必须为正，且单依赖方名额不得大于全局名额；不满足时构造返回 ErrBadConfig。
2. Register 要求依赖方标识、用户句柄与用户名都非空，否则返回 ErrInvalidRequest；凭据编号固定为依赖方标识与用户句柄拼接，重复登记返回 ErrCredentialExists。
3. 单依赖方名额已满时，只在该依赖方内选择最久未使用且不受保护的凭据逐出，最近使用时刻相同的先逐出创建序号较小者；没有可逐出对象返回 ErrSlotsFull，不得跨依赖方腾位。
4. 全局名额已满时，在所有凭据中选择最久未使用且不受保护的凭据逐出，同刻先逐出创建序号较小者；仍无对象返回 ErrSlotsFull；逐出次数累计到统计中。
5. 凭据的最近使用时刻加上保留窗口晚于当前时刻时视为受保护，受保护凭据不能被逐出；新登记凭据的最近使用时刻等于当前时刻。
6. Touch 把最近使用时刻更新为当前时刻并累加使用次数；未知凭据返回 ErrUnknownCredential；受保护状态随之重新计算。
7. Remove 删除指定凭据并释放名额；未知凭据返回 ErrUnknownCredential；删除后同编号再次登记视为新凭据。
8. SetLimits 要求两个上限都为正且单依赖方上限不大于全局上限，否则返回 ErrInvalidRequest；提高上限不逐出任何凭据。
9. 降低上限时按第 3、4 条同样的顺序逐出，直到同时满足两个上限；无法满足时返回 ErrSlotsFull，且两个上限与现有凭据都保持原样。
10. Lookup 与 CredentialInfo 返回凭据副本，未知对象返回 false；外部修改副本不得影响保管库内部状态。
11. List 按创建序号升序返回该依赖方的凭据副本；未知依赖方返回空切片；SweepUnused 删除最近使用时刻严格早于给定时刻且不受保护的凭据并返回条数。
12. Stats 返回凭据总数、依赖方数量、累计逐出数与当前受保护数；快照要保留配置、当前时刻、创建序号、逐出计数与每枚凭据的全部字段，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：登记、逐出与名额记账必须在同一步完成，同一凭据编号的并发登记只能有一个成功（并发/原子）；降低上限要么全部满足要么完全不生效（原子）；快照恢复后不得复活已逐出的凭据，也不得把受保护凭据变成可逐出（快照/恢复）。

请交回一次单依赖方逐出前后的凭据编号变化、降低上限失败时两个上限与凭据总数的对照，以及快照恢复后受保护计数的核对结果。

## 运行方式

```
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径：`gsb/batch59-go-safety-auth-08`

包名：`task`
