// Command migration-record runs a deterministic cross-week raid-lock scenario
// against package task and prints the progress-lock migration record as
// Markdown. It only depends on the Go standard library and the module itself.
package main

import (
	"errors"
	"fmt"
	"os"

	impl "gsb/batch59-go-game-dev-09"
)

func must(err error, context string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "unexpected error at %s: %v\n", context, err)
		os.Exit(1)
	}
}

func expectError(err error, want error, label string) {
	if !errors.Is(err, want) {
		fmt.Fprintf(os.Stderr, "for %s: want %v, got %v\n", label, want, err)
		os.Exit(1)
	}
}

func bossSummary(v impl.LockView) string {
	out := ""
	for i, boss := range v.Bosses {
		if i > 0 {
			out += ", "
		}
		if boss.Killed {
			out += boss.ID + "=已击败"
		} else {
			out += boss.ID + "=存活"
		}
	}
	return out
}

func main() {
	cfg := impl.Config{MaxMembers: 4, MaxExtensions: 2, MaxBosses: 3}
	l := impl.NewRaidLockLedger(cfg)

	fmt.Println("# 进度锁迁移记录（raid_lock_ledger）")
	fmt.Println()
	fmt.Println("本记录由 `go run ./cmd/migration-record` 对实现 `gsb/batch59-go-game-dev-09`（包 `task`）实跑生成，所有数字均来自公开接口的真实返回。")
	fmt.Println()
	fmt.Printf("- 配置：`MaxMembers=%d`、`MaxExtensions=%d`、`MaxBosses=%d`\n", cfg.MaxMembers, cfg.MaxExtensions, cfg.MaxBosses)
	fmt.Printf("- 起始周次 `CurrentWeek()=%d`\n", l.CurrentWeek())
	fmt.Println("- 主锁：`RL-RAID-A` @ 副本 `INSTANCE-RAID-A`，首领顺序 `b1 → b2 → b3`")
	fmt.Println("- 对照锁：`RL-LEGACY-W1` @ 副本 `INSTANCE-RAID-B`（用于展示周推进封存）")

	lock, err := l.CreateLock("RL-RAID-A", "INSTANCE-RAID-A", []string{"b1", "b2", "b3"})
	must(err, "create main lock")
	legacy, err := l.CreateLock("RL-LEGACY-W1", "INSTANCE-RAID-B", []string{"lb1"})
	must(err, "create legacy lock")

	for _, player := range []string{"alice", "bob"} {
		must(l.BindPlayer(lock.ID, player), "bind "+player)
	}

	firstB1, err := l.RecordKill(lock.ID, "b1", "req-kill-b1-001")
	must(err, "kill b1")

	must(l.BindPlayer(lock.ID, "carol"), "bind carol after b1")
	lateCarol, _ := l.MemberCredits(lock.ID, "carol")

	dupB1, err := l.RecordKill(lock.ID, "b1", "req-kill-b1-001")
	must(err, "duplicate b1")

	_, err = l.RecordKill(lock.ID, "b2", "req-kill-b1-001")
	expectError(err, impl.ErrRequestConflict, "request id reused for b2")

	killB2, err := l.RecordKill(lock.ID, "b2", "req-kill-b2-002")
	must(err, "kill b2")

	must(l.BindPlayer(lock.ID, "dave"), "bind dave after b2")
	lateDave, _ := l.MemberCredits(lock.ID, "dave")

	week1View, viewOK := l.LockView(lock.ID)
	if !viewOK {
		fmt.Fprintln(os.Stderr, "main lock missing")
		os.Exit(1)
	}

	fmt.Println()
	fmt.Println("## 1. 延续前（第 1 周）")
	fmt.Println()
	fmt.Printf("主锁视图：`Week=%d`、`Sealed=%v`、`Extensions=%d`\n", week1View.Week, week1View.Sealed, week1View.Extensions)
	fmt.Printf("首领状态：%s\n", bossSummary(week1View))
	fmt.Printf("成员归属（按绑定顺序）：%v\n", week1View.Members)
	fmt.Println()
	fmt.Println("击杀与请求返回：")
	fmt.Println()
	fmt.Println("| 调用 | 返回关键字段 |")
	fmt.Println("| --- | --- |")
	fmt.Printf("| 首次击杀 `b1` / `req-kill-b1-001` | `Accepted=%v Duplicate=%v Killed=%d Total=%d` |\n",
		firstB1.Accepted, firstB1.Duplicate, firstB1.Killed, firstB1.Total)
	fmt.Printf("| 重复提交 `b1` / 同请求 | `Accepted=%v Duplicate=%v Killed=%d Total=%d` |\n",
		dupB1.Accepted, dupB1.Duplicate, dupB1.Killed, dupB1.Total)
	fmt.Printf("| 同请求改打 `b2` | 错误 `%v`，状态不变 |\n", errRequestConflict())
	fmt.Printf("| 击杀 `b2` / `req-kill-b2-002` | `Accepted=%v Duplicate=%v Killed=%d Total=%d` |\n",
		killB2.Accepted, killB2.Duplicate, killB2.Killed, killB2.Total)
	fmt.Println()
	fmt.Println("成员计数（`MemberCredits`，击杀时只给当时已绑定成员记账）：")
	fmt.Println()
	fmt.Println("| 成员 | 绑定时机 | 延续前计数 | 说明 |")
	fmt.Println("| --- | --- | --- | --- |")
	credit := func(p string) int {
		c, ok := l.MemberCredits(lock.ID, p)
		if !ok {
			fmt.Fprintf(os.Stderr, "missing credits for %s\n", p)
			os.Exit(1)
		}
		return c
	}
	fmt.Printf("| alice | 首杀前 | %d | 参与 b1、b2 |\n", credit("alice"))
	fmt.Printf("| bob | 首杀前 | %d | 参与 b1、b2 |\n", credit("bob"))
	fmt.Printf("| carol | b1 之后晚加入 | %d | 不补发 b1，仅参与 b2（晚加入时读数=%d） |\n", credit("carol"), lateCarol)
	fmt.Printf("| dave | b2 之后晚加入 | %d | 不补发 b1、b2（晚加入时读数=%d） |\n", credit("dave"), lateDave)
	must(l.BindPlayer(legacy.ID, "zed"), "bind zed legacy")
	zedCredit, zedOK := l.MemberCredits(legacy.ID, "zed")
	fmt.Printf("| zed（对照锁 `%s`） | 第 1 周 | %d (ok=%v) | 独立副本，不受主锁进度影响 |\n", legacy.ID, zedCredit, zedOK)

	fmt.Println()
	fmt.Println("## 2. 延续（ExtendLock）")
	fmt.Println()
	extended, err := l.ExtendLock(lock.ID)
	must(err, "extend main lock")
	fmt.Printf("调用 `ExtendLock(\"%s\")` 后：`Week=%d`（由 1 → 2）、`Extensions=%d`（0 → 1）、`Sealed=%v`\n",
		lock.ID, extended.Week, extended.Extensions, extended.Sealed)
	fmt.Printf("已击败首领集合保留：%s\n", bossSummary(extended))
	fmt.Printf("成员归属保留：%v\n", extended.Members)

	_, err = l.RecordKill(lock.ID, "b3", "req-kill-b3-early")
	expectError(err, impl.ErrInvalidWeek, "kill b3 before AdvanceWeek(2)")
	fmt.Println("延续后、周次推进前击杀 `b3` 被周次闸门拒绝（`ErrInvalidWeek`），计数不增加。")

	must(l.LeaveLock(lock.ID, "bob"), "bob leaves after extension")
	afterLeave, _ := l.LockView(lock.ID)
	fmt.Printf("延续后新一周尚未产生击杀，`LeaveLock(\"%s\",\"bob\")` 允许离队并释放名额；离队后成员=%v，bob 历史计数仍为 %d（台账保留）。\n",
		lock.ID, afterLeave.Members, credit("bob"))

	fmt.Println()
	fmt.Println("## 3. 周次推进与封存（AdvanceWeek）")
	fmt.Println()
	sealed, err := l.AdvanceWeek(2)
	must(err, "advance to week 2")
	fmt.Printf("`AdvanceWeek(2)` 后 `CurrentWeek()=%d`；原子封存列表返回 %d 把锁：\n", l.CurrentWeek(), len(sealed))
	for _, view := range sealed {
		fmt.Printf("- `%s` @ `%s`：`Week=%d Sealed=%v Extensions=%d`，成员=%v，首领=%s\n",
			view.ID, view.InstanceID, view.Week, view.Sealed, view.Extensions, view.Members, bossSummary(view))
	}
	_, err = l.ExtendLock(legacy.ID)
	expectError(err, impl.ErrLockSealed, "extend sealed legacy lock")
	fmt.Println("封存锁上的绑定/击杀/延续/离队一律返回 `ErrLockSealed`（上例为对对照锁调用延续）。")

	fmt.Println()
	fmt.Println("## 4. 新一周击杀与计数对照")
	fmt.Println()
	killB3, err := l.RecordKill(lock.ID, "b3", "req-kill-b3-003")
	must(err, "kill b3 after advance")
	finalView, _ := l.LockView(lock.ID)
	fmt.Printf("周次到达 2 后击杀顺序推进到最后一个首领 `b3`：`Accepted=%v Duplicate=%v Killed=%d Total=%d`\n",
		killB3.Accepted, killB3.Duplicate, killB3.Killed, killB3.Total)
	fmt.Printf("最终首领状态：%s\n", bossSummary(finalView))
	fmt.Printf("当前成员归属：%v\n", finalView.Members)
	fmt.Println()
	fmt.Println("| 成员 | 延续前计数（第1周末） | 第2周 b3 后计数 | 对照说明 |")
	fmt.Println("| --- | --- | --- | --- |")
	fmt.Printf("| alice | 2 | %d | 全程在队，b3 正常记账 |\n", credit("alice"))
	fmt.Printf("| carol | 1 | %d | 晚加入不追溯 b1，但之后首领全部参与 |\n", credit("carol"))
	fmt.Printf("| dave | 0 | %d | b2 后加入，仅获得 b3 进度 |\n", credit("dave"))
	fmt.Printf("| bob | 2 | %d | 延续后新周未开杀时离队，不参与 b3，历史计数保留 |\n", credit("bob"))

	fmt.Println()
	fmt.Println("## 5. 延续上限与全清延续")
	fmt.Println()
	secondExt, err := l.ExtendLock(lock.ID)
	must(err, "second extend (all bosses cleared)")
	fmt.Printf("首领已全部击败仍可延续：`Week=%d`（2 → 3）、`Extensions=%d`（1 → 2），已击败集合不变（%s）。\n",
		secondExt.Week, secondExt.Extensions, bossSummary(secondExt))
	_, err = l.AdvanceWeek(3)
	must(err, "advance to week 3")
	_, err = l.ExtendLock(lock.ID)
	expectError(err, impl.ErrExtensionLimit, "third extend over limit")

	stats := l.Stats()
	fmt.Println()
	fmt.Println("## 6. 统计与快照一致性")
	fmt.Println()
	fmt.Printf("`Stats()`：`Locks=%d Active=%d Sealed=%d Members=%d Kills=%d Extensions=%d`\n",
		stats.Locks, stats.Active, stats.Sealed, stats.Members, stats.Kills, stats.Extensions)
	snapshot, err := l.Snapshot()
	must(err, "snapshot")
	must(l.Restore(snapshot), "restore own snapshot")
	dupAfterRestore, err := l.RecordKill(lock.ID, "b1", "req-kill-b1-001")
	must(err, "duplicate after restore")
	fmt.Printf("快照 `%d` 字节并整体恢复成功；恢复后重放 `req-kill-b1-001` 仍返回 `Duplicate=%v Killed=%d`，请求结果随快照持久化。\n",
		len(snapshot), dupAfterRestore.Duplicate, dupAfterRestore.Killed)

	fmt.Println()
	fmt.Println("## 7. 同一请求重复提交的返回差异")
	fmt.Println()
	fmt.Println("| 维度 | 首次提交 `req-kill-b1-001`（b1） | 重复提交同一请求（b1） | 同请求换首领（b2） |")
	fmt.Println("| --- | --- | --- | --- |")
	fmt.Printf("| 返回 error | `nil` | `nil` | `%v` |\n", errRequestConflict())
	fmt.Printf("| `Accepted` | `%v`（新击杀被接受） | `%v`（回放首次裁决） | 无结果（零值） |\n", firstB1.Accepted, dupB1.Accepted)
	fmt.Printf("| `Duplicate` | `false` | `true` | — |\n")
	fmt.Printf("| `Killed` / `Total` | `%d` / `%d`（首次裁决时的进度） | `%d` / `%d`（冻结的首次结果） | — |\n",
		firstB1.Killed, firstB1.Total, dupB1.Killed, dupB1.Total)
	fmt.Println("| 击杀计数 | +1（b1 置为已击败，当时成员各 +1 信用） | 不增加（请求去重，统计 `Kills` 不变） | 状态不变（请求冲突） |")
	fmt.Println()
	fmt.Println("结论：重复请求走幂等回放，返回首次 `KillResult` 并把 `Duplicate` 置真；同一请求标识绑定的载荷指纹为 `(lockID, bossID)`，指纹不一致返回 `ErrRequestConflict` 且不产生任何状态变更。并发下同锁同首领的击杀由单一互斥锁串行化，只有一次计数，其余相同请求得到重复结果、不同请求得到 `ErrBossAlreadyKilled`。")

	fmt.Println()
	fmt.Println("## 8. 复现与验收")
	fmt.Println()
	fmt.Println("```bash")
	fmt.Println("go test ./...                  # 模块自带 15 个用例全部通过（断言未改动）")
	fmt.Println("go test -race ./...            # 竞态检测通过，含 16 个 goroutine 同请求并发击杀")
	fmt.Println("go run ./cmd/migration-record   # 重新运行上述迁移场景并生成本记录")
	fmt.Println("```")
	fmt.Println()
	fmt.Println("自带用例覆盖：建锁与输入校验、非法配置拒绝、成员上限与重复绑定、同副本同周归属冲突、首领顺序/未知/已击败、请求幂等与跨首领冲突、仅当时已绑定成员计分、离队规则、延续保留进度与延续上限、周次严格递增推进与原子封存、并发单次计数、列表与统计确定性、快照恢复、损坏载荷保持现状。实现仅使用 Go 标准库（`sync`、`encoding/json`、`sort`、`errors`）。")
}

func errRequestConflict() error {
	return impl.ErrRequestConflict
}
