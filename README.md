# batch59-go-safety-auth-01

模块路径：`gsb/batch59-go-safety-auth-01`
包名：`task`
实现文件：`pairwise_subject_registry.go`
用例目录：`tests/`

## 题面

同一主体在两个受众扇区之间移动后，已经发出的成对标识仍被继续使用；扇区改版后旧标识还能被重新签发；两个不同扇区甚至返回了相同的标识。这些现象让下游无法再依赖标识区分受众，也无法确认旧标识是否已经作废。需要在模块 `gsb/batch59-go-safety-auth-01` 的文件 `pairwise_subject_registry.go` 中实现包名 `task`、核心类型 `PairwiseSubjectRegistry` 的成对主体登记：扇区登记、调用方归属、按扇区发号、扇区改版与主体遗忘。

公开接口：NewPairwiseSubjectRegistry(cfg PairwiseConfig) *PairwiseSubjectRegistry；Config() PairwiseConfig；SetNow(now time.Time)；CreateSector(sectorID string) error；AssignClient(sectorID, clientID string) error；MoveClient(clientID, targetSectorID string) error；RotateSector(sectorID string) (int, error)；Resolve(subjectID, clientID string) (Pairing, error)；Lookup(subjectID, sectorID string) (Pairing, bool)；ForgetSubject(subjectID string) error；Stats() PairwiseStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 扇区标识与调用方标识都必须非空；重复扇区返回 ErrSectorExists，未知扇区返回 ErrSectorNotFound。
2. 每个调用方只归属一个扇区；重复登记同一归属视为成功；改投其他扇区返回 ErrClientInAnotherSector，改投必须走 MoveClient。
3. MoveClient 只改变调用方后续解析使用的扇区；目标扇区不存在返回 ErrSectorNotFound，调用方不存在返回 ErrClientNotFound，目标与当前相同视为成功；已有配对保持原样。
4. Resolve 要求主体与调用方标识非空，否则返回 ErrInvalidRequest；调用方未登记返回 ErrClientNotFound。
5. 同一主体在同一扇区同一代号内只创建一个活动配对；重复解析返回同一成对标识与同一创建时刻，不重复占用名额；同一扇区不同代号得到不同标识。
6. 同一主体在不同扇区得到不同成对标识；同一扇区同一代号内，不论通过哪个已归属调用方解析，成对标识都必须相同。
7. 每个主体的活动配对受 MaxPairingsPerSubject 限制；达到上限返回 ErrPairingBudget 且不创建配对、不留下墓碑；非正上限表示不限制。
8. RotateSector 将当前代号加一，并把该扇区当前代号的活动配对转为墓碑；旧成对标识此后不得再被返回，Lookup 只查当前代号。
9. ForgetSubject 将主体名下全部活动配对转为墓碑并把主体记为已遗忘；之后任何扇区解析该主体都返回 ErrSubjectForgotten；重复遗忘或从未出现的主体返回 ErrSubjectUnknown。
10. Lookup 只返回当前代号的活动配对；被遗忘、已轮换或不存在时返回 false；Stats 返回扇区数、调用方数、活动配对数、墓碑数与已遗忘主体数。
11. 快照必须保留扇区代号、调用方归属、全部活动与墓碑配对以及遗忘标记；恢复后的扇区代号必须从原值继续递增，下一次轮换不得回到 1 或重新发放旧代号；遗忘标记与墓碑也必须随快照恢复，恢复后的主体不得因旧配对仍在而重新可解析。
12. Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限。

硬约束：同一主体同一调用方的并发解析只能产生一个活动配对并返回同一标识（并发/原子）；扇区代号、墓碑与遗忘标记必须随快照往返，恢复后不得回到旧代号或重新发放旧标识（快照/恢复）；活动配对按主体计数，达到上限必须失败关闭，墓碑不占名额（上限/预算）；成对标识只由主体、扇区与代号决定，同一输入在任何调用顺序下都必须稳定（确定性）。

请交回同一主体跨扇区的标识差异、扇区轮换前后的 Lookup 结论，以及活动配对达到上限时的失败计数。

## 运行方式

```bash
go test ./...
```
