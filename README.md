# batch59-go-game-dev-09

模块路径：`gsb/batch59-go-game-dev-09`
包名：`task`
实现文件：`raid_lock_ledger.go`
用例目录：`tests/`

## 题面

团队副本的进度锁在连续两周之间开始错乱：有的队伍延续了上周的锁，却在新一周里重新看到已被击败的首领；有的成员同时出现在同一副本的两把锁里，击杀后只有一半人拿到进度；重复上报同一次击杀时记录会多加一次，晚加入的成员也被补发了此前的击杀。请实现模块 `gsb/batch59-go-game-dev-09` 中文件 `raid_lock_ledger.go` 的包 `task`、核心类型 `RaidLockLedger`：以副本、周次和成员归属为边界，裁决进度锁的建立、绑定、击杀记录、延续与封存，并保证并发与快照下结论一致。

公开接口：
NewRaidLockLedger(cfg Config) *RaidLockLedger
Config() Config
CurrentWeek() uint64
AdvanceWeek(week uint64) ([]LockView, error)
CreateLock(lockID, instanceID string, bosses []string) (LockView, error)
BindPlayer(lockID, playerID string) error
LeaveLock(lockID, playerID string) error
RecordKill(lockID, bossID, requestID string) (KillResult, error)
ExtendLock(lockID string) (LockView, error)
LockView(lockID string) (LockView, bool)
MemberCredits(lockID, playerID string) (int, bool)
PlayerLock(instanceID, playerID string) (string, bool)
Locks() []LockView
Stats() LockStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含成员上限、最大延续次数和首领数上限；任一上限非正时，建立、绑定、击杀与延续返回 ErrInvalidConfig，且不留半成品。当前周从 1 开始。
2. 建立锁要求锁标识、副本标识和首领列表非空，首领不重复；空锁标识返回 ErrInvalidLock，空副本标识返回 ErrInvalidInstance，空或重复首领返回 ErrInvalidBoss。同一锁标识已存在返回 ErrLockExists，首领数超过上限返回 ErrBossLimit，锁周次为当前周。
3. 绑定成员要求标识非空、锁未封存、成员数未到上限；重复绑定同一成员返回 ErrAlreadyBound，超过上限返回 ErrMemberLimit。
4. 同一成员在同一副本的同一周只能归属一把活动锁；第二把锁返回 ErrInstanceConflict。锁封存或周次推进后，该成员可在新一周重新绑定。
5. 击杀必须按首领列表顺序推进：目标必须是下一个未击败首领，跳序返回 ErrBossOrder，未知首领返回 ErrBossUnknown，已击败首领返回 ErrBossAlreadyKilled。
6. 每次击杀带请求标识；同一请求重复提交返回首次结果并标记 Duplicate，不增加击杀计数；同一请求标识用于不同首领返回 ErrRequestConflict，状态不变。
7. 击杀成功只给当时已绑定成员记进度；晚加入成员不追溯此前进度，之后的首领仍可正常参与。
8. 延续把锁推进到下一周并保留已击败首领、成员与已用延续次数，未击败首领仍按原顺序可打；延续后需等周次推进到目标周才可继续击杀；即使首领已全部击败也允许延续，已击败集合保持不变；超过最大延续次数返回 ErrExtensionLimit。
9. 延续前必须确认所有成员在目标周没有其它同副本活动锁，任一冲突返回 ErrWeekConflict 且不消耗延续次数、不改变周次。
10. AdvanceWeek 只接受严格递增周次；相同周次是无操作并返回空列表。周次推进后，早于当前周的活动锁全部封存，封存锁上的绑定、击杀、延续与离队都返回 ErrLockSealed。
11. 锁内尚未产生击杀时允许成员离队并释放名额，延续后新一周尚未产生击杀时同样允许；已有击杀后离队返回 ErrLockStarted，非成员离队返回 ErrNotMember。列表查询按周次、副本标识、锁标识升序。
12. 快照覆盖当前周、全部锁、成员、首领状态、请求结果与统计；恢复为整体替换，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一锁同一首领的并发击杀只能产生一次计数，其余请求按幂等处理或返回已击败；周次推进与锁封存必须原子完成；同输入序列的归属、击杀与延续结果必须确定。

验收：交回一份进度锁迁移记录，包含延续前后的周次、成员归属、已击败首领与计数对照，并说明同一请求重复提交时的返回差异；本地运行模块自带用例须全部通过，断言不得改动，不允许跳过或按固定输入写死，实现只依赖标准库。

## 运行

在题包根目录执行：

```bash
go test ./...
```

模块路径为 `gsb/batch59-go-game-dev-09`，根包名为 `task`。

