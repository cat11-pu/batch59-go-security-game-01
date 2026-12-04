# batch59-go-game-dev-12

模块路径：`gsb/batch59-go-game-dev-12`
包名：`task`
实现文件：`raid_lockout_warden.go`
用例目录：`tests/`

## 题面

同一个副本进度编号被两名玩家同时使用，一名玩家击杀首领后另一名玩家的击杀列表仍是空的；已经有团内玩家的进度在参团名额满后仍被第三人加入；进度越过重置时刻后，同名编号带着上一期的首领记录重新出现；还有玩家把进度扩展到下一期后，队友看到的重置时刻没有变化。需要在模块 `gsb/batch59-go-game-dev-12` 的文件 `raid_lockout_warden.go` 中实现包名 `task`、核心类型 `RaidLockoutWarden` 的副本进度登记：同一进度编号由所有绑定玩家共享首领击杀，进度按注入时钟的固定周期重置，每个进度最多允许一次延期。

公开接口：
NewRaidLockoutWarden(cfg LockoutConfig) *RaidLockoutWarden
Config() LockoutConfig
SetNow(now time.Time)
Bind(playerID, raidID, progressID string) (LockoutState, error)
RegisterKill(playerID, raidID string, boss int) (LockoutState, error)
Extend(playerID, raidID string) (LockoutState, error)
State(playerID, raidID string) (LockoutState, bool)
Summary(playerID string) []LockoutSummary
SweepExpired() int
Stats() LockoutStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求首领数、参团名额与重置周期都为正，锚点时刻非零；配置非法时绑定、登记击杀与延期返回 ErrInvalidConfig。
2. 玩家、副本与进度编号都不能为空；空值返回 ErrInvalidRequest，且不创建任何记录。
3. Bind 让玩家加入指定进度；同一玩家在同一副本只能绑定一个存活进度，重复绑定同一进度按幂等成功返回，改绑另一个进度返回 ErrWrongProgress。
4. 一个进度编号由所有绑定玩家共享：任一玩家登记的首领击杀对全部绑定玩家可见，团内人数按当前绑定的玩家计数。
5. 每个进度的参团名额有上限；名额已满时新玩家返回 ErrLockoutFull，已在进度内的玩家重复绑定不占用新名额。
6. RegisterKill 要求玩家在该副本有存活绑定，否则返回 ErrUnknownLockout；首领序号必须在 1 到首领数之间，越界返回 ErrBossOutOfRange。
7. 同一进度内同一首领只能登记一次，重复登记返回 ErrBossAlreadySlain，击杀集合不变；返回的击杀列表按首领序号升序排列。
8. Extend 要求进度内至少有一个首领已被击杀，否则返回 ErrNoSlain；每个进度只能延期一次，重复延期返回 ErrExtensionUsed。
9. 延期把该进度的重置时刻推后一个完整周期，已击杀首领保持不变；延期是共享属性，任一玩家延期后其他玩家看到同一重置时刻，该进度在 Summary 中仍只有一条记录，且重置时刻为延期后的值。
10. 进度在到达重置时刻时失效；SweepExpired 移除所有失效进度并返回移除数量。SetNow 只接受向前的时刻，回拨被忽略，已有进度的重置时刻不因回拨改变。
11. 同名进度编号在失效后重新绑定时从空进度开始，旧的首领记录与延期标记不得带入；Summary 只列出该玩家当前存活进度并按副本标识升序。
12. 快照覆盖全部进度、绑定玩家、首领集合、延期标记与绝对重置时刻，但不包含注入时钟与配置；恢复为整体替换，恢复方沿用自身时钟与配置，损坏载荷返回 ErrBadSnapshot 且保留现有内容。

硬约束：同一进度的名额占用、玩家加入与首领击杀登记必须在同一步完成，同一首领的并发登记只有一个成功（并发/原子）；参团名额与首领序号范围都是硬上限（上限/预算）；快照恢复后按绝对重置时刻继续判定，不得重置延期标记（快照/恢复）；重复绑定与重复击杀按幂等或明确冲突收口（幂等/顺序）。

请交回同一进度两名玩家看到的击杀集合、名额满前后的绑定结果，以及延期前后与重置后的存活判定。

## 运行方式

```bash
go test ./...
```
