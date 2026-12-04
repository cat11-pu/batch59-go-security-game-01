# batch59-go-safety-vuln-08

一次供应链发布在两步构建之间断链：第一步产出的制品清单没有覆盖第二步声明的输入，验证却仍然返回成功；同一个函数指纹为同一步骤提交了两份不同的链接记录，阈值按两份计算；布局到期后旧链接仍被接收；从快照恢复后已满足的步骤重新回到待定。需要在模块 `gsb/batch59-go-safety-vuln-08` 的文件 `layout_attestation_verifier.go` 中实现包名 `task`、核心类型 `LayoutAttestationVerifier` 的布局验证器，按声明顺序校验每个步骤的函数签名阈值与制品链。

公开接口：
NewLayoutAttestationVerifier(layout LayoutSpec) (*LayoutAttestationVerifier, error)
Layout() LayoutSpec
SetNow(now time.Time)
SubmitLink(link LinkRecord) error
StepState(stepName string) (StepState, bool)
LinkCount(stepName string) int
VerifyStep(stepName string) (StepResult, error)
Verify() (LayoutResult, error)
Stats() LayoutStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 布局至少包含一个步骤；步骤名称非空且唯一，函数指纹列表非空，阈值至少为 1 且不超过列表长度，制品规则只能是 MATCH 或 ALLOW_ANY，否则构造返回 ErrBadConfig。
2. SubmitLink 要求链接编号、步骤名称、函数指纹、密钥标识与签名都非空，且签名时刻不能晚于当前时刻，否则返回 ErrInvalidRequest。
3. 当前时刻到达或超过布局到期时刻后，SubmitLink 返回 ErrLayoutExpired；链接的签名时刻到达或超过到期时刻也返回 ErrLinkExpired。
4. 未知步骤返回 ErrUnknownStep；函数指纹不在该步骤授权列表内返回 ErrUnauthorizedFunctionary。
5. 相同链接编号与完全相同内容重复提交是幂等的，返回成功且不重复计数；相同链接编号但任一字段不同返回 ErrLinkConflict。
6. 同一函数指纹对同一步骤只能提交一份链接；第二份不同链接编号返回 ErrLinkConflict，不得靠多份链接抬高阈值。
7. 步骤的不同函数指纹数达到阈值即满足；满足后新的不同链接返回 ErrStepSatisfied，重复提交原来的相同链接仍按幂等处理。
8. 制品规则为 MATCH 时，从第二步起，每一步声明的每个输入路径都必须出现在前一步的产出集合中，否则该步骤不满足并返回 ErrArtifactChain。
9. 制品规则为 ALLOW_ANY 的步骤不要求与前一步的产出衔接；第一步没有前序产出，制品链检查直接通过。
10. VerifyStep 对未满足阈值的步骤返回 ErrStepPending，对制品链断开的步骤返回 ErrArtifactChain，对未知步骤返回 ErrUnknownStep；成功时返回该步骤的不同签名数、链接数与去重后的制品列表。
11. Verify 按声明顺序走完全部步骤，任一步骤未满足或链断开即失败；成功时返回每步结果供审计复核，统计返回步骤数、已满足步骤数、链接总数与去重制品数。
12. 快照要保留布局、当前时刻、已接收链接、步骤满足状态与制品集合；损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一步骤的阈值判定与链接登记必须在同一步完成，同一函数指纹的并发提交只能有一份被接受（并发/原子）；步骤满足后进入终态，不得回退为待定，链接编号与函数指纹两层去重都必须生效（幂等/顺序）；步骤按声明顺序验证，制品链只允许向前衔接（确定性/顺序）；快照恢复后不得丢失已满足状态（快照/恢复）。

请交回同一步骤两份链接的阈值计数、断链步骤的输入与上一步产出对照，以及布局到期前后一次提交的接收结论。

## 运行方式

```
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径：`gsb/batch59-go-safety-vuln-08`

包名：`task`
