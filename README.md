# batch59-go-safety-net-03

模块路径：`gsb/batch59-go-safety-net-03`
包名：`task`
实现文件：`early_data_credential_guard.go`
用例目录：`tests/`

## 题面

会话恢复凭据被两个连接同时拿去做早期数据，两个连接都读到了请求体；凭据过期后仍然接受早期数据，调用方还能用一张凭据反复发送；早期数据超过允许字节数时只写入了一部分，应用层看到半条请求。请在模块 gsb/batch59-go-safety-net-03 的文件 early_data_credential_guard.go 中实现包名 task、核心类型 EarlyDataCredentialGuard 的早期数据准入闸门，负责凭据登记、年龄与字节预算裁决、一次性接受、拒绝标记、快照恢复与审计统计。

公开接口：NewEarlyDataCredentialGuard(defaultBudget int, maxAge int64) (*EarlyDataCredentialGuard, error)、IssueCredential(credentialID string, issuedAt int64, byteBudget int) (CredentialInfo, error)、AcceptEarlyData(credentialID string, now int64, bytes int) (Acceptance, error)、RejectEarlyData(credentialID string, now int64, reason string) error、CredentialStatus(credentialID string, now int64) (Status, bool)、SetMaxAge(maxAge int64) error、SetDefaultBudget(n int) error、Prune(now int64) int、Snapshot() (GuardSnapshot, error)、Restore(s GuardSnapshot) error、Stats() GuardStats。Acceptance 至少包含凭据标识、接受字节数、剩余预算与接受时刻；Status 至少包含状态、到期时刻与剩余预算。

行为与边界：
1. 默认字节预算在 1 到 4194304 之间，最大年龄在 1 到 600 秒之间，否则返回 ErrInvalidConfig；SetMaxAge 与 SetDefaultBudget 使用同一范围，后者只影响之后登记的凭据。
2. 凭据标识为 8 到 128 个可见 ASCII 字符，发给时刻非负，字节预算在 1 到默认预算之间，否则返回 ErrInvalidCredential；同一标识重复登记返回 ErrCredentialExists。
3. AcceptEarlyData 的逻辑时刻不得早于发给时刻，早于返回 ErrClockSkew；逻辑时刻大于或等于发给时刻加最大年龄时按过期拒绝，并把凭据标为已过期。
4. 单次请求字节数必须为正且不超过该凭据剩余预算；超过剩余预算返回 ErrBudgetExceeded，并把凭据整体标为已拒绝，不允许部分接受，也不扣减剩余预算。
5. 每张凭据只允许一次成功的早期数据接受；成功后状态为已接受并记录接受时刻与已用字节，再次接受返回 ErrCredentialReplayed 并把该凭据标为不可再用。
6. 并发接受同一凭据只能有一个成功，其余按重放返回错误；失败方不得改变已接受方的已用字节与剩余预算。
7. 已拒绝或已过期的凭据再次接受分别返回 ErrCredentialRejected 或 ErrCredentialExpired；拒绝原因只用于诊断，不参与后续裁决；保留期内被拒绝的凭据即使超过最大年龄也保持拒绝状态，不因状态查询改回已过期。
8. RejectEarlyData 只对已登记且未接受的凭据生效，拒绝原因不能为空白，空白返回 ErrInvalidCredential；未知凭据返回 ErrUnknownCredential，已接受返回 ErrCredentialAccepted，重复拒绝返回 ErrCredentialRejected。
9. CredentialStatus 返回发给时刻、到期时刻、剩余预算、状态与接受时刻；未登记返回 false；状态按调用方给的逻辑时刻计算，不读取真实时钟。
10. Prune 删除年龄超过最大年龄再加 3600 秒的凭据记录并返回条数；保留期内被拒绝与已接受的记录不得复用同一标识，删除后才允许重新登记。
11. Snapshot 保存每张凭据的发给时刻、字节预算、已用字节、状态与接受时刻，以及两个全局上限，快照为独立副本，不与内部记录共享可变映射；Restore 校验版本并整体替换，恢复后已接受凭据仍拒绝重放，版本不符返回 ErrSnapshotVersion。
12. 统计给出登记数、接受数、重放拒绝数、预算拒绝数、过期数与显式拒绝数。

硬约束：同一凭据的接受必须原子，只有一个连接能完成首次接受（并发/原子）；早期数据总量受该凭据剩余预算上限约束，超限整段拒绝（上限/预算）；状态判定只依赖调用方给的逻辑时刻（确定性）；快照恢复保留已用字节、状态与拒绝标记（快照/恢复）。

验收：交回同一凭据两次接受的状态与错误、恰好用满字节预算后的剩余量，以及快照恢复后重放同一凭据的结论；现有检查必须全部通过，不得改检查或按固定输入写死，只使用标准库并在本地完成。

## 运行方式

```bash
go test ./...
```
