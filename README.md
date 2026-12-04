# batch59-go-safety-vuln-10

模块路径：`gsb/batch59-go-safety-vuln-10`
包名：`task`
实现文件：`cookie_scope_auditor.go`
用例目录：`tests/`

## 题面

安全检查发现，同一个站点同时存在三类互相矛盾的凭据：带 __Host- 前缀却没有 Secure 的 cookie、SameSite=None 却没有 Secure 的会话 cookie，以及 Domain 写到上级域后被不该出现的子域一起带上；浏览器最终发送的集合同登记时的判断对不上，会话被带到更宽的范围。范围是 gsb/batch59-go-safety-vuln-10 的 cookie_scope_auditor.go，包名 task，核心类型 CookieScopeAuditor，负责解析单条 Set-Cookie、校验前缀与作用域、维护按名称域名路径区分的凭据集合，并按请求主机、路径与安全标记选出应当发送的记录。

公开接口：NewCookieScopeAuditor(cfg CookieConfig) *CookieScopeAuditor；Config() CookieConfig；Store(origin Origin, setCookie string, tick int64) (CookieRecord, error)；Select(origin Origin, tick int64) []CookieRecord；Remove(name string) int；Audit(tick int64) []AuditIssue；Cookies() []CookieRecord；Count() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 名称不是合法 token、属性名重复、单个 cookie 字节数超过 MaxCookieBytes 时返回 ErrInvalidCookie，集合与计数都不改变。
2. Secure 与 HttpOnly 只能作为无值属性出现，带值时判无效；属性名不区分大小写，SameSite 取值不区分大小写，未知属性忽略。
3. 名称以 __Host- 开头时必须同时具备 Secure、Path 为根路径且没有 Domain，否则返回 ErrCookiePrefix；__Secure- 开头必须具备 Secure；前缀比较区分大小写。
4. SameSite 只接受 Lax、Strict、None，缺省按 Lax；SameSite=None 必须同时有 Secure，否则返回 ErrCookiePrefix，不得悄悄降级成 Lax。
5. 没有 Domain 时按请求主机建立仅主机 cookie；有 Domain 时先去掉一个前导点，再与请求主机在点分隔的域名段边界上后缀匹配，IP 主机不得带 Domain，否则返回 ErrDomainMismatch。
6. 没有 Path 时取请求路径最后一个斜杠之前的目录；有 Path 时必须以斜杠开头且是请求路径的前缀，否则返回 ErrPathMismatch。
7. Max-Age 与 Expires 同时出现时 Max-Age 优先；Max-Age 小于等于零执行删除并返回 Deleted 记录；正数按逻辑刻度换算到期时刻，Expires 按 HTTP 日期解析后与逻辑刻度比较。
8. 集合按名称、域名、路径三元组区分；同三元组再次写入覆盖值与属性但保留首次创建次序；总数达到 MaxCookies 后新增返回 ErrCookieBudget，覆盖已有项不受影响。
9. Select 按主机归属、路径前缀、Secure 标记与到期时刻过滤：仅主机 cookie 只匹配精确主机，域 cookie 按域名段边界匹配；路径按目录边界匹配，Secure 只在安全请求中发送。
10. Select 的结果先按路径长度从长到短、同长度按首次创建次序升序；返回副本，调用方改写结果不影响内部状态；到期记录不返回。
11. Remove 按名称删除全部匹配记录并返回条数；Audit 标出 missing_secure、domain_scope、session_cookie 三类问题，按名称、域名、路径、问题码稳定排序，已删除记录不参与。
12. 快照包含凭据集合、创建次序计数与配置；恢复后选择结果与删除行为一致，损坏字节返回 ErrBadSnapshot 且原集合可用；同一三元组并发写入最终只保留一个值，预算扣减与写入必须原子完成。

硬约束：同三元组写入、预算检查与创建次序分配必须原子完成；Select 的顺序必须确定且不受内部遍历影响；凭据总数、单条字节数都有硬上限；快照与恢复要保留创建次序与到期刻度。

验收：交回三类问题 cookie 的拒绝原因、一次主机与路径选择得到的发送集合，以及覆盖同名凭据后的创建次序与删除计数；本地自测全部通过，不得改测试或按固定输入写死，只做本地实现，所有接口只依赖标准库。

## 运行方式

```bash
go test ./...
```
