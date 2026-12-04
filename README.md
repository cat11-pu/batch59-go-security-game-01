# batch59-go-safety-vuln-06

模块路径：`gsb/batch59-go-safety-vuln-06`
包名：`task`
实现文件：`honeytoken_registry.go`
用例目录：`tests/`

## 题面

安全运营在部署脚本和配置目录里放置诱饵凭据，攻击者一旦使用就应产生一次高置信告警。实际运行中同一诱饵被扫描器反复命中，告警风暴淹没了真正的使用；轮换后的旧值重新出现在新位置，系统又把它当成有效诱饵；快照恢复后已触发状态退回待触发，同一使用事件第二次上报又产生一次告警。请在模块 `gsb/batch59-go-safety-vuln-06` 的文件 `honeytoken_registry.go` 中实现包名 `task`、核心类型 `HoneytokenRegistry` 的诱饵凭据登记模块：登记不同位置的诱饵，按指纹匹配使用事件，维护触发、退役、轮换与事件去重。

公开接口：
NewHoneytokenRegistry(cfg HoneytokenConfig) (*HoneytokenRegistry, error)
Config() HoneytokenConfig
Place(spec HoneytokenSpec) error
Retire(id string) error
Rotate(id, newID, newFingerprint string) (Honeytoken, error)
Trip(event TripEvent) (TripResult, error)
Lookup(id string) (Honeytoken, bool)
ListByLocation(location string) []Honeytoken
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() HoneytokenStats

需要落地的行为：
1. 构造时 MaxTokens 与 MaxPerLocation 至少为 1，不满足返回 ErrInvalidConfig，不得留下半初始化对象。
2. 诱饵编号、指纹与位置都不得空白；种类只能是 credential、file 或 dns，否则返回 ErrInvalidToken。
3. 编号与指纹一旦使用就永久保留，包括已退役记录；重复编号返回 ErrTokenExists，重复指纹返回 ErrFingerprintUsed，退役不得让旧指纹重新可登记。
4. 每个位置的在用诱饵数不得超过 MaxPerLocation，全部在用诱饵数不得超过 MaxTokens；两个上限都只统计待触发与已触发，退役后释放名额。
5. 使用事件按指纹精确匹配，不做前缀或模糊匹配；未知指纹返回未命中，不产生告警也不消耗事件预算。
6. 待触发诱饵第一次被命中时转为已触发并产生唯一一次告警；同一诱饵再次被命中仍算匹配，但不再告警；已触发状态是粘性的，不能被后续事件或快照恢复改回待触发。
7. 同一事件编号重复上报时返回第一次的完整结论并标记重复，不得重复累计命中、告警或改变诱饵状态；去重表随快照一起恢复。
8. 事件时刻必须不早于已处理的最大时刻；严格更早的事件返回 ErrEventOrder，已经处理的事件编号优先按重复处理，不受时刻检查影响。
9. 退役把待触发或已触发的诱饵转为永久墓碑，再次退役返回 ErrTokenRetired，未知编号返回 ErrUnknownToken；退役后不能再参与轮换。
10. 轮换只接受仍可用的诱饵，先退役旧记录，再在相同位置以同一种类放置下一代诱饵；新编号、新指纹必须全局未使用，代号在原代号上加一，新记录从待触发开始。
11. 快照包含全部诱饵记录、状态、代号、事件去重表、已处理最大时刻与计数；恢复整体替换并拒绝损坏载荷，损坏时保留原状态；恢复后已触发与退役状态、重复事件结论与恢复前一致。
12. 并发登记、触发、退役、轮换与快照必须互斥，成功触发在后续查询中完整可见；统计至少给出待触发、已触发、退役、命中、告警、重复、退役命中与事件数，且与操作一致。

硬约束：事件编号与触发状态必须幂等（幂等/顺序）；总诱饵数、单位置数与事件时刻顺序共同约束（上限/预算、顺序）；快照恢复必须保留墓碑、粘性触发与去重表（快照/恢复）；并发触发与登记互斥（并发/原子）。

交付时给出同一诱饵两次使用、同一事件重复上报与一次轮换后的告警计数，以及恢复前后已触发与退役记录的对照；结论要能由放置、事件与快照复现，不能按样例写死。

## 运行方式

在包根目录执行 `go test ./...`。只使用 Go 标准库，测试不依赖网络、系统时钟或外部服务。
