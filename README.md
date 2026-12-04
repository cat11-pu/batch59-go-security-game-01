# batch59-go-safety-sys-10

模块路径：`gsb/batch59-go-safety-sys-10`
包名：`task`
实现文件：`ptrace_attach_warden.go`
用例目录：`tests/`

## 题面

进程附加裁决在受限环境下被绕过：非父进程在没有特权时也能附加同用户目标，跨用户命名空间的附加同样放行；同一个目标被两个调试进程同时持有，解除时只清掉一条关系；setuid 执行后目标仍被旧关系跟踪，审计事件也看不出拒绝原因。请实现模块 `gsb/batch59-go-safety-sys-10` 中文件 `ptrace_attach_warden.go` 的包 `task`、核心类型 `PtraceAttachWarden`：按作用域、身份、命名空间、可转储状态与配额裁决附加，维护目标与跟踪者的唯一关系，并保留有上限的审计事件。

公开接口：
NewPtraceAttachWarden(cfg Config) *PtraceAttachWarden
Config() Config
SetYamaScope(scope int) error
RegisterTarget(target Target) error
UnregisterTarget(pid int) error
Target(pid int) (Target, bool)
Attach(req AttachRequest) (AttachResult, error)
Detach(tracerPID, targetPID int, requestID string) error
Exec(targetPID int, setuid bool, requestID string) error
TracedBy(targetPID int) (int, bool)
Tracees(tracerPID int) []int
Events() []AuditEvent
Stats() WardenStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含目标数、全局跟踪数、单跟踪者、审计事件四个上限与初始作用域；任一上限非正或作用域不在零到三之间时，登记、附加与执行返回 ErrInvalidConfig。
2. 登记目标要求进程号与父进程号为正、用户号非负、命名空间标识非空；违反返回 ErrInvalidRequest，重复进程号返回 ErrTargetExists，超过上限返回 ErrTargetLimit。
3. 注销目标删除目标及现有关系并记解除事件；未知目标返回 ErrTargetNotFound。SetYamaScope 只接受零到三，非法值返回 ErrInvalidRequest，改变作用域不解除已有关系。
4. 附加要求请求标识与两个进程号有效；未知目标返回 ErrTargetNotFound。相同请求标识与载荷重复提交返回首次结果并标记 Duplicate，不同载荷返回 ErrRequestConflict。
5. 一个目标只能有一个跟踪者；同一跟踪者重复附加幂等成功，不重复占配额；其它跟踪者返回 ErrAlreadyTraced。只有成功关系才记住请求标识，失败请求可换条件重提。
6. 作用域零要求同用户、可转储与同命名空间；作用域一还要求跟踪者是目标父进程或持有附加特权；作用域二必须持有特权；作用域三即使持有特权也拒绝，返回 ErrYamaDenied。
7. 没有特权时，用户号不一致返回 ErrUIDMismatch，命名空间不一致返回 ErrNamespaceMismatch，目标不可转储返回 ErrNotDumpable；持有特权可越过这三项，但不能越过作用域三、唯一关系与配额。
8. 单跟踪者已跟踪数达到上限返回 ErrTracerQuota，全局已跟踪数达到上限返回 ErrGlobalQuota；配额只在新关系建立时占用，拒绝与幂等重复都不占用。
9. 附加成功记录关系并追加允许事件；拒绝追加拒绝事件并带原因，拒绝次数加一。事件序号单调递增，超过上限只保留最近若干条。
10. 解除只允许当前跟踪者执行；没有关系返回 ErrNotTraced，跟踪者不匹配返回 ErrNotTracer。解除成功释放配额并追加事件；相同请求重复提交幂等成功，不重复释放。
11. 普通执行保持跟踪关系与可转储状态；setuid 执行把目标标为不可转储并立即解除现有关系。执行请求重复提交幂等，执行次数只计一次。
12. Tracees 按进程号升序；快照覆盖目标、关系、作用域、成功请求结果、事件序号与统计；恢复为整体替换，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一目标并发附加只能建立一个关系，配额检查与关系写入必须原子完成；事件序号不得重复或回退；单跟踪者、全局与事件三个上限都不能被绕过；快照恢复后的关系、作用域与事件序号必须与恢复前一致。

验收：交回一份附加裁决对照，列出作用域、身份、命名空间、可转储状态与最终结论，并说明幂等重复、配额耗尽与解除后的配额释放；本地执行模块自带用例须全部通过，禁止改断言、跳过或写死固定输入，所有接口仅依赖标准库。

## 运行

在题包根目录执行：

```bash
go test ./...
```

模块路径为 `gsb/batch59-go-safety-sys-10`，根包名为 `task`。

