package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-14"
)

func newRaceWarden() *impl.RaceCheckpointWarden {
	return impl.NewRaceCheckpointWarden(impl.RaceConfig{
		MaxCheckpoints: 8,
		MaxTrackCount:  2,
		MinLapTicks:    100,
		MaxLapHistory:  2,
	})
}

func mustDefineTrack(t *testing.T, w *impl.RaceCheckpointWarden, track string, checkpoints int) {
	t.Helper()
	if err := w.DefineTrack(track, checkpoints); err != nil {
		t.Fatalf("DefineTrack(%q, %d) failed: %v", track, checkpoints, err)
	}
}

func mustStartLap(t *testing.T, w *impl.RaceCheckpointWarden, player, track string, tick int64) impl.LapState {
	t.Helper()
	state, err := w.StartLap(player, track, tick)
	if err != nil {
		t.Fatalf("StartLap(%q, %q, %d) failed: %v", player, track, tick, err)
	}
	return state
}

func mustCross(t *testing.T, w *impl.RaceCheckpointWarden, player string, checkpoint int, tick int64) impl.CrossResult {
	t.Helper()
	result, err := w.CrossCheckpoint(player, checkpoint, tick)
	if err != nil {
		t.Fatalf("CrossCheckpoint(%q, %d, %d) failed: %v", player, checkpoint, tick, err)
	}
	return result
}

func TestConfigAndTrackValidation(t *testing.T) {
	broken := impl.NewRaceCheckpointWarden(impl.RaceConfig{
		MaxCheckpoints: 1,
		MaxTrackCount:  1,
		MinLapTicks:    100,
		MaxLapHistory:  1,
	})
	if err := broken.DefineTrack("track", 2); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("broken config error = %v, want ErrInvalidConfig", err)
	}
	w := newRaceWarden()
	if err := w.DefineTrack("", 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank track error = %v, want ErrInvalidRequest", err)
	}
	if err := w.DefineTrack("track", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("one checkpoint error = %v, want ErrInvalidRequest", err)
	}
	if err := w.DefineTrack("track", 9); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over checkpoint cap error = %v, want ErrInvalidRequest", err)
	}
	mustDefineTrack(t, w, "track", 3)
	spec, ok := w.Track("track")
	if !ok || spec.Checkpoints != 3 {
		t.Fatalf("Track = %+v, %v; want 3 checkpoints", spec, ok)
	}
	if got := w.TrackCount(); got != 1 {
		t.Fatalf("TrackCount = %d, want 1", got)
	}
}

func TestDefineTrackDuplicateAndQuota(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "first", 2)
	if err := w.DefineTrack("first", 2); !errors.Is(err, impl.ErrTrackExists) {
		t.Fatalf("duplicate track error = %v, want ErrTrackExists", err)
	}
	mustDefineTrack(t, w, "second", 2)
	if err := w.DefineTrack("third", 2); !errors.Is(err, impl.ErrTrackQuota) {
		t.Fatalf("over track quota error = %v, want ErrTrackQuota", err)
	}
}

func TestStartLapValidationAndActive(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 3)
	if _, err := w.StartLap("player", "ghost", 0); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("unknown track error = %v, want ErrTrackNotFound", err)
	}
	if _, err := w.StartLap("", "track", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.StartLap("player", "track", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative tick error = %v, want ErrInvalidRequest", err)
	}
	state := mustStartLap(t, w, "player", "track", 10)
	if state.State != impl.LapRunning || state.NextCheckpoint != 1 || state.Checkpoints != 3 || state.StartTick != 10 {
		t.Fatalf("started lap = %+v, want running at checkpoint 1 from tick 10", state)
	}
	if _, err := w.StartLap("player", "track", 20); !errors.Is(err, impl.ErrLapActive) {
		t.Fatalf("second start error = %v, want ErrLapActive", err)
	}
}

func TestCrossCheckpointOutOfOrder(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 3)
	mustStartLap(t, w, "player", "track", 0)
	if _, err := w.CrossCheckpoint("player", 2, 10); !errors.Is(err, impl.ErrCheckpointOutOfOrder) {
		t.Fatalf("out of order crossing error = %v, want ErrCheckpointOutOfOrder", err)
	}
	state, ok := w.LapStatus("player")
	if !ok || state.State != impl.LapInvalid || state.InvalidReason != impl.ReasonOutOfOrder {
		t.Fatalf("status after out of order = %+v, %v; want invalid out-of-order", state, ok)
	}
	mustStartLap(t, w, "player", "track", 20)
}

func TestCrossTickRegression(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 3)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 10)
	if _, err := w.CrossCheckpoint("player", 2, 10); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("same tick crossing error = %v, want ErrTickRegression", err)
	}
	state, ok := w.LapStatus("player")
	if !ok || state.State != impl.LapInvalid || state.InvalidReason != impl.ReasonTickRegression {
		t.Fatalf("status after tick regression = %+v, %v; want invalid tick-regression", state, ok)
	}
}

func TestCrossAllCheckpoints(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 3)
	mustStartLap(t, w, "player", "track", 0)
	for i, tick := range []int64{10, 20, 30} {
		result := mustCross(t, w, "player", i+1, tick)
		if result.Checkpoint != i+1 || result.Crossed != i+1 || result.NextCheckpoint != i+2 {
			t.Fatalf("cross %d result = %+v", i+1, result)
		}
	}
	state, ok := w.LapStatus("player")
	if !ok || state.State != impl.LapRunning || state.NextCheckpoint != 4 || state.LastTick != 30 {
		t.Fatalf("status after all crossings = %+v, %v; want awaiting finish", state, ok)
	}
}

func TestFinishIncomplete(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 3)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 20)
	if _, err := w.FinishLap("player", 200); !errors.Is(err, impl.ErrLapIncomplete) {
		t.Fatalf("incomplete finish error = %v, want ErrLapIncomplete", err)
	}
	state, ok := w.LapStatus("player")
	if !ok || state.State != impl.LapInvalid || state.InvalidReason != impl.ReasonIncomplete {
		t.Fatalf("status after incomplete finish = %+v, %v", state, ok)
	}
	if _, ok := w.BestLap("player", "track"); ok {
		t.Fatal("BestLap found after incomplete lap")
	}
}

func TestFinishTooShort(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 3)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 20)
	mustCross(t, w, "player", 2, 40)
	mustCross(t, w, "player", 3, 60)
	if _, err := w.FinishLap("player", 90); !errors.Is(err, impl.ErrLapTooShort) {
		t.Fatalf("short finish error = %v, want ErrLapTooShort", err)
	}
	if _, ok := w.BestLap("player", "track"); ok {
		t.Fatal("BestLap found after too-short lap")
	}
}

func TestFinishValidAndBest(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 2)
	runLap := func(start int64, finish int64) impl.LapResult {
		mustStartLap(t, w, "player", "track", start)
		mustCross(t, w, "player", 1, start+40)
		mustCross(t, w, "player", 2, start+80)
		result, err := w.FinishLap("player", finish)
		if err != nil {
			t.Fatalf("FinishLap(%d) failed: %v", finish, err)
		}
		return result
	}
	first := runLap(0, 150)
	if first.State != impl.LapCompleted || first.DurationTicks != 150 || !first.Best {
		t.Fatalf("first lap result = %+v, want completed 150 best", first)
	}
	slower := runLap(1000, 1500)
	if slower.State != impl.LapCompleted || slower.DurationTicks != 500 || slower.Best {
		t.Fatalf("slower lap result = %+v, want completed 500 not best", slower)
	}
	faster := runLap(2000, 2130)
	if faster.DurationTicks != 130 || !faster.Best {
		t.Fatalf("faster lap result = %+v, want 130 best", faster)
	}
	best, ok := w.BestLap("player", "track")
	if !ok || best.DurationTicks != 130 || best.FinishTick != 2130 {
		t.Fatalf("BestLap = %+v, %v; want 130 at tick 2130", best, ok)
	}
}

func TestFinishEqualDurationKeepsEarlier(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 2)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 50)
	mustCross(t, w, "player", 2, 100)
	first, err := w.FinishLap("player", 200)
	if err != nil || !first.Best {
		t.Fatalf("first finish = %+v, %v; want best", first, err)
	}
	mustStartLap(t, w, "player", "track", 1000)
	mustCross(t, w, "player", 1, 1150)
	mustCross(t, w, "player", 2, 1175)
	second, err := w.FinishLap("player", 1200)
	if err != nil {
		t.Fatalf("second finish failed: %v", err)
	}
	if second.DurationTicks != 200 || second.Best {
		t.Fatalf("second finish = %+v, want duration 200 not best", second)
	}
	best, _ := w.BestLap("player", "track")
	if best.FinishTick != 200 {
		t.Fatalf("best finish tick = %d, want earlier 200", best.FinishTick)
	}
}

func TestAbandonLap(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 3)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 20)
	state, err := w.AbandonLap("player")
	if err != nil {
		t.Fatalf("AbandonLap failed: %v", err)
	}
	if state.State != impl.LapInvalid || state.InvalidReason != impl.ReasonAbandoned {
		t.Fatalf("abandoned state = %+v, want invalid abandoned", state)
	}
	if _, ok := w.BestLap("player", "track"); ok {
		t.Fatal("BestLap found after abandon")
	}
	if _, err := w.AbandonLap("player"); !errors.Is(err, impl.ErrNoLap) {
		t.Fatalf("second AbandonLap error = %v, want ErrNoLap", err)
	}
}

func TestLeaderboardOrdering(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 2)
	run := func(player string, start, finish int64) {
		mustStartLap(t, w, player, "track", start)
		mustCross(t, w, player, 1, start+40)
		mustCross(t, w, player, 2, start+80)
		if _, err := w.FinishLap(player, finish); err != nil {
			t.Fatalf("FinishLap(%q) failed: %v", player, err)
		}
	}
	run("alpha", 0, 150)
	run("bravo", 1000, 1120)
	run("charlie", 1200, 1320)
	board := w.Leaderboard("track")
	if len(board) != 3 {
		t.Fatalf("Leaderboard length = %d, want 3", len(board))
	}
	want := []string{"bravo", "charlie", "alpha"}
	for i, player := range want {
		if board[i].PlayerID != player {
			t.Fatalf("leaderboard[%d] = %q, want %q", i, board[i].PlayerID, player)
		}
	}
	if board[1].DurationTicks != board[0].DurationTicks || board[1].FinishTick <= board[0].FinishTick {
		t.Fatalf("tie ordering = %+v, want earlier finish first", board[:2])
	}
}

func TestConcurrentFinishSingleWinner(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 2)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 40)
	mustCross(t, w, "player", 2, 80)
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.FinishLap("player", 200)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	noLap := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrNoLap):
			noLap++
		default:
			t.Fatalf("concurrent finish error = %v, want nil or ErrNoLap", err)
		}
	}
	if success != 1 || noLap != workers-1 {
		t.Fatalf("concurrent finishes = %d success / %d no-lap, want 1 / %d", success, noLap, workers-1)
	}
}

func TestSnapshotRestoreBestLaps(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 2)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 40)
	mustCross(t, w, "player", 2, 80)
	if _, err := w.FinishLap("player", 150); err != nil {
		t.Fatalf("FinishLap failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewRaceCheckpointWarden(w.Config())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	best, ok := restored.BestLap("player", "track")
	if !ok || best.DurationTicks != 150 || best.FinishTick != 150 {
		t.Fatalf("restored best = %+v, %v; want 150", best, ok)
	}
	board := restored.Leaderboard("track")
	if len(board) != 1 || board[0].PlayerID != "player" {
		t.Fatalf("restored leaderboard = %+v, want player", board)
	}
}

func TestRestoreBadPayloadKeepsState(t *testing.T) {
	w := newRaceWarden()
	mustDefineTrack(t, w, "track", 2)
	mustStartLap(t, w, "player", "track", 0)
	mustCross(t, w, "player", 1, 40)
	mustCross(t, w, "player", 2, 80)
	if _, err := w.FinishLap("player", 150); err != nil {
		t.Fatalf("FinishLap failed: %v", err)
	}
	if err := w.Restore([]byte("not-a-race-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := w.Track("track"); !ok {
		t.Fatal("bad restore removed track")
	}
	if best, ok := w.BestLap("player", "track"); !ok || best.DurationTicks != 150 {
		t.Fatalf("bad restore changed best = %+v, %v", best, ok)
	}
}
