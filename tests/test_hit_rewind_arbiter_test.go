package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-dev-08"
)

func newArbiter(t *testing.T, cfg impl.RewindConfig) *impl.HitRewindArbiter {
	t.Helper()
	a, err := impl.NewHitRewindArbiter(cfg)
	if err != nil {
		t.Fatalf("NewHitRewindArbiter: %v", err)
	}
	return a
}

func baseRewindConfig() impl.RewindConfig {
	return impl.RewindConfig{
		MaxRewindTicks:  2,
		HistoryTicks:    5,
		MaxTargets:      3,
		MaxShotsPerTick: 2,
	}
}

func mustRegisterTarget(t *testing.T, a *impl.HitRewindArbiter, id string, radius float64) {
	t.Helper()
	if err := a.RegisterTarget(impl.TargetSpec{TargetID: id, Radius: radius}); err != nil {
		t.Fatalf("RegisterTarget(%s): %v", id, err)
	}
}

func mustPose(t *testing.T, a *impl.HitRewindArbiter, pose impl.Pose) {
	t.Helper()
	if err := a.RecordPose(pose); err != nil {
		t.Fatalf("RecordPose(%s@%d): %v", pose.TargetID, pose.Tick, err)
	}
}

func TestRewindConfigRejectsShortHistory(t *testing.T) {
	cfg := baseRewindConfig()
	cfg.HistoryTicks = cfg.MaxRewindTicks
	_, err := impl.NewHitRewindArbiter(cfg)
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("want ErrBadConfig, got %v", err)
	}
}

func TestRewindRegisterTargetDuplicate(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if err := a.RegisterTarget(impl.TargetSpec{TargetID: "t1", Radius: 1.0}); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("want ErrTargetExists, got %v", err)
	}
}

func TestRewindTargetBudget(t *testing.T) {
	cfg := baseRewindConfig()
	cfg.MaxTargets = 1
	a := newArbiter(t, cfg)
	mustRegisterTarget(t, a, "t1", 1.0)
	if err := a.RegisterTarget(impl.TargetSpec{TargetID: "t2", Radius: 1.0}); !errors.Is(err, impl.ErrTargetBudget) {
		t.Fatalf("want ErrTargetBudget, got %v", err)
	}
}

func TestRewindPoseUnknownTarget(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	err := a.RecordPose(impl.Pose{TargetID: "ghost", Tick: 1, X: 0, Y: 0, Z: 0, Visible: true})
	if !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("want ErrUnknownTarget, got %v", err)
	}
}

func TestRewindPoseDuplicate(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 1, X: 0, Y: 0, Z: 0, Visible: true})
	if err := a.RecordPose(impl.Pose{TargetID: "t1", Tick: 1, X: 1, Y: 0, Z: 0, Visible: true}); !errors.Is(err, impl.ErrPoseExists) {
		t.Fatalf("want ErrPoseExists, got %v", err)
	}
}

func TestRewindPoseExpired(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	err := a.RecordPose(impl.Pose{TargetID: "t1", Tick: 4, X: 0, Y: 0, Z: 0, Visible: true})
	if !errors.Is(err, impl.ErrPoseExpired) {
		t.Fatalf("want ErrPoseExpired, got %v", err)
	}
}

func TestRewindAdvanceEvictsOldPoses(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 1, X: 0, Y: 0, Z: 0, Visible: true})
	evicted, err := a.AdvanceTick(7)
	if err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	if evicted != 1 {
		t.Fatalf("evicted = %d, want 1", evicted)
	}
	if depth := a.HistoryDepth("t1"); depth != 0 {
		t.Fatalf("history depth = %d", depth)
	}
}

func TestRewindResolveHit(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 9, X: 0, Y: 0, Z: 0, Visible: true})

	result, err := a.ResolveShot(impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 9, ServerTick: 10, X: 0.5, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("ResolveShot: %v", err)
	}
	if result.Outcome != "hit" || result.Distance != 0.5 {
		t.Fatalf("result = %+v", result)
	}
}

func TestRewindResolveDistanceMiss(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 9, X: 0, Y: 0, Z: 0, Visible: true})

	result, err := a.ResolveShot(impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 9, ServerTick: 10, X: 2, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("ResolveShot: %v", err)
	}
	if result.Outcome != "miss" || result.Reason != "distance" {
		t.Fatalf("result = %+v", result)
	}
}

func TestRewindResolveOccluded(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 9, X: 0, Y: 0, Z: 0, Visible: false})

	result, err := a.ResolveShot(impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 9, ServerTick: 10, X: 0, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("ResolveShot: %v", err)
	}
	if result.Outcome != "miss" || result.Reason != "occluded" {
		t.Fatalf("result = %+v", result)
	}
}

func TestRewindDuplicateShotIdempotent(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 9, X: 0, Y: 0, Z: 0, Visible: true})
	shot := impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 9, ServerTick: 10, X: 0, Y: 0, Z: 0}

	first, err := a.ResolveShot(shot)
	if err != nil {
		t.Fatalf("first shot: %v", err)
	}
	second, err := a.ResolveShot(shot)
	if err != nil {
		t.Fatalf("second shot: %v", err)
	}
	if second.Outcome != first.Outcome || second.Distance != first.Distance {
		t.Fatalf("results differ: %+v %+v", first, second)
	}
	if stats := a.Stats(); stats.Shots != 1 || stats.Hits != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestRewindShotConflict(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 9, X: 0, Y: 0, Z: 0, Visible: true})
	shot := impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 9, ServerTick: 10, X: 0, Y: 0, Z: 0}
	if _, err := a.ResolveShot(shot); err != nil {
		t.Fatalf("first shot: %v", err)
	}
	changed := shot
	changed.X = 2
	if _, err := a.ResolveShot(changed); !errors.Is(err, impl.ErrShotConflict) {
		t.Fatalf("want ErrShotConflict, got %v", err)
	}
}

func TestRewindShotBudget(t *testing.T) {
	cfg := baseRewindConfig()
	cfg.MaxShotsPerTick = 1
	a := newArbiter(t, cfg)
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 9, X: 0, Y: 0, Z: 0, Visible: true})
	first := impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 9, ServerTick: 10, X: 0, Y: 0, Z: 0}
	if _, err := a.ResolveShot(first); err != nil {
		t.Fatalf("first shot: %v", err)
	}
	second := first
	second.ShotID = "s2"
	if _, err := a.ResolveShot(second); !errors.Is(err, impl.ErrShotBudget) {
		t.Fatalf("want ErrShotBudget, got %v", err)
	}
}

func TestRewindRemoveTarget(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if err := a.RemoveTarget("t1"); err != nil {
		t.Fatalf("RemoveTarget: %v", err)
	}
	if _, ok := a.TargetInfo("t1"); ok {
		t.Fatal("removed target still visible")
	}
	_, err := a.ResolveShot(impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 1, ServerTick: 1, X: 0, Y: 0, Z: 0})
	if !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("want ErrUnknownTarget, got %v", err)
	}
}

func TestRewindSnapshotRestore(t *testing.T) {
	a := newArbiter(t, baseRewindConfig())
	mustRegisterTarget(t, a, "t1", 1.0)
	if _, err := a.AdvanceTick(10); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	mustPose(t, a, impl.Pose{TargetID: "t1", Tick: 9, X: 0, Y: 0, Z: 0, Visible: true})
	result, err := a.ResolveShot(impl.Shot{ShotID: "s1", ShooterID: "p1", TargetID: "t1", ClientTick: 9, ServerTick: 10, X: 0, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("ResolveShot: %v", err)
	}

	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := newArbiter(t, baseRewindConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, ok := restored.ShotInfo("s1")
	if !ok || got.Outcome != result.Outcome {
		t.Fatalf("restored shot = %+v, %v", got, ok)
	}
	if _, ok := restored.TargetInfo("t1"); !ok {
		t.Fatal("restored target missing")
	}
}
