# batch59-go-game-av-05

模块路径：`gsb/batch59-go-game-av-05`
包名：`task`
实现文件：`gop_keyframe_planner.go`
用例目录：`tests/`

## 题面

直播转码集群的场景切换关键帧调度出现两类相反事故：切镜头的节目连续几秒没有关键帧，新观众接入后长时间黑屏；另一些节目按场景密集插帧，码率尖峰打满上行链路，播放端反复降档。编码器重启后，早先登记的强制请求全部消失，最长间隔从重启帧重算，观众侧看到的关键帧间隔忽长忽短。请在模块 `gsb/batch59-go-game-av-05` 的文件 `gop_keyframe_planner.go` 中实现包名 `task`、核心类型 `GopKeyframePlanner` 的关键帧调度模块：按严格递增的逻辑帧推进，在最短间隔、最长间隔、强制请求、每窗预算与请求到期之间给出唯一结论。

公开接口：
NewGopKeyframePlanner(cfg GopConfig) (*GopKeyframePlanner, error)
Config() GopConfig
RequestKeyframe(req KeyframeRequest) error
CancelRequest(id string) error
Pending() []KeyframeRequest
Advance(frame uint64) (FrameDecision, error)
LastDecision() (FrameDecision, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() GopStats

需要落地的行为：
1. 构造时校验：MinInterval 至少 1，MaxInterval 不小于 MinInterval，MaxPending 与 Window 至少 1，ForcedBudget 非负；任一项不满足返回 ErrInvalidConfig，不留半初始化对象。
2. 逻辑帧从 1 开始，首次推进必须是 1，之后只能比上一帧大 1；跳帧、回退、重复同帧返回 ErrFrameOrder。第一帧固定为关键帧，原因非空且不计入强制次数。
3. 请求编号与原因不得空白，AtFrame 至少 1，ExpireAt 不早于 AtFrame，且不得落在已处理帧上；同编号同内容重复提交无操作，内容不同返回 ErrRequestExists，已完成编号返回 ErrRequestDone。
4. 请求早于最短间隔时不能出帧，保持待处理，推进到距上一关键帧满 MinInterval 的帧再裁决，等待期间不得改写请求。
5. 距上一关键帧达到 MaxInterval 的帧必须成为关键帧，即使没有请求；这类关键帧不占强制预算，同帧已到期请求一并满足，不得再产生第二次强制。
6. 强制关键帧受滑动窗口预算约束：只统计最近 Window 个逻辑帧（含当前帧）内的强制关键帧；计数达到 ForcedBudget 时新请求不能出帧，仍保留并计入推迟次数。
7. 请求在 ExpireAt 当帧仍有效，推进到更晚帧才丢弃并计入丢弃次数；被预算挡住的请求保留到到期，不得一次被拒就删除。
8. 待处理达到 MaxPending 后新增返回 ErrRequestLimit；取消只对仍待处理者有效，取消不存在或已完成编号返回 ErrUnknownRequest，取消后的编号可重新登记。
9. Pending 按 AtFrame 升序、同帧按编号升序返回副本；LastDecision 在首次推进前返回 false，之后返回最近一帧结论。
10. 同帧多个到期请求只产生一个关键帧，原因取编号字典序最小者；关键帧、强制标记与原因必须能由帧号、请求与配置复现，不依赖调用顺序或墙上时钟。
11. 快照包含配置、最近帧、最近关键帧、强制窗口历史、待处理请求、已完成编号与计数；恢复整体替换并拒绝损坏载荷，损坏时保留原状态，恢复后继续推进的结论与未中断时一致。
12. 并发登记、取消、推进与读取必须互斥，成功写入在后续读取中完整可见，不得出现半个请求或半帧状态。

硬约束：帧序与最长间隔裁决确定（确定性/帧序）；请求编号与完成状态幂等（幂等/顺序）；待处理数量、每窗强制次数与到期共同构成上限（上限/预算）；快照保留窗口历史与已完成编号（快照/恢复）；并发读写互斥（并发/原子）。

交付时给出一次连续推进中每个关键帧的帧号、原因与是否强制，以及被预算推迟和到期丢弃的请求清单；结论要能由请求登记与帧号复现，不能按样例写死。

## 运行方式

在包根目录执行 `go test ./...`。只使用 Go 标准库，测试不依赖网络、系统时钟或外部服务。
