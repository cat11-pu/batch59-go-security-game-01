# batch59-go-safety-vuln-05

模块路径：`gsb/batch59-go-safety-vuln-05`
包名：`task`
实现文件：`openapi_security_auditor.go`
用例目录：`tests/`

## 题面

一次接口版本发布后，安全模型审计结果与实际鉴权不一致：某个写操作在局部把安全要求置空，继承了全局默认的同类操作却仍被当作已保护；引用了不存在方案的操作没有报出问题，OAuth2 方案没有声明任何作用域也被放过；以查询参数传递的密钥在所有操作上重复计为多条发现；旧版本已经下线的操作还留在审计结果里，新版本草稿在启用前就污染了线上结论。范围是 `gsb/batch59-go-safety-vuln-05` 的 `openapi_security_auditor.go`，包名 `task`，核心类型 `OpenApiSecurityAuditor`，负责按文档修订登记安全方案与操作、启用修订、生成稳定发现与快照恢复。公开接口：
NewOpenApiSecurityAuditor(cfg OpenApiConfig) (*OpenApiSecurityAuditor, error)
Config() OpenApiConfig
BeginRevision(docID string, revision uint64) error
SetGlobalSecurity(docID string, requirements []SecurityRequirement) error
RegisterScheme(docID string, scheme SecurityScheme) error
RegisterOperation(docID string, operation OperationSpec) error
RemoveOperation(docID, method, path string) bool
Activate(docID string, revision uint64) error
Revision(docID string) (uint64, bool)
Operations(docID string) []OperationSpec
Audit(docID string) []SecurityFinding
FindingCount(docID string) int
Stats() OpenApiStats
Snapshot() ([]byte, error)
Restore(data []byte) error
需要落地的行为：
1. 文档数、单文档操作数与方案数上限必须为正，否则构造失败返回 ErrInvalidConfig；文档标识为空或修订号不是正整数返回 ErrInvalidSpec；文档数达到上限返回 ErrDocumentLimit。
2. BeginRevision 为未知文档建立草稿，为已有文档打开更高修订号的草稿；修订号必须严格大于当前活动修订与当前草稿，否则 ErrRevisionOrder；打开新草稿会丢弃尚未启用的旧草稿，但线上活动修订保持不变。
3. 没有草稿时登记方案、写入全局安全要求、登记或删除操作都返回 ErrNoDraft；方案名重复返回 ErrSchemeExists，操作以方法与路径去重，重复返回 ErrOperationExists；方案数或操作数达到上限分别返回 ErrSchemeLimit 与 ErrOperationLimit。
4. 方案类型只接受 apiKey、http、oauth2、openIdConnect；apiKey 必须声明 header、query 或 cookie 之一，http 必须声明 bearer 或 basic；名称或类型非法返回 ErrInvalidSpec。操作方法只接受 GET、POST、PUT、PATCH、DELETE、HEAD、OPTIONS，路径必须以 `/` 开头。
5. 全局安全要求与操作上的安全要求都由非空方案名组成；操作显式设置安全要求时不再继承全局，显式空集合表示关闭鉴权，未显式设置时按全局要求裁决。
6. Activate 只接受当前草稿的修订号，未知文档返回 ErrDocumentNotFound，修订号不匹配返回 ErrRevisionMismatch；启用后活动操作、方案与全局要求整体切换，草稿清空，旧修订的发现不再返回。
7. 审计只针对活动修订。引用未声明方案的操作产生 `undefined-scheme`，严重度 5；写操作在生效安全要求为空时产生 `unauthenticated-write`，严重度 4。
8. 引用 OAuth2 方案但没有声明任何作用域产生 `oauth2-empty-scope`，严重度 3；被任一操作生效安全要求引用的查询参数 apiKey 方案产生 `apikey-in-query`，严重度 2，同一方案只产生一条且操作字段为 `-`。
9. 发现按严重度从高到低、指纹字典序排列，指纹由文档、修订号、操作、种类与方案构成；对同一修订重复审计必须返回完全相同的顺序与指纹。
10. Operations 返回活动修订的操作并按方法与路径排序；Revision 返回活动修订号与是否存在；RemoveOperation 只作用于草稿并按方法与路径大小写归一化。
11. 快照覆盖文档、活动与草稿修订、方案、操作、全局安全要求与计数器，恢复为整体替换；损坏载荷返回 ErrBadSnapshot 且现有状态不变；并发打开同一修订只能有一个成功，统计区分文档、修订、操作、方案与启用次数。
必须同时满足：修订号单调递增、发现顺序与指纹稳定（单调/顺序）；文档数、单文档操作数与方案数都有硬上限（上限/预算）；快照保留活动与草稿状态，损坏载荷不得部分生效（快照/恢复）；并发打开或启用同一修订原子完成（并发/原子）。交回一次局部关闭鉴权与继承全局的发现差异、一次 OAuth2 空作用域发现、一次查询参数密钥去重结果；测试文件保持原样。

## 运行方式

```bash
go test ./...
```
