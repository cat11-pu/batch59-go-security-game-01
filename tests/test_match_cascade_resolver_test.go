package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-10"
)

func resolverConfig() impl.ResolverConfig {
	return impl.ResolverConfig{MaxCascades: 4, MaxMoves: 4, BaseScore: 10, CascadeBonus: 5}
}

func horizontalBoard() [][]string {
	return [][]string{
		{"A", "A", "B", "C"},
		{"B", "C", "A", "D"},
		{"C", "D", "B", "A"},
		{"D", "B", "C", "B"},
	}
}

func verticalBoard() [][]string {
	return [][]string{
		{"A", "B", "C", "D"},
		{"A", "C", "D", "B"},
		{"B", "A", "B", "C"},
		{"C", "D", "A", "B"},
	}
}

func newResolver(t *testing.T, cfg impl.ResolverConfig, board [][]string, refill []string) *impl.MatchCascadeResolver {
	t.Helper()
	r, err := impl.NewMatchCascadeResolver(cfg, board, refill)
	if err != nil {
		t.Fatalf("NewMatchCascadeResolver failed: %v", err)
	}
	return r
}

func resolveSwap(t *testing.T, r *impl.MatchCascadeResolver, req impl.SwapRequest) impl.MoveResult {
	t.Helper()
	result, err := r.ResolveSwap(req)
	if err != nil {
		t.Fatalf("ResolveSwap(%+v) failed: %v", req, err)
	}
	return result
}

func boardsEqual(a, b [][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for row := range a {
		if len(a[row]) != len(b[row]) {
			return false
		}
		for col := range a[row] {
			if a[row][col] != b[row][col] {
				return false
			}
		}
	}
	return true
}

func TestNewRejectsRaggedBoard(t *testing.T) {
	board := [][]string{{"A", "B"}, {"A"}}
	if _, err := impl.NewMatchCascadeResolver(resolverConfig(), board, nil); !errors.Is(err, impl.ErrInvalidBoard) {
		t.Fatalf("ragged board error = %v, want ErrInvalidBoard", err)
	}
}

func TestNewRejectsInitialMatch(t *testing.T) {
	board := [][]string{
		{"A", "A", "A"},
		{"B", "C", "D"},
		{"C", "D", "B"},
	}
	if _, err := impl.NewMatchCascadeResolver(resolverConfig(), board, nil); !errors.Is(err, impl.ErrInvalidBoard) {
		t.Fatalf("initial match error = %v, want ErrInvalidBoard", err)
	}
}

func TestPossibleMovesSortedAndNonMutating(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A"})
	moves := r.PossibleMoves()
	if len(moves) == 0 {
		t.Fatal("PossibleMoves returned no moves, want at least the horizontal setup")
	}
	found := false
	for _, move := range moves {
		if move.R1 == 0 && move.C1 == 2 && move.R2 == 1 && move.C2 == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("PossibleMoves = %+v, want swap (0,2)-(1,2)", moves)
	}
	if !boardsEqual(r.Board(), horizontalBoard()) {
		t.Fatal("PossibleMoves mutated the board")
	}
	if r.Moves() != 0 || r.Score() != 0 {
		t.Fatalf("state after PossibleMoves = moves %d score %d, want zero", r.Moves(), r.Score())
	}
}

func TestSwapRejectsNonAdjacent(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A"})
	req := impl.SwapRequest{RequestID: "bad", R1: 0, C1: 0, R2: 2, C2: 2}
	if _, err := r.ResolveSwap(req); !errors.Is(err, impl.ErrInvalidSwap) {
		t.Fatalf("non-adjacent swap error = %v, want ErrInvalidSwap", err)
	}
	if !boardsEqual(r.Board(), horizontalBoard()) {
		t.Fatal("non-adjacent swap changed the board")
	}
}

func TestNoMatchSwapReverts(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A"})
	req := impl.SwapRequest{RequestID: "same", R1: 0, C1: 0, R2: 0, C2: 1}
	result := resolveSwap(t, r, req)
	if result.Code != impl.MoveNoMatch {
		t.Fatalf("no-match code = %q, want %q", result.Code, impl.MoveNoMatch)
	}
	if !boardsEqual(r.Board(), horizontalBoard()) {
		t.Fatal("no-match swap did not revert the board")
	}
	if r.Moves() != 0 || r.Score() != 0 {
		t.Fatalf("state after no-match = moves %d score %d, want zero", r.Moves(), r.Score())
	}
}

func TestHorizontalRunClearsThree(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A", "B"})
	req := impl.SwapRequest{RequestID: "h1", R1: 0, C1: 2, R2: 1, C2: 2}
	result := resolveSwap(t, r, req)
	if result.Code != impl.MoveOK || result.Cascades != 1 || len(result.Steps) != 1 {
		t.Fatalf("horizontal result = %+v, want one cascade", result)
	}
	if got := len(result.Steps[0].Cleared); got != 3 {
		t.Fatalf("cleared cells = %d, want 3", got)
	}
	if result.Score != 30 {
		t.Fatalf("score = %d, want 30", result.Score)
	}
	board := r.Board()
	if board[0][0] != "C" || board[0][1] != "D" || board[0][2] != "A" {
		t.Fatalf("refilled top row = %v, want C D A", board[0])
	}
	if r.RefillsRemaining() != 1 {
		t.Fatalf("refills remaining = %d, want 1", r.RefillsRemaining())
	}
}

func TestVerticalRunClearsThree(t *testing.T) {
	r := newResolver(t, resolverConfig(), verticalBoard(), []string{"C", "D", "A"})
	req := impl.SwapRequest{RequestID: "v1", R1: 2, C1: 0, R2: 2, C2: 1}
	result := resolveSwap(t, r, req)
	if result.Code != impl.MoveOK || result.Cascades != 1 {
		t.Fatalf("vertical result = %+v, want one cascade", result)
	}
	if got := len(result.Steps[0].Cleared); got != 3 {
		t.Fatalf("cleared cells = %d, want 3", got)
	}
	board := r.Board()
	if board[0][0] != "C" || board[1][0] != "D" || board[2][0] != "A" || board[3][0] != "C" {
		t.Fatalf("refilled column = %v, want C D A C", []string{board[0][0], board[1][0], board[2][0], board[3][0]})
	}
}

func TestGravityAndRefillOrder(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A", "B"})
	req := impl.SwapRequest{RequestID: "g1", R1: 0, C1: 2, R2: 1, C2: 2}
	resolveSwap(t, r, req)
	want := [][]string{
		{"C", "D", "A", "C"},
		{"B", "C", "B", "D"},
		{"C", "D", "B", "A"},
		{"D", "B", "C", "B"},
	}
	if !boardsEqual(r.Board(), want) {
		t.Fatalf("board after gravity = %v, want %v", r.Board(), want)
	}
}

func TestCascadeScoring(t *testing.T) {
	refill := []string{"C", "C", "C", "A", "B", "D", "A", "B", "D", "A"}
	r := newResolver(t, resolverConfig(), horizontalBoard(), refill)
	req := impl.SwapRequest{RequestID: "c1", R1: 0, C1: 2, R2: 1, C2: 2}
	result := resolveSwap(t, r, req)
	if result.Cascades != 2 || len(result.Steps) != 2 {
		t.Fatalf("cascade count = %d steps %d, want two cascades", result.Cascades, len(result.Steps))
	}
	if len(result.Steps[1].Cleared) != 4 {
		t.Fatalf("second cascade cleared = %d, want 4", len(result.Steps[1].Cleared))
	}
	if result.Steps[0].Score != 30 || result.Steps[1].Score != 60 {
		t.Fatalf("step scores = %d then %d, want 30 then 60", result.Steps[0].Score, result.Steps[1].Score)
	}
	if result.Score != 90 {
		t.Fatalf("total score = %d, want 90", result.Score)
	}
	want := [][]string{
		{"A", "B", "D", "A"},
		{"B", "C", "B", "D"},
		{"C", "D", "B", "A"},
		{"D", "B", "C", "B"},
	}
	if !boardsEqual(r.Board(), want) {
		t.Fatalf("board after two cascades = %v, want %v", r.Board(), want)
	}
}

func TestRefillExhaustionRollsBack(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D"})
	req := impl.SwapRequest{RequestID: "e1", R1: 0, C1: 2, R2: 1, C2: 2}
	if _, err := r.ResolveSwap(req); !errors.Is(err, impl.ErrRefillExhausted) {
		t.Fatalf("exhausted refill error = %v, want ErrRefillExhausted", err)
	}
	if !boardsEqual(r.Board(), horizontalBoard()) {
		t.Fatal("refill exhaustion did not roll back the board")
	}
	if r.Score() != 0 || r.Moves() != 0 || r.RefillsRemaining() != 2 {
		t.Fatalf("state after rollback = score %d moves %d refills %d, want 0/0/2", r.Score(), r.Moves(), r.RefillsRemaining())
	}
}

func TestCascadeLimitRollsBack(t *testing.T) {
	cfg := resolverConfig()
	cfg.MaxCascades = 1
	refill := []string{"C", "C", "C", "A", "B", "D"}
	r := newResolver(t, cfg, horizontalBoard(), refill)
	req := impl.SwapRequest{RequestID: "cap", R1: 0, C1: 2, R2: 1, C2: 2}
	if _, err := r.ResolveSwap(req); !errors.Is(err, impl.ErrCascadeBudget) {
		t.Fatalf("cascade cap error = %v, want ErrCascadeBudget", err)
	}
	if !boardsEqual(r.Board(), horizontalBoard()) {
		t.Fatal("cascade cap did not roll back the board")
	}
	if r.Score() != 0 || r.Moves() != 0 {
		t.Fatalf("state after cascade cap = score %d moves %d, want zero", r.Score(), r.Moves())
	}
}

func TestMoveBudgetAndAdvanceRound(t *testing.T) {
	cfg := resolverConfig()
	cfg.MaxMoves = 1
	r := newResolver(t, cfg, horizontalBoard(), []string{"C", "D", "A", "B"})
	first := impl.SwapRequest{RequestID: "m1", R1: 0, C1: 2, R2: 1, C2: 2}
	resolveSwap(t, r, first)
	second := impl.SwapRequest{RequestID: "m2", R1: 0, C1: 0, R2: 0, C2: 1}
	if _, err := r.ResolveSwap(second); !errors.Is(err, impl.ErrMoveBudget) {
		t.Fatalf("second move error = %v, want ErrMoveBudget", err)
	}
	if got := r.AdvanceRound(); got != 1 {
		t.Fatalf("AdvanceRound = %d, want 1", got)
	}
	if r.Moves() != 0 || r.Score() != 30 {
		t.Fatalf("state after advance = moves %d score %d, want 0/30", r.Moves(), r.Score())
	}
	after := resolveSwap(t, r, second)
	if after.Code != impl.MoveNoMatch {
		t.Fatalf("post-advance code = %q, want %q", after.Code, impl.MoveNoMatch)
	}
}

func TestRequestReplayIsIdempotent(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A", "B"})
	req := impl.SwapRequest{RequestID: "replay", R1: 0, C1: 2, R2: 1, C2: 2}
	first := resolveSwap(t, r, req)
	boardAfterFirst := r.Board()
	second := resolveSwap(t, r, req)
	if second.Code != first.Code || second.Score != first.Score || second.Cascades != first.Cascades || len(second.Steps) != len(first.Steps) {
		t.Fatalf("replay result = %+v, want %+v", second, first)
	}
	if !boardsEqual(r.Board(), boardAfterFirst) {
		t.Fatal("replayed request changed the board")
	}
	if r.Moves() != 1 {
		t.Fatalf("moves after replay = %d, want 1", r.Moves())
	}
}

func TestConcurrentSameRequestAppliesOnce(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A", "B"})
	req := impl.SwapRequest{RequestID: "race", R1: 0, C1: 2, R2: 1, C2: 2}
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan impl.MoveResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := r.ResolveSwap(req)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ResolveSwap error = %v, want nil", err)
		}
	}
	var first impl.MoveResult
	count := 0
	for result := range results {
		if count == 0 {
			first = result
		}
		if result.Score != first.Score || result.Code != first.Code {
			t.Fatalf("concurrent result = %+v, want %+v", result, first)
		}
		count++
	}
	if count != workers {
		t.Fatalf("returned results = %d, want %d", count, workers)
	}
	if r.Moves() != 1 || r.Score() != 30 {
		t.Fatalf("state after race = moves %d score %d, want 1/30", r.Moves(), r.Score())
	}
}

func TestSnapshotRestorePreservesBoard(t *testing.T) {
	r := newResolver(t, resolverConfig(), horizontalBoard(), []string{"C", "D", "A", "B"})
	req := impl.SwapRequest{RequestID: "snap", R1: 0, C1: 2, R2: 1, C2: 2}
	resolveSwap(t, r, req)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResolver(t, resolverConfig(), verticalBoard(), []string{"A", "B"})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !boardsEqual(restored.Board(), r.Board()) {
		t.Fatalf("restored board = %v, want %v", restored.Board(), r.Board())
	}
	if restored.Score() != 30 || restored.Moves() != 1 || restored.RefillsRemaining() != 1 {
		t.Fatalf("restored state = score %d moves %d refills %d, want 30/1/1", restored.Score(), restored.Moves(), restored.RefillsRemaining())
	}
	replayed := resolveSwap(t, restored, req)
	if replayed.Score != 30 || restored.Moves() != 1 {
		t.Fatalf("replay after restore = score %d moves %d, want 30/1", replayed.Score, restored.Moves())
	}
}
