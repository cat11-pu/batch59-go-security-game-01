# batch59-go-safety-sys-12

模块路径：`gsb/batch59-go-safety-sys-12`
包名：`task`
实现文件：`process_limit_warden.go`
用例目录：`tests/`

## 题面

批量作业的子进程在父进程下调内存硬上限后仍按旧上限分配，已终止的进程在快照恢复后又出现在视图里，未授权的调用方还能把已经下调的硬上限抬回去，全局内存用量与进程用量也对不上。范围是 gsb/batch59-go-safety-sys-12 的 process_limit_warden.go，包名 task，核心类型 ProcessLimitWarden，负责进程树、三类资源上限、软硬变更、不可回升下限、CPU 与内存记账、文件计数、全局预算、终止隔离、快照恢复和审计统计。

公开接口：NewProcessLimitWarden(globalMemory, privilegedCeiling int64) *ProcessLimitWarden；Create(pid int, limits map[LimitKind]LimitPair) error；Fork(parent, child int) error；Reap(pid int) error；LimitsOf(pid int) (ProcessLimits, error)；SetSoft(pid int, kind LimitKind, value int64) error；SetHard(pid int, kind LimitKind, value int64, privileged bool) error；ChargeCPU(pid int, millis int64) ([]WardenEvent, error)；AllocateMemory(pid int, bytes int64) ([]WardenEvent, error)；ReleaseMemory(pid int, bytes int64) error；OpenFile(pid int) ([]WardenEvent, error)；CloseFile(pid int) error；Snapshot() (WardenSnapshot, error)；Restore(s WardenSnapshot) error；Stats() (WardenStats, error)。

行为与边界：
1. Create 只接受正进程号与未登记的进程；CPU、内存、文件三类上限必须齐全，且满足 0 不大于 soft、soft 不大于 hard、hard 不大于构造时的全局上限；缺失或越界都拒绝。
2. Fork 从父进程继承当时的 soft、hard 与已记录的不可回升下限，子进程的三类用量都从零开始；父不存在、父已终止或子已存在都拒绝。
3. SetSoft 只接受 0 到当前 hard 之间的值；调低立即生效，调高不得超过 hard；失败不改变任何上限。
4. SetHard 调低时若低于当前 soft，要同步把 soft 压到新值，并把该资源记为不可回升下限；未授权调用方不得调高 hard。
5. 授权调用方调高 hard 不得超过构造时的全局上限，也不得高于该进程已记录的不可回升下限；没有下限时才可在上限内调高。
6. CPU 用量单调累加；首次越过 soft 只产生一次告警事件，之后不重复；越过 hard 产生终止事件并把进程标为已终止。
7. 已终止进程不再接受 CPU 记账、内存分配、文件打开、上限修改或再次 Fork；查询与快照仍能看到终止标记。
8. 内存分配同时受进程 soft、hard 与全局预算约束；超过 hard 一律按 hard 拒绝，未超过 hard 但超过 soft 才按 soft 拒绝，超过全局预算按预算拒绝；任一条件不满足就整笔拒绝，不产生部分占用；释放不能超过已用量，也不能把全局用量减到负数。
9. 文件打开数达到 soft 时拒绝新打开；关闭只在有已打开文件时成功；文件计数不因快照恢复而丢失。
10. Reap 只能移除没有子进程的进程，移除时归还其内存占用；有子进程时拒绝，未知进程也拒绝。
11. Snapshot 导出全局预算、全局用量、进程树、三类上限、不可回升下限、用量、告警与终止标记以及统计；Restore 整体替换，非法快照不改状态；恢复后下限与终止标记继续生效。
12. 所有上限变更、记账与快照在同一临界区完成；并发分配只能有一个成功且全局用量不超预算；同一父进程的并发 Fork 只能产生一个子进程。

硬约束：并发与原子（记账与上限变更不可分割）；快照与恢复（整体替换且失败不改状态）；上限与预算（进程硬上限、全局内存预算与授权上限同时生效）；不可回退（未授权下调后的硬下限永不放宽）。

盲区提醒：父进程下调 hard 不影响已经存在的子进程，子进程保留各自旧上限；同一父进程的并发 Fork 只能产生一个子进程，失败方不得留下半初始化进程；释放内存不能让全局用量变成负数。

验收：交回可构建的模块与测试，全部用例通过；不得修改用例、跳过或按固定输入写死；并发分配、硬下限不可回升和快照恢复自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
