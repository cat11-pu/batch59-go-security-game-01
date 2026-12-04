# batch59-go-safety-sys-07

## 题面

隔离环境中的共享内存文件在交付给只读消费方之后仍被改写：消费方按约定读取长度，写入方却在同一文件名下扩大了尺寸并覆盖尾部，校验结果与元数据对不上；另一次故障里，一组密封位只落下了一半，前半段写入被拒绝、后半段仍可写，回滚时无法判断哪一半生效。范围是模块 `gsb/batch59-go-safety-sys-07` 的 `memfd_seal_guard.go`，包名 `task`，核心类型 `MemfdSealGuard`，负责内存文件的创建与关闭、密封位的单调增补、写映射计数、写权限与伸缩及执行权限的裁决，以及状态快照与恢复，错误统一用可区分的哨兵错误表达。

公开接口：`NewMemfdSealGuard(cfg SealConfig) *MemfdSealGuard`、`Create(name string, size int64) (int, error)`、`Close(handle int) error`、`Seals(handle int) (SealSet, error)`、`AddSeals(handle int, seals SealSet) error`、`AddWriteMapping(handle int) error`、`RemoveWriteMapping(handle int) error`、`CheckWrite(handle int, offset, length int64) error`、`CheckResize(handle int, newSize int64) error`、`CheckExec(handle int) error`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`、`Stats() SealStats`。

故障与边界：
1. 创建时名称不能为空、尺寸不能为负且不能超过配置上限；同名活动文件再次创建必须拒绝，已关闭的名称可以重新使用。
2. 句柄从 1 开始单调分配，关闭后不复用；活动文件数达到上限后创建被拒绝且不改变任何计数。
3. 密封位只增不减，读回结果按位集合返回；未知位、负尺寸与不存在的句柄分别给出可区分错误。
4. 一次提交多个密封位必须整组生效或整组不生效；其中一个位不合法或依赖条件不满足时，任何位都不得落下。
5. 请求中包含封印位时必须单独提交；封印位落下后，任何新增密封位都被拒绝，但重复声明已有位仍按成功处理。
6. 存在写映射时不能加写封；加写封失败不得改变写映射计数与密封集合。
7. 写封或未来写封落下后，新增写映射被拒绝；写映射总数不得超过配置上限，超出时拒绝且不占用名额。
8. 写入裁决检查密封位与区间边界：负偏移、负长度或越过当前尺寸都拒绝；写封落下前合法区间返回成功。
9. 伸缩裁决区分缩容与扩容：缩容位拒绝变小，扩容位拒绝变大，超过全局尺寸上限一律拒绝，尺寸不变视为成功。
10. 关闭仍有写映射的文件必须拒绝；关闭成功后该句柄的密封查询与所有裁决都返回已关闭错误。
11. 快照覆盖下一个句柄、活动文件、密封集合、写映射计数与统计；恢复必须整体校验，版本、重复名称或计数不一致时保持原状态不变。
12. 并发调用必须线性化：同一时刻的写映射申请只能有不超过上限的数量成功，其余得到明确拒绝，不能出现计数超过上限。

硬约束：密封集合单调且整组提交原子；写映射计数与关闭、快照恢复保持一致；句柄与统计在并发下不重复计数；快照恢复要么整体成功要么完全不变。
交付时附上每个句柄的密封位迁移、拒绝类别与快照往返后的映射计数；实现只依赖标准库，不得改动随包检查，也不得针对固定输入写死结果。

## 运行方式

模块路径：`gsb/batch59-go-safety-sys-07`
包名：`task`
核心类型：`MemfdSealGuard`
测试文件：`tests/test_memfd_seal_guard_test.go`

在题目根目录执行：

```bash
go test ./...
```
