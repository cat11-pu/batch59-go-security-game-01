# batch59-go-safety-sys-08

某台主机上同一个用户连续创建密钥后，前一批已经撤销的密钥仍占着密钥额度，新密钥写入被拒绝；把这些撤销密钥从密钥环解链后额度没有归还；过期密钥还能被重新链接进另一个密钥环；快照恢复后链接关系与密钥状态对不上。需要在模块 `gsb/batch59-go-safety-sys-08` 的文件 `kernel_keyring_governor.go` 中实现包名 `task`、核心类型 `KernelKeyringGovernor` 的内核密钥环治理器，按用户维护密钥环、密钥状态、链接关系与密钥数、载荷字节两个额度。

公开接口：
NewKernelKeyringGovernor(cfg KeyringConfig) (*KernelKeyringGovernor, error)
Config() KeyringConfig
SetNow(now time.Time)
CreateKeyring(ownerID, name string) (KeyringInfo, error)
AddKey(ownerID, keyType, description string, payload []byte, expiresAt time.Time) (KeyInfo, error)
LinkKey(ownerID, keyringName, keyID string) error
UnlinkKey(ownerID, keyringName, keyID string) error
RevokeKey(keyID string) error
InvalidateKey(keyID string) error
KeyInfo(keyID string) (KeyInfo, bool)
ListKeyring(ownerID, keyringName string) ([]KeyInfo, error)
Reap() int
Quota(ownerID string) (KeyQuota, error)
Stats() KeyringStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置中的每用户密钥数上限、字节上限、密钥环数上限、每环链接上限都必须为正，允许的密钥类型至少一项且不得重复，否则构造返回 ErrBadConfig。
2. CreateKeyring 要求用户标识与密钥环名称非空，否则返回 ErrInvalidRequest；同一用户的同名密钥环重复创建返回 ErrKeyringExists；超过密钥环数上限返回 ErrKeyringBudget。
3. AddKey 要求用户至少已有一个密钥环，否则返回 ErrUnknownOwner；密钥类型必须在允许集合内，否则返回 ErrKeyType；描述为空返回 ErrInvalidRequest。
4. 用户当前密钥数加一超过密钥数上限，或当前字节数加本次载荷长度超过字节上限时返回 ErrQuotaExceeded，不得逐出任何旧密钥。
5. 同一用户的密钥类型与描述组合唯一，重复返回 ErrKeyExists；密钥编号按创建序号稳定生成并从 1 开始递增。
6. 到期时刻为零表示永不过期；当前时刻到达或超过到期时刻即视为过期，过期密钥不能链接、不能撤销、不能失效，查询状态为 expired。
7. LinkKey 要求密钥环存在且属于该用户，否则返回 ErrKeyringNotFound；密钥不存在返回 ErrUnknownKey；密钥归属与用户不一致返回 ErrKeyOwner；校验用户对该密钥环的链接权限后，超过每环链接上限返回 ErrKeyringFull；重复链接同一密钥到同一密钥环是幂等的，返回成功且不增加链接数。
8. UnlinkKey 对不存在的链接返回 ErrNotLinked；成功解链后该密钥的链接数减少，已处于终态的密钥仍保留在额度中等待回收。
9. RevokeKey 只接受活动且未过期的密钥，成功后状态为 revoked；重复撤销返回 ErrKeyRevoked，已失效返回 ErrKeyInvalidated，未知密钥返回 ErrUnknownKey。
10. InvalidateKey 只接受活动且未过期的密钥，成功后状态为 invalidated；重复失效返回 ErrKeyInvalidated，已撤销返回 ErrKeyRevoked。
11. ListKeyring 按创建序号升序返回该环内密钥副本；KeyInfo 返回副本，未知密钥返回 false；Quota 返回当前密钥数、字节数、密钥环数及三个上限。
12. Reap 只回收处于 revoked、invalidated 或 expired 且没有链接到任何密钥环的密钥，返回回收条数并归还额度；快照要保留密钥环、链接、密钥状态、创建序号、到期时刻、当前时刻与累计回收数，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：额度校验、密钥写入与创建序号推进必须在同一步完成，并发写入只能有一个成功（并发/原子）；额度用满时失败关闭，不淘汰旧密钥（上限/预算）；密钥状态只能从活动迁移到终态，终态不可恢复为活动，重复链接按幂等规则处理（幂等/顺序）；快照恢复后不得把终态密钥复活或丢失链接（快照/恢复）。

请交回审计所需的撤销但未解链密钥额度占用、解链后一次回收的条数与额度归还结果，以及过期边界上的链接与查询结论。

## 运行方式

```
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径：`gsb/batch59-go-safety-sys-08`

包名：`task`
