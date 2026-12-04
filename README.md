# batch59-go-safety-net-09

模块路径 `gsb/batch59-go-safety-net-09`，文件 `dmarc_alignment_arbiter.go`，包名 `task`，核心类型 `DmarcAlignmentArbiter`。

## 题面

发件域为 `news.example.com` 的邮件，SPF 通过但认证域是 `bounce.other.com`，DKIM 签名域是 `dkim.example.com`；系统按父域策略判成拒绝，而另一个严格对齐的域反而被放行。父域登记了拒绝、子域登记了隔离时，子域邮件却按父域拒绝处置；层级很深的发件域在策略查找时逐级展开且没有止境，单封求值把整个探测额度耗尽。需要在模块 `gsb/batch59-go-safety-net-09` 的文件 `dmarc_alignment_arbiter.go` 中实现包名 `task`、核心类型 `DmarcAlignmentArbiter` 的发件域对齐裁决器，按已登记策略和认证结果给出处置。

公开接口：`NewDmarcAlignmentArbiter(cfg DmarcConfig) *DmarcAlignmentArbiter`、`Config() DmarcConfig`、`RegisterPolicy(p Policy) (PolicyInfo, error)`、`UpdatePolicy(domain string, p Policy, expectedVersion int) (PolicyInfo, error)`、`RemovePolicy(domain string) error`、`PolicyInfo(domain string) (PolicyInfo, bool)`、`DomainCount() int`、`Evaluate(m Message) (Verdict, error)`、`Stats() DmarcStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`、`Reset()`。

行为与边界：
1. 策略条数上限与单封探测次数上限都必须为正，否则返回 ErrBadConfig。
2. 策略域去空白、转小写并去掉末尾点，必须至少含一个点且各段非空；模式只能是 none、quarantine、reject；子域模式为空时继承主模式；对齐为空按宽松处理；非法值返回 ErrBadPolicy。
3. RegisterPolicy 的版本从 1 开始，重复域返回 ErrPolicyExists，达到条数上限返回 ErrPolicyBudget。
4. UpdatePolicy 必须携带当前版本，版本不符返回 ErrPolicyStale，未知域返回 ErrPolicyNotFound，载荷域与入参不一致返回 ErrBadPolicy，成功后版本加一。
5. RemovePolicy 对未知域返回 ErrPolicyNotFound；移除后重新登记从版本 1 开始。
6. Evaluate 先检查消息编号与发件域非空；SPF 通过必须带认证域；DKIM 通过必须至少一个非空签名域；非法消息返回 ErrInvalidMessage，且不消耗探测额度。
7. 策略查找从完整发件域开始，逐级去掉最左域名段，命中第一个已登记后缀即停止；探测次数按实际检查层级计；超过上限仍无命中返回 ErrProbeBudget。
8. 精确命中使用主模式；命中父域使用子域模式；完全无策略返回 none 与 no-policy，策略域为空，探测次数等于实际检查层级。
9. 严格对齐要求认证域与策略域完全相同；宽松对齐允许认证域是策略域的子域，但必须按域名段边界判定，`notexample.com` 不算 `example.com` 的子域。
10. SPF 通过且认证域对齐记 SPF 对齐，DKIM 通过且任一签名域对齐记 DKIM 对齐；两者都对齐时原因为 aligned-both，至少一个对齐则处置为 none。
11. 没有任何对齐时处置取生效模式：精确命中用主模式，父域命中用子域模式，原因为 no-aligned-auth；处置只会是 none、quarantine、reject 之一，父域与子域的生效模式不得混用。
12. Snapshot 保留每个策略的域、模式、对齐与版本；Restore 遇到损坏载荷返回 ErrBadSnapshot 且原状态不变；并发登记与更新必须原子，同一期望版本的并发更新只有一个成功。

硬约束：策略表与版本号的并发读写必须一致，单封求值不能看到半更新策略；策略条数与探测层级都是硬上限；快照恢复后版本必须延续，旧版本提交不得被接受；处置结果与原因必须同时返回，不能只给模式不给依据。

请交回一条 SPF 未对齐但 DKIM 宽松对齐邮件的处置与原因、深层发件域的探测次数与超限结论，以及父域策略换版后的生效版本。

## 运行

在题包根目录执行：

```bash
go test ./...
```

测试位于 `tests/test_dmarc_alignment_arbiter_test.go`，只依赖标准库。
