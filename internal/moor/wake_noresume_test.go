// A moored ship with no resume text wakes on its own for a merge conflict or an own failing check, and for nothing else.
package moor

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func noResume(st Status, reviewers ...string) WakeInput {
	in := wInput(st, reviewers...)
	in.NoResume = true
	return in
}

// polled decides twice, a debounce apart.
func polled(in WakeInput) (first, second Decision) {
	first = DecideWake(in)
	in.State, in.Now = first.Next, in.Now.Add(wDebounce)
	return first, DecideWake(in)
}

func TestAShipWithNoResumeTextWakesForAConflictOnceAfterTheDebounce(t *testing.T) {
	in := noResume(conflicting())

	d := settled(t, in)

	if !d.Wake || d.PR != wpr1 || !reflect.DeepEqual(kinds(d), []EventKind{EventConflict}) {
		t.Fatalf("Wake = %v on %q with %v, want a wake on %s for the conflict", d.Wake, d.PR, kinds(d), wpr1)
	}
	in.State, in.Now = d.Next, wNow.Add(2*wDebounce)
	in.Record.MooredAt = wNow.Add(wDebounce)
	if first, again := polled(in); first.Wake || again.Wake {
		t.Errorf("the same conflict woke the ship again: %+v", again)
	}
}

func TestAShipWithNoResumeTextWakesForAStackThatConflictsWithItsBase(t *testing.T) {
	st := wOpen()
	st.ConflictsWithBase, st.StackChecked = "main", true

	d := settled(t, noResume(st))

	if !d.Wake || d.PR != wpr1 {
		t.Fatalf("Wake = %v on %q, want a wake for the base conflict", d.Wake, d.PR)
	}
}

func TestAShipWithNoResumeTextWakesForAnOwnFailingCheckOnceAfterTheDebounce(t *testing.T) {
	in := noResume(failing("CI / test"))

	d := settled(t, in)

	if !d.Wake || d.PR != wpr1 || !reflect.DeepEqual(kinds(d), []EventKind{EventCheckFailed}) {
		t.Fatalf("Wake = %v on %q with %v, want a wake on %s for the failing check", d.Wake, d.PR, kinds(d), wpr1)
	}
	in.State, in.Now = d.Next, wNow.Add(2*wDebounce)
	in.Record.MooredAt = wNow.Add(wDebounce)
	if first, again := polled(in); first.Wake || again.Wake {
		t.Errorf("the same failing check woke the ship again: %+v", again)
	}
}

func TestTheRoundOfAShipWithNoResumeTextIsForItsLowestPRWithAConflictOrFailingCheck(t *testing.T) {
	for name, layers := range map[string][]Status{
		"a failing check above a branch behind": {behindStrict(), failing("CI / test")},
		"a conflict above a branch behind":      {behindStrict(), conflicting()},
	} {
		t.Run(name, func(t *testing.T) {
			in := fixInput(layers...)
			in.NoResume = true

			round, ok := DecideFixRound(in)
			d := settled(t, in)

			if !ok || round.PR != wpr2 {
				t.Errorf("Fix round = %v on %q, want one on %s", ok, round.PR, wpr2)
			}
			if !d.Wake || d.PR != wpr2 {
				t.Errorf("Wake = %v on %q, want a wake on %s", d.Wake, d.PR, wpr2)
			}
		})
	}
}

func TestAShipWithNoResumeTextHasNoFixRoundForABranchBehindAlone(t *testing.T) {
	in := fixInput(behindStrict())
	in.NoResume = true

	if round, ok := DecideFixRound(in); ok {
		t.Errorf("Fix round on %q, want none with no conflict or failing check", round.PR)
	}
}

func TestAShipWithNoResumeTextDoesNotWakeWithoutAConflictOrFailingCheck(t *testing.T) {
	review := wOpen()
	review.Reviews = []Review{wRev("R1", wUser("jbuffin"), "CHANGES_REQUESTED", "rename it", wEv)}
	for _, c := range []struct {
		name string
		st   Status
	}{
		{"a review that wakes a ship", review},
		{"behind a strict base", behindStrict()},
	} {
		t.Run(c.name, func(t *testing.T) {
			if first, second := polled(noResume(c.st)); first.Wake || second.Wake {
				t.Errorf("woke: %+v then %+v, want no wake with no conflict or failing check", first, second)
			}
		})
	}
}

func TestAFreshReviewDoesNotDelayTheConflictWakeOfAShipWithNoResumeText(t *testing.T) {
	st := conflicting()
	st.Reviews = []Review{wRev("R1", wUser("jbuffin"), "COMMENTED", "and rename it", wNow.Add(-time.Minute))}
	in := noResume(st)
	in.State = WakeState{PRs: map[string]PRWake{wpr1: {Seen: map[string]time.Time{"conflict": wEv}}}}

	d := DecideWake(in)

	if !d.Wake || !slices.Contains(kinds(d), EventConflict) {
		t.Fatalf("Wake = %v with %v, want the waited-out conflict to wake", d.Wake, kinds(d))
	}
}

func TestEventsThatDoNotWakeAShipWithNoResumeTextKeepTheirBookkeeping(t *testing.T) {
	st := behindStrict()
	st.Reviews = []Review{wRev("R1", wUser("jbuffin"), "CHANGES_REQUESTED", "rename it", wEv)}
	in := noResume(st)
	cursor := Cursor{At: wT0}
	in.State = WakeState{PRs: map[string]PRWake{wpr1: {Cursor: cursor}}}

	first, second := polled(in)

	for i, d := range []Decision{first, second} {
		got := d.Next.PRs[wpr1]
		if d.Wake || !reflect.DeepEqual(got.Cursor, cursor) || !got.RoundStart.IsZero() {
			t.Errorf("poll %d: Wake = %v, state = %+v, want no round and the cursor left at %+v", i+1, d.Wake, got, cursor)
		}
		if seen := got.Seen["behind"]; !seen.Equal(wNow) {
			t.Errorf("poll %d: the branch was first seen behind at %v, want %v kept", i+1, seen, wNow)
		}
	}
}
