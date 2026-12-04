# batch59-go-game-other-02

模块路径：`gsb/batch59-go-game-other-02`
包名：`task`
实现文件：`locale_fallback_resolver.go`
用例目录：`tests/`

## 题面

界面文本在 zh-Hant-TW 下显示成英文，在 zh_TW 下又显示成简体；新语言目录只发布了一半，玩家在切换瞬间看到同一屏里两种语言的文本；缺少键时回退链还会跳过默认语言，直接把键名显示出来。请在模块 gsb/batch59-go-game-other-02 的文件 locale_fallback_resolver.go 中实现包名 task、核心类型 LocaleFallbackResolver 的界面文本回退解析器，负责语言标识规范化、逐级回退链、目录暂存与整代发布、玩家语言绑定、快照恢复与统计。

公开接口：NewLocaleFallbackResolver(defaultLocale string, maxDepth int) (*LocaleFallbackResolver, error)、NormalizeLocale(locale string) (string, error)、FallbackChain(locale string) ([]string, error)、StageCatalog(locale string, entries map[string]string) error、PublishCatalog(version uint64) (CatalogInfo, error)、Resolve(locale, key string) (ResolvedText, error)、SetActiveLocale(playerID, locale string) error、ActiveLocale(playerID string) (string, bool)、Snapshot() (ResolverSnapshot, error)、Restore(s ResolverSnapshot) error、Stats() ResolverStats。ResolvedText 至少包含键、文本、命中语言、命中层级与缺失语言列表；CatalogInfo 至少包含版本、语言列表与键总数。

行为与边界：
1. 构造时默认语言必须能规范化，回退深度上限必须在 1 到 8 之间，否则返回 ErrInvalidConfig。
2. 语言标识规范化去掉首尾空白、把下划线换成连字符、统一小写；空标识、超过 35 个字符、含非法字符或出现空子段返回 ErrInvalidLocale。
3. 回退链从完整标识起逐级去掉最右子段，去重后追加默认语言；默认语言已在链中不重复；链长超过深度上限返回 ErrFallbackDepth，不做静默截断。
4. 单字母扩展子段及其右侧参数整体丢弃，不能单独成为一级回退；带这类扩展段的标识即使能规范化，回退链也必须从扩展段之前继续。
5. 目录暂存按语言整体替换：同一语言重复暂存时后一版覆盖前一版，暂存内容不影响已发布代际，也不改变玩家当前解析结果。
6. 每种语言键数上限 4096，键长 1 到 128 且只允许字母、数字、点、下划线、连字符，值非空且不超过 4096 字节；越界返回 ErrCatalogLimit 或 ErrInvalidEntry，失败不破坏该语言上一版暂存。
7. PublishCatalog 的版本号必须严格大于当前已发布版本，且至少有一个暂存目录；没有暂存返回 ErrNothingToPublish，版本不符返回 ErrVersionOrder。
8. 发布在一次原子步骤内把所有暂存目录切为新的活动代际，旧代际整体不可见；发布失败不改变任何已发布目录，暂存保持原样。
9. Resolve 沿回退链找第一个包含该键的目录，返回命中语言、命中层级与文本；链上没有该键的语言（含未装载目录）按链序记入缺失列表；全部缺失返回 ErrMissingKey，不得返回空文本冒充命中。
10. 键存在但值为空白视为非法目录项，在暂存时拒绝；发布后的目录只读，Resolve 不得修改目录内容，只能更新解析与未命中统计。
11. 玩家语言绑定按玩家标识保存，空标识返回 ErrInvalidPlayer，非法语言返回 ErrInvalidLocale；绑定语言即使当前没有目录也保留，Resolve 时按回退链继续；ActiveLocale 对未绑定玩家返回 false。
12. Snapshot 保存活动版本、已发布目录与玩家绑定，未发布草稿不进入快照；Restore 校验版本并整体替换，恢复后发布版本必须大于恢复出的活动版本，版本不符返回 ErrSnapshotVersion；统计给出代数、语言数、键数、解析次数与未命中次数。

硬约束：目录发布必须在同一步内切完整代，解析只能看到旧代或新代之一（并发/原子）；单语言键数、键值长度与回退深度都受硬上限约束（上限/预算）；发布版本严格递增且重复暂存幂等覆盖（幂等/顺序）；快照恢复保留活动代际与玩家绑定（快照/恢复）。

验收：交回 zh-Hant-TW 与 zh_TW 两条标识的回退链、一次整代发布前后同一键的命中语言，以及快照恢复后的活动版本号；现有检查必须全部通过，不得改检查或按固定输入写死，只使用标准库并在本地完成。

## 运行方式

```bash
go test ./...
```
