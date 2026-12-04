# batch59-go-safety-auth-03

模块路径：`gsb/batch59-go-safety-auth-03`
包名：`task`
实现文件：`oidc_state_registry.go`
用例目录：`tests/`

## 题面

登录认证回调在浏览器里被连点两次，两次都换到了会话；另一个调用方的回调只改了重定向地址，也被同一个 state 放行；待处理请求表没有上限，攻击者用大量授权请求把内存撑满。请在模块 gsb/batch59-go-safety-auth-03 的文件 oidc_state_registry.go 中实现包名 task、核心类型 OidcStateRegistry 的授权请求状态登记表，负责 state 与 nonce 登记、调用方与重定向地址绑定、一次性回调消费、上限控制、快照恢复与审计统计。

公开接口：NewOidcStateRegistry(globalCap, perClientCap int) (*OidcStateRegistry, error)、Register(req AuthRequest, now int64) (Registered, error)、Consume(state, clientID, redirectURI, nonce string, now int64) (Consumed, error)、Lookup(state string, now int64) (PendingInfo, bool)、RevokeClient(clientID string) int、Prune(now int64) int、SetCaps(globalCap, perClientCap int) error、Snapshot() (RegistrySnapshot, error)、Restore(s RegistrySnapshot) error、Stats() RegistryStats、Reset()。AuthRequest 至少包含 state、nonce、调用方标识、重定向地址与有效秒数；Consumed 至少包含 state、调用方标识、nonce、会话引用与重放标记。

行为与边界：
1. 全局上限与每调用方上限都必须在 1 到 1000000 之间，否则返回 ErrInvalidConfig；SetCaps 使用同一范围，下调不驱逐已有待处理项，只阻止新登记。
2. state 与 nonce 长度为 16 到 128 且只含可见 ASCII，调用方标识非空且不超过 64 个字符，重定向地址以 https:// 开头、不超过 512 个字符且不含片段，有效秒数在 30 到 600 之间，否则返回 ErrInvalidRequest。
3. Register 以调用方给的逻辑时刻计算到期时刻；逻辑时刻为负返回 ErrInvalidClock；同一 state 已登记且参数完全一致时返回首次登记结果、不延长到期，参数不同返回 ErrStateConflict。
4. state 全表唯一；已消费或已过期的记录保留到保留期结束，期间重新登记返回 ErrStateExists，不分配替代 state。
5. 新登记先检查该调用方的待处理数量，达到每调用方上限返回 ErrClientCap；再检查全局待处理数量，达到全局上限返回 ErrGlobalCap；两个上限同时触顶时先返回 ErrClientCap；拒绝不写入任何记录。
6. Consume 按 state 查找；未登记返回 ErrStateUnknown，已过期返回 ErrStateExpired 并把该项移出待处理表，已消费且绑定全部一致时按首次结果幂等返回、重放标记为真，不再签发新会话。
7. 消费必须同时匹配调用方、重定向地址与 nonce，任一不符分别返回 ErrClientMismatch、ErrRedirectMismatch、ErrNonceMismatch，且不改变待处理项。
8. 重定向地址按登记时的字节逐一比较，不做大小写、末尾斜杠或默认端口归一化；nonce 按完整字符串比较。
9. 同一 state 的并发消费只能有一个首次成功，其余按重放返回同一会话引用；首次消费结果包含 state、调用方、nonce 与确定性的会话引用。
10. 到期判定只使用调用方给出的逻辑时刻，不读取真实时钟；now 大于或等于到期时刻按已过期处理。
11. Lookup 只返回仍在待处理表中且未到期的项，已过期或已消费返回 false；RevokeClient 原子移除该调用方全部待处理项并返回条数，已消费记录保留。
12. Prune 移除已过期待处理项与保留期结束的已消费记录，返回移除条数，保留期固定为到期后再 300 秒；Snapshot 保存待处理项、已消费结果、上限与统计，Restore 校验版本并整体替换，版本不符返回 ErrSnapshotVersion。

硬约束：同一 state 的消费必须原子，只有一个首次成功（并发/原子）；已消费结果按 state 幂等重放、待处理表按上限拒绝新登记（幂等/顺序、上限/预算）；快照恢复保留消费结果与到期时刻（快照/恢复）；到期判定只依赖逻辑时刻，不读取真实时钟（确定性）。

验收：交回同一 state 两次回调的会话引用与重放标记、八个并发消费中首次成功的数量，以及快照恢复后继续回调的结果；现有检查必须全部通过，不得改检查或按固定输入写死，只使用标准库并在本地完成。

## 运行方式

```bash
go test ./...
```
