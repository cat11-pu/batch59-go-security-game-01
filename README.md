# batch59-go-safety-net-07

安全 / 网络与通信安全

## 题面

边缘节点在恢复早期数据后出现同一份凭据被两个请求同时核销，后到的请求读到已用标记却仍继续处理；另一次纪元推进后，旧纪元的凭据仍能通过，导致回落完整握手的流量被错误放行。范围是 gsb/batch59-go-safety-net-07 的 early_data_admission.go，包名 task，核心类型 EarlyDataAdmission，负责登记用于会话恢复的早期数据凭据、检查签发时刻与所属纪元、按方法白名单和字节预算裁决，并在并发下只允许一次核销。凭据核销后保留已用标记与核销时刻，供重放判断与清理使用。

公开接口：NewEarlyDataAdmission(cfg Config) *EarlyDataAdmission；IssueGrant(id, subject string, issuedAt, maxEarlyData, epoch int64) error；Evaluate(req EarlyRequest, now int64) (Verdict, error)；RevokeGrant(id string) error；AdvanceEpoch(newEpoch int64) error；Grant(id string) (GrantInfo, bool)；Prune(now int64) int；SetAllowedMethods(methods []string) error；Snapshot() Snapshot；Restore(s Snapshot) error；Stats() Stats；Epoch() int64。

故障与边界：
1. 凭据标识或主体为空、单凭据字节上限不为正、签发纪元与当前纪元不一致时拒绝签发；重复标识返回已存在。
2. 凭据总数达到上限后新签发返回上限错误，已有凭据与纪元字节账不变。
3. 未知凭据、已撤销凭据、旧纪元凭据一律回落完整握手，并给出对应原因，不产生错误。
4. 凭据年龄为当前时刻减签发时刻；年龄为负但未超过允许偏差时按零处理，超过偏差返回时钟偏差错误。
5. 凭据年龄超过最长有效时长时回落完整握手；方法不在白名单、正文超过单凭据上限或超过纪元字节预算时同样回落。
6. 所有检查通过后才原子核销凭据并记账；核销后再次评估同一凭据回落完整握手，不重复计入接受量。
7. 方法不符或预算不足的回落不消耗凭据，修正请求后仍可使用；撤销是永久状态，重复撤销按幂等处理。
8. 纪元只能严格递增；推进后纪元字节账归零，旧纪元凭据全部回落，新纪元凭据正常签发与核销。
9. 撤销未知凭据返回不存在；撤销已核销凭据只标记撤销，不回滚已接受字节。
10. 清理删除已撤销凭据、超过保留期的已核销凭据，以及超过最长有效时长加保留期仍未核销的凭据，并返回删除数量。
11. 方法白名单不能为空且不能含空字符串；替换后只影响后续评估，已接受记录不变。
12. 快照包含配置、全部凭据、当前纪元、纪元字节账与统计；恢复时纪元必须为正、凭据标识不能重复、字节账不能为负，否则拒绝。

硬约束：同一凭据的核销是原子的，并发评估恰好一个接受、其余回落；凭据总数、单凭据字节和纪元字节都是硬预算；纪元推进提供严格顺序；快照恢复后核销状态、纪元字节账与统计必须与导出时一致。

交付：交回并发核验与旧纪元放行的定位说明、方法白名单和字节预算的边界数据，以及在项目根目录运行全部测试的结果；不得修改测试、跳过测试或按固定输入写死，只做本地实现。

## 运行方式

在模块根目录执行：

```bash
go test ./...
```

- 模块路径：`gsb/batch59-go-safety-net-07`
- 根包：`package task`
- 核心类型：`EarlyDataAdmission`
- 源文件：`early_data_admission.go`
- 测试目录：`tests/`
