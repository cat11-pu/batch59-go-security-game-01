package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch59-go-game-av-03"
)

func newVoiceLedger() *impl.PolyphonyVoiceLedger {
	return impl.NewPolyphonyVoiceLedger(impl.VoiceConfig{
		MaxVoices:  4,
		MaxGroups:  4,
		TailBudget: 4,
	})
}

func mustStart(t *testing.T, l *impl.PolyphonyVoiceLedger, req impl.VoiceRequest) impl.StartResult {
	t.Helper()
	res, err := l.Start(req)
	if err != nil {
		t.Fatalf("Start(%q) failed: %v", req.VoiceID, err)
	}
	return res
}

func TestStartAdmitsVoiceAndTickRendersIt(t *testing.T) {
	l := newVoiceLedger()
	res := mustStart(t, l, impl.VoiceRequest{
		VoiceID: "v1", Group: "sfx", Priority: 2, Duration: 3, Tail: 2, Gain: 80,
	})
	if res.Voice.VoiceID != "v1" || res.Voice.Phase != "active" || res.Voice.Remaining != 3 {
		t.Fatalf("start result = %+v, want active v1 with three frames left", res)
	}
	if res.Frame != 0 {
		t.Fatalf("start frame = %d, want 0", res.Frame)
	}
	state, ok := l.Voice("v1")
	if !ok || state.Gain != 80 || state.Group != "sfx" {
		t.Fatalf("Voice = %+v/%v, want gain 80 in sfx", state, ok)
	}
	tick, err := l.Tick()
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if len(tick.Slices) != 1 || tick.Slices[0].VoiceID != "v1" || tick.Slices[0].Gain != 80 {
		t.Fatalf("tick = %+v, want one v1 slice at gain 80", tick)
	}
	stats := l.Stats()
	if stats.Started != 1 || stats.Frame != 0 || stats.Groups != 1 {
		t.Fatalf("stats = %+v, want one start in one group", stats)
	}
}

func TestStartRejectsInvalidRequests(t *testing.T) {
	l := newVoiceLedger()
	cases := []impl.VoiceRequest{
		{VoiceID: "", Group: "sfx", Priority: 1, Duration: 1, Gain: 50},
		{VoiceID: "v1", Group: " ", Priority: 1, Duration: 1, Gain: 50},
		{VoiceID: "v1", Group: "sfx", Priority: -1, Duration: 1, Gain: 50},
		{VoiceID: "v1", Group: "sfx", Priority: 101, Duration: 1, Gain: 50},
		{VoiceID: "v1", Group: "sfx", Priority: 1, Duration: 0, Gain: 50},
		{VoiceID: "v1", Group: "sfx", Priority: 1, Duration: 1, Tail: -1, Gain: 50},
		{VoiceID: "v1", Group: "sfx", Priority: 1, Duration: 1, Gain: 0},
		{VoiceID: "v1", Group: "sfx", Priority: 1, Duration: 1, Gain: 101},
	}
	for i, req := range cases {
		if _, err := l.Start(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
}

func TestStartRejectsDuplicateVoiceIdentifier(t *testing.T) {
	l := newVoiceLedger()
	mustStart(t, l, impl.VoiceRequest{VoiceID: "v1", Group: "sfx", Priority: 1, Duration: 5, Gain: 50})
	if _, err := l.Start(impl.VoiceRequest{
		VoiceID: "v1", Group: "amb", Priority: 9, Duration: 5, Gain: 60,
	}); !errors.Is(err, impl.ErrVoiceExists) {
		t.Fatalf("duplicate start error = %v, want ErrVoiceExists", err)
	}
}

func TestGroupLimitRejectsWithoutHigherPriority(t *testing.T) {
	l := newVoiceLedger()
	if err := l.SetGroupLimit("sfx", 1); err != nil {
		t.Fatalf("SetGroupLimit failed: %v", err)
	}
	mustStart(t, l, impl.VoiceRequest{VoiceID: "v1", Group: "sfx", Priority: 2, Duration: 5, Gain: 50})
	if _, err := l.Start(impl.VoiceRequest{
		VoiceID: "v2", Group: "sfx", Priority: 2, Duration: 5, Gain: 50,
	}); !errors.Is(err, impl.ErrNoVoice) {
		t.Fatalf("equal priority start error = %v, want ErrNoVoice", err)
	}
	state, ok := l.Voice("v1")
	if !ok || state.Phase != "active" {
		t.Fatalf("v1 after rejected start = %+v/%v, want still active", state, ok)
	}
}

func TestPreemptionChoosesLowestPriority(t *testing.T) {
	l := newVoiceLedger()
	if err := l.SetGroupLimit("sfx", 2); err != nil {
		t.Fatalf("SetGroupLimit failed: %v", err)
	}
	mustStart(t, l, impl.VoiceRequest{VoiceID: "high", Group: "sfx", Priority: 5, Duration: 5, Tail: 1, Gain: 50})
	mustStart(t, l, impl.VoiceRequest{VoiceID: "low", Group: "sfx", Priority: 3, Duration: 5, Tail: 1, Gain: 50})
	res := mustStart(t, l, impl.VoiceRequest{
		VoiceID: "top", Group: "sfx", Priority: 9, Duration: 2, Gain: 70,
	})
	if len(res.Evicted) != 1 || res.Evicted[0].VoiceID != "low" {
		t.Fatalf("evicted = %+v, want only low", res.Evicted)
	}
	if state, ok := l.Voice("high"); !ok || state.Phase != "active" {
		t.Fatalf("high after preemption = %+v/%v, want active", state, ok)
	}
}

func TestPreemptionTieBreaksBySmallestIdentifier(t *testing.T) {
	l := newVoiceLedger()
	if err := l.SetGroupLimit("sfx", 2); err != nil {
		t.Fatalf("SetGroupLimit failed: %v", err)
	}
	mustStart(t, l, impl.VoiceRequest{VoiceID: "voice-b", Group: "sfx", Priority: 3, Duration: 5, Tail: 1, Gain: 50})
	mustStart(t, l, impl.VoiceRequest{VoiceID: "voice-a", Group: "sfx", Priority: 3, Duration: 5, Tail: 1, Gain: 50})
	res := mustStart(t, l, impl.VoiceRequest{
		VoiceID: "voice-c", Group: "sfx", Priority: 6, Duration: 2, Gain: 70,
	})
	if len(res.Evicted) != 1 || res.Evicted[0].VoiceID != "voice-a" {
		t.Fatalf("evicted = %+v, want voice-a by identifier tie break", res.Evicted)
	}
}

func TestPreemptionRequiresStrictlyHigherPriority(t *testing.T) {
	l := newVoiceLedger()
	if err := l.SetGroupLimit("amb", 1); err != nil {
		t.Fatalf("SetGroupLimit failed: %v", err)
	}
	mustStart(t, l, impl.VoiceRequest{VoiceID: "bed", Group: "amb", Priority: 5, Duration: 9, Gain: 30})
	if _, err := l.Start(impl.VoiceRequest{
		VoiceID: "alert", Group: "amb", Priority: 5, Duration: 2, Gain: 80,
	}); !errors.Is(err, impl.ErrNoVoice) {
		t.Fatalf("same priority preemption error = %v, want ErrNoVoice", err)
	}
}

func TestNaturalFinishMovesThroughReleaseTail(t *testing.T) {
	l := newVoiceLedger()
	mustStart(t, l, impl.VoiceRequest{VoiceID: "v1", Group: "sfx", Priority: 1, Duration: 2, Tail: 1, Gain: 60})
	if err := l.AdvanceFrame(1); err != nil {
		t.Fatalf("AdvanceFrame(1) failed: %v", err)
	}
	if state, ok := l.Voice("v1"); !ok || state.Phase != "active" || state.Remaining != 1 {
		t.Fatalf("frame 1 state = %+v/%v, want active with one frame left", state, ok)
	}
	if err := l.AdvanceFrame(2); err != nil {
		t.Fatalf("AdvanceFrame(2) failed: %v", err)
	}
	if state, ok := l.Voice("v1"); !ok || state.Phase != "tail" || state.TailLeft != 1 {
		t.Fatalf("frame 2 state = %+v/%v, want tail with one frame left", state, ok)
	}
	if err := l.AdvanceFrame(3); err != nil {
		t.Fatalf("AdvanceFrame(3) failed: %v", err)
	}
	if _, ok := l.Voice("v1"); ok {
		t.Fatal("released voice is still queryable")
	}
	if stats := l.Stats(); stats.Finished != 1 || stats.Preempted != 0 {
		t.Fatalf("stats after natural finish = %+v, want one finished voice", stats)
	}
}

func TestStopMovesActiveVoiceIntoReleaseTail(t *testing.T) {
	l := newVoiceLedger()
	mustStart(t, l, impl.VoiceRequest{VoiceID: "v1", Group: "sfx", Priority: 1, Duration: 10, Tail: 2, Gain: 40})
	if err := l.Stop("v1"); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if state, ok := l.Voice("v1"); !ok || state.Phase != "tail" || state.TailLeft != 2 {
		t.Fatalf("state after stop = %+v/%v, want tail with two frames", state, ok)
	}
	if err := l.Stop("v1"); !errors.Is(err, impl.ErrVoiceInTail) {
		t.Fatalf("second stop error = %v, want ErrVoiceInTail", err)
	}
	if err := l.Stop("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("unknown stop error = %v, want ErrVoiceNotFound", err)
	}
	if err := l.AdvanceFrame(1); err != nil {
		t.Fatalf("AdvanceFrame(1) failed: %v", err)
	}
	if err := l.AdvanceFrame(2); err != nil {
		t.Fatalf("AdvanceFrame(2) failed: %v", err)
	}
	if _, ok := l.Voice("v1"); ok {
		t.Fatal("voice remains after its release tail ended")
	}
}

func TestAdvanceFrameRequiresExactlyOneStep(t *testing.T) {
	l := newVoiceLedger()
	if err := l.AdvanceFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("jump error = %v, want ErrFrameOrder", err)
	}
	if err := l.AdvanceFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("in-place error = %v, want ErrFrameOrder", err)
	}
	if err := l.AdvanceFrame(1); err != nil {
		t.Fatalf("AdvanceFrame(1) failed: %v", err)
	}
	if stats := l.Stats(); stats.Frame != 1 {
		t.Fatalf("frame = %d, want 1", stats.Frame)
	}
}

func TestLimitSettersValidateBounds(t *testing.T) {
	l := newVoiceLedger()
	if err := l.SetMasterLimit(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero master limit error = %v, want ErrInvalidRequest", err)
	}
	if err := l.SetMasterLimit(5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("master limit above config error = %v, want ErrInvalidRequest", err)
	}
	if err := l.SetMasterLimit(2); err != nil {
		t.Fatalf("valid master limit failed: %v", err)
	}
	if err := l.SetGroupLimit("sfx", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative group limit error = %v, want ErrInvalidRequest", err)
	}
	if err := l.SetGroupLimit("sfx", 5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("group limit above config error = %v, want ErrInvalidRequest", err)
	}
}

func TestGroupSlotBudgetRejectsNewGroup(t *testing.T) {
	l := impl.NewPolyphonyVoiceLedger(impl.VoiceConfig{MaxVoices: 4, MaxGroups: 2, TailBudget: 2})
	mustStart(t, l, impl.VoiceRequest{VoiceID: "a", Group: "one", Priority: 1, Duration: 3, Gain: 50})
	mustStart(t, l, impl.VoiceRequest{VoiceID: "b", Group: "two", Priority: 1, Duration: 3, Gain: 50})
	if _, err := l.Start(impl.VoiceRequest{
		VoiceID: "c", Group: "three", Priority: 1, Duration: 3, Gain: 50,
	}); !errors.Is(err, impl.ErrGroupBudget) {
		t.Fatalf("third group error = %v, want ErrGroupBudget", err)
	}
}

func TestConcurrentDuplicateStartHasSingleWinner(t *testing.T) {
	l := newVoiceLedger()
	req := impl.VoiceRequest{VoiceID: "race", Group: "sfx", Priority: 4, Duration: 5, Gain: 50}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Start(req)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrVoiceExists):
		default:
			t.Fatalf("concurrent start error = %v, want nil or ErrVoiceExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted starts = %d, want exactly 1", accepted)
	}
	if stats := l.Stats(); stats.Started != 1 {
		t.Fatalf("started = %d, want 1", stats.Started)
	}
}

func TestConcurrentLastSlotHasSingleWinner(t *testing.T) {
	l := impl.NewPolyphonyVoiceLedger(impl.VoiceConfig{MaxVoices: 1, MaxGroups: 2, TailBudget: 1})
	reqs := []impl.VoiceRequest{
		{VoiceID: "alpha", Group: "one", Priority: 3, Duration: 5, Gain: 50},
		{VoiceID: "beta", Group: "two", Priority: 3, Duration: 5, Gain: 50},
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(reqs))
	for _, req := range reqs {
		req := req
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Start(req)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrNoVoice):
		default:
			t.Fatalf("concurrent slot error = %v, want nil or ErrNoVoice", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted starts = %d, want exactly 1", accepted)
	}
}

func TestSnapshotRestorePreservesActiveVoice(t *testing.T) {
	l := newVoiceLedger()
	mustStart(t, l, impl.VoiceRequest{VoiceID: "v1", Group: "sfx", Priority: 2, Duration: 4, Tail: 1, Gain: 90})
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newVoiceLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.Voice("v1")
	if !ok || state.Phase != "active" || state.Remaining != 4 || state.Gain != 90 {
		t.Fatalf("restored voice = %+v/%v, want active v1 with four frames", state, ok)
	}
	if _, err := restored.Start(impl.VoiceRequest{
		VoiceID: "v1", Group: "sfx", Priority: 2, Duration: 1, Gain: 50,
	}); !errors.Is(err, impl.ErrVoiceExists) {
		t.Fatalf("duplicate after restore error = %v, want ErrVoiceExists", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Voice("v1"); !ok {
		t.Fatal("voice lost after a rejected restore")
	}
}
