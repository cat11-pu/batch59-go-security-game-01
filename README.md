# batch59-go-safety-net-04

<!--PROMPT-START-->
分支与总部已用证书完成认证，重建子安全关联时出现两类问题：一次换键把流量切到新关联后，旧关联仍被当作可用目标，重复的创建报文又生成了第二套 SPI，导致同一条隧道出现两个入站映射；另一次对端重发了同一消息号的创建请求，本端却新建了子关联，消息号水位随之后退。需要在模块 `gsb/batch59-go-safety-net-04` 的文件 `ike_child_sa_arbiter.go` 中实现包名 `task`、核心类型 `IkeChildSaArbiter` 的子安全关联裁决器。

公开接口：
NewIkeChildSaArbiter(cfg IkeConfig) *IkeChildSaArbiter
Config() IkeConfig
SetNow(now time.Time)
RegisterIkeSa(peerID string, outboundSPI uint64) error
CreateChild(req ChildRequest) (ChildResult, error)
RekeyChild(childID string, req ChildRequest) (ChildResult, error)
DeleteChild(childID string, messageID uint64) error
Child(childID string) (ChildRecord, bool)
PeerChildren(peerID string) []ChildRecord
ExpireDue() int
Stats() IkeStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记对等体要求标识非空、出站 SPI 非零；同一标识重复登记返回 ErrPeerExists，SPI 已被任何对等体或子关联占用返回 ErrSpiInUse。
2. 创建请求要求子关联标识、对等体标识非空，提议数量不超过上限，流量选择器非空且为合法前缀；非法输入返回 ErrInvalidRequest，提议超限返回 ErrProposalBudget。
3. 提议按请求顺序逐个匹配本端允许的加密与完整性算法，选中第一个都支持的提议；有效存活期取请求值与配置上限的较小者；没有可用提议返回 ErrNoProposal。
4. 流量选择器按前缀解析并去重；换键时新选择器必须被旧选择器完全包含，出现扩张返回 ErrSelectorWiden。
5. 入站与出站 SPI 都从配置范围取最小可用值，并跳过所有在用值；显式申请的 SPI 越界返回 ErrSPIOutOfRange，已被占用返回 ErrSpiInUse，范围耗尽返回 ErrSPIExhausted。
6. 每个对等体的子关联数量（含正在抽干的旧关联）不得超过上限，超出返回 ErrChildBudget。
7. 每个对等体维护单调消息号水位：小于水位返回 ErrMessageStale；等于水位且请求内容完全相同时返回原结果并标记为重放，不再消耗 SPI 或额度；等于水位但内容不同返回 ErrMessageConflict。
8. 只有成功的创建、换键或删除才推进消息号水位；校验失败不得推进，后续更大消息号仍可继续处理。
9. 换键要求旧关联处于活跃状态；新关联建立后旧关联转入抽干并记录抽干截止时刻，同时只允许一个活跃的换键结果，对抽干中的旧关联再次换键返回 ErrRekeyInFlight。
10. 删除对活跃或抽干中的关联生效并释放其 SPI；子关联不存在返回 ErrChildNotFound；已删除的关联不能被查询到。
11. 生命周期到期先转入抽干，抽干窗口结束后才移除；ExpireDue 返回本次迁移或移除的条数，没有到期项返回零；迁移与移除都累计到 Stats 的 Expired。
12. 快照要保留对等体、消息号水位与上次操作、子关联状态、SPI 占用和到期时刻；恢复后旧消息号仍按水位拒绝，损坏载荷返回 ErrBadSnapshot 且现有内容不变；快照不保存场景时钟，恢复后的到期判断以恢复后设置的时刻为准。

硬约束：SPI 取号与消息号水位推进必须在同一步完成，并发创建同一消息号只有一个产生新关联（并发/原子）；消息号严格递增，同一消息号同一内容按幂等重放返回原结果，水位推进确定（确定性/幂等/顺序）；每个对等体的子关联数量与 SPI 范围都是硬上限（上限/预算）；快照恢复不得重置消息号水位或复活已删除关联（快照/恢复）。

请交回一次换键后新旧关联的并存状态与 SPI 占用表、同一消息号并发创建的胜负计数，以及抽干窗口结束时的关联移除结果；不得改动随附验证、跳过或按固定输入写死，只做本地实现且仅依赖标准库。
<!--PROMPT-END-->

## 运行

模块路径：gsb/batch59-go-safety-net-04
包名：task
核心类型：IkeChildSaArbiter
源文件：ike_child_sa_arbiter.go

```bash
go test ./...
```
