# batch59-go-game-dev-17

模块路径：`gsb/batch59-go-game-dev-17`
包名：`task`
实现文件：`save_slot_migrator.go`
用例目录：`tests/`

## 题面

新版本发布后，旧存档读不出来；迁移半途失败，原存档已被改写且没有可回退的副本；同一存档被两次迁移，第二次从错误版本继续套用规则；字段改名时源字段缺失，却被悄悄跳过，最终生成缺字段的存档。请在模块 `gsb/batch59-go-game-dev-17` 的文件 `save_slot_migrator.go` 中实现包名 `task`、核心类型 `SaveSlotMigrator` 的存档槽迁移器：每个槽位记录版本与字段集合，迁移只能按已登记的单步链向前推进，整次迁移要么全部成功要么保持原样，迁移前可保留一份回退副本。

公开接口：
NewSaveSlotMigrator(cfg MigratorConfig) (*SaveSlotMigrator, error)
Config() MigratorConfig
RegisterMigration(spec MigrationSpec) error
Store(slotID string, version int, fields map[string]string) (SaveView, error)
Migrate(slotID string, target int, keepBackup bool) (SaveView, error)
Inspect(slotID string) (SaveView, error)
Backup(slotID string) (SaveView, error)
Rollback(slotID string) (SaveView, error)
Delete(slotID string) error
List() []SaveView
Stats() MigratorStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求槽位上限、单槽字段上限、迁移条数上限与单条操作数上限都为正，不满足返回 ErrInvalidConfig。
2. RegisterMigration 要求起始版本不小于一、目标版本恰好为起始版本加一、操作列表非空且不超过单条上限；每个起始版本只能登记一条迁移，重复返回 ErrMigrationExists，超上限返回 ErrMigrationBudget。
3. 迁移操作只允许设置、删除、改名与补默认值四种；设置要求字段名与值非空，删除要求字段名非空，改名要求源名与目标名非空且不同，补默认值要求字段名与值非空，其他情况返回 ErrInvalidMigration。
4. Store 要求槽位标识非空、版本不小于一、字段数不超过上限，否则返回 ErrInvalidSlot；重复槽位返回 ErrSlotExists，槽位达到上限返回 ErrSlotBudget；写入时按字段名排序计算摘要并随槽位保存。
5. 槽位内容对外只读：Inspect 返回字段副本，调用方改写副本不影响已存槽位；未知槽位返回 ErrUnknownSlot。
6. Migrate 要求目标版本大于当前版本，小于返回 ErrDowngrade，相等时返回当前视图且不产生副本；从当前版本到目标版本缺少任一单步迁移时返回 ErrNoMigration。
7. 迁移按版本逐级套用，每级内部按操作列表顺序执行：设置直接写入，删除要求源字段存在，改名要求源字段存在且目标名当前缺失，补默认值只在字段缺失时写入。
8. 任一级任一操作不满足前置条件，整次迁移失败并返回 ErrMigrationFailed，原槽位内容、版本与已有副本都保持不变。
9. keepBackup 为真且迁移成功时，把迁移前的内容与版本写入该槽位的回退副本，回退副本不占主槽位上限；同一槽位只保留最近一份回退副本，新副本覆盖旧副本。
10. Backup 显式生成回退副本并返回副本视图，不改变主槽位；对未知槽位返回 ErrUnknownSlot。
11. Rollback 要求存在回退副本，用副本内容替换主槽位并删除该副本；没有副本返回 ErrNoBackup，回退后再次回退仍返回 ErrNoBackup。
12. Delete 删除主槽位及其回退副本，未知槽位返回 ErrUnknownSlot；List 只列主槽位并按标识升序排列；Stats 返回槽位总数、副本数、迁移数与累计迁移数；快照覆盖迁移表、主槽位、回退副本与统计计数，恢复整体替换，损坏载荷返回 ErrBadSnapshot 且原状态不变。

硬约束：迁移的逐级计算、副本写入与主槽位替换必须原子完成，失败时主槽位与已有副本都保持原样（并发/原子）；迁移链只能按单步向前推进，版本相等不产生副本、回退只回一层（幂等/顺序）；槽位数、字段数、迁移数与单条操作数都有上限，满时拒绝新增而不驱逐已有内容（上限/预算）；快照恢复后主槽位、回退副本与版本必须与保存时一致（快照/恢复）。

最后给出迁移失败前后主槽位与副本的版本对照、字段改名缺源时的返回码，以及回退一次与再次回退的结果。

## 运行方式

```bash
go test ./...
```
