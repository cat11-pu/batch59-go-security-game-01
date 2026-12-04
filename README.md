# batch59-go-game-other-03

<!--PROMPT-START-->
切换语言后，部分界面出现两种互斥故障：同一按键在简体中文能取到文案，在繁体中文却回退成空白，而英文同键仍能正常显示；另一次更新把带占位符的句子换成另一种占位符写法，旧语言的兄弟键仍在用原写法，运行时格式化直接抛错。需要在模块 `gsb/batch59-go-game-other-03` 的文件 `localization_fallback_binder.go` 中实现包名 `task`、核心类型 `LocalizationFallbackBinder` 的词条绑定器，按语言父链解析词条并在提交前完成占位符一致性校验。

公开接口：
NewLocalizationFallbackBinder(cfg LocaleConfig) *LocalizationFallbackBinder
Config() LocaleConfig
RegisterLocale(tag, parent string) error
ReparentLocale(tag, parent string) error
SetFallbackDepth(depth int) error
StageBundle(gen uint64, tag string, entries map[string]string) error
Commit(gen uint64) error
Abort(gen uint64) error
Resolve(locale, key string) (ResolvedText, error)
MissingKeys(locale string) []string
LocaleInfo(tag string) (LocaleInfo, bool)
Generation() uint64
Stats() LocaleStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 语言标识先裁剪空白、下划线转连字符并转小写；空串、含非法字符、首尾连字符或连续连字符返回 ErrInvalidLocale。
2. 登记语言时父语言必须已存在，父链深度超过当前回退深度返回 ErrDepthExceeded；语言数量超过上限返回 ErrLocaleBudget；重复登记返回 ErrLocaleExists。
3. ReparentLocale 只能改到已存在语言下；新父链形成环返回 ErrLocaleCycle，深度超限返回 ErrDepthExceeded，未知语言返回 ErrUnknownLocale。
4. 暂存代际必须等于当前代际加一，否则返回 ErrGenerationMismatch；未知语言返回 ErrUnknownLocale；同一代际同一语言重复暂存返回 ErrBundleExists。
5. 暂存键值按该语言合并，提交前不可见；提交同一代际的全部语言是原子的，提交后新词条整体生效，未提及的旧键保留。
6. 空键或空语言返回 ErrInvalidRequest；单代际暂存条目总数超过预算返回 ErrEntryBudget，且不留下部分暂存。
7. 词条占位符写作花括号包围的名字；括号不配对、名字为空或含非法字符返回 ErrBadPlaceholder。
8. 同一个键在所有语言下的占位符名字集合必须完全一致；新暂存键与已提交或同代际暂存键的集合不同时返回 ErrPlaceholderMismatch，整个语言包都不进入暂存。
9. 解析按请求语言、父语言、祖父语言逐级查找；先命中者生效，返回来源语言与经过的跳数；语言标识按同样规则归一化。
10. 父链长度超过当前回退深度时解析失败关闭并返回 ErrDepthExceeded，不静默截短后继续查表；深度下调不取消已登记语言。
11. 全链都找不到键时返回 ErrKeyMissing，并把键记入该请求语言的缺词清单；清单按字典序返回且同键只出现一次，某键之后解析成功时从清单移除。
12. Commit 与 Abort 在没有暂存时返回 ErrNoStaging，代际与暂存不一致返回 ErrGenerationMismatch；快照只包含已提交代际、语言、词条、缺词清单与计数，恢复后解析结果一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：提交同一代际的全部语言必须原子完成，并发提交只有一个成功（并发/原子）；解析顺序、来源语言与缺词清单排序完全确定（确定性/顺序）；回退深度、语言数与暂存条目都是硬上限（上限/预算）；快照恢复不得改变已提交代际或复活暂存内容（快照/恢复）。

请交回繁体语言回退到英文的逐级来源、同一代际并发提交的胜负计数，以及占位符集合不一致时整包被拒前后的暂存状态；不得改动随附验证、跳过或按固定输入写死，只做本地实现且仅依赖标准库。
<!--PROMPT-END-->

## 运行

模块路径：gsb/batch59-go-game-other-03
包名：task
核心类型：LocalizationFallbackBinder
源文件：localization_fallback_binder.go

```bash
go test ./...
```
