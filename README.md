# batch59-go-safety-net-05

模块路径：`gsb/batch59-go-safety-net-05`
包名：`task`
实现文件：`alpn_policy_arbiter.go`
用例目录：`tests/`

## 题面

一次 TLS 接入改造后，同一批发起端在灰度节点上被选到不同协议：服务端偏好列表的顺序没有被遵守，发起端把 h2 放在后面就落到 http/1.1；必须支持 h2 的策略在发起端未提供 h2 时仍然握手成功；允许回退的策略在发起端只提供未知协议时也没有拒绝；策略替换后，正在进行的握手被新列表改写，同一连接前后结论不一致。范围是 `gsb/batch59-go-safety-net-05` 的 `alpn_policy_arbiter.go`，包名 `task`，核心类型 `AlpnPolicyArbiter`，负责按 SNI 安装协议策略、在握手开始时固定策略代际、按服务端偏好选择协议、回退裁决与快照恢复。公开接口：
NewAlpnPolicyArbiter(cfg AlpnConfig) (*AlpnPolicyArbiter, error)
Config() AlpnConfig
InstallPolicy(policy AlpnPolicy) (AlpnPolicyState, error)
RemovePolicy(sni string) bool
LookupPolicy(sni string) (AlpnPolicyState, bool)
PolicyCount() int
BeginHandshake(sni string) (string, error)
Negotiate(handshakeID string, offered []string) (AlpnDecision, error)
EndHandshake(handshakeID string) bool
ActiveHandshakes() int
Stats() AlpnStats
Snapshot() ([]byte, error)
Restore(data []byte) error
需要落地的行为：
1. 策略数、单策略协议数、发起端协议数与会话数上限必须为正，否则构造失败返回 ErrInvalidConfig；SNI 为空、协议列表为空、协议标识为空或重复、必需协议不在列表、回退协议不在列表、允许回退却没有回退协议，都返回 ErrInvalidPolicy。
2. SNI 按小写并去掉末尾点归一化，`*` 作为兜底策略；精确 SNI 优先于 `*`，两者同时存在时精确策略生效。
3. 同一 SNI 重复安装视为策略替换，每次替换都把该 SNI 的代际加一；新 SNI 达到策略上限返回 ErrPolicyLimit，已存在 SNI 的替换不受上限影响。
4. 协议标识按区分大小写的精确字符串比较，不忽略大小写，也不做别名归并；服务端选择只按策略里的协议顺序遍历，发起端顺序不参与优先级。
5. BeginHandshake 先找精确 SNI 策略，找不到再找 `*`；两者都不存在返回 ErrNoPolicy；同时进行的握手数达到上限返回 ErrHandshakeLimit。
6. 握手开始时把当前策略的协议列表、必需协议、回退协议、允许回退标记与代际整体固定下来；之后策略替换或删除都不影响该握手，Negotiate 返回固定时的代际。
7. Negotiate 只接受已开始的握手，未知握手返回 ErrHandshakeNotFound；发起端协议数超过上限返回 ErrOfferLimit；空协议列表按无交集处理。
8. 必须提供必需协议时，发起端未提供该协议返回未允许且原因为 required-missing；否则按策略顺序取第一个发起端也提供的协议，返回原因为 selected。
9. 没有任何交集时，只有在允许回退、回退协议非空且发起端也提供了回退协议时才选择回退，原因为 fallback；发起端未提供回退协议仍按 no-overlap 拒绝。
10. EndHandshake 返回是否存在，重复结束返回否并保持计数不变；ActiveHandshakes 返回当前未结束的握手数；统计区分安装、开始、达成、拒绝与结束。
11. 快照覆盖策略、代际、进行中的握手及其固定策略，恢复为整体替换；损坏载荷返回 ErrBadSnapshot 且现有状态不变；安装、开始与结束必须原子完成，并发安装同一 SNI 后只保留一份策略且代际连续递增。
必须同时满足：策略代际与协议选择顺序确定（确定性/顺序）；策略数、协议数、发起端协议数与会话数都有硬上限（上限/预算）；快照保留握手固定的策略代际（快照/恢复）；并发安装与握手状态迁移原子完成（并发/原子）。交回一次发起端顺序与服务端偏好相反的选择、一次必需协议缺失的拒绝、一次策略替换前后两个握手的代际差异；测试文件保持原样。

## 运行方式

```bash
go test ./...
```
