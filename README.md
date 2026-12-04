# batch59-go-game-av-02

模块路径：`gsb/batch59-go-game-av-02`
包名：`task`
实现文件：`resample_phase_accumulator.go`
用例目录：`tests/`

## 题面

把一条 48 kHz 音轨转成 44.1 kHz 后，连续播放十分钟时比视频快了约半秒，块号重复提交还会让同一段音频被算两次；把输出速率在块中间改掉后，相位被清零，接缝处出现明显断裂。请在模块 gsb/batch59-go-game-av-02 的文件 resample_phase_accumulator.go 中实现包名 task、核心类型 ResamplePhaseAccumulator 的采样率转换相位累加器，负责流登记、逐块输出帧数核算、余数跨块结转、速率切换、流结束尾帧、快照恢复与统计。

公开接口：NewResamplePhaseAccumulator(maxBlockOut int) (*ResamplePhaseAccumulator, error)、RegisterStream(streamID string, inRate, outRate, channels int) error、SubmitBlock(streamID string, blockSeq uint64, inFrames int) (BlockResult, error)、SwitchOutputRate(streamID string, newRate int, atSeq uint64) error、FinishStream(streamID string) (TailResult, error)、StreamState(streamID string) (StreamState, bool)、SetBlockBudget(n int) error、Snapshot() (AccumulatorSnapshot, error)、Restore(s AccumulatorSnapshot) error、Stats() AccumulatorStats、Reset()。BlockResult 至少包含块号、输入帧数、输出帧数、余数与累计输出帧数；StreamState 至少包含输入速率、输出速率、声道、最后块号、余数与状态。

行为与边界：
1. 构造时每块输出上限必须在 1 到 65536 之间，越界返回 ErrInvalidBudget；SetBlockBudget 使用同一范围，只影响之后提交的块。
2. 输入与输出速率必须在 8000 到 192000 之间，声道数在 1 到 8 之间，流标识非空且唯一；参数非法返回 ErrInvalidStream，重复登记返回 ErrStreamExists。
3. 块号从 1 起严格连续；重复块号且输入帧数相同时返回首次结果，不推进相位也不增加统计；输入帧数不同返回 ErrBlockConflict；跳号或倒退返回 ErrBlockOrder。
4. 每块输出帧数由累计相位与输入帧数按输入输出速率比计算，整数部分输出，余数留到下一块；连续多块的余数必须结转，累计输出帧数等于按总输入帧数换算后的下取整值。
5. 单块输出帧数不得超过当前块预算，超出返回 ErrBudgetExceeded 且相位、块号与统计都不推进；随后提交合法块时，结果必须与从未发生拒绝时一致。
6. 输出速率切换只能指定下一个待提交块号，提前指定返回 ErrSwitchEarly，指定已提交块返回 ErrSwitchLate，已有待生效切换时再次指定返回 ErrSwitchPending。
7. 速率切换在该块开始时生效，切换前的相位与余数必须保留，不得清零；切换块及之后的输出按新速率计算；输入与输出速率互质且块长很小时，余数要跨很多块结转，这条路径同样不能丢余数；切换发生在余数非零的块边界时也必须保留该余数。
8. FinishStream 只允许在至少提交一个块后调用；存在待生效切换时返回 ErrSwitchPending；结束时余数不为零补一个尾帧，余数为零则尾帧为零。
9. 流结束后状态为 finished，再提交块或再次结束返回 ErrStreamClosed；StreamState 返回速率、声道、最后块号、余数、累计输出帧数与状态。
10. 未登记的流提交、切换、结束或查询分别返回 ErrUnknownStream 或 false；Reset 清空全部流并把每块输出上限恢复到构造值。
11. Snapshot 保存每路流的速率、相位、最后块号、最近结果、待生效切换与状态，但不保存被拒绝块留下的临时计数；Restore 校验版本后整体替换，版本不符返回 ErrSnapshotVersion，恢复后重复块号仍按首次结果返回。
12. 统计给出流数、已接受块数、输出帧数、被拒块数与尾帧数。

硬约束：同一流的块提交与速率切换必须串行化，失败不得留下半步状态（并发/原子）；块号严格连续、重复块号幂等（幂等/顺序）；单块输出受预算上限约束，超限整块拒绝（上限/预算）；快照恢复保留相位与最近结果（快照/恢复）。

验收：交回三段连续块的总输出帧数与理论下取整值的对照、速率切换前后的余数变化，以及快照恢复后继续提交的块结果；现有检查必须全部通过，不得改检查或按固定输入写死，只依赖标准库并在本地完成。

## 运行方式

```bash
go test ./...
```
