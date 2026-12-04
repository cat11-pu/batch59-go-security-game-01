# batch59-go-safety-other-03

模块路径：`gsb/batch59-go-safety-other-03`
包名：`task`
实现文件：`crypto_shred_vault.go`
用例目录：`tests/`

## 题面

按主体删除数据后，本应隔离的对象仍能被旧任务读出：销毁只更新了主体状态，没有让该主体下已包裹的对象密钥失效；另一个事故是销毁与主密钥轮换同时发生时，轮换把旧包裹重新写回，残留对象继续可读。范围是 `gsb/batch59-go-safety-other-03` 的 `crypto_shred_vault.go`，包名 `task`，核心类型 `CryptoShredVault`，负责主体密钥、对象密钥包裹、主密钥轮换、销毁与残留校验。公开接口：
NewCryptoShredVault(cfg VaultConfig) *CryptoShredVault
Config() VaultConfig
RegisterSubject(subjectID, masterKeyID string) error
RegisterObject(objectID, subjectID, dekID string) error
RotateMasterKey(subjectID, newMasterKeyID string) (int, error)
ShredSubject(subjectID string) (ShredReport, error)
ReadObject(objectID string) (ObjectView, error)
Verify(subjectID string) (VerifyReport, error)
LookupSubject(subjectID string) (SubjectRecord, bool)
LookupObject(objectID string) (ObjectRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() VaultStats

需要落地的行为：
1. RegisterSubject 要求主体编号与主密钥编号都非空，重复登记返回 ErrSubjectExists；新主体状态为 active，代次从 1 开始，对象数为 0。
2. RegisterObject 要求对象编号、主体编号、对象密钥编号都非空；主体必须存在且处于 active，否则分别返回 ErrSubjectNotFound 与 ErrSubjectShredded；对象编号重复返回 ErrObjectExists；该主体对象数达到 MaxObjectsPerSubject 返回 ErrObjectLimit。
3. 新登记对象记录所属主体、当前主密钥、对象密钥与代次 1，状态为可读；ReadObject 返回对象编号、主体编号、对象密钥编号、主密钥编号与代次；未知对象返回 ErrObjectNotFound，不可读对象返回 ErrObjectUnreadable。
4. RotateMasterKey 只作用于 active 主体；新主密钥必须非空且不同于当前主密钥；该主体可读对象数超过 MaxRewrapPerCall 时返回 ErrRewrapBudget，且主体、对象与计数都不改变；成功后主体代次加一，全部可读对象换到新主密钥且对象代次加一，返回换包裹的对象数。
5. ShredSubject 对未知主体返回 ErrSubjectNotFound；对 active 主体先递增主体代次，再把该主体全部对象置为不可读并清除其对象密钥与主密钥引用，整个过程一次完成，返回被销毁的对象数；对已销毁主体再次调用返回幂等结果，AlreadyShredded 为 true、对象数为 0，代次不再变化。
6. 主体销毁后，RegisterObject 返回 ErrSubjectShredded，RotateMasterKey 返回 ErrSubjectShredded，ReadObject 返回 ErrObjectUnreadable；销毁一个主体不得影响其他主体的可读对象。
7. Verify 对未知主体返回 ErrSubjectNotFound；对已销毁主体返回按对象编号升序的残留可读对象列表、Shredded 为 true，列表为空时 OK 为 true；对未销毁主体只报告当前可读对象，不改变任何状态。
8. 销毁与主密钥轮换并发时，两者必须线性化：轮换先完成则随后销毁使全部对象不可读；销毁先完成则轮换返回 ErrSubjectShredded；结束后不得留下任何可读对象。
9. 快照覆盖主体状态、主密钥、代次、对象数、对象密钥、对象主密钥、对象代次与统计；恢复是整体替换，可分别恢复可读与已销毁两种状态。
10. 已销毁主体的快照恢复后再次销毁仍按幂等处理，不增加对象计数；损坏载荷返回 ErrBadSnapshot 且原状态不变。
11. LookupSubject 与 LookupObject 返回副本，调用方修改返回值不得影响内部状态；Stats 汇总主体数、active 与 shredded 数量、对象数、可读对象数、销毁次数与换包裹次数，供审计核对。
12. 配置在构造时复制，Config 返回副本；上限都按构造时的值执行，登记、轮换与销毁要么全部生效要么完全不生效。

硬约束：销毁必须幂等且原子覆盖主体全部对象；轮换受单次对象预算约束；销毁与轮换并发时按同一把锁线性化，保证最终没有可读对象；快照恢复后不可读状态与代次必须保持。需要提供的证据为四组：销毁前后各对象的读取结果、轮换预算不足时的主体与对象状态、并发销毁与轮换后的残留校验、以及可读与已销毁两份快照恢复后的读取结果；最后说明销毁一个主体后另一主体的可读对象数。

## 运行方式

```bash
go test ./...
```
