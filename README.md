# batch59-go-safety-sys-02

模块路径：`gsb/batch59-go-safety-sys-02`
包名：`task`
实现文件：`ptrace_scope_arbiter.go`
用例目录：`tests/`

## 题面

一台共享构建机上的跟踪请求越过了隔离边界：普通账号对不属于自己血缘的进程发起跟踪，进程被挂起后内存被读取；另一个请求在同一进程上成功两次，两个跟踪者同时收到停止事件，进程状态无法收敛。还有进程在执行新映像后仍向旧跟踪者上报，隔离策略形同虚设。值班人员只能看到跟踪关系存在，无法判断它是按哪一级范围、哪条血缘和哪个可转储标记被放行的。范围是 gsb/batch59-go-safety-sys-02 的 ptrace_scope_arbiter.go，核心类型为 PtraceScopeArbiter，负责进程登记、父子血缘、可转储标记、跟踪范围裁决、独占关系与执行后重置。构造用 NewPtraceScopeArbiter(cfg ScopeConfig)，主要接口包括 RegisterProcess(spec ProcessSpec) (ProcessState, error)、UnregisterProcess(pid int) (bool, error)、SetDumpable(pid int, dumpable bool) error、Attach(tracerPID, traceePID int, privileged bool) (AttachResult, error)、Detach(tracerPID, traceePID int) error、Exec(pid int, setuid bool) (ExecResult, error)、Process(pid int) (ProcessState, bool)、TracerOf(pid int) (int, bool)、Tracees(pid int) []int、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 进程标识必须为正数，父标识为 0 表示根进程；父进程必须已登记，进程不能以自身为父。重复标识返回 ErrProcessExists，登记数达到 MaxProcesses 返回 ErrProcessLimit。
2. 范围只接受 0 到 3，其他值下任何附加都返回 ErrInvalidScope。范围 0 允许任意已登记且可转储的进程互相附加；范围 1 只允许祖先对后代附加；范围 2 只允许具备管理权限的主体附加；范围 3 一律拒绝。
3. 范围 2 的放行必须同时满足管理权限与被跟踪进程可转储两个条件，缺一即拒绝；范围 1 的管理权限不能替代血缘条件。可转储标记为假时，任何范围都返回 ErrNotDumpable，SetDumpable 只能修改已登记进程。
4. 进程不能跟踪自身，返回 ErrSelfTrace；被跟踪进程是跟踪者的祖先时返回 ErrTraceCycle，父子表与跟踪关系都不能成环。
5. 同一被跟踪进程只允许一个跟踪者：相同跟踪者重复附加幂等成功且不改变镜像代次，另一个跟踪者附加返回 ErrAlreadyTraced。每个跟踪者的在跟踪进程数达到 MaxTracee 后返回 ErrTraceLimit。
6. 跟踪者与跟踪者之间可以形成链，但链上每个进程仍受范围、可转储与上限约束；Tracees 按进程标识升序返回副本，调用方修改返回值不影响内部关系。
7. 分离只接受当前跟踪者：跟踪者不符返回 ErrNotTracer，本来没有跟踪者返回 ErrNotAttached，未知进程返回 ErrProcessNotFound。分离后跟踪关系立即消失，可被其他跟踪者重新附加。
8. Exec 使镜像代次加一；若进程正被跟踪，先解除关系并在结果中报告原跟踪者，再允许按新镜像重新附加。setuid 执行把可转储标记清零，之后必须显式恢复该标记才能再次附加。
9. 注销进程只接受没有任何关系的进程：仍被跟踪返回 ErrTracedProcess，仍有在跟踪对象返回 ErrHasTracees，仍有子进程返回 ErrHasChildren；注销成功返回 true，重复注销返回 false 与 nil。
10. 快照保存全部进程的父子关系、可转储标记、镜像代次、登记代次与活动跟踪关系；恢复时校验父子表与跟踪关系无环、跟踪者唯一、进程数与限制相容。快照损坏、版本不符或关系矛盾返回 ErrBadSnapshot 且原表一点不变。
11. 全部登记、附加、分离、执行与注销在同一把锁内完成；并发附加同一被跟踪进程只能有一个成功，其余返回 ErrAlreadyTraced。快照恢复后已解除的跟踪关系不得复活，活动关系保持原跟踪者。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死，也不得访问真实进程、真实调试接口或外部服务。交回各范围级别的放行与拒绝记录、独占跟踪关系的变化序列，以及快照恢复后的父子表与活动跟踪者。

## 运行方式

```bash
go test ./...
```
