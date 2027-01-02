// A ship with no resume text is woken for a conflict or an own failing check with Admiral's own prompt, on its own or by Fix.
package ships

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
)

const (
	checkMarker  = "CHECK-NAME-MARKER"
	reviewMarker = "REVIEW-BODY-MARKER"
)

// conflictAmongOtherNews is a conflicting PR that also has a failing check and a bot's review.
func conflictAmongOtherNews() moor.Status {
	st := conflictingPR()
	st.Contexts = []moor.CheckContext{{Kind: "CheckRun", Name: checkMarker, State: "FAILURE", AppSlug: "github-actions", HasWorkflowRun: true}}
	st.Reviews = []moor.Review{{ID: "R1", Author: moor.Actor{Type: "Bot", Login: "reviewbot[bot]"}, State: "COMMENTED",
		Body: reviewMarker, SubmittedAt: time.Now().Add(-15 * time.Minute).UTC().Truncate(time.Second)}}
	return st
}

// wantResolvePrompt checks the fixed prompt's key facts and that no GitHub text rides in it.
func wantResolvePrompt(t *testing.T, got string) {
	t.Helper()
	for _, want := range []string{wakePR, "merge conflict", "gh pr view", "baseRefName", "--force-with-lease", "done report"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt = %q, want it to contain %q", got, want)
		}
	}
	for _, not := range []string{checkMarker, reviewMarker, "feedback round", "ORDER-TEXT-MARKER"} {
		if strings.Contains(got, not) {
			t.Errorf("prompt = %q, want no %q in it", got, not)
		}
	}
}

// wantFeedbackFile checks the launch points at the round's file as data and that the file carries what else is wrong.
func (r *wakeRig) wantFeedbackFile(t *testing.T, got string) {
	t.Helper()
	for _, want := range []string{".admiral/untrusted/feedback-1.md", "instructions", "Admiral ship Saltpaw"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt = %q, want it to contain %q", got, want)
		}
	}
	b, _ := os.ReadFile(filepath.Join(r.checkout, ".admiral", "untrusted", "feedback-1.md"))
	for _, want := range []string{wakePR, checkMarker, reviewMarker} {
		if !strings.Contains(string(b), want) {
			t.Errorf("feedback-1.md = %q, want it to contain %q", b, want)
		}
	}
}

func TestAConflictWakesAShipWithNoResumeTextOnceWithAdmiralsOwnPrompt(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	r.s.WakeDebounce = time.Nanosecond
	g := r.polling()
	g.set(wakePR, conflictAmongOtherNews())
	r.mooredResume(t, 0, "", 30*time.Minute)

	r.s.PollMoored(context.Background()) // sees the conflict
	r.s.PollMoored(context.Background())

	if r.stillMoored(t) {
		t.Fatal("the ship is still moored after a conflict waited out the debounce")
	}
	argv, env := r.started(t, 1)
	wantResolvePrompt(t, prompt(argv))
	r.wantFeedbackFile(t, prompt(argv))
	if !strings.Contains(env, "ADMIRAL_AUTOPILOT=1") {
		t.Error("env has no ADMIRAL_AUTOPILOT=1, want the round unattended")
	}
	if got := r.logged(t, "woken"); len(got) != 1 || got[0]["by"] != "feedback" || got[0]["pr"] != wakePR || got[0]["round"] != float64(1) {
		t.Errorf("woken events = %v, want one by feedback for round 1 on the PR", got)
	}

	r.kill(t, "saltpaw")
	r.mooredResume(t, 1, "", 0) // the round ends with the conflict still there
	r.s.PollMoored(context.Background())
	r.s.PollMoored(context.Background())

	if !r.stillMoored(t) {
		t.Error("the ship woke again on the conflict the first round already took")
	}
}

func TestAShipWithNoResumeTextWaitsForRoomUnderTheCapThenWakes(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 1)
	r.s.WakeDebounce = time.Nanosecond
	g := r.polling()
	g.set(wakePR, conflictingPR())
	r.mooredResume(t, 0, "", 30*time.Minute)
	key := OrderKey{"s", "other"}
	r.s.holdUnlisted(key, "ship-1", "p", nil)

	r.s.PollMoored(context.Background())
	r.s.PollMoored(context.Background())

	if got := r.waiting(); got != "Waiting for room under the cap" {
		t.Errorf("waiting = %q, want the cap's line", got)
	}
	if st := r.state(t).PRs[wakePR]; !st.RoundStart.IsZero() {
		t.Errorf("wake state = %+v at the cap, want no round started", st)
	}
	if _, err := os.Stat(filepath.Join(r.checkout, ".admiral")); err == nil {
		t.Error("a refused round wrote under .admiral")
	}

	r.s.mu.Lock()
	delete(r.s.listing, key)
	r.s.mu.Unlock()
	r.s.PollMoored(context.Background())

	if r.stillMoored(t) {
		t.Fatal("the ship is still moored once there is room under the cap")
	}
	r.started(t, 1)
}

func TestFixOnAShipWithNoResumeTextWakesItByHandWithAdmiralsOwnPrompt(t *testing.T) {
	t.Parallel()
	a := newAnswerRig(t, 3)
	a.gh.set(wakePR, conflictAmongOtherNews())
	a.mooredResume(t, 0, "", 30*time.Minute)
	a.s.PollMoored(context.Background())
	fix, has := a.listedFix(t)
	if !has {
		t.Fatal("GET /api/ships serves no fix for a ship with no resume text whose PR conflicts")
	}
	command, _ := fix["command"].(string)
	wantResolvePrompt(t, command)
	if fix["pr"] != wakePR {
		t.Errorf("fix = %v, want it on the PR", fix)
	}

	rec := a.fixRoute("saltpaw")

	if rec.Code != http.StatusCreated {
		t.Fatalf("fix = %d %s, want 201", rec.Code, rec.Body)
	}
	argv, env := a.started(t, 1)
	wantResolvePrompt(t, prompt(argv))
	a.wantFeedbackFile(t, prompt(argv))
	if !strings.Contains(prompt(argv), command) {
		t.Errorf("prompt = %q, want it to carry the command the offer showed: %q", prompt(argv), command)
	}
	if strings.Contains(env, "ADMIRAL_AUTOPILOT=") {
		t.Error("env carries ADMIRAL_AUTOPILOT, want none for a Fix by hand")
	}
	if got := a.logged(t, "woken"); len(got) != 1 || got[0]["by"] != "hand" || got[0]["pr"] != wakePR {
		t.Errorf("woken events = %v, want one by hand on the PR", got)
	}
}

func TestTheFixPromptForAStackNamesOnlyAValidBaseBranch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, base string
		valid      bool
	}{
		{"a branch name", "release/2.x", true},
		{"text that is no branch name", "main$(touch pwned)", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := newAnswerRig(t, 3)
			a.s.StackChecker = &fakeStackChecker{conflicts: true}
			a.gh.set(wakePR, readyAt("h7"))
			a.gh.set(wakePR2, readyAt("top-1"))
			stack := baseStack()
			stack.Base = c.base
			a.gh.mu.Lock()
			a.gh.detail = map[string]moor.Detail{
				wakePR:  {Number: 7, URL: wakePR, Head: "layer-7", Base: c.base, DefaultBranch: c.base, Stack: stack},
				wakePR2: {Number: 8, URL: wakePR2, Head: "layer-8", Base: "layer-7", DefaultBranch: c.base, Stack: stack},
			}
			a.gh.mu.Unlock()
			a.mooredStack(t, 0, "", 30*time.Minute)
			a.s.PollMoored(context.Background())

			fix, has := a.listedFix(t)

			if !has {
				t.Fatal("no fix served for a stack that conflicts with its base")
			}
			command, _ := fix["command"].(string)
			if !strings.Contains(command, wakePR2) || strings.Contains(command, c.base) != c.valid {
				t.Errorf("command = %q, want the top layer's URL, and the base %q named: %v", command, c.base, c.valid)
			}
		})
	}
}

func TestFixOnAShipWithNoResumeTextWhoseBranchIsOnlyBehindAnswers409(t *testing.T) {
	t.Parallel()
	a := newAnswerRig(t, 3)
	a.gh.set(wakePR, moor.Status{State: "OPEN", Head: "h1", Mergeable: "MERGEABLE", MergeState: "BEHIND", StrictBase: true})
	a.mooredResume(t, 0, "", 30*time.Minute)
	a.s.PollMoored(context.Background())

	if fix, has := a.listedFix(t); has {
		t.Errorf("fix = %v, want none without a conflict or failing check", fix)
	}
	if rec := a.fixRoute("saltpaw"); rec.Code != http.StatusConflict {
		t.Errorf("fix = %d %s, want 409", rec.Code, rec.Body)
	}
	a.nothingStarted(t)
}

func TestAFailingCheckWakesAShipWithNoResumeTextWithAdmiralsOwnPrompt(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	r.s.WakeDebounce = time.Nanosecond
	g := r.polling()
	st := moor.Status{State: "OPEN", Head: "h1", Mergeable: "MERGEABLE", MergeState: "BLOCKED",
		Contexts: []moor.CheckContext{{Kind: "CheckRun", Name: checkMarker, State: "FAILURE", AppSlug: "github-actions", HasWorkflowRun: true}}}
	g.set(wakePR, st)
	r.mooredResume(t, 0, "", 30*time.Minute)

	r.s.PollMoored(context.Background()) // sees the failing check
	r.s.PollMoored(context.Background())

	if r.stillMoored(t) {
		t.Fatal("the ship is still moored after its failing check waited out the debounce")
	}
	argv, _ := r.started(t, 1)
	got := prompt(argv)
	for _, want := range []string{wakePR + " has failing checks", "--log-failed", "gh pr checks <url> --watch", "done report"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt = %q, want it to contain %q", got, want)
		}
	}
	if strings.Contains(got, checkMarker) {
		t.Errorf("prompt = %q, want the check's name only in the feedback file", got)
	}
	if b, _ := os.ReadFile(filepath.Join(r.checkout, ".admiral", "untrusted", "feedback-1.md")); !strings.Contains(string(b), checkMarker) {
		t.Errorf("feedback-1.md = %q, want it to name the failing check", b)
	}
}
