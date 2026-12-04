package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-dev-18"
)

func newComboSequencer() *impl.ComboCommandSequencer {
	return impl.NewComboCommandSequencer(impl.SequencerConfig{
		MaxCombos:          8,
		MaxTokensPerPlayer: 6,
		MaxGapFrames:       3,
		ConsumeLogLimit:    8,
	})
}

func comboDef(id string, gap uint64, tokens ...string) impl.ComboDef {
	return impl.ComboDef{ComboID: id, Tokens: tokens, MaxGap: gap}
}

func mustRegisterCombo(t *testing.T, s *impl.ComboCommandSequencer, def impl.ComboDef) {
	t.Helper()
	if err := s.RegisterCombo(def); err != nil {
		t.Fatalf("RegisterCombo(%+v) failed: %v", def, err)
	}
}

func mustSubmitComboInput(t *testing.T, s *impl.ComboCommandSequencer, player string, frame uint64, token string) {
	t.Helper()
	if err := s.Submit(player, frame, token); err != nil {
		t.Fatalf("Submit(%q, %d, %q) failed: %v", player, frame, token, err)
	}
}

func mustAdvanceComboFrame(t *testing.T, s *impl.ComboCommandSequencer, frame uint64) {
	t.Helper()
	if err := s.AdvanceTo(frame); err != nil {
		t.Fatalf("AdvanceTo(%d) failed: %v", frame, err)
	}
}

func mustComboMatch(t *testing.T, s *impl.ComboCommandSequencer, player string) impl.ComboMatch {
	t.Helper()
	match, ok := s.Match(player)
	if !ok {
		t.Fatalf("Match(%q) not ready", player)
	}
	return match
}

func TestRegisterComboValidationAndDuplicates(t *testing.T) {
	s := newComboSequencer()
	invalid := []impl.ComboDef{
		comboDef("", 1, "a", "b"),
		comboDef("empty-tokens", 1),
		comboDef("single-token", 1, "a"),
		comboDef("blank-token", 1, "a", ""),
		comboDef("zero-gap", 0, "a", "b"),
		comboDef("large-gap", 4, "a", "b"),
	}
	for _, def := range invalid {
		if err := s.RegisterCombo(def); !errors.Is(err, impl.ErrInvalidCombo) {
			t.Fatalf("RegisterCombo(%+v) error = %v, want ErrInvalidCombo", def, err)
		}
	}
	def := comboDef("combo-a", 2, "left", "right")
	mustRegisterCombo(t, s, def)
	if got := s.ComboCount(); got != 1 {
		t.Fatalf("ComboCount = %d, want 1", got)
	}
	if err := s.RegisterCombo(def); !errors.Is(err, impl.ErrComboExists) {
		t.Fatalf("duplicate RegisterCombo error = %v, want ErrComboExists", err)
	}
}

func TestComboRegistrationLimit(t *testing.T) {
	s := impl.NewComboCommandSequencer(impl.SequencerConfig{
		MaxCombos:          2,
		MaxTokensPerPlayer: 4,
		MaxGapFrames:       2,
		ConsumeLogLimit:    4,
	})
	mustRegisterCombo(t, s, comboDef("one", 1, "a", "b"))
	mustRegisterCombo(t, s, comboDef("two", 1, "c", "d"))
	if err := s.RegisterCombo(comboDef("three", 1, "e", "f")); !errors.Is(err, impl.ErrComboLimit) {
		t.Fatalf("over-limit RegisterCombo error = %v, want ErrComboLimit", err)
	}
	if got := s.ComboCount(); got != 2 {
		t.Fatalf("ComboCount = %d, want 2", got)
	}
}

func TestSubmitRejectsInvalidAndStaleInput(t *testing.T) {
	s := newComboSequencer()
	if err := s.Submit("", 1, "a"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank player error = %v, want ErrInvalidInput", err)
	}
	if err := s.Submit("p1", 1, ""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank token error = %v, want ErrInvalidInput", err)
	}
	mustAdvanceComboFrame(t, s, 5)
	if err := s.Submit("p1", 4, "a"); !errors.Is(err, impl.ErrStaleInput) {
		t.Fatalf("stale frame error = %v, want ErrStaleInput", err)
	}
	mustSubmitComboInput(t, s, "p1", 5, "a")
	mustSubmitComboInput(t, s, "p1", 6, "b")
	stats := s.Stats()
	if stats.BufferedTokens != 2 {
		t.Fatalf("BufferedTokens = %d, want 2", stats.BufferedTokens)
	}
}

func TestAdvanceRejectsFrameRegression(t *testing.T) {
	s := newComboSequencer()
	mustAdvanceComboFrame(t, s, 5)
	if got := s.Frame(); got != 5 {
		t.Fatalf("Frame = %d, want 5", got)
	}
	if err := s.AdvanceTo(4); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("regressing AdvanceTo error = %v, want ErrFrameRegression", err)
	}
	mustAdvanceComboFrame(t, s, 5)
	if got := s.Frame(); got != 5 {
		t.Fatalf("Frame after equal advance = %d, want 5", got)
	}
}

func TestSimpleComboReadyOnlyAtFrameBoundary(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("dash", 1, "left", "right"))
	mustSubmitComboInput(t, s, "p1", 1, "left")
	mustSubmitComboInput(t, s, "p1", 2, "right")
	if _, ok := s.Match("p1"); ok {
		t.Fatal("Match before frame boundary = ready, want not ready")
	}
	mustAdvanceComboFrame(t, s, 2)
	match := mustComboMatch(t, s, "p1")
	if match.ComboID != "dash" || match.PlayerID != "p1" {
		t.Fatalf("match = %+v, want dash for p1", match)
	}
	if len(match.TokenFrames) != 2 || match.TokenFrames[0] != 1 || match.TokenFrames[1] != 2 {
		t.Fatalf("match frames = %v, want [1 2]", match.TokenFrames)
	}
	if match.EvaluatedFrame != 2 {
		t.Fatalf("EvaluatedFrame = %d, want 2", match.EvaluatedFrame)
	}
}

func TestGapBeyondAndAtLimit(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("tight", 1, "a", "b"))
	mustSubmitComboInput(t, s, "p1", 1, "a")
	mustSubmitComboInput(t, s, "p1", 3, "b")
	mustAdvanceComboFrame(t, s, 3)
	if _, ok := s.Match("p1"); ok {
		t.Fatal("gap 2 match with MaxGap 1 = ready, want not ready")
	}

	wide := newComboSequencer()
	mustRegisterCombo(t, wide, comboDef("wide", 2, "a", "b"))
	mustSubmitComboInput(t, wide, "p1", 1, "a")
	mustSubmitComboInput(t, wide, "p1", 3, "b")
	mustAdvanceComboFrame(t, wide, 3)
	if match := mustComboMatch(t, wide, "p1"); match.ComboID != "wide" {
		t.Fatalf("gap at limit match = %+v, want wide", match)
	}
}

func TestLongestSuffixWins(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("short", 1, "a", "b"))
	mustRegisterCombo(t, s, comboDef("long", 1, "x", "a", "b"))
	mustSubmitComboInput(t, s, "p1", 1, "x")
	mustSubmitComboInput(t, s, "p1", 2, "a")
	mustSubmitComboInput(t, s, "p1", 3, "b")
	mustAdvanceComboFrame(t, s, 3)
	match := mustComboMatch(t, s, "p1")
	if match.ComboID != "long" {
		t.Fatalf("match = %+v, want longest suffix long", match)
	}
	if len(match.TokenFrames) != 3 {
		t.Fatalf("match frames = %v, want three frames", match.TokenFrames)
	}
}

func TestEqualLengthTieBreakByComboID(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("combo-b", 1, "a", "b"))
	mustRegisterCombo(t, s, comboDef("combo-a", 1, "a", "b"))
	mustSubmitComboInput(t, s, "p1", 1, "a")
	mustSubmitComboInput(t, s, "p1", 2, "b")
	mustAdvanceComboFrame(t, s, 2)
	match := mustComboMatch(t, s, "p1")
	if match.ComboID != "combo-a" {
		t.Fatalf("tie-break combo = %q, want combo-a", match.ComboID)
	}
}

func TestConsumeIsIdempotentAndClearsReady(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("dash", 1, "left", "right"))
	mustSubmitComboInput(t, s, "p1", 1, "left")
	mustSubmitComboInput(t, s, "p1", 2, "right")
	mustAdvanceComboFrame(t, s, 2)

	first, err := s.Consume("p1", "req-1")
	if err != nil {
		t.Fatalf("first Consume failed: %v", err)
	}
	if first.Duplicate || first.ComboID != "dash" || len(first.TokenFrames) != 2 {
		t.Fatalf("first consume = %+v, want fresh dash result", first)
	}
	again, err := s.Consume("p1", "req-1")
	if err != nil {
		t.Fatalf("replayed Consume failed: %v", err)
	}
	if !again.Duplicate || again.ComboID != "dash" {
		t.Fatalf("replayed consume = %+v, want duplicate dash result", again)
	}
	if _, err := s.Consume("p1", "req-2"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("consume after clearing error = %v, want ErrNotReady", err)
	}
	if got := s.Stats().Consumed; got != 1 {
		t.Fatalf("Consumed = %d, want 1", got)
	}
}

func TestConsumeWithoutReadyAndBadRequest(t *testing.T) {
	s := newComboSequencer()
	if _, err := s.Consume("", "req-1"); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("blank player error = %v, want ErrBadRequest", err)
	}
	if _, err := s.Consume("p1", ""); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("blank request error = %v, want ErrBadRequest", err)
	}
	if _, err := s.Consume("p1", "req-1"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("consume with no match error = %v, want ErrNotReady", err)
	}
}

func TestBufferCapDropsOldestToken(t *testing.T) {
	s := impl.NewComboCommandSequencer(impl.SequencerConfig{
		MaxCombos:          4,
		MaxTokensPerPlayer: 3,
		MaxGapFrames:       2,
		ConsumeLogLimit:    4,
	})
	mustRegisterCombo(t, s, comboDef("ab", 1, "a", "b"))
	mustSubmitComboInput(t, s, "p1", 1, "a")
	mustSubmitComboInput(t, s, "p1", 2, "x")
	mustSubmitComboInput(t, s, "p1", 3, "y")
	mustSubmitComboInput(t, s, "p1", 4, "b")
	if got := s.Stats().BufferedTokens; got != 3 {
		t.Fatalf("BufferedTokens = %d, want capped 3", got)
	}
	mustAdvanceComboFrame(t, s, 4)
	if _, ok := s.Match("p1"); ok {
		t.Fatal("match after oldest token drop = ready, want not ready")
	}
}

func TestFutureTokenWaitsForFrameBoundary(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("ab", 1, "a", "b"))
	mustSubmitComboInput(t, s, "p1", 5, "a")
	mustSubmitComboInput(t, s, "p1", 6, "b")
	mustAdvanceComboFrame(t, s, 0)
	if _, ok := s.Match("p1"); ok {
		t.Fatal("future tokens matched at frame 0, want not ready")
	}
	mustAdvanceComboFrame(t, s, 5)
	if _, ok := s.Match("p1"); ok {
		t.Fatal("only first token eligible at frame 5, want not ready")
	}
	mustAdvanceComboFrame(t, s, 6)
	if match := mustComboMatch(t, s, "p1"); match.ComboID != "ab" {
		t.Fatalf("future token match = %+v, want ab", match)
	}
}

func TestResetPlayerClearsBufferAndReady(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("ab", 1, "a", "b"))
	mustSubmitComboInput(t, s, "p1", 1, "a")
	mustSubmitComboInput(t, s, "p1", 2, "b")
	mustAdvanceComboFrame(t, s, 2)
	_ = mustComboMatch(t, s, "p1")
	s.ResetPlayer("p1")
	if _, ok := s.Match("p1"); ok {
		t.Fatal("Match after ResetPlayer = ready, want not ready")
	}
	if got := s.Stats().BufferedTokens; got != 0 {
		t.Fatalf("BufferedTokens after reset = %d, want 0", got)
	}
	mustSubmitComboInput(t, s, "p1", 3, "a")
	mustSubmitComboInput(t, s, "p1", 4, "b")
	mustAdvanceComboFrame(t, s, 4)
	if match := mustComboMatch(t, s, "p1"); match.ComboID != "ab" {
		t.Fatalf("match after reset and rebuild = %+v, want ab", match)
	}
}

func TestSnapshotRestorePreservesReadyAndBuffer(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("dash", 1, "left", "right"))
	mustSubmitComboInput(t, s, "p1", 1, "left")
	mustSubmitComboInput(t, s, "p1", 2, "right")
	mustAdvanceComboFrame(t, s, 2)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newComboSequencer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Frame(); got != 2 {
		t.Fatalf("restored Frame = %d, want 2", got)
	}
	if match := mustComboMatch(t, restored, "p1"); match.ComboID != "dash" {
		t.Fatalf("restored match = %+v, want dash", match)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Match("p1"); !ok {
		t.Fatal("ready match lost after malformed Restore")
	}
	result, err := restored.Consume("p1", "restore-req")
	if err != nil || result.ComboID != "dash" || result.Duplicate {
		t.Fatalf("Consume after restore = %+v, %v; want fresh dash", result, err)
	}
}

func TestConcurrentConsumeSingleWinner(t *testing.T) {
	s := newComboSequencer()
	mustRegisterCombo(t, s, comboDef("dash", 1, "left", "right"))
	mustSubmitComboInput(t, s, "p1", 1, "left")
	mustSubmitComboInput(t, s, "p1", 2, "right")
	mustAdvanceComboFrame(t, s, 2)

	const workers = 16
	var wg sync.WaitGroup
	type outcome struct {
		result impl.ConsumeResult
		err    error
	}
	outcomes := make(chan outcome, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			result, err := s.Consume("p1", fmt.Sprintf("req-%02d", index))
			outcomes <- outcome{result: result, err: err}
		}(i)
	}
	wg.Wait()
	close(outcomes)

	winners := 0
	for item := range outcomes {
		if item.err == nil {
			winners++
			if item.result.Duplicate || item.result.ComboID != "dash" {
				t.Fatalf("winning consume = %+v, want fresh dash", item.result)
			}
			continue
		}
		if !errors.Is(item.err, impl.ErrNotReady) {
			t.Fatalf("losing consume error = %v, want ErrNotReady", item.err)
		}
	}
	if winners != 1 {
		t.Fatalf("winning consumes = %d, want exactly 1", winners)
	}
}
