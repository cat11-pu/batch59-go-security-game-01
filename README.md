# batch59-go-safety-sys-06

模块路径：`gsb/batch59-go-safety-sys-06`
包名：`task`
实现文件：`file_lease_arbiter.go`
用例目录：`tests/`

## 题面

归档进程对一个大文件持写租约时，读取进程一直等待却没有期限；租约到期后访问方仍被挡住；有的持有者收到打断通知后继续拖延，系统没有强制收回；同一持有者的访问又被误判成冲突。请在模块 `gsb/batch59-go-safety-sys-06` 的文件 `file_lease_arbiter.go` 中实现包名 `task`、核心类型 `FileLeaseArbiter` 的文件租约模块：登记被租约保护的文件，按逻辑时刻发放读写租约，冲突访问触发打断，持有者在宽限期内释放或降级，超过期限则强制收回。

公开接口：
NewFileLeaseArbiter(cfg LeaseConfig) (*FileLeaseArbiter, error)
Config() LeaseConfig
RegisterFile(id string) error
Acquire(fileID, holder string, mode LeaseMode, tick, ttl uint64) (LeaseRecord, error)
Renew(leaseID string, tick, ttl uint64) error
Release(leaseID string) error
RequestAccess(fileID, holder string, write bool, tick uint64) (AccessOutcome, error)
Respond(leaseID, action string, tick uint64) error
Tick(tick uint64) int
Lease(id string) (LeaseRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() FileLeaseStats

需要落地的行为：
1. 构造时 MaxFiles 与 MaxLeases 至少为 1，Grace 至少为 1，不满足返回 ErrInvalidConfig，不得留下半初始化对象。
2. 文件编号不得空白且全局唯一，重复登记返回 ErrFileExists，文件数达到 MaxFiles 后新增返回 ErrFileLimit；未登记文件的操作返回 ErrUnknownFile。
3. 租约请求的时刻与存活期都必须大于零，持有者不得空白，读写权限模式只能是 read 或 write，否则返回 ErrInvalidLease；存活期换算成绝对到期时刻。
4. 同一文件同时只能存在一个活动或打断中的租约，已有租约时再次申请返回 ErrLeaseBusy；全局活动租约数达到 MaxLeases 后返回 ErrLeaseLimit。
5. 只读租约允许其他持有者只读访问，但写访问必须触发打断；写租约阻止其他持有者的读写访问；租约持有者自己的访问不算冲突，也不触发打断。
6. 冲突访问在租约处于活动态时建立打断，记录请求方与读写意图，并把截止时刻设为当前时刻加 Grace；同一租约已经处于打断态时复用原截止时刻，不得因为再次请求而顺延。
7. 打断截止时刻到达或越过后，冲突访问直接强制收回租约并放行；截止时刻之前仍返回待处理，不得提前收回，也不得无限等待。
8. 打断响应只接受 release 与 downgrade：release 立即收回租约；downgrade 只允许写租约降为只读，并且只有在请求方要读时才能解除打断，请求方要写时仍保持打断到原截止时刻。
9. 续租只延长租约自身的到期时刻，不得延长已经建立的打断截止时刻；租约在到期时刻到达后不能再续租，返回 ErrLeaseExpired。
10. Tick 推进逻辑时刻：到期租约转为 expired，超过打断截止时刻的租约转为 revoked 并计入强制收回；同一租约同时满足两种条件时先记到期，只计一次状态变化。
11. 快照包含文件集合、全部租约的活动状态、打断请求方、读写意图、到期与截止时刻以及计数；恢复整体替换并拒绝损坏载荷，损坏时保留原状态；恢复后访问裁决与恢复前一致。
12. 并发登记、申请、续租、释放、访问、响应、Tick 与快照必须互斥，成功写入在后续查询中完整可见；统计至少给出文件数、活动数、打断数、收回数、到期数、放行数、打断数与强制收回数。

硬约束：租约状态与打断截止按逻辑时刻裁决（确定性/顺序）；文件数、活动租约数与宽限期共同约束（上限/预算）；快照恢复保留打断状态与截止时刻（快照/恢复）；并发操作互斥，不同持有者的租约相互隔离（并发/原子）。

交付时给出一次只读租约被写访问打断后的释放与放行结果、一次超过宽限期的强制收回结果，以及续租前后到期时刻与打断截止时刻的对照；结论要能由文件、租约、访问与逻辑时刻复现，不能按样例写死。

## 运行方式

在包根目录执行 `go test ./...`。只使用 Go 标准库，测试不依赖网络、系统时钟或外部服务。
