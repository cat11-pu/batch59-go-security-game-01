# batch59-go-safety-sys-13

模块路径：`gsb/batch59-go-safety-sys-13`
包名：`task`
实现文件：`sealed_memfd_warden.go`
用例目录：`tests/`

## 题面

交给隔离进程共享的内存段在标记为不可写之后仍能通过旧映射改写；段已经达到租户字节预算，扩容却仍然成功；释放还有可写映射的段没有报错，后续写入落到已释放的段上；恢复快照后新建的段编号与旧段重复。需要在模块 `gsb/batch59-go-safety-sys-13` 的文件 `sealed_memfd_warden.go` 中实现包名 `task`、核心类型 `SealedMemfdWarden` 的密封内存段管理器：封印只能增加不能撤销，写、扩容、收缩与新建可写映射分别受对应封印和租户预算约束。

公开接口：
NewSealedMemfdWarden(cfg MemfdConfig) *SealedMemfdWarden
Config() MemfdConfig
Create(owner string, size int64, seals SealSet) (Segment, error)
AddSeal(segmentID string, seals SealSet) (Segment, error)
Write(segmentID string, offset, length int64) error
Truncate(segmentID string, size int64) error
MapWritable(segmentID string) (Mapping, error)
UnmapWritable(segmentID, mappingID string) error
Release(segmentID string) error
SegmentInfo(segmentID string) (Segment, bool)
Usage(owner string) BudgetUsage
Stats() MemfdStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 所有者标识非空、段大小为正且不超过单段上限；空值或越界返回 ErrInvalidRequest。配置中的租户字节上限、段数上限与单段上限都为正，非法配置在创建时返回 ErrInvalidConfig。
2. Create 按递增编号生成段并把大小计入租户预算；初始封印按请求设置，已释放的编号永不复用；租户段数或字节预算超限返回 ErrBudgetExceeded。
3. AddSeal 只允许增加封印；请求中包含已生效封印时按并集成功返回，不产生错误；未知段返回 ErrUnknownSegment。
4. 段上存在可写映射时增加写封印返回 ErrWritableMappings，封印不变；先解除全部可写映射后可以增加写封印。
5. 写封印或未来写封印生效后，直接写返回 ErrSealedWrite；写请求的偏移与长度必须落在段大小内，越界返回 ErrOutOfRange。
6. 增长封印生效时扩容返回 ErrSealedGrow，收缩封印生效时缩容返回 ErrSealedShrink；未受对应封印约束时截断成功并更新段大小；截断到原大小时按无操作成功，不受增长或收缩封印影响。
7. 扩容需要额外的租户字节预算，预算不足返回 ErrBudgetExceeded 且段大小不变；缩容与释放归还字节预算。
8. MapWritable 在写封印或未来写封印生效时返回 ErrSealedWrite；未来写封印只阻断新的可写映射与直接写，已建立的可写映射保留；成功时生成递增映射编号并增加可写映射计数。
9. UnmapWritable 要求段与映射编号同时匹配，否则返回 ErrUnknownMapping；解除后计数递减，重复解除返回同样的未知映射错误。
10. Release 在仍有可写映射时返回 ErrMapped 且段保持不变；成功释放后段不可查询、字节与段数归还，重复释放返回 ErrUnknownSegment。
11. SegmentInfo 返回段拷贝，未知段返回 false；Usage 只统计当前占用；Stats 给出存活段数、占用字节、可写映射数与累计封印、释放计数。
12. 快照覆盖段、封印、可写映射编号与计数、下一个段编号与累计统计，但不包含配置；恢复为整体替换，恢复方按自身配置执行上限，损坏载荷返回 ErrBadSnapshot 且保留现有内容。

硬约束：增加写封印与新建可写映射必须在同一步裁决，二者不能同时成功（并发/原子）；租户字节预算与段数、单段大小都是硬上限（上限/预算）；封印集合只增不减且重复请求幂等（幂等/顺序）；快照恢复保留映射编号与封印状态（快照/恢复）。

请交回同一段在可写映射存在时增加写封印的结论、预算边界的扩容结果，以及释放前后租户占用的字节与段数。

## 运行方式

```bash
go test ./...
```
