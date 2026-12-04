# batch59-go-game-av-03

<!--PROMPT-START-->
新对局上线后，音效层出现两种异常：同一帧里连续触发多个技能音效时，后一个会把前一个直接掐断，听感上出现明显爆音；另一个是低优先级的环境音在帧边界被回收后仍继续占用复音名额，导致技能音效在关键时刻没有可用实例。需要在模块 `gsb/batch59-go-game-av-03` 的文件 `polyphony_voice_ledger.go` 中实现包名 `task`、核心类型 `PolyphonyVoiceLedger` 的复音实例账本，按逻辑帧管理实例的启动、抢占、释放尾音与回收。

公开接口：
NewPolyphonyVoiceLedger(cfg VoiceConfig) *PolyphonyVoiceLedger
Config() VoiceConfig
SetMasterLimit(limit int) error
SetGroupLimit(group string, limit int) error
AdvanceFrame(frame uint64) error
Start(req VoiceRequest) (StartResult, error)
Stop(voiceID string) error
Tick() (TickResult, error)
Voice(voiceID string) (VoiceState, bool)
GroupUsage(group string) (GroupUsage, bool)
Stats() VoiceStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 实例标识与分组标识非空，优先级取 0 到 100，时长至少 1 帧，尾音帧数不得为负，增益取 1 到 100，否则返回 ErrInvalidRequest。
2. 同一标识在活跃或尾音阶段重复启动返回 ErrVoiceExists；实例完全回收后标识可以再次使用。
3. 帧号只能从当前帧前进一帧，跳跃、回退或原地推进返回 ErrFrameOrder；启动、停止和取帧都按当前帧记账。
4. 首次出现的分组自动登记并占用一个分组名额；分组名额达到配置上限时，新分组返回 ErrGroupBudget。
5. 分组活跃实例达到该组上限，或全部活跃实例达到总上限时，启动请求必须抢占一个优先级严格更低的实例；没有符合条件的实例返回 ErrNoVoice。
6. 抢占对象先取优先级最低者，优先级相同取启动帧最早者，仍相同取标识字典序最小者；被抢占实例进入释放尾音阶段，并立即让出活跃名额。
7. 尾音阶段不占用活跃名额，但受尾音渲染预算约束；预算已满时最老的尾音被立即截断，启动请求照常成功。
8. 活跃实例的自然时长耗尽后自动进入尾音；尾音帧数走完才彻底回收；尾音为零的实例在让出名额时直接回收。
9. Stop 对活跃实例立即转入尾音，对尾音实例返回 ErrVoiceInTail，对不存在实例返回 ErrVoiceNotFound。
10. 总上限或分组上限下调到低于当前活跃数时，已在播实例不被打断，新启动在用量降回上限以下前只能走抢占或失败。
11. SetMasterLimit 与 SetGroupLimit 只接受 1 到配置上限之间的整数，超出返回 ErrInvalidRequest；SetGroupLimit 对未登记分组在名额允许时先校验参数再登记；上限下调不改写已登记分组。
12. 快照要保留帧号、上限、分组、实例阶段与剩余帧数、尾音剩余和计数；恢复后尾音按剩余帧数继续，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一帧内启动、抢占与名额让出必须原子完成，并发启动同一标识只有一个成功（并发/原子）；抢占对象的选择与取帧顺序完全由帧号、优先级、启动帧和标识决定（确定性/帧序）；分组名额、总上限与尾音预算都是硬上限（上限/预算）；快照恢复不得重置帧号或复活已回收实例（快照/恢复）。

请交回一次连续触发中抢占对象的完整选择记录、同一标识并发启动的胜负计数，以及快照恢复后尾音的剩余帧数核对结果；不得改动随附验证、跳过或按固定输入写死，只做本地实现且仅依赖标准库。
<!--PROMPT-END-->

## 运行

模块路径：gsb/batch59-go-game-av-03
包名：task
核心类型：PolyphonyVoiceLedger
源文件：polyphony_voice_ledger.go

```bash
go test ./...
```
