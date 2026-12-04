# batch59-go-game-dev-04

两名玩家确认交换后，装备和金币只到了一边：提交时先扣除了发起方物品，再校验接收方负载，校验失败后发起方物品没有退回，双方确认状态却已经被清空；另一边同一件物品被双方同时放进报价，系统按两份拷贝各自结算，物品凭空多出一件。现有逻辑把校验和落账拆成多次写入，也没有把报价修订与确认绑定。请在模块 `gsb/batch59-go-game-dev-04` 的文件 `trade_swap_arbiter.go` 中实现包名 `task`、核心类型 `TradeSwapArbiter` 的交换账本，负责玩家负载登记、开立交易、暂存物品、设定金币、双方确认、原子提交、取消、到期清扫与快照恢复。

公开接口：NewTradeSwapArbiter(cfg Config) *TradeSwapArbiter；RegisterPlayer(id string, load, limit int64) error；Player(id string) (Player, bool)；OpenTrade(id, sideA, sideB string, expiresAt int64) error；Stage(tradeID, playerID string, item ItemStack) error；Unstage(tradeID, playerID, itemID string) error；SetCurrency(tradeID, playerID string, amount int64) error；Confirm(tradeID, playerID string) (int, error)；Commit(tradeID string, now int64) (CommitResult, error)；Cancel(tradeID string) error；Sweep(now int64) int；Trade(tradeID string) (TradeView, error)；Stats() Stats；Snapshot() (State, error)；Restore(state State) error。

行为与边界：
1. 玩家标识非空且只能登记一次；负载与负载上限均不得为负，重复登记返回 ErrConflict。
2. 交易编号全局唯一，双方必须是不同且已登记的玩家；任一玩家已有未结束交易时拒绝开立，未结束交易总数受上限约束。
3. 暂存物品必须属于报价方且物品编号在整笔交易内唯一；同一方重复暂存返回 ErrDuplicate，超过单方槽位上限返回 ErrLimit。
4. 撤销暂存只能移除本方当前报价中的物品；物品不存在返回 ErrNotFound，已提交交易上的任何修改返回 ErrCommitted。
5. 金币必须非负且不超过单笔上限；设置金币或任何报价变化都把修订号加一，并同时清空双方确认。
6. 确认记录玩家对当前修订号的确认；重复确认同一修订号幂等返回修订号，不重复计数。
7. 提交要求双方都对当前修订号确认；仅一方确认返回 ErrNotReady，且不得改变任何负载、报价或状态。
8. 提交按整笔交易计算双方负载：本方当前负载减去送出重量加上收到重量，任一超过负载上限返回 ErrCapacity，所有状态保持提交前的样子。
9. 提交成功在同一原子步骤内更新双方负载、清空报价归属并写入交付结果；同一交易再次提交返回首次结果，不得重复增减负载。
10. 取消只对未结束交易生效，重复取消返回成功且不重复释放；已提交交易取消返回 ErrCommitted。
11. 到期按调用方给出的逻辑时刻判断；提交时已到期返回 ErrExpired 并结束交易，Sweep 只清扫到期且未结束的交易并释放双方的开立占用。
12. 快照覆盖玩家、交易、修订、确认、交付结果与到期时刻；恢复是整体替换，已提交结果不得丢失，已到期但尚未清扫的交易在下次提交时仍按到期拒绝。

硬约束：提交的负载校验与双方落账必须原子完成，失败不得留下半成品（并发/原子）；重复提交和重复取消必须幂等，修订变化必须使旧确认失效（幂等/顺序）；单方报价槽位、单笔金币和未结束交易数各有上限（上限/预算）；快照恢复后修订、确认和绝对到期不得回退（快照/恢复）。

验收：测试目录里的用例需要全部通过；不得改动测试文件，也不得按固定输入返回结果；另需给出一次成功交换的双方负载变化、一次负载拒绝前后的修订与确认对照，以及到期清扫释放占用的记录；实现仅依赖标准库，验收在本地完成。

## 运行方式

模块路径：`gsb/batch59-go-game-dev-04`
包名：`task`
实现文件：`trade_swap_arbiter.go`

在题包根目录执行：

```bash
go test ./...
```
