# batch59-go-safety-sys-11

模块路径：`gsb/batch59-go-safety-sys-11`
包名：`task`
实现文件：`ptrace_scope_guard.go`
用例目录：`tests/`

## 题面

进程调试接入的审批范围在最近一次策略调整后出现偏差：受限范围下非祖先调用方仍能接入同用户进程，目标进程被标记为不可转储后特权调用方也被一并拒绝，目标退出后旧的跟踪关系仍留在视图里，导致新调用方无法接入。范围是 gsb/batch59-go-safety-sys-11 的 ptrace_scope_guard.go，包名 task，核心类型 PtraceScopeGuard，负责进程登记、父子关系、转储标记、范围策略、异常授权、接入与解除、进程替换与退出清理、快照恢复和审计统计。

公开接口：NewPtraceScopeGuard(scope, attemptBudget int) *PtraceScopeGuard；Register(pid, parent, uid int, dumpable bool) error；SetParent(pid, parent int) error；SetDumpable(pid int, dumpable bool) error；SetScope(scope int) error；GrantException(target, tracer int, expiresAt int64) error；Attach(tracer, target int, privileged bool, now int64) (AttachResult, error)；Detach(tracer, target int) error；OnExec(pid int, privilegeChanged bool) error；OnExit(pid int) error；TracerOf(pid int) (int, error)；Snapshot() (PtraceSnapshot, error)；Restore(s PtraceSnapshot) error；Stats() (PtraceStats, error)。

行为与边界：
1. 进程号必须为正，根进程 parent 为 0；父进程必须已经登记；重复登记同一进程拒绝；SetParent 不得让父子关系成环，缺失进程一律报错。
2. 接入者不能是目标自身；目标已有跟踪者时拒绝；一个跟踪者可以同时跟踪多个目标，但每个目标只能有一个跟踪者。
3. 范围 0 只要求同用户且目标可转储，特权调用方可以越过可转储限制；范围 1 在范围 0 基础上还要求调用方是目标祖先或持有未到期的成对异常授权，特权调用方可以越过祖先要求；范围 2 只有特权调用方或成对异常授权可以接入；非法范围拒绝。
4. 异常授权按目标与调用方成对登记，带绝对到期时刻；成功接入即消费；到期后不得再用；同一对目标的重复授权只保留较晚到期的一份。
5. 可转储为 false 且调用方没有特权时拒绝；特权调用方在范围允许时可以接入；接入成功后 TracerOf 返回跟踪者，未跟踪返回 0。
6. 解除只能由当前跟踪者发起，其他调用方拒绝；解除后目标可以重新被接入。
7. 特权发生变化的进程替换必须自动解除跟踪并把目标置为不可转储；普通替换保留原跟踪关系。
8. 进程退出时，跟踪者退出要解除它的全部目标；目标退出要清除它的跟踪关系；退出进程不再可查询，也不计入统计。
9. 每个目标维护拒绝次数；达到构造时的尝试预算后，该目标后续任何接入都拒绝，直到进程退出；拒绝次数不因解除或授权而清零。
10. Snapshot 导出范围、预算、进程、父子关系、转储标记、跟踪关系、异常授权、拒绝次数与统计；Restore 必须整体替换，非法快照不改动原状态；恢复后跟踪关系与拒绝次数继续有效。
11. 所有接入裁决和状态变更在同一临界区完成；同一目标的并发接入只能有一个成功；Stats 返回进程数、已跟踪数、拒绝总数与授权总数。

硬约束：并发与原子（裁决和写入不可分割）；快照与恢复（整体替换且失败不改状态）；上限与预算（每个目标的拒绝预算为硬上限，不因授权重置）；幂等与顺序（重复解除、重复登记的处理固定，父子链判定稳定）。

盲区提醒：异常授权到期后只忽略不删除历史记录；同一调用方对多个目标的拒绝预算彼此独立；快照恢复后已过期但尚未清理的授权仍然不可用。

验收：交回可构建的模块与测试，全部用例通过；不得修改用例、跳过或按固定输入写死；并发接入、授权到期和快照恢复自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
