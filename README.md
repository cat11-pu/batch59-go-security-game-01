# batch59-go-safety-auth-06

模块路径：`gsb/batch59-go-safety-auth-06`
包名：`task`
实现文件：`session_cookie_chunker.go`
用例目录：`tests/`

## 题面

登录认证状态超过单个 Cookie 的大小上限后被浏览器截断，用户刷新页面就掉线；把状态拆成多块后，块的顺序和缺块没有被校验，攻击者删掉一块仍能拼出旧会话；会话轮换后旧一代的整组 Cookie 还能重放；同一站点的会话数量也没有上限。请在模块 `gsb/batch59-go-safety-auth-06` 的文件 `session_cookie_chunker.go` 中实现包名 `task`、核心类型 `SessionCookieChunker` 的会话分块模块：把会话内容拆成编号 Cookie 与清单 Cookie，读取时重组校验，并在轮换后保留有限的上一代宽限。

公开接口：
NewSessionCookieChunker(cfg ChunkConfig) (*SessionCookieChunker, error)
Config() ChunkConfig
Write(sessionID string, payload []byte, now, ttl uint64) ([]SessionCookie, error)
Read(sessionID string, cookies []SessionCookie, now uint64) ([]byte, error)
Cookies(sessionID string) ([]SessionCookie, error)
Close(sessionID string) error
Expire(now uint64) int
Session(sessionID string) (SessionRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() ChunkStats

需要落地的行为：
1. 构造时 MaxChunks、MaxChunkBytes、MaxSessions 与 GraceTicks 至少为 1，不满足返回 ErrInvalidConfig，不得留下半初始化对象。
2. 会话编号不得空白，写入时刻与存活期都必须大于零；新会话数达到 MaxSessions 后返回 ErrSessionLimit，已有会话的轮换不受此限。
3. 会话内容按 MaxChunkBytes 固定切块，空内容也占一块；块数超过 MaxChunks 时整次写入返回 ErrPayloadTooLarge，且原会话不变。
4. 每次写入推进一代并返回完整 Cookie 集合：一个清单 Cookie 加从零开始连续编号的数据块 Cookie；名字必须唯一，数据块编号必须是十进制数字而不是字符串排序。
5. 写入会保留上一代内容，上一代只在写入时刻加 GraceTicks 之内可读；再写一代会丢弃更早的上一代，旧两代及以上的 Cookie 必须返回 ErrStaleGeneration。
6. 读取要求会话存在且未过期，过期返回 ErrSessionExpired，关闭或不存在返回 ErrUnknownSession；过期清理只由写入、读取或 Expire 推进，不依赖真实时钟。
7. 读取必须恰好有一个清单 Cookie，数据块编号覆盖清单声明的全部序号；缺块、重号、多余块或清单重复都返回 ErrInvalidCookies。
8. 清单声明代号、块数、总长度与整段摘要；重组后的字节必须与清单一致，也必须与服务端保存的该代内容逐字节一致，任一不符返回 ErrInvalidCookies。
9. 清单代号等于当前代时读取当前内容；等于上一代且在宽限内时读取上一代内容；其他代号一律拒绝，宽限截止时刻本身仍算可读。
10. Cookies 返回当前代的完整 Cookie 集合副本；Close 立即删除会话并使全部 Cookie 失效；Expire 删除到期会话并清理已过宽限的上一代，返回删除的会话数。
11. 快照包含当前代与上一代内容、代号、到期与宽限时刻以及计数；恢复整体替换并拒绝损坏载荷，损坏时保留原状态；恢复后两代读取结论与恢复前一致。
12. 并发写入、读取、关闭、清理与快照必须互斥，成功写入在后续读取中完整可见；统计至少给出会话数、写入数、读取数、轮换数、拒绝数与过期数。

硬约束：数据块编号按数值顺序重组，清单先于内容校验（确定性/顺序）；会话数、块数与单块字节共同构成上限（上限/预算）；轮换代际与宽限截止按逻辑时刻裁决（快照/恢复）；并发读写互斥（并发/原子）。

交付时给出一次多块写入后缺块、重号与篡改的拒绝结果，以及轮换后当前代、上一代和更早一代的读取对照；结论要能由会话内容、代号与逻辑时刻复现，不能按样例写死。

## 运行方式

在包根目录执行 `go test ./...`。只使用 Go 标准库，测试不依赖网络、系统时钟或外部服务。
