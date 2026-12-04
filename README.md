# batch59-go-game-render-08

模块路径 `gsb/batch59-go-game-render-08`，文件 `decal_compositor.go`，包名 `task`，核心类型 `DecalCompositor`。

## 题面

同一面墙在一帧内登记了多张弹孔贴花，最该显示的那张却被后登记的弱贴花挤掉；帧号从 12 直接推进到 15 后，本应还剩两帧寿命的痕迹整片消失；从快照恢复后的第一次推进，剩余帧数又按错误基准重算，痕迹提前褪净。需要在模块 `gsb/batch59-go-game-render-08` 的文件 `decal_compositor.go` 中实现包名 `task`、核心类型 `DecalCompositor` 的贴花渲染合成器，按接收面维护有序贴花栈，用逻辑帧号而不是真实时间推进淡出。

公开接口：`NewDecalCompositor(cfg DecalConfig) *DecalCompositor`、`Config() DecalConfig`、`Register(spec DecalSpec) (DecalInfo, error)`、`Remove(decalID string) error`、`Advance(frameID uint64) (AdvanceResult, error)`、`ReceiverLayers(receiverID string) (ReceiverLayers, bool)`、`DecalInfo(decalID string) (DecalInfo, bool)`、`DecalCount() int`、`ReceiverCount() int`、`Stats() DecalStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`、`Reset()`。

行为与边界：
1. 接收面上限、总上限与默认寿命都必须为正，否则返回 ErrBadConfig；贴花编号与接收面标识去空白后非空，投影矩形四个值有限、宽高为正且落在接收面内，寿命为负拒绝，统一返回 ErrBadDecal；编号重复返回 ErrDecalExists。
2. 寿命为零使用默认寿命；到期帧等于当前帧加寿命，剩余帧数按到期帧与当前帧的差计算；登记序号从 1 开始递增并在移除后不复用。
3. 接收面满额时只有严格更高优先级的贴花能替换当前最低优先级中登记最早的一张，被替换者立即不可见并计入替换数；来者优先级不更高则返回 ErrReceiverFull，接收面状态不变。
4. 总上限是硬上限；目标接收面没有可替换对象且总数已满时返回 ErrTotalBudget；Remove 成功立即释放一个总名额。
5. ReceiverLayers 按优先级降序、同优先级按登记序号升序返回副本；未知接收面返回 false；DecalInfo 同样返回副本，未知编号返回 false。
6. Advance 的帧号必须严格大于当前帧，重复、回退或为零都返回 ErrFrameOrder；一次推进的差值就是两个不同帧号之差。
7. 推进按差值扣减每条贴花的剩余寿命，到达到期帧即移除并计入过期数；结果同时给出现帧号、推进差值、过期数与仍活跃数。
8. 推进失败不得改变帧号、剩余寿命或任何贴花，必须保持原子；成功后帧号只在全部过期处理完成后更新。
9. Remove 未知编号返回 ErrDecalNotFound；移除后同一编号可以重新登记；移除不影响其他接收面的顺序。
10. ReceiverCount 只统计仍有贴花的接收面；DecalCount 返回当前保留总数；Stats 累计登记、拒绝、替换、过期、移除与推进帧数。
11. Snapshot 保留配置、当前帧、序号水位、每条贴花的绝对到期帧与优先级；Restore 遇到损坏载荷返回 ErrBadSnapshot 且原状态不变；恢复后帧号与到期帧必须延续。
12. Reset 清空贴花、帧号与计数但保留配置；重置后可以重新从一号序号开始登记。

硬约束：同一接收面的并发登记与推进必须原子，并发登记不得让总数超过上限；同优先级满额时后来者被拒，先到者保留；快照恢复不得复活已过期贴花，下一次推进必须按恢复出的帧号计算差值。

请交回同一接收面三次登记后的可见顺序、跨帧推进前后的剩余帧数，以及快照恢复后继续推进的到期结论。

## 运行

在题包根目录执行：

```bash
go test ./...
```

测试位于 `tests/test_decal_compositor_test.go`，只依赖标准库。
