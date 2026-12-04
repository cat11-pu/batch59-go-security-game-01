# batch59-go-safety-net-01

模块路径：`gsb/batch59-go-safety-net-01`
包名：`task`
实现文件：`dane_tlsa_arbiter.go`
用例目录：`tests/`

## 题面

TLS 连接在服务发布新的证书关联后仍被旧关联放行；策略过期后连接没有失败关闭，而是退回公共信任；同一服务的关联顺序不同，裁决选中的记录也不一样。需要在模块 `gsb/batch59-go-safety-net-01` 的文件 `dane_tlsa_arbiter.go` 中实现包名 `task`、核心类型 `DaneTlsaArbiter` 的证书关联裁决：服务归一、策略发布、失败关闭、记录选择与到期清扫。

公开接口：NewDaneTlsaArbiter(cfg DaneConfig) *DaneTlsaArbiter；Config() DaneConfig；SetNow(now time.Time)；Publish(pub TlsaPublication) (TlsaPolicy, error)；Evaluate(service ServiceKey, chain PresentedChain) (Verdict, error)；Lookup(service ServiceKey) (TlsaPolicy, bool)；Withdraw(service ServiceKey) error；SweepExpired() int；Stats() DaneStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 服务标识由主机、端口与传输层组成；主机去空白、转小写并去掉结尾点后归一，端口必须在 1 到 65535，传输层只接受 tcp 与 udp，否则返回 ErrInvalidRequest。
2. 发布至少要有一条关联；usage 只允许 0 到 3，selector 只允许 0 到 1，matching 只允许 0 到 2，越界返回 ErrUnsupportedRecord；关联数据必须非空。
3. 完全相同的关联先去重，再按 MaxRecordsPerService 检查上限；超限返回 ErrRecordBudget，原策略保持不变。
4. 存活期必须为正；MaxTTL 为正时发布有效期取发布时刻加两者较小值；发布代号从 1 开始逐次递增。
5. 未认证策略裁决返回 ErrInsecurePolicy；伪造策略优先返回 ErrBogusPolicy；两者都不得回退到公共信任。
6. 没有任何策略返回 ErrNoPolicy；已过期策略与过期墓碑返回 ErrPolicyExpired；Withdraw 删除活动策略，未知策略返回 ErrNoPolicy。
7. 到期时刻等于当前时刻即视为过期；SweepExpired 把已过期的活动策略移入墓碑并返回条数，重复清扫返回 0，墓碑不得再被当成活动策略。
8. usage 为 3 时只与叶证书关联；usage 为 2 时只与颁发者链关联，叶证书自身不算；usage 为 0 与 1 还要求呈现链已通过公共信任校验，否则返回 ErrNotPkixTrusted；同一策略混用依赖公共信任的记录时，整条策略按失败关闭处理。
9. selector 为 0 使用证书字段，为 1 使用公钥字段；matching 为 0 比较原始标识，为 1 比较 256 位摘要，为 2 比较 512 位摘要；比较忽略大小写。
10. 多条关联同时命中时，按 usage、selector、matching 与关联数据的固定顺序取第一条，裁决结果与发布顺序无关。
11. Lookup 返回深拷贝；调用方改写返回的记录不得影响后续裁决。Stats 返回活动服务数、活动记录数、接受数与拒绝数。
12. 快照必须保留活动策略、过期墓碑与各服务代号；恢复后的到期时刻沿用原绝对时刻，不得按恢复时刻重新计时；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：发布替换必须在一步内完成，并发裁决只能看到完整的旧策略或完整的新策略，不得混合新旧记录（并发/原子）；策略过期、未认证与伪造都必须失败关闭（失败关闭）；记录数量与存活期都有硬上限（上限/预算）；快照往返保留代号与绝对到期时刻，恢复后已过期墓碑不得复活（快照/恢复）；候选关联按固定元组顺序裁决，结果与发布顺序无关（确定性）。

请交回旧关联在新发布后仍被提交时的裁决、过期边界上失败关闭的结果，以及并发替换期间每次裁决命中的代号与到期时刻。

## 运行方式

```bash
go test ./...
```
