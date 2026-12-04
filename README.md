# batch59-go-safety-vuln-07

## 题面

浏览器跨源请求的放行结果与端点声明对不上：同一份策略在预检阶段允许了自定义头，实际请求却把来源回显成通配，带凭据的会话因此被缓存层串到别的来源；另一次排查发现，运维连续两次下发相同策略，版本号却每次递增，旧版本的发现记录被反复重建，审计口径无法对齐。范围是 `gsb/batch59-go-safety-vuln-07` 的 `cors_policy_auditor.go`，包名 `task`，核心类型 `CorsPolicyAuditor`，负责端点策略登记与版本化、预检与实际请求裁决、策略缺陷发现、发现预算与快照恢复。

公开接口：`NewCorsPolicyAuditor(maxAgeCap, findingBudget int) *CorsPolicyAuditor`、`Install(endpoint string, p CorsPolicy) (InstallResult, error)`、`Remove(endpoint string) error`、`Policy(endpoint string) (CorsPolicy, bool)`、`Preflight(endpoint string, req CorsRequest) (Decision, error)`、`Evaluate(endpoint string, req CorsRequest) (Decision, error)`、`Findings() []Finding`、`SetFindingBudget(n int) error`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`、`Stats() CorsStats`。

故障与边界：
1. 端点名称不能为空；策略安装后进行规范化，来源、方法与头名按大小写不敏感比较，首尾空白被去掉。
2. 同一端点重复安装内容等价的策略必须幂等：版本不变、发现不重建、统计中的未变化次数增加。
3. 内容不同的策略安装后版本递增一，该端点上一版本的发现全部被新版本的发现替换，其他端点不受影响。
4. 来源为通配且允许凭据时，任何实际请求都不得放行，并产生一条通配与凭据冲突的发现。
5. 来源精确匹配时按规范化后的来源比较；通配来源只在不允许凭据时匹配；字面 null 来源只匹配 null 来源。
6. 预检请求的方法必须在方法白名单内；方法通配只在不允许凭据时生效，带凭据的通配方法不得放行。
7. 预检请求的每个头名都必须落在头白名单内，头名大小写不敏感；头通配在允许凭据时不得放行非简单头。
8. 预检结果的缓存时长取策略声明与审计上限的较小值；策略声明为负时按零处理，存储的策略原文不被改写。
9. 动态回显来源且未声明来源维度的缓存键变化时，产生缺失来源变化标记的发现；同一策略版本内该发现只记录一次。
10. 发现按端点、类别与策略版本去重；全局发现数量受预算限制，超出的新发现被丢弃并计入丢弃数，但不影响安装结果。
11. 未登记的端点、空来源与空方法在裁决时给出可区分错误；移除不存在的端点返回未找到。
12. 快照覆盖端点策略、版本、发现与统计；恢复必须整体校验，版本或摘要不一致时保持原状态；并发安装同一策略只能有一个调用报告内容变化。

硬约束：安装与版本推进原子；发现去重按策略版本隔离；发现预算有上限且丢弃可计量；快照恢复要么整体成功要么完全不变。

交付内容为各端点版本变化记录、预检与实际请求的裁决原因、发现类别及丢弃数；不要改动随包检查，不要按固定样例写死，全部逻辑在本地完成且仅用标准库。

## 运行方式

模块路径：`gsb/batch59-go-safety-vuln-07`
包名：`task`
核心类型：`CorsPolicyAuditor`
测试文件：`tests/test_cors_policy_auditor_test.go`

在题目根目录执行：

```bash
go test ./...
```
