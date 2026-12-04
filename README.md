# batch59-go-safety-auth-20

模块路径：`gsb/batch59-go-safety-auth-20`
包名：`task`
实现文件：`credential_presentation_board.go`
用例目录：`tests/`

## 题面

凭据展示接口在联调环境里把未被请求的“角色”声明一起返回，另一个请求拿已经被状态列表标为撤销的凭据仍然拿到了展示结论；还有同一枚绑定随机数被两个展示编号同时消费。范围是模块 `gsb/batch59-go-safety-auth-20` 的文件 `credential_presentation_board.go`，包名 `task`，核心类型 `CredentialPresentationBoard`，负责签发者密钥、凭据、状态列表、一次性挑战和选择性披露展示。

公开接口：
NewCredentialPresentationBoard(cfg PresentationConfig) *CredentialPresentationBoard
Config() PresentationConfig
AdvanceTo(tick uint64) error
Tick() uint64
RegisterIssuer(issuerID, keyID string, validFrom, validUntil uint64) error
RevokeIssuerKey(issuerID, keyID string) error
LookupIssuer(issuerID, keyID string) (IssuerKey, bool)
RegisterCredential(cred Credential) error
RevokeCredential(credentialID string) error
LookupCredential(credentialID string) (Credential, bool)
PublishStatusList(issuerID string, version uint64, revoked []int) error
StatusList(issuerID string) (uint64, []int, bool)
IssueChallenge(subjectID, audience string, expiresAt uint64) (Challenge, error)
LookupChallenge(nonce string) (Challenge, bool)
Present(req PresentationRequest) (PresentationResult, error)
LookupPresentation(presentationID string) (PresentationResult, bool)
Stats() PresentationStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 签发者与密钥标识非空，有效起始刻度必须早于结束刻度；重复密钥返回 ErrIssuerExists，密钥总数达到上限返回 ErrIssuerLimit；查询返回副本。
2. 凭据标识、签发者、密钥、主体非空，声明非空且不超过单凭据上限，签发刻度早于到期刻度，状态位不得为负；违反任一条件返回 ErrInvalidCredential。
3. 登记凭据时签发者密钥必须存在且未撤销；签发刻度必须落在密钥有效窗口内，结束刻度当刻不算有效；未知密钥返回 ErrIssuerUnknown，已撤销密钥返回 ErrIssuerRevoked。
4. 重复凭据标识返回 ErrCredentialExists，凭据总数达到上限返回 ErrCredentialLimit；撤销未知凭据返回 ErrCredentialNotFound，撤销后所有展示一律拒绝。
5. 状态列表版本必须大于零且严格递增，索引不得为负、不得重复、数量不得超过上限；未知签发者返回 ErrIssuerUnknown，版本不递增返回 ErrStatusVersion，其余非法输入返回 ErrInvalidStatusList。
6. 挑战要求主体与受众非空、到期刻度严格大于当前刻度；挑战记录达到上限返回 ErrChallengeBudget；挑战编号按递增序号生成，查询返回副本。
7. 展示要求展示编号、凭据标识、主体、受众、随机数都非空；同一展示编号重复提交返回原结果并标记 Duplicate，不重新校验当前状态，也不再次消费挑战。
8. 校验顺序固定为凭据存在、凭据未撤销、主体匹配、签发者密钥存在且未撤销、凭据时间窗、状态列表、挑战绑定、声明子集；前一步失败不得进入后一步。
9. 凭据在签发刻度当刻生效，在到期刻度当刻失效；签发者密钥在签发后到期不再单独否决展示，只有密钥撤销、凭据到期或状态列表撤销位才拒绝。
10. 展示返回的声明只能是请求披露的子集，未请求的声明不得出现；披露未知声明返回 ErrUnknownClaim，必需声明未被披露返回 ErrClaimMissing，披露数量超过上限返回 ErrDisclosureBudget。
11. 挑战只能消费一次，使用过返回 ErrChallengeUsed，主体或受众不匹配返回 ErrChallengeMismatch，到达到期刻度返回 ErrChallengeExpired；校验失败不得消费挑战。
12. 快照包含当前刻度、签发者密钥、凭据、状态列表版本与撤销位、挑战使用位和展示记录；恢复后查询与继续展示结果一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变；并发展示同一挑战只能有一个成功。

硬约束：展示校验、挑战消费与结果入账必须在同一步完成（并发/原子）；展示编号幂等且同一挑战只消费一次（幂等/顺序）；密钥、凭据、挑战、展示和状态位都有上限（上限/预算）；快照保留绝对刻度和挑战使用位（快照/恢复）。

请交回两条声明被请求时的披露结果、状态列表撤销位前后的展示结论，以及同一挑战并发消费的胜负。

## 运行方式

```bash
go test ./...
```
