# batch59-go-safety-sys-09

模块路径 `gsb/batch59-go-safety-sys-09`，文件 `audit_watch_registry.go`，包名 `task`，核心类型 `AuditWatchRegistry`。

## 题面

给目录加上审计监视后，`/srv/app2` 的写入也被算进 `/srv/app` 的规则；同一路径同一键重复下发让规则数暴涨并触发上限，而规则上限被当成建议值，超出后仍然继续写入；锁定后的规则集被一次快照恢复重新变成可改；三条规则同时命中一个事件时只返回了其中一条，审计证据缺少完整来源。需要在模块 `gsb/batch59-go-safety-sys-09` 的文件 `audit_watch_registry.go` 中实现包名 `task`、核心类型 `AuditWatchRegistry` 的文件审计监视登记器，管理规则、权限掩码、子树命中与不可变锁定。

公开接口：`NewAuditWatchRegistry(cfg WatchConfig) *AuditWatchRegistry`、`Config() WatchConfig`、`Add(rule WatchRule) (WatchRule, bool, error)`、`Remove(path, key string) error`、`Lock() error`、`Locked() bool`、`Rules() []WatchRule`、`RuleCount() int`、`Rule(path, key string) (WatchRule, bool)`、`Match(eventPath string) (MatchResult, error)`、`Stats() WatchStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`。

行为与边界：
1. 规则上限与单事件命中上限都必须为正，否则返回 ErrBadConfig。
2. 路径去空白并规范化，必须是绝对路径；键去空白后非空；掩码只能由读、写、执行、属性四位组成且不能为零；非法值返回 ErrBadRule。
3. 同一路径同一键重复登记时合并掩码并返回合并标记，不新增规则，也不占规则名额；子树标记不同返回 ErrRuleConflict；合并失败不得改变原掩码。
4. 新增规则达到上限返回 ErrRuleBudget；移除规则后名额立即释放；同一路径不同键各自占一个名额。
5. Remove 对未知规则返回 ErrRuleNotFound；删除后同一路径键可以重新登记，计数器保留累计值。
6. Lock 只能成功一次，之后任何新增或删除返回 ErrLocked；Locked 报告不可变状态；锁定是单向终态，没有解锁入口。
7. Rules 返回按路径升序、同路径按键升序的副本；RuleCount 返回当前规则数；Rule 按规范化路径与键查询并返回副本。
8. Match 的事件路径同样规范化且必须绝对，否则返回 ErrBadEvent；精确规则只命中完全相同的事件路径。
9. 子树规则命中自身及全部后代，但必须按目录分隔符边界匹配；根路径的子树规则覆盖全部绝对事件路径；`/srv/app2` 不能被 `/srv/app` 命中。
10. 命中数超过单事件上限时整体失败并返回 ErrMatchBudget，不返回部分结果；未超限时结果按规则顺序排列且计数一致。
11. Snapshot 保留规则、锁定标记、配置与累计计数；Restore 遇到损坏载荷返回 ErrBadSnapshot 且原状态不变；恢复到锁定快照后仍不可变，不能借恢复绕过。
12. Stats 分别累计新增、合并、删除、成功匹配与匹配拒绝次数；空注册表匹配返回零条而不是错误。

硬约束：并发新增同一路径键只能得到一条规则且掩码为各次提交的并集，并发新增不同规则不得突破上限；锁定与新增的竞争必须让锁定后的所有写入失败；快照恢复必须原样保留锁定状态与计数；同一事件的多条命中必须全部返回或整体失败，不允许只给部分证据。

请交回三条规则同时命中一个事件时的顺序与超限结论、同一路径键重复下发后的合并掩码，以及锁定快照恢复后再次新增的拒绝原因。

## 运行

在题包根目录执行：

```bash
go test ./...
```

测试位于 `tests/test_audit_watch_registry_test.go`，只依赖标准库。
