# batch59-go-safety-auth-02

- 领域：安全
- 子方向：身份认证
- 模块路径：gsb/batch59-go-safety-auth-02
- 根包：task
- 题面文件：resident_credential_book.go

## 题面

同一台设备上的常驻凭据名额用满后，新登记把一枚仍被标记为保护的凭据替换掉了；被替换的编号在重启后又重新登记成功，旧断言仍能通过。范围是 gsb/batch59-go-safety-auth-02 的 resident_credential_book.go，包名 task，核心类型 ResidentCredentialBook，职责是凭据登记、名额淘汰、保护标记、认证顺序与快照恢复。

公开接口：NewResidentCredentialBook(slotLimit int) *ResidentCredentialBook；Register(req RegisterRequest) (RegisterResult, error)；Authenticate(credentialID string, tick int64) error；Protect(credentialID string) error；Unprotect(credentialID string) error；Evict(credentialID, requestID string) error；Credential(credentialID string) (CredentialView, error)；List() []CredentialView；SetSlotLimit(limit int) error；Snapshot() Snapshot；Restore(s Snapshot) error。

凭据编号是设备侧生成的稳定标识，用户编号只用于展示与审计；模块不保存私钥或断言内容，只保存状态、最后使用 tick 与使用次数。所有时间都来自调用方传入的逻辑 tick，不读取系统时钟；同一 tick 内的多次认证按调用顺序处理。

行为与边界：
1. 名额上限按活跃凭据计数，活跃数不得超过上限；名额为零时任何登记都拒绝。
2. 登记要求凭据编号、用户编号与请求号非空，tick 非负；请求号为空或 tick 为负拒绝，不满足拒绝且不登记。
3. 同一凭据编号只能存在一次；活跃重复拒绝，已淘汰编号永久不可再登记，墓碑不随取消保护或名额上调消失。
4. 请求号幂等：同一请求重复提交返回原结果并标记重放；同一请求号携带不同内容拒绝，重放结果与首次结果逐字段一致。
5. 名额未满时直接登记为活跃，最后使用 tick 取登记 tick，使用次数在登记时归零。
6. 名额已满时自动淘汰最后使用 tick 最早的未保护活跃凭据；并列按编号升序，自动淘汰只比较未保护活跃凭据，保护凭据不参与。
7. 没有可淘汰候选时登记拒绝，活跃集合不变；淘汰与登记在同一步完成，不能只淘汰不登记，淘汰记录保留原最后使用 tick 供审计。
8. 认证只允许活跃凭据；未知凭据返回未找到，tick 小于该凭据最后使用 tick 时拒绝且不更新。
9. 保护与取消保护只作用于活跃凭据；保护不改变最后使用 tick，取消保护也不改变使用顺序。
10. 显式淘汰允许作用于任意活跃凭据，包括保护凭据；不要求先取消保护，请求号幂等，淘汰后编号进入不可复用墓碑。
11. 名额上限下调只在活跃数不超过新上限时成功，否则拒绝且上限不变；上调立即生效。
12. 快照包含活跃凭据、淘汰墓碑、请求记录与统计；恢复时校验版本，版本不符拒绝，恢复后重放判定和自动淘汰顺序必须一致。

硬约束：并发与原子（淘汰旧凭据与登记新凭据一步完成）；幂等与顺序（请求号去重、认证 tick 单调）；上限与预算（常驻名额）；快照与恢复（墓碑、请求记录与使用顺序）。

验收：交回 ResidentCredentialBook 的登记结果、自动淘汰顺序、认证拒绝原因和墓碑恢复对照，淘汰与认证结论要能只凭登记序列复现，随题测试全部通过；不得修改测试或按固定输入写死，只做本地实现并只使用标准库。

## 运行

```bash
cd batch59-go-safety-auth-02
go test ./...
```

测试目录为 tests，包名 task，通过 impl 别名导入模块路径。只使用标准库。
