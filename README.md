# batch59-go-safety-auth-05

用户在两个浏览器页签同时发起登录，回调只带回其中一个状态串，另一个浏览器页签的随机数却被写进了同一条记录；更严重的是，回调参数里的接入方与发起时不一致，账本仍然把事务标成完成并交换了授权码。排查发现事务只保存状态串，没有绑定接入方、签发方、回调地址和随机数，也没有在消费时一次性封存。请在模块 `gsb/batch59-go-safety-auth-05` 的文件 `login_transaction_ledger.go` 中实现包名 `task`、核心类型 `LoginTransactionLedger` 的登录事务账本，负责开立事务、一次性消费、绑定校验、取消、到期清扫、上限控制与快照恢复。

公开接口：NewLoginTransactionLedger(cfg Config) *LoginTransactionLedger；Begin(clientID, issuer, redirectURI, nonce, state string, now int64) (Transaction, error)；Consume(state, clientID, issuer, redirectURI, nonce string, now int64) (Transaction, error)；Cancel(state string, now int64) error；Sweep(now int64) int；Get(state string) (Transaction, bool)；PendingCount() int；SetLimits(cfg Config) error；Stats() Stats；Snapshot() (State, error)；Restore(state State) error；Reset()。

行为与边界：
1. 接入方、签发方、回调地址、随机数与状态串都不得为空；存活期必须为正；任一不满足返回 ErrInvalid 且不创建记录。
2. 状态串全局唯一，完成、失败、过期或取消的记录都保留墓碑，不能再次用同一状态串开立；重复开立返回 ErrConflict。
3. 单接入方待处理数与全局待处理数各有上限，记录总数也有上限；达到任一上限返回 ErrLimit，已有记录不变。
4. 开立成功返回待处理事务，到期时刻等于开立时刻加存活期；同一接入方的多个浏览器页签各自独立，不共享随机数或状态串。
5. 消费按固定顺序判定：状态串不存在返回 ErrNotFound；已完成返回 ErrConsumed；失败、过期或取消返回 ErrClosed。
6. 消费时当前刻到达或超过到期时刻，先把事务置为过期并返回 ErrExpired，不得再校验绑定字段。
7. 绑定校验按原样依次比较接入方、签发方、回调地址与随机数，不做大小写或空白归一；第一个不匹配的字段写入失败原因，事务置为失败并返回 ErrMismatch。
8. 绑定全部匹配时在同一原子步骤内把事务置为完成、记录消费时刻并返回完成事务；再次消费同一状态串返回 ErrConsumed。
9. 取消只对待处理事务生效；重复取消返回成功且不重复写墓碑；已完成返回 ErrConsumed，已过期按到期处理并返回 ErrExpired。
10. 到期清扫只把待处理且已到期的事务置为过期并返回数量；已被消费或已取消的事务不受影响。
11. 调整上限时先整体校验；下调到低于当前待处理数返回 ErrLimit，现有事务全部保留，不因上限变化被回收。
12. 快照覆盖全部事务、墓碑、失败原因和统计；恢复是整体替换，完成墓碑不得消失、到期时刻不得重置；损坏快照返回 ErrBadSnapshot 且现有状态不变。

硬约束：消费的绑定校验与状态封存必须原子完成，并发消费只允许一个成功（并发/原子）；完成、失败与取消后的状态不可逆，重复消费按墓碑拒绝（幂等/顺序）；待处理数、记录总数和存活期各有上限（上限/预算）；快照恢复后墓碑、失败原因与绝对到期不得回退（快照/恢复）。

验收：测试目录中的用例都要通过；不得改测试文件，也不得写死固定输入；另需给出一次绑定不符的失败原因、一次已完成事务的墓碑拒绝，以及上限调整前后的待处理数量对照；实现只依赖标准库，验证在本地进行。

## 运行方式

模块路径：`gsb/batch59-go-safety-auth-05`
包名：`task`
实现文件：`login_transaction_ledger.go`

在题包根目录执行：

```bash
go test ./...
```
