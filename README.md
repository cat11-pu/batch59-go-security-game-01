# batch59-go-safety-vuln-01

模块路径：`gsb/batch59-go-safety-vuln-01`
包名：`task`
实现文件：`xml_signature_wrap_guard.go`
用例目录：`tests/`

## 题面

签名覆盖的断言在消费时被换成同一文档里标识相同的另一个元素，仍然进入业务处理；被签名元素被挪到包装层之后，摘要也没有变化；同一份绑定被并发提交两次，两次都通过了。需要在模块 `gsb/batch59-go-safety-vuln-01` 的文件 `xml_signature_wrap_guard.go` 中实现包名 `task`、核心类型 `XmlSignatureWrapGuard` 的签名包装拦截：文档登记、引用解析、变换校验、一次性绑定与元素索引核对。

公开接口：NewXmlSignatureWrapGuard(cfg XmlGuardConfig) *XmlSignatureWrapGuard；Config() XmlGuardConfig；SetNow(now time.Time)；RegisterDocument(doc XmlDocument) (string, error)；DocumentInfo(documentID string) (XmlDocument, bool)；Verify(documentID string, ref XmlSignatureRef) (AssertionBinding, error)；Consume(bindingID string, elementIndex int) error；BindingInfo(bindingID string) (AssertionBinding, bool)；SweepExpired() int；Stats() XmlGuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 文档由有序元素组成，父索引必须指向更早的元素，根元素父索引为 -1 且全文档恰好一个根；元素标识、元素名与摘要都非空。
2. 元素数量超过 MaxElements 返回 ErrElementBudget；任意两个元素标识相同返回 ErrDuplicateID；树形不合法返回 ErrMalformedDocument。
3. RegisterDocument 返回由元素序列计算出的稳定指纹；同一文档重复登记返回同一指纹；DocumentInfo 返回深拷贝。
4. 引用只接受空串或井号加标识两种形式；空串指向根元素，井号后为空、外部地址或裸标识返回 ErrUnsupportedReference，找不到标识返回 ErrUnknownReference。
5. 引用指向 Signature 元素返回 ErrSignatureReference；引用摘要与元素摘要不一致返回 ErrDigestMismatch。
6. 变换只接受 c14n、exc-c14n 与 enveloped-signature；出现未知变换、重复变换或超过 MaxTransforms 返回 ErrUnsupportedTransform。
7. 被签名元素名只接受 Assertion 与 Response，且必须是根元素或根的直接子元素；其他元素名或更深的嵌套返回 ErrNotSignedRoot。
8. 验证成功签发一次性绑定，包含文档指纹、元素索引、元素标识、元素名、父索引与绝对到期时刻；绑定到期由 BindingTTL 决定。
9. Consume 必须同时给出绑定与调用方实际要处理的元素索引；索引不一致返回 ErrWrapDetected 且不消费绑定，任何一次不一致都必须拒绝，只有正确索引才把绑定标记为已消费。
10. 未知绑定返回 ErrBindingNotFound；已到期返回 ErrBindingExpired；已消费返回 ErrBindingUsed；同一绑定并发消费只能有一个成功。
11. SweepExpired 标记未消费且已到期的绑定并返回新增条数，重复清扫返回 0；Stats 返回文档数、绑定数、已消费数与拒绝数。
12. 快照保留文档、绑定、消费标记与到期时刻，恢复后绑定沿用原绝对到期时刻，不按恢复时刻续期；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：验证成功后的绑定、消费标记与计数必须在同一步完成，并发消费同一绑定只能有一个成功（并发/原子）；绑定是一次性的，换索引、重复提交与过期都必须失败关闭（幂等/顺序）；元素数量与变换数量都有硬上限（上限/预算）；快照往返保留文档指纹、消费标记与到期时刻，恢复不得复活已消费绑定（快照/恢复）；同一文档的指纹与同一引用的裁决结果只由元素序列决定（确定性）。

请交回元素索引被替换时的消费结论、同一绑定并发提交的胜负计数，以及恢复后仍未消费绑定的可用状态。

## 运行方式

```bash
go test ./...
```
