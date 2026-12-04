# batch59-go-safety-net-13

模块路径：`gsb/batch59-go-safety-net-13`
包名：`task`
实现文件：`stream_reset_warden.go`
用例目录：`tests/`

## 题面

一条连接会话在被对端连续重置多个流之后仍然接受新的流，重置次数没有触发任何防护收口；流编号被复用后，旧流的数据仍被算到新流上；把并发上限调低以后，已有流被一起断开；排空结束后的第一批重置立刻又触发排空。需要在模块 `gsb/batch59-go-safety-net-13` 的文件 `stream_reset_warden.go` 中实现包名 `task`、核心类型 `StreamResetWarden` 的连接流表：按逻辑 tick 统计每个窗口内的重置次数，超过预算就进入排空，并严格校验流编号顺序与并发上限。

公开接口：
NewStreamResetWarden(cfg ResetConfig) *StreamResetWarden
Config() ResetConfig
SetTick(tick uint64)
OpenStream(streamID uint32) (StreamInfo, error)
CompleteStream(streamID uint32) error
ResetStream(streamID uint32) (ResetVerdict, error)
UpdateLimit(maxConcurrent int) error
StreamInfo(streamID uint32) (StreamInfo, bool)
ActiveCount() int
DrainInfo() DrainState
Stats() ResetStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求并发上限、每窗口重置预算与窗口 tick 长度都为正，排空宽限 tick 不能为负；配置非法时打开流与重置流返回 ErrInvalidConfig。
2. 打开流的编号必须为正且严格大于此前打开过的最大编号，否则返回 ErrStreamIDOrder；编号一旦关闭也不得复用。
3. 并发流数量达到上限时新流返回 ErrStreamLimit；关闭或重置流释放名额后可以继续打开；SetTick 只接受向前的逻辑 tick，回拨被忽略。
4. CompleteStream 只接受当前打开的流，正常结束不消耗重置预算；未知流返回 ErrUnknownStream，已关闭流返回 ErrStreamClosed。
5. ResetStream 关闭一条打开的流并消耗一次窗口预算；未知流返回 ErrUnknownStream，已关闭流返回 ErrStreamClosed，且不重复计入预算。
6. 窗口按 tick 除以窗口长度划分；同一窗口内的重置次数超过预算时，触发排空并返回带触发标记的结果，触发排空的那次重置仍然关闭流。
7. 排空状态下打开新流返回 ErrDraining；已有流仍可正常结束或被重置，但重置不再重复触发排空。
8. 排空持续到当前 tick 加宽限 tick 为止；到达该 tick 后连接恢复接流，且窗口重置计数从零重新开始，不沿用排空前的计数。
9. UpdateLimit 只调整后续打开的并发上限，已有流不受影响；新上限为正，非法值返回 ErrInvalidRequest。
10. 窗口边界恰好落在 tick 的整数倍时立即进入新窗口，新窗口的重置预算独立计算；同一窗口内的预算剩余数按已发生的重置递减。
11. StreamInfo 返回流状态拷贝，未知流返回 false；DrainInfo 返回是否排空、排空结束 tick 与最近触发 tick。
12. 快照覆盖流表、最大编号、逻辑 tick、当前窗口计数、排空状态与累计统计，但不包含配置；恢复为整体替换，恢复方沿用自身配置，损坏载荷返回 ErrBadSnapshot 且保留现有内容。

硬约束：打开流的名额检查与流表写入、重置流的预算扣减与排空触发必须在同一步完成，同一流的并发重置只有一个成功（并发/原子）；并发上限与每窗口重置预算都是硬上限，触发后失败关闭而不是回收已有流（上限/预算）；流编号严格递增、tick 只进不退，配对结果不依赖遍历顺序（确定性/顺序）；快照恢复保留排空结束 tick 与窗口计数（快照/恢复）。

请交回同一窗口内重置次数达到预算前后的排空状态、排空结束后的首次接流结果，以及流编号回退与并发上限下调时的处理结论。

## 运行方式

```bash
go test ./...
```
