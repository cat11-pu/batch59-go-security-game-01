# batch59-go-safety-sys-04

<!--PROMPT-START-->
同一台构建机上，运维账号本应只能以构建用户执行一条固定路径的发布命令，但实际可以借参数拼接执行同目录下的任意脚本；另一次策略更新只改了一条规则的顺序，原本被拒绝的提权请求突然通过，审计里却查不到是哪条规则起了作用。需要在模块 `gsb/batch59-go-safety-sys-04` 的文件 `sudo_rule_evaluator.go` 中实现包名 `task`、核心类型 `SudoRuleEvaluator` 的提权规则求值器，按规则顺序给出可解释的最终裁决。

公开接口：
NewSudoRuleEvaluator(cfg SudoConfig) *SudoRuleEvaluator
Config() SudoConfig
SetNow(now time.Time)
StageRules(gen uint64, rules []SudoRule) error
Commit(gen uint64) error
Abort(gen uint64) error
Generation() uint64
RuleCount(gen uint64) int
Evaluate(req SudoRequest) (SudoDecision, error)
Explain(req SudoRequest) (SudoTrace, error)
Stats() SudoStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. StageRules 要求代际等于当前代际加一且没有未提交暂存，否则返回 ErrGenerationMismatch 或 ErrStagingBusy；提交与放弃都要求存在对应暂存，否则返回 ErrNoStaging；提交代际与暂存不一致返回 ErrGenerationMismatch。
2. 规则标识在暂存内必须唯一，重复返回 ErrDuplicateRule；规则总数超过上限返回 ErrRuleBudget，任何一条非法都使整批暂存失败。
3. 命令必须是绝对的规范路径，含相对段、双斜杠、结尾斜杠或通配字符返回 ErrBadRule；请求里的命令不合规返回 ErrInvalidRequest。
4. 主体写成用户名或百分号开头的组名；主机写成星号或精确主机名；运行身份为空时取配置默认值；参数为空表示匹配任意参数，非空时逐位匹配，星号只匹配单个参数。
5. 摘要写成 sha256 加六十四位十六进制；格式错误返回 ErrBadRule；规则带摘要时请求必须带相同摘要，否则该规则不匹配。
6. 时间窗左闭右开：当前时刻早于生效时刻或到达失效时刻时规则不匹配；未设置的时刻端点不受约束。
7. 求值按提交顺序逐条匹配，最后一条匹配规则生效；前面的允许会被后面的拒绝覆盖，反之亦然；没有任何规则匹配时返回未匹配裁决而不是错误。
8. 允许裁决回填运行身份与是否需要口令确认；拒绝裁决同样携带最后匹配规则的标识与序号，未匹配裁决不带规则信息。
9. 每次 Evaluate 计入一次求值并按允许、拒绝、未匹配分别累计；Explain 返回全部规则的逐条匹配记录，裁决与 Evaluate 相同，但不改变统计计数。
10. 暂存规则在提交前不参与求值，求值始终使用已提交代际；提交后新代际原子替换旧代际，在途求值要么看到旧代际要么看到新代际。
11. 主机名、组名与参数按字节精确比较，主机名与组名区分大小写，规则不展开主机别名；规则参数里的星号不跨参数边界。
12. 快照要保留已提交代际、规则顺序、规则内容与统计计数；未提交暂存放不进快照，恢复后也不存在；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：规则代际提交与求值读取必须原子，并发提交只有一个成功（并发/原子）；求值严格按提交顺序、最后匹配生效，统计口径固定（确定性/顺序）；规则数量与暂存条目都是硬上限（上限/预算）；快照恢复不得改变已提交代际顺序或复活旧代际（快照/恢复）。

请交回一条允许规则被后置拒绝规则覆盖的逐条匹配记录、同一代际并发提交的胜负计数，以及带摘要规则在请求缺少摘要时的裁决结果；不得改动随附验证、跳过或按固定输入写死，只做本地实现且仅依赖标准库。
<!--PROMPT-END-->

## 运行

模块路径：gsb/batch59-go-safety-sys-04
包名：task
核心类型：SudoRuleEvaluator
源文件：sudo_rule_evaluator.go

```bash
go test ./...
```
