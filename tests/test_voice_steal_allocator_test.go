package task

import (
	"errors"
	"testing"

	impl "gsb/batch59-go-game-av-04"
)

func voiceMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func voiceAllocator(poly, reserved int, release int64) *impl.VoiceStealAllocator {
	return impl.NewVoiceStealAllocator(impl.Config{Polyphony: poly, Reserved: reserved, ReleaseTicks: release})
}

func TestVoiceAllocatesLowestFree(t *testing.T) {
	a := voiceAllocator(4, 0, 10)
	first, err := a.NoteOn(0, 60, 100, 5, 1)
	voiceMust(t, err)
	second, err := a.NoteOn(0, 62, 100, 5, 1)
	voiceMust(t, err)
	if first != 0 || second != 1 {
		t.Fatalf("voice ids = %d and %d, want 0 and 1", first, second)
	}
}

func TestVoiceRetriggerSameKey(t *testing.T) {
	a := voiceAllocator(4, 0, 10)
	first, err := a.NoteOn(0, 60, 100, 5, 1)
	voiceMust(t, err)
	second, err := a.NoteOn(0, 60, 90, 7, 2)
	voiceMust(t, err)
	if first != second {
		t.Fatalf("retrigger used voice %d then %d", first, second)
	}
	if a.Stats().Active != 1 {
		t.Fatalf("active = %d, want 1", a.Stats().Active)
	}
}

func TestVoiceFullRejectsLowerPriority(t *testing.T) {
	a := voiceAllocator(1, 0, 10)
	_, err := a.NoteOn(0, 60, 100, 10, 1)
	voiceMust(t, err)
	_, err = a.NoteOn(0, 62, 100, 5, 2)
	if !errors.Is(err, impl.ErrNoVoice) {
		t.Fatalf("err = %v, want no voice", err)
	}
	if a.Stats().Rejected != 1 {
		t.Fatalf("rejected = %d, want 1", a.Stats().Rejected)
	}
}

func TestVoiceStealsLowerPriority(t *testing.T) {
	a := voiceAllocator(1, 0, 10)
	_, err := a.NoteOn(0, 60, 100, 10, 1)
	voiceMust(t, err)
	id, err := a.NoteOn(0, 62, 100, 20, 2)
	voiceMust(t, err)
	state, err := a.Voice(id)
	voiceMust(t, err)
	if state.Note != 62 {
		t.Fatalf("stolen voice note = %d, want 62", state.Note)
	}
	if a.Stats().Stolen != 1 {
		t.Fatalf("stolen = %d, want 1", a.Stats().Stolen)
	}
}

func TestVoiceEqualPriorityStealsOldest(t *testing.T) {
	a := voiceAllocator(2, 0, 10)
	_, err := a.NoteOn(0, 60, 100, 5, 10)
	voiceMust(t, err)
	_, err = a.NoteOn(0, 62, 100, 5, 20)
	voiceMust(t, err)
	id, err := a.NoteOn(0, 64, 100, 5, 30)
	voiceMust(t, err)
	first, err := a.Voice(0)
	voiceMust(t, err)
	second, err := a.Voice(1)
	voiceMust(t, err)
	if id != 0 || first.Note != 64 || second.Note != 62 {
		t.Fatalf("id=%d voice0=%d voice1=%d", id, first.Note, second.Note)
	}
}

func TestVoiceReservedRejectsLowPriority(t *testing.T) {
	a := voiceAllocator(4, 2, 10)
	first, err := a.NoteOn(0, 60, 100, 10, 1)
	voiceMust(t, err)
	second, err := a.NoteOn(0, 62, 100, 10, 1)
	voiceMust(t, err)
	if first != 2 || second != 3 {
		t.Fatalf("voice ids = %d and %d, want 2 and 3", first, second)
	}
	_, err = a.NoteOn(0, 64, 100, 10, 1)
	if !errors.Is(err, impl.ErrNoVoice) {
		t.Fatalf("err = %v, want no voice", err)
	}
}

func TestVoiceHighPriorityUsesReserved(t *testing.T) {
	a := voiceAllocator(4, 2, 10)
	first, err := a.NoteOn(0, 60, 100, 90, 1)
	voiceMust(t, err)
	second, err := a.NoteOn(0, 62, 100, 90, 1)
	voiceMust(t, err)
	if first != 0 || second != 1 {
		t.Fatalf("voice ids = %d and %d, want 0 and 1", first, second)
	}
}

func TestVoiceNoteOffRelease(t *testing.T) {
	a := voiceAllocator(1, 0, 10)
	id, err := a.NoteOn(0, 60, 100, 5, 0)
	voiceMust(t, err)
	voiceMust(t, a.NoteOff(0, 60, 5))
	state, err := a.Voice(id)
	voiceMust(t, err)
	if state.Phase != "release" {
		t.Fatalf("phase = %q, want release", state.Phase)
	}
	if state.ReleaseAt != 15 {
		t.Fatalf("release at = %d, want 15", state.ReleaseAt)
	}
	if a.Stats().Releasing != 1 {
		t.Fatalf("releasing = %d, want 1", a.Stats().Releasing)
	}
}

func TestVoiceTickReleasesVoice(t *testing.T) {
	a := voiceAllocator(1, 0, 10)
	_, err := a.NoteOn(0, 60, 100, 5, 0)
	voiceMust(t, err)
	voiceMust(t, a.NoteOff(0, 60, 5))
	events, err := a.Tick(14)
	voiceMust(t, err)
	if len(events) != 0 {
		t.Fatalf("events at 14 = %d, want 0", len(events))
	}
	events, err = a.Tick(15)
	voiceMust(t, err)
	if len(events) != 1 || events[0].Kind != "released" {
		t.Fatalf("events at 15 = %#v", events)
	}
	state, err := a.Voice(0)
	voiceMust(t, err)
	if state.Phase != "free" {
		t.Fatalf("phase = %q, want free", state.Phase)
	}
}

func TestVoiceTickRejectsClockRegression(t *testing.T) {
	a := voiceAllocator(2, 0, 10)
	_, err := a.Tick(10)
	voiceMust(t, err)
	_, err = a.Tick(9)
	if !errors.Is(err, impl.ErrClock) {
		t.Fatalf("err = %v, want clock", err)
	}
}

func TestVoiceNoteOffUnknown(t *testing.T) {
	a := voiceAllocator(2, 0, 10)
	err := a.NoteOff(0, 60, 1)
	if !errors.Is(err, impl.ErrUnknownNote) {
		t.Fatalf("err = %v, want unknown note", err)
	}
}

func TestVoiceInvalidParameters(t *testing.T) {
	a := voiceAllocator(2, 0, 10)
	if _, err := a.NoteOn(16, 60, 100, 5, 1); !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("channel err = %v, want invalid", err)
	}
	if _, err := a.NoteOn(0, 128, 100, 5, 1); !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("note err = %v, want invalid", err)
	}
	if _, err := a.NoteOn(0, 60, 0, 5, 1); !errors.Is(err, impl.ErrInvalid) {
		t.Fatalf("velocity err = %v, want invalid", err)
	}
}

func TestVoiceShrinkPolyphony(t *testing.T) {
	a := voiceAllocator(2, 0, 10)
	_, err := a.NoteOn(0, 60, 100, 5, 1)
	voiceMust(t, err)
	_, err = a.NoteOn(0, 62, 100, 5, 1)
	voiceMust(t, err)
	err = a.SetPolyphony(1)
	if !errors.Is(err, impl.ErrLimit) {
		t.Fatalf("err = %v, want limit", err)
	}
}

func TestVoiceSnapshotRestore(t *testing.T) {
	a := voiceAllocator(2, 0, 10)
	_, err := a.NoteOn(0, 60, 100, 5, 1)
	voiceMust(t, err)
	voiceMust(t, a.NoteOff(0, 60, 2))
	state, err := a.Snapshot()
	voiceMust(t, err)

	restored := voiceAllocator(2, 0, 10)
	voiceMust(t, restored.Restore(state))
	stats := restored.Stats()
	if stats.Active != 0 || stats.Releasing != 1 {
		t.Fatalf("stats after restore = %#v", stats)
	}
	voice, err := restored.Voice(0)
	voiceMust(t, err)
	if voice.Phase != "release" || voice.ReleaseAt != 12 {
		t.Fatalf("voice after restore = %#v", voice)
	}
}

func TestVoiceStats(t *testing.T) {
	a := voiceAllocator(2, 0, 10)
	_, err := a.NoteOn(0, 60, 100, 5, 1)
	voiceMust(t, err)
	_, err = a.NoteOn(0, 62, 100, 5, 1)
	voiceMust(t, err)
	stats := a.Stats()
	if stats.Active != 2 || stats.Free != 0 {
		t.Fatalf("stats = %#v", stats)
	}
	voiceMust(t, a.NoteOff(0, 60, 2))
	stats = a.Stats()
	if stats.Active != 1 || stats.Releasing != 1 {
		t.Fatalf("stats after note off = %#v", stats)
	}
}
