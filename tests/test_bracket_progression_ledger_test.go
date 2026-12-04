package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-15"
)

var bracketEntrants = []string{"alpha", "bravo", "charlie", "delta"}

func newBracketLedger() *impl.BracketProgressionLedger {
	return impl.NewBracketProgressionLedger(impl.BracketConfig{
		MaxEntrants:  8,
		MaxBrackets:  2,
		SeriesLength: 1,
	})
}

func mustCreateBracket(t *testing.T, l *impl.BracketProgressionLedger, id string, entrants []string) impl.BracketState {
	t.Helper()
	state, err := l.CreateBracket(id, entrants)
	if err != nil {
		t.Fatalf("CreateBracket(%q) failed: %v", id, err)
	}
	return state
}

func mustMatchState(t *testing.T, l *impl.BracketProgressionLedger, bracketID, matchID string) impl.MatchState {
	t.Helper()
	match, ok := l.Match(bracketID, matchID)
	if !ok {
		t.Fatalf("Match(%q, %q) not found", bracketID, matchID)
	}
	return match
}

func TestConfigAndCreateValidation(t *testing.T) {
	broken := impl.NewBracketProgressionLedger(impl.BracketConfig{MaxEntrants: 1, MaxBrackets: 1, SeriesLength: 1})
	if _, err := broken.CreateBracket("cup", bracketEntrants); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("entrant cap error = %v, want ErrInvalidConfig", err)
	}
	even := impl.NewBracketProgressionLedger(impl.BracketConfig{MaxEntrants: 8, MaxBrackets: 1, SeriesLength: 2})
	if _, err := even.CreateBracket("cup", bracketEntrants); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("even series error = %v, want ErrInvalidConfig", err)
	}
	l := newBracketLedger()
	if _, err := l.CreateBracket("", bracketEntrants); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank bracket error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.CreateBracket("cup", []string{"only"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("one entrant error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.CreateBracket("cup", []string{"alpha", "alpha"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate entrant error = %v, want ErrInvalidRequest", err)
	}
	tooMany := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}
	if _, err := l.CreateBracket("cup", tooMany); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over entrant cap error = %v, want ErrInvalidRequest", err)
	}
}

func TestCreateBracketStructure(t *testing.T) {
	l := newBracketLedger()
	state := mustCreateBracket(t, l, "cup", bracketEntrants)
	if state.Rounds != 2 || state.Total != 3 || state.Completed != 0 || state.Champion != "" {
		t.Fatalf("bracket state = %+v, want 2 rounds, 3 matches, no champion", state)
	}
	matches := l.Matches("cup")
	if len(matches) != 3 {
		t.Fatalf("Matches length = %d, want 3", len(matches))
	}
	first := mustMatchState(t, l, "cup", "M1-1")
	if first.State != impl.MatchReady || first.EntrantA != "alpha" || first.EntrantB != "delta" {
		t.Fatalf("M1-1 = %+v, want ready alpha vs delta", first)
	}
	second := mustMatchState(t, l, "cup", "M1-2")
	if second.State != impl.MatchReady || second.EntrantA != "bravo" || second.EntrantB != "charlie" {
		t.Fatalf("M1-2 = %+v, want ready bravo vs charlie", second)
	}
	final := mustMatchState(t, l, "cup", "M2-1")
	if final.State != impl.MatchPending || final.EntrantA != "" || final.EntrantB != "" {
		t.Fatalf("M2-1 = %+v, want pending with empty slots", final)
	}
}

func TestBracketDuplicateAndQuota(t *testing.T) {
	l := impl.NewBracketProgressionLedger(impl.BracketConfig{MaxEntrants: 8, MaxBrackets: 1, SeriesLength: 1})
	mustCreateBracket(t, l, "cup", bracketEntrants)
	if _, err := l.CreateBracket("cup", bracketEntrants); !errors.Is(err, impl.ErrBracketExists) {
		t.Fatalf("duplicate bracket error = %v, want ErrBracketExists", err)
	}
	if _, err := l.CreateBracket("second", bracketEntrants); !errors.Is(err, impl.ErrBracketQuota) {
		t.Fatalf("over bracket quota error = %v, want ErrBracketQuota", err)
	}
	if got := l.BracketCount(); got != 1 {
		t.Fatalf("BracketCount = %d, want 1", got)
	}
}

func TestReportValidation(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	if _, err := l.ReportResult("ghost", "M1-1", "alpha", 1, 0); !errors.Is(err, impl.ErrBracketNotFound) {
		t.Fatalf("unknown bracket error = %v, want ErrBracketNotFound", err)
	}
	if _, err := l.ReportResult("cup", "M9-9", "alpha", 1, 0); !errors.Is(err, impl.ErrMatchNotFound) {
		t.Fatalf("unknown match error = %v, want ErrMatchNotFound", err)
	}
	if _, err := l.ReportResult("cup", "M1-1", "ghost", 1, 0); !errors.Is(err, impl.ErrInvalidWinner) {
		t.Fatalf("nonparticipant winner error = %v, want ErrInvalidWinner", err)
	}
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 2, 0); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("over series score error = %v, want ErrInvalidScore", err)
	}
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 0, 1); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("winner with fewer wins error = %v, want ErrInvalidScore", err)
	}
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0); err != nil {
		t.Fatalf("valid result failed: %v", err)
	}
}

func TestReportAdvancesToFinal(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0); err != nil {
		t.Fatalf("M1-1 report failed: %v", err)
	}
	final := mustMatchState(t, l, "cup", "M2-1")
	if final.State != impl.MatchPending || final.EntrantA != "alpha" || final.EntrantB != "" {
		t.Fatalf("final after one semi = %+v, want pending alpha vs empty", final)
	}
	if _, err := l.ReportResult("cup", "M1-2", "bravo", 1, 0); err != nil {
		t.Fatalf("M1-2 report failed: %v", err)
	}
	final = mustMatchState(t, l, "cup", "M2-1")
	if final.State != impl.MatchReady || final.EntrantA != "alpha" || final.EntrantB != "bravo" {
		t.Fatalf("final after both semis = %+v, want ready alpha vs bravo", final)
	}
}

func TestReportDuplicateRejected(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0); err != nil {
		t.Fatalf("first report failed: %v", err)
	}
	if _, err := l.ReportResult("cup", "M1-1", "delta", 1, 0); !errors.Is(err, impl.ErrMatchClosed) {
		t.Fatalf("second report error = %v, want ErrMatchClosed", err)
	}
	state, _ := l.Bracket("cup")
	if state.Completed != 1 {
		t.Fatalf("completed matches = %d, want 1", state.Completed)
	}
}

func TestReportFinalSetsChampion(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	for _, call := range []struct {
		match  string
		winner string
	}{
		{"M1-1", "alpha"},
		{"M1-2", "bravo"},
	} {
		if _, err := l.ReportResult("cup", call.match, call.winner, 1, 0); err != nil {
			t.Fatalf("%s report failed: %v", call.match, err)
		}
	}
	if _, err := l.ReportResult("cup", "M2-1", "alpha", 1, 0); err != nil {
		t.Fatalf("final report failed: %v", err)
	}
	champion, ok := l.Champion("cup")
	if !ok || champion != "alpha" {
		t.Fatalf("Champion = %q, %v; want alpha", champion, ok)
	}
	state, _ := l.Bracket("cup")
	if state.Champion != "alpha" || state.Completed != 3 {
		t.Fatalf("final bracket state = %+v, want alpha and 3 completed", state)
	}
}

func TestReportSeriesScore(t *testing.T) {
	l := impl.NewBracketProgressionLedger(impl.BracketConfig{MaxEntrants: 8, MaxBrackets: 1, SeriesLength: 3})
	mustCreateBracket(t, l, "cup", []string{"alpha", "bravo"})
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("one-win early finish error = %v, want ErrInvalidScore", err)
	}
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 2, 2); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("tied series error = %v, want ErrInvalidScore", err)
	}
	result, err := l.ReportResult("cup", "M1-1", "alpha", 2, 1)
	if err != nil {
		t.Fatalf("2-1 result failed: %v", err)
	}
	if result.Winner != "alpha" || result.WinsA != 2 || result.WinsB != 1 {
		t.Fatalf("series result = %+v, want alpha 2-1", result)
	}
}

func TestForfeitAdvancesOpponent(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	result, err := l.Forfeit("cup", "M1-1", "alpha")
	if err != nil {
		t.Fatalf("Forfeit failed: %v", err)
	}
	if result.Winner != "delta" || !result.Walkover {
		t.Fatalf("forfeit result = %+v, want delta walkover", result)
	}
	match := mustMatchState(t, l, "cup", "M1-1")
	if match.State != impl.MatchCompleted || match.Winner != "delta" || !match.Walkover {
		t.Fatalf("forfeited match = %+v, want completed delta walkover", match)
	}
	final := mustMatchState(t, l, "cup", "M2-1")
	if final.EntrantA != "delta" {
		t.Fatalf("final entrant A = %q, want delta", final.EntrantA)
	}
}

func TestForfeitValidation(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	if _, err := l.Forfeit("cup", "M1-1", "ghost"); !errors.Is(err, impl.ErrEntrantNotFound) {
		t.Fatalf("unknown entrant error = %v, want ErrEntrantNotFound", err)
	}
	if _, err := l.Forfeit("cup", "M2-1", "alpha"); !errors.Is(err, impl.ErrMatchNotReady) {
		t.Fatalf("pending match forfeit error = %v, want ErrMatchNotReady", err)
	}
	if _, err := l.Forfeit("cup", "M1-1", "alpha"); err != nil {
		t.Fatalf("valid forfeit failed: %v", err)
	}
	if _, err := l.Forfeit("cup", "M1-1", "delta"); !errors.Is(err, impl.ErrMatchClosed) {
		t.Fatalf("closed match forfeit error = %v, want ErrMatchClosed", err)
	}
}

func TestNextMatch(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	match, ok := l.NextMatch("cup", "alpha")
	if !ok || match.MatchID != "M1-1" {
		t.Fatalf("NextMatch(alpha) = %+v, %v; want M1-1", match, ok)
	}
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0); err != nil {
		t.Fatalf("M1-1 report failed: %v", err)
	}
	match, ok = l.NextMatch("cup", "alpha")
	if !ok || match.MatchID != "M2-1" {
		t.Fatalf("NextMatch(alpha after semi) = %+v, %v; want M2-1", match, ok)
	}
	if _, ok := l.NextMatch("cup", "delta"); ok {
		t.Fatal("NextMatch(delta) found a match after elimination")
	}
	if _, ok := l.NextMatch("cup", "ghost"); ok {
		t.Fatal("NextMatch(ghost) found a match")
	}
}

func TestStandingsOrdering(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	for _, call := range []struct {
		match  string
		winner string
	}{
		{"M1-1", "alpha"},
		{"M1-2", "bravo"},
		{"M2-1", "alpha"},
	} {
		if _, err := l.ReportResult("cup", call.match, call.winner, 1, 0); err != nil {
			t.Fatalf("%s report failed: %v", call.match, err)
		}
	}
	standings := l.Standings("cup")
	if len(standings) != 4 {
		t.Fatalf("Standings length = %d, want 4", len(standings))
	}
	if standings[0].EntrantID != "alpha" || standings[0].Wins != 2 || standings[0].Eliminated {
		t.Fatalf("champion standing = %+v, want alpha 2 wins not eliminated", standings[0])
	}
	if standings[1].EntrantID != "bravo" || standings[1].Wins != 1 || !standings[1].Eliminated {
		t.Fatalf("runner-up standing = %+v, want bravo 1 win eliminated", standings[1])
	}
	if standings[2].EntrantID != "charlie" || standings[3].EntrantID != "delta" {
		t.Fatalf("tail standings = %+v, want charlie then delta by seed", standings[2:])
	}
}

func TestConcurrentReportSingleWinner(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	closed := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrMatchClosed):
			closed++
		default:
			t.Fatalf("concurrent report error = %v, want nil or ErrMatchClosed", err)
		}
	}
	if success != 1 || closed != workers-1 {
		t.Fatalf("concurrent reports = %d success / %d closed, want 1 / %d", success, closed, workers-1)
	}
	state, _ := l.Bracket("cup")
	if state.Completed != 1 {
		t.Fatalf("completed matches = %d, want 1", state.Completed)
	}
}

func TestSnapshotRestoreMidBracket(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0); err != nil {
		t.Fatalf("M1-1 report failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewBracketProgressionLedger(l.Config())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	closed := mustMatchState(t, restored, "cup", "M1-1")
	if closed.State != impl.MatchCompleted || closed.Winner != "alpha" {
		t.Fatalf("restored M1-1 = %+v, want completed alpha", closed)
	}
	if _, err := restored.ReportResult("cup", "M1-2", "bravo", 1, 0); err != nil {
		t.Fatalf("restored M1-2 report failed: %v", err)
	}
	if _, err := restored.ReportResult("cup", "M2-1", "alpha", 1, 0); err != nil {
		t.Fatalf("restored final report failed: %v", err)
	}
	if champion, ok := restored.Champion("cup"); !ok || champion != "alpha" {
		t.Fatalf("restored champion = %q, %v; want alpha", champion, ok)
	}
}

func TestRestoreBadPayloadKeepsState(t *testing.T) {
	l := newBracketLedger()
	mustCreateBracket(t, l, "cup", bracketEntrants)
	if _, err := l.ReportResult("cup", "M1-1", "alpha", 1, 0); err != nil {
		t.Fatalf("M1-1 report failed: %v", err)
	}
	if err := l.Restore([]byte("not-a-bracket-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := l.Bracket("cup"); !ok {
		t.Fatal("bad restore removed existing bracket")
	}
	match := mustMatchState(t, l, "cup", "M1-1")
	if match.State != impl.MatchCompleted || match.Winner != "alpha" {
		t.Fatalf("bad restore changed match = %+v", match)
	}
}
