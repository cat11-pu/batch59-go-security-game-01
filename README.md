# batch59-go-safety-net-11

模块路径：`gsb/batch59-go-safety-net-11`
包名：`task`
实现文件：`tls_record_epoch_guard.go`
用例目录：`tests/`

## 题面

一次密钥换新后，接收侧把仍在使用旧密钥的迟到记录当成伪造直接丢弃，连接在换新后的头几个回执就断了；另一条连接则相反，旧密钥的序号被重复接受，重放防护形同虚设。发送侧的序号额度也没有和换新绑定，额度耗尽后仍在签发记录。范围是 gsb/batch59-go-safety-net-11 的 tls_record_epoch_guard.go，包名 task，核心类型 TlsRecordEpochGuard，负责维护收发两个方向的密钥代际与序号、在换新时保留上一代接收密钥的一小段核验额度、按预算强制换新，并把每次换新写入审计记录。

公开接口：NewTlsRecordEpochGuard(cfg EpochConfig, sendKey, recvKey string) (*TlsRecordEpochGuard, error)；Config() EpochConfig；SendKey() KeyState；RecvKey() KeyState；Seal(length int) (RecordSeal, error)；Open(rec RecordSeal) error；UpdateSendKey(epoch int, keyID string) error；UpdateRecvKey(epoch int, keyID string) error；PreviousRecv() (KeyState, bool)；RecordCount() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 单条记录字节上限与单代序号额度必须为正、重叠额度不得为负，否则构造返回 ErrInvalidConfig；收发初始密钥都不能为空且必须不同，否则返回 ErrInvalidKey。
2. 初始收发代际都为零、下一代序号为零；SendKey 与 RecvKey 返回当前代际、密钥标识、已用序号与已处理条数。
3. Seal 只接受一字节到 MaxRecordBytes 之间的长度，零、负数或超限返回 ErrRecordTooLarge，且不推进序号。
4. 每次成功 Seal 使用当前发送代际与下一个序号，写满 MaxRecordsPerKey 条后下一次返回 ErrRecordBudget，状态保持在上一条成功记录之后。
5. UpdateSendKey 要求新代际恰好是当前代际加一，密钥标识非空且从未在任一方向使用过，否则返回 ErrEpochOrder 或 ErrKeyReuse；成功后发送序号归零，接收方向完全不变。
6. UpdateRecvKey 规则相同；当前接收代际转为保留代际并带上重叠额度，新代际序号归零；重叠额度为零时旧代立即不可用，先前保留的更老代际也立即失效。
7. Open 对当前接收代际要求序号正好等于下一个期望值，偏小返回 ErrReplay，偏大返回 ErrSequenceGap，任何拒绝都不改变序号与计数。
8. Open 对保留代际在额度大于零时按同样的顺序规则接受，每接受一条扣减一次额度；额度用尽后返回 ErrOldEpoch，不得再以任何序号接受旧代际。
9. 比保留代际更老或比当前代际更新的记录分别返回 ErrOldEpoch 与 ErrEpochOrder；同一密钥标识在收发两个方向共用一个已用集合。
10. 并发 Seal 必须产生互不重复且连续的序号；同一方向同一代际的并发换新只能有一个成功，失败方不得留下半更新的密钥或序号。
11. RecordCount 统计两个方向成功处理的记录总数；换新不清零该计数，快照与恢复必须保留它。
12. 快照包含收发密钥状态、保留代际及剩余额度、已用密钥集合与记录总数；恢复后代际、序号和额度完全一致，已用密钥仍拒绝复用，损坏字节返回 ErrBadSnapshot 且原状态可用。

硬约束：换新与保留代际安装必须原子完成，失败不得改变任一方向；接收序号必须严格递增，重放与缺口都不能推进期望值；单代序号额度与旧代保留额度都是硬上限；快照与恢复要保留密钥标识、序号和剩余额度。

验收：交回换新后的收发代际、旧代允许接受的剩余条数与额度耗尽后的错误，以及恢复快照后继续接收的序号结果；本地自测全部通过，不得改测试或按固定输入写死，只做本地实现，所有接口只依赖标准库。

## 运行方式

```bash
go test ./...
```
