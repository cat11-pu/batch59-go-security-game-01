# batch59-go-safety-sys-01

模块路径：`gsb/batch59-go-safety-sys-01`
包名：`task`
实现文件：`keyring_grant_tree.go`
用例目录：`tests/`

## 题面

一处共享钥匙串被撤销后，子钥匙串里的普通键仍能读出内容；失效的钥匙串还留在父环的检索结果里；两条链接合并后最长路径超过上限，却没有被拒绝。需要在模块 `gsb/batch59-go-safety-sys-01` 的文件 `keyring_grant_tree.go` 中实现包名 `task`、核心类型 `KeyringGrantTree` 的钥匙串授权图：普通键、钥匙串、权限位、链接、级联撤销、失效与到期清扫。

公开接口：NewKeyringGrantTree(cfg KeyringConfig) *KeyringGrantTree；Config() KeyringConfig；SetNow(now time.Time)；CreateKeyring(description string) (KeyInfo, error)；AddKey(kind, description, payload string) (KeyInfo, error)；SetPermissions(keyID string, permissions Permission) error；SetExpiry(keyID string, expiresAt time.Time) error；Link(keyringID, keyID string) error；Unlink(keyringID, keyID string) error；Describe(keyID string) (KeyInfo, bool)；Read(keyID string) (string, error)；Resolve(keyringID, description string) (KeyInfo, error)；Revoke(keyID string) error；Invalidate(keyID string) error；SweepExpired() int；Stats() KeyringStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 钥匙串与普通键的标识由模块统一分配，描述非空否则返回 ErrInvalidRequest；新增超过 MaxKeys 返回 ErrKeyBudget。
2. 新键默认拥有完整权限位；SetPermissions 整体替换掩码，未知键返回 ErrKeyNotFound，已撤销或已失效键拒绝修改。
3. Link 要求父级是钥匙串、父级具备 Write 与 Link 位；权限不足返回 ErrPermissionDenied，父级不是钥匙串返回 ErrInvalidRequest。
4. 父或子已撤销、已失效或已过期时 Link 与 Unlink 失败关闭；重复链接同一对父子返回成功且只保留一条边，Unlink 不存在的边返回 ErrLinkNotFound。
5. 链接不得形成环：自链接与把祖先挂到后代之下都返回 ErrCycle；链接后全图最长路径超过 MaxDepth 返回 ErrDepthBudget，且不留下这条边。
6. 单个钥匙串的直接子键数量超过 MaxLinksPerKeyring 返回 ErrLinkBudget；释放一条边后可以再链接。
7. Read 只对普通键有效，钥匙串返回 ErrNotPlainKey；缺少 Read 位返回 ErrPermissionDenied；已撤销、已失效、已过期分别返回对应错误。
8. 到期时刻到达即过期，Read、Link 与 Resolve 都跳过过期键；只有普通键可设置到期，SweepExpired 标记已到期键并返回新增条数，重复清扫返回 0。
9. Resolve 只查直接子键，要求 Search 位；同名多键按创建顺序取最早的一个；描述为空返回 ErrInvalidRequest，找不到返回 ErrKeyNotFound，对已撤销或已失效的钥匙串返回对应错误。
10. Revoke 沿子边级联把整棵子树标记为已撤销，边保留；共享子键只处理一次；再次撤销返回 ErrKeyRevoked。
11. Invalidate 把键标记为已失效，并断开它的全部入边；若它是钥匙串，还要断开其全部出边，但子键本身保持活动，可在其他父环下继续被检索；对已失效键再失效返回 ErrKeyInvalidated，撤销已失效键也返回 ErrKeyInvalidated。
12. Stats 返回键数、钥匙串数、边数、已撤销、已失效与已过期数量；快照保留键内容、权限、状态、到期时刻与链接，恢复后到期时刻沿用原绝对值，不按恢复时刻续期；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一把键的并发撤销只能有一次成功，其余调用必须看到已撤销状态（并发/原子）；撤销与读取并发时，读取只能得到完整内容或失败关闭，不能读到撤销后的残留（并发/原子）；权限、链接与状态必须随快照往返，恢复不得复活已撤销或已失效键（快照/恢复）；键数、每环链接数与最长路径都有硬上限（上限/预算）；同名键检索按创建顺序固定命中（确定性）。

请交回级联撤销后子键的读取结论、超深链接被拒后保留的边数，以及同名键检索命中的创建顺序。

## 运行方式

```bash
go test ./...
```
