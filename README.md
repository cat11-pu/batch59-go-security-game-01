# batch59-go-safety-sys-05

模块路径：`gsb/batch59-go-safety-sys-05`
包名：`task`
实现文件：`rlimit_budget_guard.go`
用例目录：`tests/`

## 题面

一台主机上的多个服务进程先后把打开文件上限调到 300，单个进程都返回成功，进程数量一多整机描述符仍然被耗尽；子进程继承父进程的上限后又跟着父进程的后续调整一起变化；低权限进程直接把硬上限改大也被接受；高权限提升没有次数约束，审计时无法说明哪一次提升越过了系统天花板。范围是 `gsb/batch59-go-safety-sys-05` 的 `rlimit_budget_guard.go`，包名 `task`，核心类型 `RlimitBudgetGuard`，负责进程登记、父子继承、软硬上限写入、按用户聚合与快照恢复。公开接口：
NewRlimitBudgetGuard(cfg RlimitConfig) (*RlimitBudgetGuard, error)
Config() RlimitConfig
RegisterRoot(pid, uid int) error
Spawn(parentPID, childPID, uid int) error
SetLimit(pid int, resource string, soft, hard uint64, privileged bool) error
GetLimit(pid int, resource string) (ResourceLimit, bool)
Release(pid int) error
UIDUsage(uid int, resource string) uint64
ProcessCount() int
ChildCount(pid int) int
Stats() RlimitStats
Snapshot() ([]byte, error)
Restore(data []byte) error
需要落地的行为：
1. 进程数上限、系统天花板、默认软硬上限、按用户聚合预算和特权提升次数必须自洽：默认软上限不得大于默认硬上限，默认硬上限与聚合预算都不得高于系统天花板，否则构造失败返回 ErrInvalidConfig。
2. RegisterRoot 要求进程号为正、用户号非负，否则 ErrInvalidProcess；重复登记 ErrProcessExists；达到进程数上限 ErrProcessLimit；未显式写入的资源按默认软硬上限返回。
3. Spawn 只接受已登记的父进程，子进程用户号必须与父进程一致，否则 ErrCredentialMismatch；子进程标识重复 ErrProcessExists；子进程在创建时复制父进程当前显式上限，之后父进程再调整不影响子进程。
4. SetLimit 要求资源名非空、软上限不大于硬上限、硬上限不超过系统天花板，否则 ErrInvalidLimit 且不改变任何记录。
5. 非特权调用可以下调硬上限，也可以在现有硬上限内上调软上限；硬上限增大返回 ErrHardIncrease。
6. 特权调用可以把硬上限提高到系统天花板以内，但每个进程的硬上限提升次数受配置约束，超过返回 ErrRaiseBudget；只有硬上限真正增大才消耗次数。
7. 同一用户同一资源的硬上限聚合不得超过按用户预算，聚合时每个进程按显式值或默认值计入；超限返回 ErrUIDBudget，写入与聚合都不生效。
8. Spawn 在建子进程前先做继承后的聚合检查，超限返回 ErrUIDBudget 且不得留下半个子进程；默认值同样参与聚合。
9. Release 只能移除没有直接子进程的进程，仍有子进程返回 ErrHasChildren；未知进程返回 ErrProcessNotFound；释放后该进程的聚合份额立即消失。
10. UIDUsage 返回某用户某资源的硬上限合计，ChildCount 返回直接子进程数；统计需区分登记、创建、写入成功、拒绝和释放。
11. 快照覆盖进程树、用户号、显式上限、提升次数与计数器；恢复为整体替换，损坏载荷返回 ErrBadSnapshot 且现有记录不变；并发登记同一进程只能有一个成功。
必须同时满足：软硬上限只能按特权与聚合规则单向调整（单调/顺序）；进程数、硬上限天花板、按用户聚合与提升次数都有硬上限（上限/预算）；快照恢复保留父子关系与提升次数（快照/恢复）；并发登记与写入原子完成（并发/原子）。交回一次父子继承前后、一次非特权硬上限提升被拒、一次按用户聚合越界的返回差异；测试文件保持原样。

## 运行方式

```bash
go test ./...
```
