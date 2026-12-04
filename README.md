# batch59-go-game-dev-02

模块路径：`gsb/batch59-go-game-dev-02`
包名：`task`
实现文件：`raid_lockout_arbiter.go`
用例目录：`tests/`

## 题面

新一周重置后，同一名玩家在两个锁定编号里各记了一次首领击杀，团队误以为拿到了两份击杀记录；另一名玩家在首领击杀前已经离队，系统仍把他算进击杀名单。扩展过的锁定在重置后又被要求重新绑定，队长无法判断哪个编号还能进、哪个编号已经作废。范围是 gsb/batch59-go-game-dev-02 的 raid_lockout_arbiter.go，核心类型为 RaidLockoutArbiter，负责团队副本锁定编号的建立、成员进出、首领击杀记账、玩家绑定、扩展与重置推进。构造用 NewRaidLockoutArbiter(cfg LockoutConfig)，主要接口包括 StartLockout(spec LockoutSpec) (LockoutState, error)、JoinLockout(lockoutID, playerID string) (LockoutState, error)、LeaveLockout(lockoutID, playerID string) error、ClaimBoss(lockoutID, playerID, bossID string) (ClaimResult, error)、ExtendLockout(lockoutID string) (LockoutState, error)、AdvanceReset() (ResetReport, error)、Admit(lockoutID, playerID string) error、Lockout(lockoutID string) (LockoutState, bool)、PlayerBinding(playerID string) (BindingState, bool)、Members(lockoutID string) ([]string, bool)、BossClaims(lockoutID, bossID string) (int, bool)、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 锁定编号与队长标识不能为空或全空白；首领列表不能为空，首领不能重复，数量超过 MaxBosses 返回 ErrBossLimit。活动锁定数达到 MaxLockouts 返回 ErrLockoutLimit，已经出现过的编号永久占用，再次建立返回 ErrLockoutExists。
2. 新建锁定处于 open，代次等于当前重置代次，队长自动成为成员；成员数上限为 MaxMembers，加入时超过返回 ErrMemberLimit。首领列表在建立时固定，之后不能增删。
3. 加入只接受活动锁定，重复加入同一玩家幂等成功且不改变成员集合；离队只接受当前成员，非成员返回 ErrNotMember。击杀前离队的玩家不获得该首领记录，但已经获得的其他首领记录与绑定继续保留。
4. 击杀要求玩家仍是成员、首领属于该锁定；玩家第一次有效击杀时绑定到该锁定，之后同一玩家在同一首领上的重复击杀幂等成功且不增加计数，返回 NewlyClaimed 为假。
5. 玩家一旦绑定，只能在绑定编号内继续击杀与进入；进入其他活动编号返回 ErrBoundElsewhere，进入绑定编号返回成功，未绑定的玩家可以进入任意活动编号。
6. 扩展只能申请一次，重复扩展返回 ErrAlreadyExtended；只有活动锁定可以扩展，已过期返回 ErrLockoutExpired。扩展必须在重置前申请，重置后保留下来的扩展锁定仍属于旧代，不能再次扩展。
7. 重置刻是确定性的逻辑代次推进：当前代次加一，未扩展的活动锁定全部转 expired，已扩展的保留为 open 并继续使用原代次；指向过期锁定的玩家绑定全部清除，指向保留锁定的绑定继续有效。
8. 过期锁定不能再加入、击杀、扩展或进入，错误统一为 ErrLockoutExpired；锁定编号即使过期也不能被新锁定复用，查询仍然能读到 expired 状态。
9. Members 按玩家标识升序返回副本，BossClaims 返回该首领的击杀人数与首领是否存在；调用方修改返回结果不影响内部记录。LockoutCount 只统计 open 锁定。
10. 快照保存当前代次、全部锁定的首领、成员、击杀、扩展与过期标记以及玩家绑定；恢复时校验首领存在、成员与击杀标识非空、绑定指向未过期锁定且玩家确有击杀。坏快照返回 ErrBadSnapshot 且原状态不变。
11. 全部建立、加入、离队、击杀、扩展、重置与恢复在同一把锁内完成；并发击杀同一玩家的两个不同锁定只能产生一个绑定与一条新记录，其余返回 ErrBoundElsewhere 或幂等结果。快照恢复后重放同一击杀请求不得增加击杀计数。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死；所有推进只依赖内存记录与逻辑重置代次，不读取系统时钟。交回重置前后的锁定状态、玩家绑定变化与首领击杀计数，以及快照恢复后的活动锁定数量。

## 运行方式

```bash
go test ./...
```
