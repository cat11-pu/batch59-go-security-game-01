# batch59-go-game-dev-13

模块路径：`gsb/batch59-go-game-dev-13`
包名：`task`
实现文件：`arena_pairing_board.go`
用例目录：`tests/`

## 题面

同一批等待候选在不同机器上得到不同的对阵；分数差在窗口之外的候选被提前配到一起；已经配对成功的一方没有确认，另一方继续等待却再也匹配不到；等待过久的候选被配对进新对局而不是退出。需要在模块 `gsb/batch59-go-game-dev-13` 的文件 `arena_pairing_board.go` 中实现包名 `task`、核心类型 `ArenaPairingBoard` 的竞技场配对板：按逻辑 tick 与加入序号确定性地组合整队候选，分数窗口随等待时间扩张，配对后进入限时确认。

公开接口：
NewArenaPairingBoard(cfg PairingConfig) *ArenaPairingBoard
Config() PairingConfig
SetTick(tick uint64)
Join(partyID string, mmr, roster int) (PartyTicket, error)
Leave(partyID string) error
AdvanceTick() AdvanceResult
Confirm(matchID, partyID string) (MatchOffer, error)
Offer(matchID string) (MatchOffer, bool)
Ticket(partyID string) (PartyTicket, bool)
PoolStats() PairingStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求整队人数、初始窗口、窗口步长、窗口上限、最大等待 tick、确认宽限 tick 与池上限都为正，且初始窗口不大于窗口上限；配置非法时加入返回 ErrInvalidConfig。
2. 队伍标识非空且唯一，重复加入返回 ErrAlreadyQueued；整队人数必须等于配置人数，分数不能为负，否则返回 ErrInvalidRequest。
3. 加入返回带递增序号、加入 tick 与当前窗口的候选票据；池内候选（含已配对未确认）达到上限时返回 ErrPoolFull；SetTick 只接受向前的 tick，回拨被忽略。
4. 候选的配对窗口等于初始窗口加上等待 tick 乘以窗口步长，达到窗口上限后不再扩大；窗口按较年长候选的等待时间计算。
5. AdvanceTick 先把逻辑 tick 推进一格，再处理到期未确认的对局、达到最大等待的候选，最后按加入序号从旧到新尝试配对。
6. 两名候选的分数差不超过较年长候选的窗口时配对成功，生成递增对局编号与确认截止 tick；双方进入已配对未确认状态，不参与同一 tick 的后续配对。
7. 已配对未确认的候选不能离开，返回 ErrReserved；等待中的候选可以离开，未知候选返回 ErrUnknownParty；离开后重新加入会获得新的更大序号并排在等待序列末尾。
8. 等待 tick 达到最大等待仍未配对的候选在对局配对前被移出池，并在推进结果中列出；之后重新加入会获得新的更大序号。
9. Confirm 要求对局存在、候选属于该对局且尚未到期；未知对局返回 ErrUnknownMatch，非本局候选返回 ErrNotInMatch，到期或已作废返回 ErrMatchExpired。
10. 同一方重复确认按幂等成功返回当前对局；双方都确认后对局完成，两侧退出等待池，可以重新加入新对局。
11. 确认截止 tick 前未完成双方确认时，对局在推进时作废，两侧都退出等待池并在结果中列出；Offer 查询保留该对局的作废状态。
12. 快照覆盖逻辑 tick、序号与对局编号水位、等待候选、未确认对局与累计统计，但不包含配置；恢复为整体替换，恢复方按自身配置推进，损坏载荷返回 ErrBadSnapshot 且保留现有内容。

硬约束：加入时的池上限检查与票据写入、配对时的双方状态迁移与对局编号生成必须在同一步完成（并发/原子）；池上限、等待上限与确认宽限都是硬预算（上限/预算）；同一 tick 的配对顺序只由加入序号决定，重复推进得到相同的对阵（确定性/帧序）；快照恢复保留 tick、序号水位与未确认对局（快照/恢复）。

请交回分数差跨窗口边界的配对结论、确认截止前后的对局状态，以及池满与重新加入后的序号变化。

## 运行方式

```bash
go test ./...
```
