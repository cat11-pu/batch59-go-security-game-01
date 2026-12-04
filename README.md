# batch59-go-safety-net-08

一条连接在两百毫秒内连续打开并立刻重置数百条流，防护逻辑只按单条流计费，连接仍然留在服务里，同一来源前缀随后又开了第二条连接继续同样的动作；窗口滚动后旧计数没有清零，正常连接被永久拒绝；隔离到期后连接状态仍显示为封禁。需要在模块 `gsb/batch59-go-safety-net-08` 的文件 `reset_storm_guard.go` 中实现包名 `task`、核心类型 `ResetStormGuard` 的流重置防护器，按逻辑帧窗口统计每条连接与每个对端的重置次数，并在超预算时隔离连接或封禁对端。

公开接口：
NewResetStormGuard(cfg ResetStormConfig) (*ResetStormGuard, error)
Config() ResetStormConfig
AdvanceTick(n int) int
CurrentTick() uint64
OpenStream(connID, peerID string, streamID uint32) error
CloseStream(connID string, streamID uint32) error
RecordReset(connID string, streamID uint32) error
ConnectionState(connID string) (ConnState, bool)
PeerState(peerID string) (PeerState, bool)
Stats() ResetStormStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置中的窗口长度、单连接重置上限、单对端重置上限、并发流上限与隔离时长都必须为正，否则构造返回 ErrBadConfig。
2. OpenStream 要求连接标识、对端标识非空且流编号大于零，否则返回 ErrInvalidRequest；同一连接内重复打开仍在活动状态的流编号返回 ErrStreamExists。
3. 连接首次打开流时建立连接记录与对端记录；连接处于隔离期返回 ErrConnQuarantined，对端处于封禁期返回 ErrPeerBlocked。
4. 活动流数量达到并发流上限时返回 ErrStreamBudget，不得逐出已有活动流；正常关闭一条流后可以再打开。
5. CloseStream 只接受活动流，未知或已关闭的流返回 ErrUnknownStream；正常关闭不增加重置计数。
6. RecordReset 只接受活动流，未知或已经重置的流返回 ErrUnknownStream；成功时关闭该流，并同时增加连接与对端的本窗口重置计数与累计计数。
7. 单连接本窗口重置计数超过上限时，连接进入隔离，隔离截止时刻为当前帧加隔离时长，本次重置仍然计数，返回 ErrConnBudget。
8. 单对端本窗口重置计数超过上限时，该对端下所有连接进入隔离，对端进入封禁，截止时刻规则同上，返回 ErrPeerBudget。
9. AdvanceTick 对负增量按零处理，按帧推进当前时刻；跨过窗口边界时把所有连接与对端的本窗口重置计数清零，但未到期的隔离与封禁保持原截止时刻。
10. AdvanceTick 返回本次推进中到期的隔离数量；到期后连接可以重新打开流，ConnectionState 中的隔离截止时刻归零。
11. ConnectionState 与 PeerState 返回副本，未知对象返回 false；统计返回连接数、对端数、活动流数、累计重置数、被拒绝的重置请求数与当前隔离连接数。
12. 快照要保留当前帧、窗口起点、每条连接的活动流集合与计数、对端计数以及全部隔离与封禁截止时刻；损坏载荷返回 ErrBadSnapshot，且现有状态不变。

硬约束：重置计数、流关闭与隔离判定必须在同一步完成，同一活动流的并发重置只能有一个成功（并发/原子）；每连接、每对端和活动流都有硬上限，超限失败关闭而不是淘汰旧记录（上限/预算）；窗口推进按帧号确定性计算，不得依赖真实时钟（确定性/帧序）；快照恢复后不得重置当前帧或提前解除隔离（快照/恢复）。

请交回一次连接预算超限前后的活动流与重置计数、一次对端封禁涉及的连接清单，以及窗口推进后计数清零但隔离仍生效的对照结果。

## 运行方式

```
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径：`gsb/batch59-go-safety-net-08`

包名：`task`
