# batch59-go-safety-vuln-09

模块路径 `gsb/batch59-go-safety-vuln-09`，文件 `patch_presence_registry.go`，包名 `task`，核心类型 `PatchPresenceRegistry`。

## 题面

两台主机上同一服务的版本字段都写着 2.4.1，其中一台的摘要命中修复构建被判为已修复，另一台的摘要其实属于未修复构建却因为版本字段相同被放过；修复条目撤销后，此前判为已修复的主机仍沿用旧结论；并发发布两个修复条目时目录修订被覆盖，后续提交带着过期修订继续生效。需要在模块 `gsb/batch59-go-safety-vuln-09` 的文件 `patch_presence_registry.go` 中实现包名 `task`、核心类型 `PatchPresenceRegistry` 的漏洞补丁存在性登记器，以构建摘要为主、版本字段仅供展示。

公开接口：`NewPatchPresenceRegistry(cfg PresenceConfig) *PatchPresenceRegistry`、`Config() PresenceConfig`、`Revision() int`、`Publish(patch PatchEntry, expectedRevision int) (PatchInfo, error)`、`Revoke(patchID string, expectedRevision int) (PatchInfo, error)`、`PatchInfo(patchID string) (PatchInfo, bool)`、`RegisterArtifact(hostID string, art Artifact) (ArtifactInfo, error)`、`RemoveArtifact(hostID, name string) error`、`HostArtifacts(hostID string) ([]ArtifactInfo, bool)`、`Evaluate(hostID, name string) (Verdict, error)`、`Stats() PresenceStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`。

行为与边界：
1. 修复条目上限与单主机构件上限都必须为正，否则返回 ErrBadConfig。
2. 条目编号非空；修复指纹与受影响指纹至少一边非空；每个指纹去空白并转小写后必须是八到六十四位十六进制；同一指纹不得同时出现在两边；非法值返回 ErrBadPatch。
3. Publish 必须携带期望目录修订，修订不符返回 ErrRevisionStale；编号重复返回 ErrPatchExists；达到条目上限返回 ErrPatchBudget；成功后修订加一，条目序号等于新修订。
4. Revoke 对未知编号返回 ErrPatchNotFound，对已撤销条目返回 ErrPatchRevoked，修订不符返回 ErrRevisionStale；成功后保留指纹但不再作为修复依据，修订加一。
5. PatchInfo 返回条目副本，未知编号返回 false；调用方修改返回的指纹切片不得影响内部数据。
6. 主机标识与构件名去空白后非空，摘要必须合法；同一主机同名构件再次登记视为替换，不增加数量；新增超出上限返回 ErrArtifactBudget；主机在首次登记时隐式建立。
7. RemoveArtifact 对未知主机或未知构件返回 ErrArtifactNotFound；HostArtifacts 按名称升序返回副本，未知主机返回 false。
8. Evaluate 要求主机与构件都存在，否则分别返回 ErrUnknownHost 与 ErrArtifactNotFound；结论只由摘要与当前目录决定，版本字段不参与判定。
9. 摘要命中任一未撤销条目的修复指纹判为 fixed，原因为 fixed-by-patch；多个条目命中时取序号更大的那个。
10. 摘要未命中有效修复但命中已撤销条目的修复指纹判为 vulnerable，原因为 revoked-fix；只命中受影响指纹判为 vulnerable，原因为 known-vulnerable；两者都没有判为 unknown，原因为 no-match，且不携带条目编号。
11. 同一构件在同一目录修订下重复求值返回缓存结论并标记 cached；目录修订变化、构件替换或移除后缓存立即失效；Stats 区分求值、缓存命中与三种结论的计数。
12. Snapshot 保留目录修订、条目的撤销状态与序号、主机构件与配置；Restore 遇到损坏载荷返回 ErrBadSnapshot 且原状态不变；恢复后旧期望修订不得再被接受；并发发布或撤销同一期望修订只有一个成功。

硬约束：目录修订的推进与条目写入必须原子，求值只能看到某一个完整修订；条目数、构件数与指纹校验都是硬边界；快照恢复必须延续修订与撤销墓碑，不能把已撤销条目恢复成有效修复。

请交回两个版本字段相同但摘要不同构件的三种结论、条目撤销后的修订号与重新求值结论，以及并发发布同一期望修订的胜负结果。

## 运行

在题包根目录执行：

```bash
go test ./...
```

测试位于 `tests/test_patch_presence_registry_test.go`，只依赖标准库。
