package main

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	guard "gsb/batch59-go-safety-net-08"
)

func mustGuard(cfg guard.ResetStormConfig) *guard.ResetStormGuard {
	g, err := guard.NewResetStormGuard(cfg)
	if err != nil {
		panic(err)
	}
	return g
}

func mustOpen(g *guard.ResetStormGuard, connID, peerID string, streamID uint32) {
	if err := g.OpenStream(connID, peerID, streamID); err != nil {
		panic(fmt.Sprintf("open %s/%d: %v", connID, streamID, err))
	}
}

func errName(err error) string {
	switch {
	case err == nil:
		return "nil (接受)"
	case errors.Is(err, guard.ErrConnBudget):
		return "ErrConnBudget"
	case errors.Is(err, guard.ErrPeerBudget):
		return "ErrPeerBudget"
	case errors.Is(err, guard.ErrConnQuarantined):
		return "ErrConnQuarantined"
	case errors.Is(err, guard.ErrPeerBlocked):
		return "ErrPeerBlocked"
	case errors.Is(err, guard.ErrStreamBudget):
		return "ErrStreamBudget"
	case errors.Is(err, guard.ErrStreamExists):
		return "ErrStreamExists"
	case errors.Is(err, guard.ErrUnknownStream):
		return "ErrUnknownStream"
	case errors.Is(err, guard.ErrInvalidRequest):
		return "ErrInvalidRequest"
	case errors.Is(err, guard.ErrBadSnapshot):
		return "ErrBadSnapshot"
	default:
		return err.Error()
	}
}

func printStats(g *guard.ResetStormGuard) {
	s := g.Stats()
	fmt.Printf("    Stats{连接数=%d 对端数=%d 活动流=%d 累计重置=%d 被拒重置=%d 隔离连接=%d}\n",
		s.Connections, s.Peers, s.ActiveStreams, s.TotalResets, s.RejectedResets, s.Quarantined)
}

func printConn(g *guard.ResetStormGuard, connID string) {
	s, ok := g.ConnectionState(connID)
	if !ok {
		fmt.Printf("    连接 %-16s 记录不存在\n", connID)
		return
	}
	fmt.Printf("    连接 %-16s 对端=%-18s 活动流=%d 本窗口重置=%d 累计重置=%d 隔离截止帧=%d\n",
		s.ConnID, s.PeerID, s.ActiveStreams, s.WindowResets, s.TotalResets, s.QuarantinedUntil)
}

func printPeer(g *guard.ResetStormGuard, peerID string) {
	p, ok := g.PeerState(peerID)
	if !ok {
		fmt.Printf("    对端 %-18s 记录不存在\n", peerID)
		return
	}
	fmt.Printf("    对端 %-18s 涉及连接=%d 本窗口重置=%d 累计重置=%d 封禁截止帧=%d\n",
		p.PeerID, p.Connections, p.WindowResets, p.TotalResets, p.BlockedUntil)
}

func main() {
	reportConnBudget()
	reportPeerBan()
	reportWindowRollover()
	reportSnapshotAndConcurrency()
}

// 场景一：连接预算超限前后的活动流与重置计数。
func reportConnBudget() {
	fmt.Println("==============================================================")
	fmt.Println("报告一：单连接预算超限前后（短时间内连续开流并重置的连接）")
	fmt.Println("==============================================================")
	cfg := guard.ResetStormConfig{
		WindowTicks:          10,
		MaxResetsPerConn:     3,
		MaxResetsPerPeer:     20,
		MaxConcurrentStreams: 8,
		QuarantineTicks:      5,
	}
	g := mustGuard(cfg)
	connID, peerID := "conn-prefix-7f3a-01", "peer-prefix-7f3a"
	fmt.Printf("配置: 窗口=%d帧 单连接重置上限=%d 单对端重置上限=%d 并发流上限=%d 隔离时长=%d帧 起始帧=%d\n\n",
		cfg.WindowTicks, cfg.MaxResetsPerConn, cfg.MaxResetsPerPeer,
		cfg.MaxConcurrentStreams, cfg.QuarantineTicks, g.CurrentTick())

	for _, streamID := range []uint32{1, 2, 3, 4} {
		mustOpen(g, connID, peerID, streamID)
	}
	fmt.Println("连续打开 4 条流后：")
	printConn(g, connID)
	printStats(g)

	for _, streamID := range []uint32{1, 2, 3} {
		fmt.Printf("  RecordReset(%s, stream=%d) -> %s\n", connID, streamID, errName(g.RecordReset(connID, streamID)))
	}
	fmt.Println("\n[超限前对照] 第 3 次重置已入账：本窗口=3（等于上限，尚未“超过”），stream-4 仍活动：")
	printConn(g, connID)
	printPeer(g, peerID)

	fmt.Printf("\n  RecordReset(%s, stream=4) -> %s\n", connID, errName(g.RecordReset(connID, 4)))
	fmt.Println("[超限后对照] 第 4 次重置仍计数并关闭 stream-4，连接在同一步进入隔离：")
	printConn(g, connID)
	printPeer(g, peerID)
	printStats(g)

	fmt.Printf("\n  隔离期尝试 OpenStream(%s, stream=5) -> %s\n", connID,
		errName(g.OpenStream(connID, peerID, 5)))
	fmt.Println()
}

// 场景二：同一来源前缀的多条连接触发对端封禁，打印涉及连接清单。
func reportPeerBan() {
	fmt.Println("==============================================================")
	fmt.Println("报告二：同一来源前缀开第二条连接继续重置 -> 对端封禁及连接清单")
	fmt.Println("==============================================================")
	cfg := guard.ResetStormConfig{
		WindowTicks:          10,
		MaxResetsPerConn:     10,
		MaxResetsPerPeer:     5,
		MaxConcurrentStreams: 8,
		QuarantineTicks:      5,
	}
	g := mustGuard(cfg)
	peerID := "peer-prefix-203.0.113.0/24"
	connFirst := "conn-prefix-7f3a-01"
	connSecond := "conn-prefix-7f3a-02"

	fmt.Printf("配置: 单连接上限=%d（两条连接各自都未触连接预算） 单对端上限=%d 隔离/封禁时长=%d帧\n\n",
		cfg.MaxResetsPerConn, cfg.MaxResetsPerPeer, cfg.QuarantineTicks)

	for _, streamID := range []uint32{1, 2, 3} {
		mustOpen(g, connFirst, peerID, streamID)
		if err := g.RecordReset(connFirst, streamID); err != nil {
			panic(err)
		}
	}
	fmt.Printf("第一条连接 %s 完成 3 次重置（对端本窗口=3）\n", connFirst)

	for _, streamID := range []uint32{1, 2, 3} {
		mustOpen(g, connSecond, peerID, streamID)
		fmt.Printf("第二条连接 %s RecordReset(stream=%d) -> %s\n",
			connSecond, streamID, errName(g.RecordReset(connSecond, streamID)))
	}

	fmt.Println("\n[对端封禁] 第 6 次跨连接重置使对端本窗口计数 6 > 5：对端封禁，其下全部连接同一步隔离")
	printPeer(g, peerID)
	fmt.Println("涉及连接清单（按连接标识）：")
	for _, connID := range []string{connFirst, connSecond} {
		printConn(g, connID)
	}
	printStats(g)

	connThird := "conn-prefix-7f3a-03"
	fmt.Printf("\n  同前缀新连接 %s OpenStream(stream=1) -> %s（不建立记录）\n",
		connThird, errName(g.OpenStream(connThird, peerID, 1)))
	if state, ok := g.ConnectionState(connThird); ok {
		fmt.Printf("    意外：%s 仍有记录 %+v\n", connThird, state)
	} else {
		fmt.Printf("    ConnectionState(%s) = (零值, false)，失败关闭且未污染连接表\n", connThird)
	}
	fmt.Println()
}

// 场景三：窗口滚动后计数清零，但隔离仍生效；到期后截止时刻归零。
func reportWindowRollover() {
	fmt.Println("==============================================================")
	fmt.Println("报告三：窗口滚动 -> 计数清零 vs 隔离/封禁截止时刻保持")
	fmt.Println("==============================================================")
	cfg := guard.ResetStormConfig{
		WindowTicks:          10,
		MaxResetsPerConn:     2,
		MaxResetsPerPeer:     20,
		MaxConcurrentStreams: 8,
		QuarantineTicks:      30,
	}
	g := mustGuard(cfg)
	connID, peerID := "conn-roll-1", "peer-roll"
	fmt.Printf("配置: 窗口=%d帧 单连接上限=%d 隔离时长=%d帧（隔离长于窗口，便于对照）\n\n",
		cfg.WindowTicks, cfg.MaxResetsPerConn, cfg.QuarantineTicks)

	for _, streamID := range []uint32{1, 2, 3} {
		mustOpen(g, connID, peerID, streamID)
	}
	fmt.Printf("  reset stream=1 -> %s\n", errName(g.RecordReset(connID, 1)))
	fmt.Printf("  reset stream=2 -> %s（本窗口=2，等于上限）\n", errName(g.RecordReset(connID, 2)))
	fmt.Printf("  reset stream=3 -> %s（本窗口=3 > 2，隔离截止=0+30=30）\n", errName(g.RecordReset(connID, 3)))

	fmt.Println("\n[滚动前] 当前帧 =", g.CurrentTick())
	printConn(g, connID)
	printPeer(g, peerID)
	fmt.Printf("  隔离期 OpenStream(stream=4) -> %s\n", errName(g.OpenStream(connID, peerID, 4)))

	expiredAtBoundary := g.AdvanceTick(cfg.WindowTicks)
	fmt.Printf("\n  AdvanceTick(%d) 推进到帧 %d，本次到期隔离数 = %d（截止帧 30 未到）\n",
		cfg.WindowTicks, g.CurrentTick(), expiredAtBoundary)
	fmt.Println("[滚动后对照] 跨窗口边界，本窗口计数已清零，隔离截止时刻仍为 30：")
	printConn(g, connID)
	printPeer(g, peerID)
	fmt.Printf("  滚动后 OpenStream(stream=5) -> %s（隔离仍然生效，没有被窗口滚动提前解除）\n",
		errName(g.OpenStream(connID, peerID, 5)))

	g.AdvanceTick(19)
	fmt.Printf("\n  再 AdvanceTick(19) -> 当前帧 %d（距截止帧 30 还差 1 帧）\n", g.CurrentTick())
	fmt.Printf("  OpenStream(stream=6) -> %s\n", errName(g.OpenStream(connID, peerID, 6)))
	expiredAtDeadline := g.AdvanceTick(1)
	fmt.Printf("  再 AdvanceTick(1) -> 当前帧 %d，本次到期隔离数 = %d\n", g.CurrentTick(), expiredAtDeadline)
	if state, ok := g.ConnectionState(connID); ok {
		fmt.Printf("  到期后 ConnectionState: QuarantinedUntil=%d（已归零） ActiveStreams=%d\n",
			state.QuarantinedUntil, state.ActiveStreams)
	}
	fmt.Printf("  到期后 OpenStream(stream=6) -> %s（连接恢复接流，不存在“到期仍显示封禁”）\n",
		errName(g.OpenStream(connID, peerID, 6)))
	fmt.Println()
}

// 附加自检：快照/恢复不重置帧、不提前解除隔离，损坏载荷不改状态；
// 同一活动流的并发重置只有一个成功。
func reportSnapshotAndConcurrency() {
	fmt.Println("==============================================================")
	fmt.Println("附加自检：快照/恢复 与 并发重置原子性")
	fmt.Println("==============================================================")
	cfg := guard.ResetStormConfig{
		WindowTicks:          10,
		MaxResetsPerConn:     1,
		MaxResetsPerPeer:     10,
		MaxConcurrentStreams: 4,
		QuarantineTicks:      7,
	}
	g := mustGuard(cfg)
	mustOpen(g, "conn-snap", "peer-snap", 1)
	mustOpen(g, "conn-snap", "peer-snap", 2)
	if err := g.RecordReset("conn-snap", 1); err != nil {
		panic(err)
	}
	if err := g.RecordReset("conn-snap", 2); !errors.Is(err, guard.ErrConnBudget) {
		panic(fmt.Sprintf("want ErrConnBudget, got %v", err))
	}
	g.AdvanceTick(3)
	data, err := g.Snapshot()
	if err != nil {
		panic(err)
	}
	restored := mustGuard(cfg)
	if err := restored.Restore(data); err != nil {
		panic(err)
	}
	state, ok := restored.ConnectionState("conn-snap")
	fmt.Printf("  恢复后: ok=%v 当前帧=%d(期望3) 隔离截止=%d(期望7，保持) 本窗口=%d 累计=%d\n",
		ok, restored.CurrentTick(), state.QuarantinedUntil, state.WindowResets, state.TotalResets)
	fmt.Printf("  恢复后隔离未被提前解除，OpenStream -> %s\n",
		errName(restored.OpenStream("conn-snap", "peer-snap", 9)))

	truncated := append([]byte(nil), data[:len(data)/2]...)
	fmt.Printf("  Restore(截断快照) -> %s\n", errName(restored.Restore(truncated)))
	fmt.Printf("  Restore(垃圾载荷) -> %s\n", errName(restored.Restore([]byte("not-a-snapshot"))))
	afterBad, _ := restored.ConnectionState("conn-snap")
	fmt.Printf("  两次损坏恢复后现有状态不变: 当前帧=%d 隔离截止=%d 本窗口=%d\n",
		restored.CurrentTick(), afterBad.QuarantinedUntil, afterBad.WindowResets)

	cg := mustGuard(guard.ResetStormConfig{
		WindowTicks:          10,
		MaxResetsPerConn:     1000,
		MaxResetsPerPeer:     1000,
		MaxConcurrentStreams: 16,
		QuarantineTicks:      5,
	})
	mustOpen(cg, "conn-conc", "peer-conc", 1)
	const goroutines = 32
	var wg sync.WaitGroup
	var successes int64
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := cg.RecordReset("conn-conc", 1); err == nil {
				atomic.AddInt64(&successes, 1)
			}
		}()
	}
	wg.Wait()
	fmt.Printf("  %d 个并发重置同一活动流: 成功=%d(期望1)，其余返回 ErrUnknownStream 并计入被拒重置\n",
		goroutines, atomic.LoadInt64(&successes))
	printStats(cg)
	fmt.Println()
}
