# batch59-go-safety-net-06

模块路径：`gsb/batch59-go-safety-net-06`
包名：`task`
实现文件：`subresource_integrity_gate.go`
用例目录：`tests/`

## 题面

内容分发网络切换后，页面上的第三方脚本在没有摘要的情况下继续执行，另一个跨源脚本没有获得跨源权限却因为摘要正确被放行；同一资源同时带新旧算法摘要时，校验器先匹配到较弱的算法并错误放行；空内容被当成无需校验。请在模块 `gsb/batch59-go-safety-net-06` 的文件 `subresource_integrity_gate.go` 中实现包名 `task`、核心类型 `SubresourceIntegrityGate` 的子资源完整性闸门：为每个文档维护加载会话，按资源类型和摘要裁决是否放行，并记录可复现的结论。

公开接口：
NewSubresourceIntegrityGate(cfg SriConfig) (*SubresourceIntegrityGate, error)
Config() SriConfig
StartDocument(id string) error
CloseDocument(id string) error
Load(req ResourceLoad) (ResourceVerdict, error)
Verdict(documentID, url string) (ResourceVerdict, bool)
ResourceCount(documentID string) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() SriStats

需要落地的行为：
1. 构造时 MaxHashes、MaxResourcesPerDocument 与 MaxDocuments 至少为 1，不满足返回 ErrInvalidConfig，不得留下半初始化对象。
2. 文档编号不得空白且同时只能存在一个会话，重复开启返回 ErrDocumentExists；文档数达到 MaxDocuments 后返回 ErrDocumentLimit；关闭不存在的文档返回 ErrUnknownDocument。
3. 加载请求必须指向已开启的文档，地址不得空白，类型只能是 script、style 或 other，否则返回 ErrInvalidRequest；失败请求不占用文档资源名额，也不改变已有结论。
4. 资源类型为 script 且要求脚本完整性、或为 style 且要求样式完整性时，缺少摘要直接判为 blocked；未要求完整性的类型缺少摘要判为 unchecked，不做摘要校验。
5. 跨源资源没有获得跨源权限时，即使摘要完全匹配也判为 blocked；同源资源不受该条件影响。
6. 摘要算法只接受 sha256、sha384 与 sha512，摘要长度必须分别等于 32、48 与 64 字节；算法未知或长度不符返回 ErrInvalidIntegrity，并按失败关闭处理，不得退回未校验。
7. 同一资源带多个算法时只考虑其中最强的算法，弱算法的摘要即使匹配也不参与结论；同一最强算法下任一条摘要匹配即放行，全部不匹配则 blocked。
8. 空内容按普通字节计算摘要，不得跳过校验或直接判为 unchecked；空内容同样占用资源名额。
9. 单个资源的摘要条数不得超过 MaxHashes，否则返回 ErrHashLimit；每次成功加载都计入文档资源数，达到 MaxResourcesPerDocument 后返回 ErrResourceLimit。
10. Verdict 返回文档内某个地址最后一次加载的结论副本，未知地址返回 false；关闭文档后其全部结论不可再读。
11. 快照包含文档会话、资源计数、逐地址结论与统计；恢复整体替换并拒绝损坏载荷，损坏时保留原状态；恢复后已有关闭前的结论、计数与统计一致。
12. 并发开启关闭文档、加载与读取必须互斥，成功加载在后续查询中完整可见；统计至少给出文档数、加载数、放行数、拦截数与未校验数。

硬约束：摘要算法强弱顺序与同算法任一匹配必须确定（确定性/顺序）；跨源许可必须先于摘要结论生效（确定性）；摘要条数与文档资源数受上限约束（上限/预算）；快照恢复保留逐地址结论与计数（快照/恢复）；并发读写互斥（并发/原子）。

交付时给出同一资源分别使用 sha256 与 sha512 摘要的放行结果、一次跨源无许可的拦截结果，以及恢复前后逐地址结论的对照；结论要能由文档、资源内容与摘要元数据复现，不能按样例写死。

## 运行方式

在包根目录执行 `go test ./...`。只使用 Go 标准库，测试不依赖网络、系统时钟或外部服务。
