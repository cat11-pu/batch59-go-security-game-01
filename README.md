# batch59-go-safety-net-02

模块路径：`gsb/batch59-go-safety-net-02`
包名：`task`
实现文件：`tcp_ao_keychain_guard.go`
用例目录：`tests/`

## 题面

一条跨机房链路的认证密钥在凌晨切换后，两端在轮换窗口内出现大量验签失败，连接被反复重建；运维把旧密钥提前删除后，在途报文全部被丢弃。另一些设备在重新登记时复用了已退役的密钥标识，旧报文被当成新密钥发出，审计记录里出现同一标识对应两份密钥材料。值班人员只能看到连接中断，无法判断某个报文是被当前密钥、上一代密钥还是重放报文拒绝，只能逐个抓包比对。范围是 gsb/batch59-go-safety-net-02 的 tcp_ao_keychain_guard.go，核心类型为 TcpAoKeychainGuard，负责对等体密钥链的登记、发送主密钥轮换、接收双代并存、按密钥的序号窗口与审计快照。构造用 NewTcpAoKeychainGuard(cfg KeychainConfig)，主要接口包括 AddPeer(peerID string) error、AddKey(peerID string, spec KeySpec) (KeyState, error)、ActivateSendKey(peerID string, keyID uint32) (KeyState, error)、RetireKey(peerID string, keyID uint32) (KeyState, error)、RemoveKey(peerID string, keyID uint32) (bool, error)、SignSegment(peerID string, keyID uint32, seq uint64, payload []byte) (SegmentAuth, error)、VerifySegment(peerID string, auth SegmentAuth, payload []byte) (VerifyResult, error)、SweepExpired() int、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 对等体标识不能为空或全空白，重复登记返回 ErrPeerExists；登记数达到 MaxPeers 后新对等体返回 ErrPeerLimit。
2. 密钥标识从 1 起，0 返回 ErrInvalidKeyID；材料长度低于 MinKeyMaterial 返回 ErrWeakKey；算法只接受空串或 hmac-sha256，其他值返回 ErrInvalidKey。
3. 同一对等体内密钥标识唯一，重复返回 ErrKeyExists；不同标识但材料摘要相同返回 ErrDuplicateMaterial。已退役或已移除的标识永久占用，不能再次登记。
4. 新密钥状态为 pending，既不参与发送也不参与接收；每个对等体活跃密钥数达到 MaxKeysPerPeer 后 AddKey 返回 ErrKeyLimit，retired 与 expired 不计入活跃数。
5. ActivateSendKey 只接受 pending 密钥：新密钥成为唯一 primary，原 primary 降为 secondary 并只保留接收能力，到期时刻为当前模块时钟加 RotationOverlap；原 secondary 立即转 retired。重复激活当前 primary 幂等成功。
6. 对 secondary、retired、expired 密钥再次激活一律拒绝；secondary 返回 ErrKeySecondary，retired 与 expired 返回 ErrKeyRetired，已移除标识同样返回 ErrKeyRetired。
7. 发送只使用 primary：没有 primary 返回 ErrNoSendKey；序号从 1 起且必须严格大于该密钥已发送的最大序号，否则返回 ErrInvalidSequence；空载荷返回 ErrInvalidPayload。同一密钥的发送序号只增不减。
8. 接收只接受 primary 与 secondary；pending 返回 ErrKeyNotReady，retired 与 expired 返回 ErrKeyRetired。摘要不符返回 ErrMACMismatch，且不推进该密钥的接收窗口。
9. 每个密钥维护固定宽度的接收窗口；重复序号或落后窗口超过 ReplayWindow 的序号返回 ErrReplay，未越界的新序号推进窗口高水位。窗口只按已验签通过的报文推进，MAC 失败的报文不占位。
10. 到达到期时刻的同一时刻即视为过期；SweepExpired 把 secondary 推进为 expired 并只计一次，过期密钥不再能验签。RetireKey 对 primary 返回 ErrPrimaryKey，对 pending 与 secondary 立即停用；RemoveKey 同样不能移除 primary，移除成功的标识进入永久墓碑。
11. 全部状态变更在同一把锁内完成；并发验签同一份报文只能有一个成功，其余返回 ErrReplay；并发登记同一密钥标识只能有一个成功，其余返回 ErrKeyExists。所有时间判断只看 SetNow 设置的模块时钟。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死，也不得依赖真实网络、系统时钟或外部服务。交回轮换前后的主备密钥状态、被拒绝报文的序号与原因，以及快照恢复后的墓碑与窗口高水位。

## 运行方式

```bash
go test ./...
```
