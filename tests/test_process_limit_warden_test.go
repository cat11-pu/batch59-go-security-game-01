package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-safety-sys-12"
)

func limitMap(cpuSoft, cpuHard, memSoft, memHard, fileSoft, fileHard int64) map[impl.LimitKind]impl.LimitPair {
	return map[impl.LimitKind]impl.LimitPair{
		impl.LimitCPU:    {Soft: cpuSoft, Hard: cpuHard},
		impl.LimitMemory: {Soft: memSoft, Hard: memHard},
		impl.LimitFiles:  {Soft: fileSoft, Hard: fileHard},
	}
}

func mustCreateProcess(t *testing.T, w *impl.ProcessLimitWarden, pid int, limits map[impl.LimitKind]impl.LimitPair) {
	t.Helper()
	if err := w.Create(pid, limits); err != nil {
		t.Fatalf("Create(%d) failed: %v", pid, err)
	}
}

func TestCreateValidatesLimitsAndDuplicates(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	if err := w.Create(0, limitMap(0, 10, 0, 10, 0, 10)); !errors.Is(err, impl.ErrInvalidPID) {
		t.Fatalf("Create(0) error = %v, want ErrInvalidPID", err)
	}
	partial := map[impl.LimitKind]impl.LimitPair{impl.LimitCPU: {Soft: 0, Hard: 10}}
	if err := w.Create(10, partial); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("partial limits error = %v, want ErrInvalidLimits", err)
	}
	if err := w.Create(10, limitMap(20, 10, 0, 10, 0, 10)); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("soft above hard error = %v, want ErrInvalidLimits", err)
	}
	if err := w.Create(10, limitMap(0, 300, 0, 10, 0, 10)); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("above ceiling error = %v, want ErrInvalidLimits", err)
	}
	mustCreateProcess(t, w, 10, limitMap(0, 100, 0, 100, 0, 10))
	if err := w.Create(10, limitMap(0, 100, 0, 100, 0, 10)); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate Create error = %v, want ErrProcessExists", err)
	}
}

func TestForkInheritsLimitsAndStartsZeroUsage(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 1, limitMap(10, 100, 100, 200, 1, 2))
	if _, err := w.ChargeCPU(1, 5); err != nil {
		t.Fatalf("ChargeCPU failed: %v", err)
	}
	if _, err := w.AllocateMemory(1, 40); err != nil {
		t.Fatalf("AllocateMemory failed: %v", err)
	}
	if _, err := w.OpenFile(1); err != nil {
		t.Fatalf("OpenFile failed: %v", err)
	}
	if err := w.Fork(1, 2); err != nil {
		t.Fatalf("Fork failed: %v", err)
	}
	child, err := w.LimitsOf(2)
	if err != nil {
		t.Fatalf("LimitsOf(2) failed: %v", err)
	}
	if child.Parent != 1 || child.CPUUsed != 0 || child.MemoryUsed != 0 || child.FilesOpen != 0 {
		t.Fatalf("child = %+v, want parent 1 and zero usage", child)
	}
	if child.Limits[impl.LimitCPU] != (impl.LimitPair{Soft: 10, Hard: 100}) {
		t.Fatalf("child CPU limits = %+v, want inherited 10/100", child.Limits[impl.LimitCPU])
	}
}

func TestForkRejectsUnknownKilledParentAndDuplicateChild(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 1, limitMap(1, 1, 0, 10, 0, 10))
	mustCreateProcess(t, w, 2, limitMap(0, 10, 0, 10, 0, 10))
	if err := w.Fork(99, 3); !errors.Is(err, impl.ErrNoSuchProcess) {
		t.Fatalf("unknown parent error = %v, want ErrNoSuchProcess", err)
	}
	if err := w.Fork(1, 2); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate child error = %v, want ErrProcessExists", err)
	}
	if _, err := w.ChargeCPU(1, 2); err != nil {
		t.Fatalf("ChargeCPU failed: %v", err)
	}
	if err := w.Fork(1, 3); !errors.Is(err, impl.ErrProcessKilled) {
		t.Fatalf("killed parent error = %v, want ErrProcessKilled", err)
	}
}

func TestSetSoftBoundsAndInvalidKind(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(50, 100, 100, 200, 1, 2))
	if err := w.SetSoft(10, impl.LimitCPU, 120); !errors.Is(err, impl.ErrSoftAboveHard) {
		t.Fatalf("SetSoft above hard error = %v, want ErrSoftAboveHard", err)
	}
	if err := w.SetSoft(10, impl.LimitCPU, -1); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative SetSoft error = %v, want ErrInvalidAmount", err)
	}
	if err := w.SetSoft(10, impl.LimitKind("bogus"), 1); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidKind", err)
	}
	if err := w.SetSoft(99, impl.LimitCPU, 10); !errors.Is(err, impl.ErrNoSuchProcess) {
		t.Fatalf("unknown process error = %v, want ErrNoSuchProcess", err)
	}
	if err := w.SetSoft(10, impl.LimitCPU, 80); err != nil {
		t.Fatalf("SetSoft valid failed: %v", err)
	}
	proc, err := w.LimitsOf(10)
	if err != nil || proc.Limits[impl.LimitCPU].Soft != 80 {
		t.Fatalf("LimitsOf = %+v, %v; want CPU soft 80", proc, err)
	}
}

func TestSetHardLoweringClampsSoftAndPins(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(50, 100, 100, 200, 1, 2))
	if err := w.SetHard(10, impl.LimitCPU, 60, false); err != nil {
		t.Fatalf("SetHard(60) failed: %v", err)
	}
	proc, err := w.LimitsOf(10)
	if err != nil || proc.Limits[impl.LimitCPU] != (impl.LimitPair{Soft: 50, Hard: 60}) {
		t.Fatalf("after SetHard(60) = %+v, %v; want 50/60", proc, err)
	}
	if err := w.SetHard(10, impl.LimitCPU, 20, false); err != nil {
		t.Fatalf("SetHard(20) failed: %v", err)
	}
	proc, err = w.LimitsOf(10)
	if err != nil || proc.Limits[impl.LimitCPU] != (impl.LimitPair{Soft: 20, Hard: 20}) {
		t.Fatalf("after SetHard(20) = %+v, %v; want 20/20", proc, err)
	}
	if err := w.SetHard(10, impl.LimitCPU, 30, true); !errors.Is(err, impl.ErrHardPinned) {
		t.Fatalf("privileged raise above floor error = %v, want ErrHardPinned", err)
	}
	if err := w.SetHard(10, impl.LimitCPU, 30, false); !errors.Is(err, impl.ErrHardPinned) {
		t.Fatalf("unprivileged raise error = %v, want ErrHardPinned", err)
	}
}

func TestPrivilegedHardRaiseRespectsCeilingAndFloor(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(50, 100, 100, 200, 1, 2))
	if err := w.SetHard(10, impl.LimitCPU, 200, true); err != nil {
		t.Fatalf("privileged SetHard(200) failed: %v", err)
	}
	if err := w.SetSoft(10, impl.LimitCPU, 180); err != nil {
		t.Fatalf("SetSoft(180) failed: %v", err)
	}
	if err := w.SetHard(10, impl.LimitCPU, 300, true); !errors.Is(err, impl.ErrHardCeiling) {
		t.Fatalf("above ceiling error = %v, want ErrHardCeiling", err)
	}
	if err := w.SetHard(10, impl.LimitCPU, 50, true); err != nil {
		t.Fatalf("SetHard(50) failed: %v", err)
	}
	proc, err := w.LimitsOf(10)
	if err != nil || proc.Limits[impl.LimitCPU] != (impl.LimitPair{Soft: 50, Hard: 50}) {
		t.Fatalf("after lowering = %+v, %v; want 50/50", proc, err)
	}
	if err := w.SetHard(10, impl.LimitCPU, 60, true); !errors.Is(err, impl.ErrHardPinned) {
		t.Fatalf("raise after floor error = %v, want ErrHardPinned", err)
	}
}

func TestCPUWarningOnceAndKillAtHard(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(50, 100, 0, 10, 0, 10))
	events, err := w.ChargeCPU(10, 40)
	if err != nil || len(events) != 0 {
		t.Fatalf("ChargeCPU(40) = %+v, %v; want none", events, err)
	}
	events, err = w.ChargeCPU(10, 20)
	if err != nil || len(events) != 1 || events[0].Kind != "cpu_warning" {
		t.Fatalf("ChargeCPU(20) = %+v, %v; want one cpu_warning", events, err)
	}
	events, err = w.ChargeCPU(10, 10)
	if err != nil || len(events) != 0 {
		t.Fatalf("ChargeCPU(10) after warning = %+v, %v; want none", events, err)
	}
	events, err = w.ChargeCPU(10, 30)
	if err != nil || len(events) != 0 {
		t.Fatalf("ChargeCPU(30) at hard = %+v, %v; want none", events, err)
	}
	events, err = w.ChargeCPU(10, 1)
	if err != nil || len(events) != 1 || events[0].Kind != "cpu_kill" {
		t.Fatalf("ChargeCPU(1) above hard = %+v, %v; want cpu_kill", events, err)
	}
	if _, err := w.ChargeCPU(10, 1); !errors.Is(err, impl.ErrProcessKilled) {
		t.Fatalf("ChargeCPU after kill error = %v, want ErrProcessKilled", err)
	}
	stats, err := w.Stats()
	if err != nil || stats.CPUWarnings != 1 || stats.Killed != 1 {
		t.Fatalf("Stats = %+v, %v; want one warning and one kill", stats, err)
	}
}

func TestAmountValidation(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(10, 100, 100, 200, 1, 2))
	if _, err := w.ChargeCPU(10, 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero CPU error = %v, want ErrInvalidAmount", err)
	}
	if _, err := w.ChargeCPU(10, -1); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative CPU error = %v, want ErrInvalidAmount", err)
	}
	if _, err := w.AllocateMemory(10, 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero memory error = %v, want ErrInvalidAmount", err)
	}
	if err := w.ReleaseMemory(10, 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero release error = %v, want ErrInvalidAmount", err)
	}
	if _, err := w.ChargeCPU(99, 1); !errors.Is(err, impl.ErrNoSuchProcess) {
		t.Fatalf("unknown process error = %v, want ErrNoSuchProcess", err)
	}
}

func TestMemorySoftHardAndReleaseBounds(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(0, 10, 100, 200, 0, 10))
	if _, err := w.AllocateMemory(10, 80); err != nil {
		t.Fatalf("AllocateMemory(80) failed: %v", err)
	}
	if _, err := w.AllocateMemory(10, 30); !errors.Is(err, impl.ErrSoftLimit) {
		t.Fatalf("soft memory error = %v, want ErrSoftLimit", err)
	}
	if err := w.ReleaseMemory(10, 50); err != nil {
		t.Fatalf("ReleaseMemory(50) failed: %v", err)
	}
	if _, err := w.AllocateMemory(10, 60); err != nil {
		t.Fatalf("AllocateMemory(60) failed: %v", err)
	}
	if _, err := w.AllocateMemory(10, 120); !errors.Is(err, impl.ErrHardLimit) {
		t.Fatalf("hard memory error = %v, want ErrHardLimit", err)
	}
	if err := w.ReleaseMemory(10, 100); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("over release error = %v, want ErrInvalidAmount", err)
	}
	proc, err := w.LimitsOf(10)
	if err != nil || proc.MemoryUsed != 90 {
		t.Fatalf("MemoryUsed = %d, %v; want 90", proc.MemoryUsed, err)
	}
}

func TestGlobalMemoryBudgetShared(t *testing.T) {
	w := impl.NewProcessLimitWarden(150, 250)
	mustCreateProcess(t, w, 1, limitMap(0, 10, 200, 200, 0, 10))
	mustCreateProcess(t, w, 2, limitMap(0, 10, 200, 200, 0, 10))
	if _, err := w.AllocateMemory(1, 100); err != nil {
		t.Fatalf("p1 AllocateMemory failed: %v", err)
	}
	if _, err := w.AllocateMemory(2, 60); !errors.Is(err, impl.ErrGlobalBudget) {
		t.Fatalf("p2 over budget error = %v, want ErrGlobalBudget", err)
	}
	if _, err := w.AllocateMemory(2, 50); err != nil {
		t.Fatalf("p2 AllocateMemory(50) failed: %v", err)
	}
	if err := w.ReleaseMemory(1, 100); err != nil {
		t.Fatalf("p1 ReleaseMemory failed: %v", err)
	}
	if _, err := w.AllocateMemory(2, 100); err != nil {
		t.Fatalf("p2 AllocateMemory(100) failed: %v", err)
	}
	if _, err := w.AllocateMemory(2, 1); !errors.Is(err, impl.ErrGlobalBudget) {
		t.Fatalf("p2 final over budget error = %v, want ErrGlobalBudget", err)
	}
}

func TestFileLimitAndClose(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(0, 10, 0, 10, 2, 3))
	if _, err := w.OpenFile(10); err != nil {
		t.Fatalf("first OpenFile failed: %v", err)
	}
	if _, err := w.OpenFile(10); err != nil {
		t.Fatalf("second OpenFile failed: %v", err)
	}
	if _, err := w.OpenFile(10); !errors.Is(err, impl.ErrSoftLimit) {
		t.Fatalf("third OpenFile error = %v, want ErrSoftLimit", err)
	}
	if err := w.CloseFile(10); err != nil {
		t.Fatalf("CloseFile failed: %v", err)
	}
	if _, err := w.OpenFile(10); err != nil {
		t.Fatalf("OpenFile after close failed: %v", err)
	}
	if err := w.CloseFile(10); err != nil {
		t.Fatalf("CloseFile failed: %v", err)
	}
	if err := w.CloseFile(10); err != nil {
		t.Fatalf("CloseFile failed: %v", err)
	}
	if err := w.CloseFile(10); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("extra CloseFile error = %v, want ErrInvalidAmount", err)
	}
}

func TestReapRequiresNoChildrenAndReleasesMemory(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 1, limitMap(0, 10, 100, 200, 0, 10))
	if err := w.Fork(1, 2); err != nil {
		t.Fatalf("Fork failed: %v", err)
	}
	if _, err := w.AllocateMemory(2, 40); err != nil {
		t.Fatalf("AllocateMemory failed: %v", err)
	}
	if err := w.Reap(1); !errors.Is(err, impl.ErrHasChildren) {
		t.Fatalf("Reap parent error = %v, want ErrHasChildren", err)
	}
	if err := w.Reap(2); err != nil {
		t.Fatalf("Reap child failed: %v", err)
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.GlobalUsed != 0 {
		t.Fatalf("GlobalUsed after reap = %d, want 0", snap.GlobalUsed)
	}
	if err := w.Reap(1); err != nil {
		t.Fatalf("Reap parent failed: %v", err)
	}
	stats, err := w.Stats()
	if err != nil || stats.Processes != 0 {
		t.Fatalf("Stats = %+v, %v; want no processes", stats, err)
	}
}

func TestSnapshotRestorePreservesUsageAndWarning(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(10, 100, 100, 200, 0, 10))
	if _, err := w.ChargeCPU(10, 20); err != nil {
		t.Fatalf("ChargeCPU failed: %v", err)
	}
	if _, err := w.AllocateMemory(10, 50); err != nil {
		t.Fatalf("AllocateMemory failed: %v", err)
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, err := w.AllocateMemory(10, 20); err != nil {
		t.Fatalf("AllocateMemory after snapshot failed: %v", err)
	}
	if _, err := w.ChargeCPU(10, 10); err != nil {
		t.Fatalf("ChargeCPU after snapshot failed: %v", err)
	}
	if err := w.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	proc, err := w.LimitsOf(10)
	if err != nil {
		t.Fatalf("LimitsOf failed: %v", err)
	}
	if proc.CPUUsed != 20 || proc.MemoryUsed != 50 || !proc.CPUWarned {
		t.Fatalf("restored process = %+v, want CPU 20 memory 50 and warning", proc)
	}
	events, err := w.ChargeCPU(10, 90)
	if err != nil || len(events) != 1 || events[0].Kind != "cpu_kill" {
		t.Fatalf("ChargeCPU to kill = %+v, %v; want cpu_kill", events, err)
	}
}

func TestRestorePreservesHardFloorAndKilledFlag(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 10, limitMap(0, 100, 0, 100, 0, 10))
	if err := w.SetHard(10, impl.LimitCPU, 60, false); err != nil {
		t.Fatalf("SetHard failed: %v", err)
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := w.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := w.SetHard(10, impl.LimitCPU, 70, true); !errors.Is(err, impl.ErrHardPinned) {
		t.Fatalf("raise after restore error = %v, want ErrHardPinned", err)
	}
	if _, err := w.ChargeCPU(10, 61); err != nil {
		t.Fatalf("ChargeCPU kill failed: %v", err)
	}
	killedSnap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after kill failed: %v", err)
	}
	if err := w.Restore(killedSnap); err != nil {
		t.Fatalf("Restore killed snapshot failed: %v", err)
	}
	if _, err := w.ChargeCPU(10, 1); !errors.Is(err, impl.ErrProcessKilled) {
		t.Fatalf("ChargeCPU after restore error = %v, want ErrProcessKilled", err)
	}
}

func TestStatsCountsDenialsAndKills(t *testing.T) {
	w := impl.NewProcessLimitWarden(1000, 250)
	mustCreateProcess(t, w, 1, limitMap(1, 100, 50, 100, 1, 2))
	mustCreateProcess(t, w, 2, limitMap(1, 100, 50, 100, 1, 2))
	if _, err := w.AllocateMemory(2, 60); !errors.Is(err, impl.ErrSoftLimit) {
		t.Fatalf("memory denial error = %v, want ErrSoftLimit", err)
	}
	if _, err := w.OpenFile(2); err != nil {
		t.Fatalf("OpenFile failed: %v", err)
	}
	if _, err := w.OpenFile(2); !errors.Is(err, impl.ErrSoftLimit) {
		t.Fatalf("file denial error = %v, want ErrSoftLimit", err)
	}
	if _, err := w.ChargeCPU(2, 2); err != nil {
		t.Fatalf("ChargeCPU warning failed: %v", err)
	}
	if _, err := w.ChargeCPU(1, 101); err != nil {
		t.Fatalf("ChargeCPU kill failed: %v", err)
	}
	stats, err := w.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Processes != 2 || stats.Killed != 1 || stats.CPUWarnings != 1 || stats.Denials != 2 {
		t.Fatalf("Stats = %+v, want processes 2 killed 1 warnings 1 denials 2", stats)
	}
}
