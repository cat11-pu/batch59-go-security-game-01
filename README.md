# batch59-go-safety-net-10

模块路径：`gsb/batch59-go-safety-net-10`
包名：`task`
实现文件：`chain_constraint_builder.go`
用例目录：`tests/`

## 题面

证书链构建器把叶子证书挂到了不受名称约束的中间证书上：中间证书只允许某个域名后缀，叶子却带着无关主机名通过校验；根证书的路径长度限制被忽略，跨签成环时构建反复绕回同一张证书；候选路径并存时，选择结果还随登记顺序变化。请实现模块 `gsb/batch59-go-safety-net-10` 中文件 `chain_constraint_builder.go` 的包 `task`、核心类型 `ChainConstraintBuilder`：在显式时间点从叶子向信任锚构建唯一路径，并执行名称约束、路径长度、用途与签名算法策略检查。

公开接口：
NewChainConstraintBuilder(cfg Config) *ChainConstraintBuilder
Config() Config
AddCertificate(cert Certificate) error
AddAnchor(certID string) error
Certificate(id string) (Certificate, bool)
Certificates() []Certificate
Anchors() []string
Build(leafID string, requiredEKUs []string, at int64) (ChainResult, error)
LastChain() (ChainResult, bool)
Stats() BuilderStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含最大路径深度与最大证书数；任一上限非正时，登记与构建返回 ErrInvalidConfig，且不改变已有状态。
2. 登记要求证书标识、主体、签发者和签名算法非空，生效不晚于失效，路径长度不小于负一；非 CA 不得带路径长度或名称约束，违反返回 ErrInvalidCertificate。
3. 证书标识唯一，重复登记返回 ErrCertExists；达到最大证书数返回 ErrCertLimit。信任锚必须是已登记的 CA，非 CA 返回 ErrNotCA，未知标识返回 ErrCertNotFound，重复加入同一锚是幂等成功。
4. 构建从叶子出发，只选择主体与当前签发者完全相等、且为 CA 的证书作为下一跳；找不到候选返回 ErrNoPath，叶子或锚标识不存在返回 ErrCertNotFound。
5. 路径上所有证书在给定时间点都必须满足生效时刻不晚于该点、失效时刻不早于该点；任一张过期或尚未生效返回 ErrExpired。路径证书数超过最大深度或出现重复证书返回 ErrDepthExceeded。
6. 候选路径按证书数升序、再按路径上证书标识逐项字典序选择；只检查第一条完整路径，不合规直接失败，不跳到更长路径。
7. 路径长度约束统计某 CA 下方路径中 CA 证书的数量，不把叶子计入；数量超过该 CA 声明的路径长度返回 ErrPathLen。
8. 名称约束逐级向下作用：某 CA 的允许后缀非空时，其下方每张证书的每个 DNS 名称都要匹配至少一个后缀；禁止后缀命中任意一个返回 ErrNameConstraint。匹配按点分隔域名边界且不区分大小写。
9. 扩展密钥用途要求：要求的用途集合必须被叶子和路径上每个声明了非空用途集合的 CA 全部包含；CA 集合为空表示不额外限制，违反返回 ErrEKU。
10. 签发者声明允许的签名算法集合时，下一跳证书的签名算法必须在集合内；集合为空不限制。存在主体匹配的 CA 但都因算法被拒时返回 ErrSigAlg。
11. 路径必须终止在已登记的信任锚；锚自身同样要满足有效期、路径长度、名称约束与用途检查。构建成功才更新最近成功链，失败只累计失败次数并保留原链。
12. 快照覆盖证书、信任锚、最近成功链与统计；恢复为整体替换，损坏载荷返回 ErrBadSnapshot 且现有状态不变。证书列表与锚列表都按标识升序返回。

硬约束：相同证书集合与时间点必须得到同一条路径，登记顺序不得影响选择；最大深度与最大证书数两个上限都必须先于路径落地生效；构建失败必须保留最近成功链；快照恢复后的构建结论必须与恢复前一致。

验收：交回一份链构建对照，列出叶子、各候选路径长度、最终路径与命中的约束，并说明一次路径长度失败后最近成功链是否保留；模块自带用例应在本地全部通过，断言不可修改，不可跳过或按固定输入写死，代码只用标准库。

## 运行

在题包根目录执行：

```bash
go test ./...
```

模块路径为 `gsb/batch59-go-safety-net-10`，根包名为 `task`。

