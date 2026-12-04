# batch59-go-safety-auth-11

模块路径：`gsb/batch59-go-safety-auth-11`
包名：`task`
实现文件：`caller_secret_rotator.go`
用例目录：`tests/`

## 题面

一次计划内的接入方密钥换新让三个服务同时掉线：新密钥上线后旧密钥被立即作废，滚动发布中的实例还在用旧密钥，认证全部失败；更糟的是两个值班人几乎同时提交换新，系统各发了一枚新密钥，真正生效的那枚没人记录，审计里只剩一串对不上的代号。范围是 gsb/batch59-go-safety-auth-11 的 caller_secret_rotator.go，包名 task，核心类型 CallerSecretRotator，负责按调用方维护密钥代际、在换新时保留一段重叠核验期、按请求标识去重，并把代际、退役与撤销状态一起纳入快照。

公开接口：NewCallerSecretRotator(cfg SecretConfig) *CallerSecretRotator；Config() SecretConfig；RegisterCaller(id string, tick int) error；Rotate(callerID, secret, requestID string, tick int) (RotationResult, error)；Verify(callerID, secret string, tick int) (VerifyResult, error)；Revoke(callerID string, epoch int, tick int) error；Prune(tick int) int；ActiveEpochs(callerID string) []int；SecretCount(callerID string) int；Callers() []string；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 调用方标识去掉首尾空白后不得为空且不超过六十四字节，区分大小写；重复登记返回 ErrCallerExists，超过 MaxCallers 返回 ErrCallerBudget，失败时不留下半个调用方。
2. 密钥去空白后长度必须在八到一百二十八字节之间，否则返回 ErrSecretInvalid；空请求标识、空调用方或非法逻辑刻度一律拒绝，且不消耗密钥名额。
3. 上限字段必须为正、重叠期不得为负，否则构造返回 ErrInvalidConfig；调用方列表与活动代际都按稳定顺序返回。
4. 首次 Rotate 为调用方建立第一代密钥，状态为活动，退役时刻为零；返回结果包含调用方、代际与空退役清单。
5. 之后每次 Rotate 把代际加一，新密钥活动，原有活动与退役中密钥全部转为退役中，退役时刻为本次刻度加重叠期；返回的退役代际按升序排列。
6. 活动与退役中的密钥合计不得超过 MaxSecretsPerCaller，超过返回 ErrSecretBudget 且不新增代际；已撤销密钥不占名额但保留记录。
7. 同一调用方在同一逻辑刻度只允许一次换新；同刻度不同请求标识返回 ErrRotationConflict，不得产生两枚活动密钥。
8. 请求标识按调用方记忆：重复提交返回首次结果，不新增代际也不延长退役时刻；同一标识换用不同密钥返回 ErrRequestConflict。
9. Verify 对活动密钥始终通过；退役中密钥在刻度小于退役时刻时通过，到达或超过退役时刻返回 ErrSecretExpired；已撤销返回 ErrSecretRevoked，未知密钥返回 ErrBadSecret，未知调用方返回 ErrInvalidCaller。
10. Revoke 按代际撤销，未知代际返回 ErrInvalidEpoch；重复撤销同一代际返回成功且不改变状态与退役刻度；撤销活动密钥后该调用方可以暂时没有活动密钥，后续换新仍从下一代继续。
11. Prune 只清理退役到期或已撤销的记录，返回清理条数，活动密钥永不清理；ActiveEpochs 按升序返回活动与退役代际，SecretCount 返回保留记录总数并包含已撤销记录；代际单调递增，清理后不得复用任何旧代际。
12. 同一请求标识并发换新只能有一个成功，其余等待并复用同一结果；快照包含调用方、密钥记录、下一代计数与请求记忆，恢复后代际与退役时刻一致，损坏字节返回 ErrBadSnapshot 且原状态可用。

硬约束：换新、退役时刻写入与请求记忆必须原子完成；请求标识和代际推进必须幂等且单调；活动加退役密钥数量、调用方数量都有硬上限；快照与恢复要保留撤销记录、下一代计数与请求结论。

验收：交回换新后的活动代际、退役代际与各自到期刻度，验证重叠期内新老密钥的核验结果，以及重复请求标识返回的首次结果；本地自测全部通过，不得改测试或按固定输入写死，只做本地实现，所有接口只依赖标准库。

## 运行方式

```bash
go test ./...
```
