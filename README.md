# batch59-go-safety-vuln-03

模块路径：`gsb/batch59-go-safety-vuln-03`
包名：`task`
实现文件：`email_auth_chain_arbiter.go`
用例目录：`tests/`

## 题面

发件域配置 SPF 之后，伪造邮件仍然被判为通过：包含链已经超过查询上限，判定却继续向下执行；子域邮件命中了组织域策略，却按主域策略放行。另一个现象是同一封邮件的重复评估给出不同处置，运营无法解释分桶结果。范围是 `gsb/batch59-go-safety-vuln-03` 的 `email_auth_chain_arbiter.go`，包名 `task`，核心类型 `EmailAuthChainArbiter`，负责装载发件域记录、维护主机地址与组织域映射、执行 SPF 递归、判定 DKIM 与 SPF 对齐，并按 DMARC 策略给出处置。公开接口：
NewEmailAuthChainArbiter(cfg AuthChainConfig) *EmailAuthChainArbiter
Config() AuthChainConfig
SetSPFRecord(domain string, terms []SPFTerm) error
AddSPFRecord(domain string, terms []SPFTerm) error
SetHostAddresses(host string, addrs []string) error
SetMX(domain string, hosts []string) error
SetOrganizationalDomain(domain, org string) error
SetDMARCPolicy(domain string, policy DMARCPolicy) error
SPFCheck(domain, remoteIP string) (SPFResult, error)
Evaluate(msg AuthMessage) (AuthVerdict, error)
LookupPolicy(domain string) (DMARCPolicy, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() AuthChainStats

需要落地的行为：
1. SetSPFRecord 替换该域已有的全部记录，AddSPFRecord 追加一条；域名不得为空，词条种类只能是 all、ip4、ip6、a、mx、exists、include、redirect，限定符只能是空、+、-、~、?，不合法返回 ErrInvalidTerm。
2. SPF 按词条顺序匹配：all 立即给出结果；ip4 与 ip6 按地址段匹配；a 与 exists 查看主机地址；mx 查看邮件交换主机地址；include 递归求值。首个命中的词条按限定符给出 pass、fail、softfail 或 neutral，默认限定符为 +。
3. include 的目标返回 pass 时，按 include 自身的限定符给出结果，认证域记为被包含域；目标返回 fail、softfail 或 neutral 时继续匹配后续词条；目标没有记录或返回永久错误时，整条链返回永久错误。
4. redirect 只在其余词条都没有命中时求值，结果与认证域都取自目标域；记录同时含 all 与 redirect 时返回永久错误；重定向目标缺失或自身永久错误时同样返回永久错误。
5. 每次 include、a、mx、exists、redirect 都消耗一次查询预算，超过 MaxLookups 立即返回永久错误；a、mx、exists 的地址查询结果为空时增加空查询计数，超过 MaxVoidLookups 也返回永久错误；同一域存在多条记录时返回永久错误。
6. SPFCheck 返回结果、认证域、已用查询数与空查询数；域没有记录时返回 none；来源地址无法解析或消息字段为空时返回 ErrInvalidMessage，不改变任何状态。
7. SetHostAddresses 与 SetMX 校验地址和主机名并保存副本；同一主机再次设置时整体替换；空集合表示该主机没有地址，供空查询计数使用。
8. SetOrganizationalDomain 登记名字到组织域的映射，未登记时按名字自身处理；宽松对齐比较双方的组织域，严格对齐要求完全相同。
9. SetDMARCPolicy 只接受 none、quarantine、reject 三种策略，子域策略可为空或同三种；Pct 必须在 0 到 100 之间；ADKIM 与 ASPF 只能是 r、s 或空，空按 r 处理，非法值返回 ErrInvalidPolicy。
10. Evaluate 先求 SPF，再逐个检查 DKIM 签名；SPF 与 DKIM 分别按 ASPF、ADKIM 对齐。任一通路为 pass 且对齐，DMARC 判定通过，处置为 none；否则按策略查找结果处置。
11. 策略按 From 域精确匹配优先，其次按组织域匹配；从组织域匹配到且 From 是子域时优先使用子域策略，未设置子域策略才用主策略。
12. 未通过时按消息标识的稳定散列得到 0 到 99 的桶号，桶号小于 Pct 才执行策略，否则处置为 none；结论包含桶号与是否执行，同一消息重复评估必须完全一致。签名数量超过 MaxSignatures 返回 ErrSignatureBudget。快照覆盖记录、地址、交换主机、组织域映射、策略与统计，恢复整体替换；损坏载荷返回 ErrBadSnapshot 且原状态不变；Config 返回副本，并发评估必须线性化。

硬约束：查询与空查询共用有上限的预算；分桶只依赖消息标识，保证确定性；策略与记录替换原子生效；快照恢复后同一输入给出同一结论。交付材料包括四组数据：包含链触顶时的结果与查询数、严格与宽松对齐的两个结论、Pct 为 0 与 100 的处置、快照恢复前后的同一封邮件结论；另附并发评估的结论一致性说明。

## 运行方式

```bash
go test ./...
```
