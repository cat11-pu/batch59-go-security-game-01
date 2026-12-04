# 进度锁迁移记录（raid_lock_ledger）

本记录由 `go run ./cmd/migration-record` 对实现 `gsb/batch59-go-game-dev-09`（包 `task`）实跑生成，所有数字均来自公开接口的真实返回。

- 配置：`MaxMembers=4`、`MaxExtensions=2`、`MaxBosses=3`
- 起始周次 `CurrentWeek()=1`
- 主锁：`RL-RAID-A` @ 副本 `INSTANCE-RAID-A`，首领顺序 `b1 → b2 → b3`
- 对照锁：`RL-LEGACY-W1` @ 副本 `INSTANCE-RAID-B`（用于展示周推进封存）

## 1. 延续前（第 1 周）

主锁视图：`Week=1`、`Sealed=false`、`Extensions=0`
首领状态：b1=已击败, b2=已击败, b3=存活
成员归属（按绑定顺序）：[alice bob carol dave]

击杀与请求返回：

| 调用 | 返回关键字段 |
| --- | --- |
| 首次击杀 `b1` / `req-kill-b1-001` | `Accepted=true Duplicate=false Killed=1 Total=3` |
| 重复提交 `b1` / 同请求 | `Accepted=true Duplicate=true Killed=1 Total=3` |
| 同请求改打 `b2` | 错误 `request id reused for different payload`，状态不变 |
| 击杀 `b2` / `req-kill-b2-002` | `Accepted=true Duplicate=false Killed=2 Total=3` |

成员计数（`MemberCredits`，击杀时只给当时已绑定成员记账）：

| 成员 | 绑定时机 | 延续前计数 | 说明 |
| --- | --- | --- | --- |
| alice | 首杀前 | 2 | 参与 b1、b2 |
| bob | 首杀前 | 2 | 参与 b1、b2 |
| carol | b1 之后晚加入 | 1 | 不补发 b1，仅参与 b2（晚加入时读数=0） |
| dave | b2 之后晚加入 | 0 | 不补发 b1、b2（晚加入时读数=0） |
| zed（对照锁 `RL-LEGACY-W1`） | 第 1 周 | 0 (ok=true) | 独立副本，不受主锁进度影响 |

## 2. 延续（ExtendLock）

调用 `ExtendLock("RL-RAID-A")` 后：`Week=2`（由 1 → 2）、`Extensions=1`（0 → 1）、`Sealed=false`
已击败首领集合保留：b1=已击败, b2=已击败, b3=存活
成员归属保留：[alice bob carol dave]
延续后、周次推进前击杀 `b3` 被周次闸门拒绝（`ErrInvalidWeek`），计数不增加。
延续后新一周尚未产生击杀，`LeaveLock("RL-RAID-A","bob")` 允许离队并释放名额；离队后成员=[alice carol dave]，bob 历史计数仍为 2（台账保留）。

## 3. 周次推进与封存（AdvanceWeek）

`AdvanceWeek(2)` 后 `CurrentWeek()=2`；原子封存列表返回 1 把锁：
- `RL-LEGACY-W1` @ `INSTANCE-RAID-B`：`Week=1 Sealed=true Extensions=0`，成员=[zed]，首领=lb1=存活
封存锁上的绑定/击杀/延续/离队一律返回 `ErrLockSealed`（上例为对对照锁调用延续）。

## 4. 新一周击杀与计数对照

周次到达 2 后击杀顺序推进到最后一个首领 `b3`：`Accepted=true Duplicate=false Killed=3 Total=3`
最终首领状态：b1=已击败, b2=已击败, b3=已击败
当前成员归属：[alice carol dave]

| 成员 | 延续前计数（第1周末） | 第2周 b3 后计数 | 对照说明 |
| --- | --- | --- | --- |
| alice | 2 | 3 | 全程在队，b3 正常记账 |
| carol | 1 | 2 | 晚加入不追溯 b1，但之后首领全部参与 |
| dave | 0 | 1 | b2 后加入，仅获得 b3 进度 |
| bob | 2 | 2 | 延续后新周未开杀时离队，不参与 b3，历史计数保留 |

## 5. 延续上限与全清延续

首领已全部击败仍可延续：`Week=3`（2 → 3）、`Extensions=2`（1 → 2），已击败集合不变（b1=已击败, b2=已击败, b3=已击败）。

## 6. 统计与快照一致性

`Stats()`：`Locks=2 Active=1 Sealed=1 Members=4 Kills=3 Extensions=2`
快照 `1140` 字节并整体恢复成功；恢复后重放 `req-kill-b1-001` 仍返回 `Duplicate=true Killed=1`，请求结果随快照持久化。

## 7. 同一请求重复提交的返回差异

| 维度 | 首次提交 `req-kill-b1-001`（b1） | 重复提交同一请求（b1） | 同请求换首领（b2） |
| --- | --- | --- | --- |
| 返回 error | `nil` | `nil` | `request id reused for different payload` |
| `Accepted` | `true`（新击杀被接受） | `true`（回放首次裁决） | 无结果（零值） |
| `Duplicate` | `false` | `true` | — |
| `Killed` / `Total` | `1` / `3`（首次裁决时的进度） | `1` / `3`（冻结的首次结果） | — |
| 击杀计数 | +1（b1 置为已击败，当时成员各 +1 信用） | 不增加（请求去重，统计 `Kills` 不变） | 状态不变（请求冲突） |

结论：重复请求走幂等回放，返回首次 `KillResult` 并把 `Duplicate` 置真；同一请求标识绑定的载荷指纹为 `(lockID, bossID)`，指纹不一致返回 `ErrRequestConflict` 且不产生任何状态变更。并发下同锁同首领的击杀由单一互斥锁串行化，只有一次计数，其余相同请求得到重复结果、不同请求得到 `ErrBossAlreadyKilled`。

## 8. 复现与验收

```bash
go test ./...                  # 模块自带 15 个用例全部通过（断言未改动）
go test -race ./...            # 竞态检测通过，含 16 个 goroutine 同请求并发击杀
go run ./cmd/migration-record   # 重新运行上述迁移场景并生成本记录
```

自带用例覆盖：建锁与输入校验、非法配置拒绝、成员上限与重复绑定、同副本同周归属冲突、首领顺序/未知/已击败、请求幂等与跨首领冲突、仅当时已绑定成员计分、离队规则、延续保留进度与延续上限、周次严格递增推进与原子封存、并发单次计数、列表与统计确定性、快照恢复、损坏载荷保持现状。实现仅使用 Go 标准库（`sync`、`encoding/json`、`sort`、`errors`）。
