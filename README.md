# batch59-go-safety-vuln-04

边缘转发层与源站对同一个请求的正文边界判断不一致：审计记录里请求长度为 120，源站却按分块编码继续读到下一个请求的开头，后续请求被拼进了前一个请求；另一条链路上，两侧都按长度处理但计算出的长度不同，告警却没有留下可复核的证据。排查发现判定逻辑只检查单个头，没有按转发顺序逐跳重放，也没有把长度与传输编码的冲突固化成可追溯的结论。请在模块 `gsb/batch59-go-safety-vuln-04` 的文件 `smuggle_boundary_arbiter.go` 中实现包名 `task`、核心类型 `SmuggleBoundaryArbiter` 的请求边界仲裁账本，负责登记转发跳、接收请求、逐跳判定正文框架、生成或抑制证据，并支持快照恢复。

公开接口：NewSmuggleBoundaryArbiter(limits Limits) *SmuggleBoundaryArbiter；RegisterHop(policy HopPolicy) error；Submit(req Request) (string, error)；Evaluate(auditID string) (Verdict, error)；VerdictFor(requestID string) (Verdict, bool)；Findings(now int64) []Finding；Suppress(fingerprint string, until int64, reason string) error；Stats() Stats；Snapshot() (State, error)；Restore(state State) error；Reset()。

行为与边界：
1. 跳标识非空且全局唯一，顺序号不得重复；登记数量超过上限返回 ErrLimit，重复标识返回 ErrDuplicateHop。
2. 每个请求必须为每个已登记跳提供且只提供一条观测；未知跳返回 ErrUnknownHop，重复或缺失返回 ErrInvalid，且不得写入账本。
3. 同一请求标识重复提交且内容一致时返回原审计编号，请求计数不增加；内容不一致返回 ErrConflict，原结论保持不变。
4. 长度头逐个去空白后按十进制解析，出现非法值、负值或多个不同值都判为框架歧义，该跳结论标记为歧义。
5. 传输编码按逗号拆成记号，去掉记号两侧空白并统一小写；最后一个记号不是 chunked，或 chunked 出现在中间，均判为歧义。
6. 长度与传输编码同时出现时按跳策略裁决：严格模式判歧义，优先传输编码取分块，优先长度取长度值。
7. 相邻跳的裁决结果按框架方式和长度比较，任一不同即生成分歧证据，结论为可疑；任意跳歧义则结论为阻断，阻断优先于可疑。
8. 逐跳裁决必须按登记顺序执行，而不是按请求内观测的排列顺序；同一审计编号重复求值返回同一结论，不重复生成证据。
9. 证据按方法、目标、跳标识和证据码生成稳定指纹；抑制只影响可见证据集合，不改变已生成的结论，抑制在给定期刻到期后重新可见。
10. 证据总数有上限；达到上限后新请求不得再产生证据，已有证据和结论原样保留。
11. 快照覆盖跳、请求、结论、证据、抑制和审计编号；恢复是整体替换，不得复活已消费的审计编号；Reset 清空求值账本但保留跳登记。
12. 统计返回已登记跳数、请求数、三类结论数量和证据数；并发提交与求值必须串行成一条可见历史。

硬约束：同一请求的提交、求值与证据落账必须原子完成（并发/原子）；重复提交与重复求值必须幂等且按跳顺序裁决（幂等/顺序）；跳数、头值数与证据数各有上限（上限/预算）；快照恢复后结论、证据和抑制到期时刻不得重置（快照/恢复）。

验收：交付前测试目录中的用例应全部通过；不得改动测试文件或在实现里写死固定输入；另需给出一次阻断请求的逐跳裁决与证据指纹、一次抑制前后的可见性对照，以及快照恢复前后的结论对照；全部实现只使用标准库，运行在本地。

## 运行方式

模块路径：`gsb/batch59-go-safety-vuln-04`
包名：`task`
实现文件：`smuggle_boundary_arbiter.go`

在题包根目录执行：

```bash
go test ./...
```
