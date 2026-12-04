# batch59-go-safety-other-01

模块路径：`gsb/batch59-go-safety-other-01`
包名：`task`
实现文件：`envelope_key_escrow.go`
用例目录：`tests/`

## 题面

租户轮换密钥版本后，新封套仍被写到已经转为仅解密的旧版本；某个版本被销毁后，引用它的封套仍能解封；同一请求编号重复提交时又生成了第二个封套。需要在模块 `gsb/batch59-go-safety-other-01` 的文件 `envelope_key_escrow.go` 中实现包名 `task`、核心类型 `EnvelopeKeyEscrow` 的封套密钥托管：租户登记、版本轮换、封套创建、重新包装、解封与版本销毁。

公开接口：NewEnvelopeKeyEscrow(cfg EscrowConfig) *EnvelopeKeyEscrow；Config() EscrowConfig；SetNow(now time.Time)；RegisterTenant(tenantID string) error；Rotate(tenantID string) (KekVersion, error)；Versions(tenantID string) ([]KekVersion, error)；CreateEnvelope(req EnvelopeRequest) (Envelope, error)；Rewrap(envelopeID string) (Envelope, error)；Unwrap(envelopeID string) (EnvelopeSecret, error)；DestroyVersion(tenantID string, version int) (int, error)；EnvelopeInfo(envelopeID string) (Envelope, bool)；Stats() EscrowStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 租户标识非空，否则返回 ErrInvalidRequest；重复登记返回 ErrTenantExists；登记即创建版本 1 并置为活动。
2. Rotate 把当前活动版本转为仅解密并创建下一个版本；版本号从 1 单调递增，销毁后也不复用；超过 MaxVersions 返回 ErrVersionBudget 且不改变现有版本。
3. Versions 按版本号升序返回副本；未知租户返回 ErrTenantNotFound。
4. CreateEnvelope 要求租户、请求编号与数据密钥摘要都非空；未知租户返回 ErrTenantNotFound。
5. 请求编号在租户内幂等：相同请求与相同摘要返回原封套；相同请求不同摘要返回 ErrRequestConflict；不同请求即使摘要相同也创建新封套；幂等重放不占用封套名额。
6. 新封套落在当前活动版本；未销毁封套数超过 MaxEnvelopes 返回 ErrEnvelopeBudget；封套编号单调递增。
7. Unwrap 对活动与仅解密版本返回封套材料；对已销毁封套返回 ErrEnvelopeDestroyed；未知封套返回 ErrEnvelopeNotFound。
8. Rewrap 把封套迁到当前活动版本并刷新包装材料；已在活动版本时幂等返回且不增加迁移计数；已销毁封套返回 ErrEnvelopeDestroyed。
9. DestroyVersion 只能销毁非活动版本；活动版本返回 ErrVersionActive；未知版本返回 ErrVersionNotFound；未知租户返回 ErrTenantNotFound。
10. DestroyVersion 在同一原子步骤里把目标版本标为已销毁，并把所有仍引用该版本的未销毁封套标为已销毁，返回受影响封套数；已销毁版本再次销毁返回 ErrVersionDestroyed。
11. EnvelopeInfo 返回副本；Stats 返回租户数、版本数、活动版本数、封套数、未销毁数、已销毁数与迁移次数。
12. 快照保留租户、版本状态、封套、请求编号幂等记录与封套序号；恢复后已销毁版本与封套保持销毁，仅解密版本不得提升为活动，活动版本保持唯一；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：轮换与建封套并发时，封套只能落在轮换前或轮换后的活动版本，不得落到仅解密版本，也不得出现半写状态（并发/原子）；同一封套的并发重新包装只能产生一次迁移计数（并发/原子）；版本号与请求编号的幂等记录必须随快照往返，恢复不得复用已销毁版本号或重复创建封套（快照/恢复）；版本数与未销毁封套数都有硬上限（上限/预算）；版本号单调递增、封套编号单调递增（确定性/顺序）。

请交回轮换前后封套落在哪个版本、销毁版本时受影响的封套数量，以及重复请求编号两次提交得到的封套标识。

## 运行方式

```bash
go test ./...
```
