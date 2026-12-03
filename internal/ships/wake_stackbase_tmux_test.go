// A moored stack that conflicts with its base wakes on its own.
package ships

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// polls runs the moored poll twice: the first sees a condition, the second finds its debounce passed.
func (a *answerRig) polls() {
	a.s.PollMoored(context.Background())
	a.s.PollMoored(context.Background())
}

// wokenForTheBase wakes the two-PR ship for its base conflict and moors it again after that round.
func (a *answerRig) wokenForTheBase(t *testing.T, ck *fakeStackChecker) {
	t.Helper()
	a.s.WakeDebounce = time.Nanosecond
	a.mooredLayers(t, ck, 0)
	a.polls()
	if a.stillMoored(t) {
		t.Fatal("the stack's conflict with its base never woke the ship")
	}
	argv, _ := a.started(t, 1)
	if got, want := prompt(argv), "/commodore resume run-7 feedback round 1 on "+wakePR2; got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
	a.kill(t, "saltpaw")
	a.mooredStack(t, 1, "/commodore resume run-7", 30*time.Minute)
}

func (a *answerRig) wokenOnlyOnce(t *testing.T) {
	t.Helper()
	a.polls()
	if got := len(a.logged(t, "woken")); got != 1 || !a.stillMoored(t) {
		t.Errorf("woken %d times, still moored %v, want the one round and the ship left moored", got, a.stillMoored(t))
	}
}

func TestAMooredStackThatConflictsWithItsBaseIsWokenOnceWithTheProblemInItsFeedback(t *testing.T) {
	t.Parallel()
	a := newAnswerRig(t, 3)

	a.wokenForTheBase(t, &fakeStackChecker{conflicts: true})

	b, err := os.ReadFile(filepath.Join(a.checkout, ".admiral", "untrusted", "feedback-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Feedback on the ship's PRs: " + wakePR + ", " + wakePR2 + "\n", "conflicts with main as a whole"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("feedback-1.md lacks %q:\n%s", want, b)
		}
	}
	a.wokenOnlyOnce(t)
}

func TestABaseConflictSeenClearByTheStackCheckWakesTheShipAgainWhenItReturns(t *testing.T) {
	t.Parallel()
	a := newAnswerRig(t, 3)
	ck := &fakeStackChecker{conflicts: true}
	a.wokenForTheBase(t, ck)

	ck.set(false, nil)
	a.s.PollMoored(context.Background())
	ck.set(true, nil)
	a.polls()

	argv, _ := a.started(t, 2)
	if got, want := prompt(argv), "/commodore resume run-7 feedback round 2 on "+wakePR2; got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
}

func TestAStackCheckThatCannotRunDoesNotMakeAStandingBaseConflictNewAgain(t *testing.T) {
	t.Parallel()
	a := newAnswerRig(t, 3)
	ck := &fakeStackChecker{conflicts: true}
	a.wokenForTheBase(t, ck)

	ck.set(false, errors.New("fetch failed"))
	a.s.PollMoored(context.Background())
	ck.set(true, nil)

	a.wokenOnlyOnce(t)
}
