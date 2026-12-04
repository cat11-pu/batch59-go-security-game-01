# batch59-go-safety-vuln-02

模块路径：`gsb/batch59-go-safety-vuln-02`
包名：`task`
实现文件：`cors_preflight_arbiter.go`
用例目录：`tests/`

## 题面

浏览器端的跨源请求在某次策略发布后被错误放行：带凭据的请求命中了通配来源，返回结果把请求来源原样回显，第三方站点因此可以读取登录态数据；另一个接口的预检只声明了读取方法，实际写入请求却直接沿用旧缓存通过。策略换代后旧预检仍然有效，值班人员只能看到请求成功，无法判断命中的是哪一版策略、哪一条来源规则。范围是 gsb/batch59-go-safety-vuln-02 的 cors_preflight_arbiter.go，核心类型为 CorsPreflightArbiter，负责端点策略归一、来源匹配、凭据互斥、预检缓存与策略换代失效。构造用 NewCorsPreflightArbiter(cfg CorsConfig)，主要接口包括 SetPolicy(endpointID string, policy CorsPolicy) (PolicyRevision, error)、PolicyOf(endpointID string) (PolicyRevision, bool)、Preflight(endpointID, origin, method string, headers []string) (PreflightGrant, error)、CheckActual(endpointID, origin, method string, headers []string, withCredentials bool) (ActualDecision, error)、Invalidate(endpointID string) int、CacheSize(endpointID string) int、SweepExpired() int、EndpointCount() int、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 端点标识不能为空或全空白；新端点使登记数超过 MaxEndpoints 时返回 ErrEndpointLimit。策略必须至少有一条来源和一种方法，否则返回 ErrInvalidPolicy。
2. 来源只接受 http 与 https，主机名按小写归一，默认端口 80 与 443 在归一后去掉，结尾的点也去掉；带非根路径、查询串、片段或用户信息的来源返回 ErrInvalidOrigin。重复来源在归一后去重，不产生两条规则。
3. 通配来源只能单独出现，与具体来源并列返回 ErrInvalidPolicy；通配来源与凭据同时开启返回 ErrCredentialWildcard。具体来源与空来源只按归一后的完整值精确匹配。
4. 空来源 null 只能由策略显式列出才放行，通配来源不得匹配 null。方法只接受大写 HTTP 记号，小写或其他字符返回 ErrInvalidMethod；请求头名称按小写归一，重复去重。
5. 策略有效期必须为正数，超过 MaxAgeCap 时按上限截断，返回的 PolicyRevision 中给出截断后的值。每次 SetPolicy 都递增该端点的修订号，即使内容相同也换代并清空全部预检缓存。
6. 预检要求来源被策略允许、方法在允许集合内、每个请求头在允许集合内，否则分别返回 ErrOriginDenied、ErrMethodNotAllowed、ErrHeaderNotAllowed。允许头写通配符时只覆盖普通请求头，不覆盖 Authorization。
7. 预检通过后按来源与方法组合缓存一份授权，缓存记录修订号、允许的请求头集合与绝对到期时刻；同一组合再次预检覆盖旧记录，不增加缓存条数。
8. 每个端点缓存条数受 MaxCacheEntries 约束；达到上限时仍要接受新的预检，并按最早到期淘汰一条旧记录，缓存条数不得越过上限。到期时刻的同一时刻即视为失效。
9. 实际请求分为简单请求与需预检请求：读取、HEAD 与只携带 Accept、Accept-Language、Content-Language 的提交可凭策略直接放行；其他方法或带自定义头的请求必须命中未过期且修订号相同的预检，且请求头是授权集合的子集，否则返回 ErrPreflightRequired。
10. 带凭据的实际请求要求策略开启凭据，否则返回 ErrCredentialsDenied；通配来源策略不得返回具体来源，只能返回通配标记。Invalidate 清空一个端点的全部预检并返回条数，未知端点返回负一。
11. 快照保存端点策略、修订号与预检记录，恢复时校验来源已归一、方法合法、预检修订号不超过端点修订号；坏快照返回 ErrBadSnapshot 且原状态不变。全部状态变更在同一把锁内完成，并发预检同一组合只能留下一条缓存。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死，也不得访问真实浏览器、网络或外部服务。交回来源归一表、凭据与通配的拒绝记录，以及策略换代前后的预检缓存条数与实际请求结论。

## 运行方式

```bash
go test ./...
```
