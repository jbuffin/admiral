// A done ship resolves its own PRs' conflicts before it moors.
package ships

import (
	"encoding/json"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

func conflictingStatus() moor.Status {
	st := readyStatus()
	st.Mergeable, st.MergeState = "CONFLICTING", "DIRTY"
	return st
}

// typed is the pane's whole text, empty once the session is gone.
func (r *liveRig) typed() string {
	out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "capture-pane", "-p", "-J", "-S", "-", "-t", "saltpaw").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func (r *liveRig) tmuxSet(t *testing.T, args ...string) {
	t.Helper()
	all := append([]string{"-S", r.s.Launcher.Socket, "set-option"}, args...)
	if out, err := exec.Command(r.s.Launcher.Tmux, all...).CombinedOutput(); err != nil {
		t.Fatalf("tmux set-option %v: %v: %s", args, err, out)
	}
}

// stop ends the turn as the Stop hook does, with a stop id of its own.
func (r *liveRig) stop(t *testing.T) {
	t.Helper()
	r.tmuxSet(t, "-p", "-t", "saltpaw", "@admiral-"+sessionhost.OptStopID, sessionhost.NewStopID())
	r.turn(t, "needs_you", "stop")
}

// anotherTurn lets the server see the ship working before it stops again.
func (r *liveRig) anotherTurn(t *testing.T) {
	t.Helper()
	r.turn(t, "working", "")
	holdsFor(t, settleHold(), "the ship left the live list while it was working", func() bool { return r.live(t) })
	r.stop(t)
}

// done runs the service over a working ship whose done report lists prs, and returns once GitHub confirmed them.
func (r *liveRig) done(t *testing.T, prs ...string) {
	t.Helper()
	tmuxtest.Go(t, r.s.Run)
	r.turn(t, "working", "")
	r.writeReport(t, "done", prs...)
	r.confirmed(t, len(prs))
}

func (r *liveRig) confirmed(t *testing.T, n int) {
	t.Helper()
	waitUntil(t, "GitHub to confirm the PRs", func() bool { s, _, _ := r.wire(t); return len(s.OpenPRs) == n })
}

// prompted waits for the PR's URL to appear in the pane more than after times, and returns how often it does.
func (r *liveRig) prompted(t *testing.T, url string, after int) (n int) {
	t.Helper()
	waitUntil(t, "the resolve prompt at the ship's prompt", func() bool {
		if _, err := os.Stat(r.mooredFile()); err == nil {
			t.Fatal("the ship moored without the resolve prompt")
		}
		n = strings.Count(r.typed(), url)
		return n > after
	})
	return n
}

func (r *liveRig) staysLive(t *testing.T, msg string) {
	t.Helper()
	holdsFor(t, settleHold(), msg, func() bool {
		_, err := os.Stat(r.mooredFile())
		return err != nil && r.live(t)
	})
}

func TestADoneShipWithAConflictingPRIsPromptedAndNotMoored(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.gh.pollGitHub.set(livePR7, conflictingStatus())
	r.done(t, livePR7)

	r.stop(t)

	r.prompted(t, livePR7, 0)
	r.staysLive(t, "the ship moored on the stop it was just prompted at")
	if got := strings.ToLower(r.typed()); !strings.Contains(got, "conflict") {
		t.Errorf("pane = %q, want the prompt to say the PR conflicts", got)
	}
}

func TestAPromptedShipMoorsOnceItsPRIsMergeableAndItStopsAgain(t *testing.T) {
	t.Parallel()
	for name, rewrite := range map[string]bool{"with a fresh report": true, "with the report unchanged": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newLiveRig(t, false)
			r.gh.pollGitHub.set(livePR7, conflictingStatus())
			r.done(t, livePR7)
			r.stop(t)
			r.prompted(t, livePR7, 0)

			r.gh.pollGitHub.set(livePR7, readyStatus())
			r.turn(t, "working", "")
			if rewrite {
				r.writeReport(t, "done", livePR7)
				r.confirmed(t, 1)
			}
			r.anotherTurn(t)

			r.waitMoored(t)
			r.wantMooredLog(t)
		})
	}
}

func TestAShipThatStillConflictsIsPromptedTwiceThenMoored(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.gh.pollGitHub.set(livePR7, conflictingStatus())
	r.done(t, livePR7)
	r.stop(t)
	first := r.prompted(t, livePR7, 0)

	r.anotherTurn(t)
	r.prompted(t, livePR7, first)
	r.staysLive(t, "the ship moored on its second prompt's stop")
	r.anotherTurn(t)

	r.waitMoored(t)
	r.wantMooredLog(t)
}

func TestANewLaunchOfTheShipStartsItsPromptCountAgain(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.gh.pollGitHub.set(livePR7, conflictingStatus())
	r.done(t, livePR7)
	r.stop(t)
	first := r.prompted(t, livePR7, 0)
	r.anotherTurn(t)
	second := r.prompted(t, livePR7, first)

	// A wake is a new launch of the session, told apart by this option.
	if err := r.s.setSessionOptions(r.ctx, "saltpaw", map[string]string{"launched": "2027-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	r.anotherTurn(t)

	r.prompted(t, livePR7, second)
	r.staysLive(t, "a new launch moored instead of being prompted")
}

func TestAShipWhosePRGitHubHasNotComputedYetIsReadAgainAndPromptedOnAConflict(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.s.MoorRetry = time.Minute
	unknown := readyStatus()
	unknown.Mergeable, unknown.MergeState = "UNKNOWN", "UNKNOWN"
	r.gh.pollGitHub.set(livePR7, unknown)
	r.done(t, livePR7)
	before := len(r.gh.callLog())

	r.stop(t)
	waitUntil(t, "the PR to be read at the stop", func() bool {
		if _, err := os.Stat(r.mooredFile()); err == nil {
			t.Fatal("the ship moored while GitHub had not said whether its PR conflicts")
		}
		return len(r.gh.callLog()) > before
	})
	r.gh.pollGitHub.set(livePR7, conflictingStatus())

	r.prompted(t, livePR7, 0)
}

func TestAShipWhosePRStaysUnknownPastTheRetryWindowMoors(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.s.MoorRetry = 300 * time.Millisecond
	unknown := readyStatus()
	unknown.Mergeable, unknown.MergeState = "UNKNOWN", "UNKNOWN"
	r.gh.pollGitHub.set(livePR7, unknown)
	r.done(t, livePR7)

	r.stop(t)

	r.waitMoored(t)
}

func TestADoneShipWhoseStackConflictsWithItsBaseAsAWholeIsPrompted(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.s.StackChecker = &fakeStackChecker{conflicts: true}
	r.gh.pollGitHub.set(livePR7, readyAt("h7"))
	r.gh.pollGitHub.set(livePR9, readyAt("top-1"))
	r.gh.mu.Lock()
	r.gh.detail = stackedDetails(2)
	r.gh.mu.Unlock()
	r.done(t, livePR7, livePR9)

	r.stop(t)

	r.prompted(t, livePR9, 0)
	got := r.typed()
	for _, want := range []string{livePR7, "main", "rebase"} {
		if !strings.Contains(got, want) {
			t.Errorf("pane = %q, want the prompt to hold %q", got, want)
		}
	}
}

// reviews waits for the ship to list url as a PR it reviews.
func (r *liveRig) reviews(t *testing.T, url string) {
	t.Helper()
	waitUntil(t, "the ship to list "+url+" as reviewed", func() bool {
		_, raw, _ := r.wire(t)
		var prs []struct {
			URL       string
			Reviewing bool
		}
		_ = json.Unmarshal(raw["prs"], &prs)
		return slices.ContainsFunc(prs, func(p struct {
			URL       string
			Reviewing bool
		}) bool {
			return p.URL == url && p.Reviewing
		})
	})
}

func ownUnit(state string) moor.Status {
	st := readyStatus()
	st.Contexts = []moor.CheckContext{
		{Kind: "CheckRun", Name: "lint", State: "SUCCESS", AppSlug: "github-actions", HasWorkflowRun: true},
		{Kind: "CheckRun", Name: "unit", State: state, AppSlug: "github-actions", HasWorkflowRun: true},
	}
	return st
}

func TestADoneShipWhoseOwnChecksFailOrStillRunIsPromptedAndNotMoored(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		state, says string
	}{
		"still running": {"", "still running"},
		"failing":       {"FAILURE", "failing"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newLiveRig(t, false)
			r.gh.pollGitHub.set(livePR7, ownUnit(c.state))
			r.done(t, livePR7)

			r.stop(t)

			r.prompted(t, livePR7, 0)
			r.staysLive(t, "the ship moored on the stop it was just prompted at")
			if got := r.typed(); !strings.Contains(got, c.says) || !strings.Contains(got, "--watch") {
				t.Errorf("pane = %q, want the prompt to say the checks are %s and to wait for them", got, c.says)
			}
		})
	}
}

func TestAShipPromptedAboutItsChecksMoorsOnceTheyPassAndItStopsAgain(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.gh.pollGitHub.set(livePR7, ownUnit(""))
	r.done(t, livePR7)
	r.stop(t)
	r.prompted(t, livePR7, 0)

	r.gh.pollGitHub.set(livePR7, ownUnit("SUCCESS"))
	r.anotherTurn(t)

	r.waitMoored(t)
	r.wantMooredLog(t)
}

func TestADoneShipIsNotHeldBackByWhatIsNoProblemOfItsOwn(t *testing.T) {
	t.Parallel()
	behind := readyStatus()
	behind.MergeState, behind.StrictBase = "BEHIND", true
	for name, c := range map[string]struct {
		own      moor.Status
		reviewed bool // the ship also carries a conflicting PR it reviews
	}{
		"behind a strict base":  {own: behind},
		"its checks passed":     {own: ownUnit("SUCCESS")},
		"a PR the ship reviews": {own: readyStatus(), reviewed: true},
		"another app's check runs": {own: func() moor.Status {
			st := readyStatus()
			st.Contexts = []moor.CheckContext{{Kind: "CheckRun", Name: "bot", AppSlug: "some-app"}}
			return st
		}()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newLiveRig(t, false)
			r.gh.pollGitHub.set(livePR7, c.own)
			prs := []string{livePR7}
			if c.reviewed {
				r.gh.pollGitHub.set(livePR9, conflictingStatus())
				if err := r.s.setSessionOptions(r.ctx, "saltpaw", map[string]string{"prs": livePR9, "reviewing": livePR9}); err != nil {
					t.Fatal(err)
				}
				prs = append(prs, livePR9)
			}
			r.done(t, prs...)
			if c.reviewed {
				r.reviews(t, livePR9)
			}

			r.stop(t)

			r.waitMoored(t)
		})
	}
}

func TestStopEndsAShipWhileTheReadBeforeItsMooringIsUnanswered(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.s.MoorRetry = time.Minute
	r.gh.pollGitHub.set(livePR7, readyStatus())
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	r.gh.mu.Lock()
	r.gh.block = block
	r.gh.mu.Unlock()
	r.done(t, livePR7)
	r.stop(t)
	r.staysLive(t, "the ship moored without an answer about its PR")

	stopped := make(chan int, 1)
	go func() { stopped <- r.post("stop", "").Code }()

	var code int
	waitUntil(t, "Stop to answer while the read is unanswered", func() bool {
		select {
		case code = <-stopped:
			return true
		default:
			return false
		}
	})
	if code != 200 {
		t.Errorf("stop = %d, want 200", code)
	}
}

// failTmux makes the service's tmux fail every call of the subcommand, and pass the rest through.
func (r *liveRig) failTmux(t *testing.T, subcommand string) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "tmux")
	body := "#!/bin/sh\ncase \"$*\" in *" + subcommand + "*) exit 1 ;; esac\nexec '" + r.s.Launcher.Tmux + "' \"$@\"\n"
	testexe.Write(t, script, body)
	r.s.Launcher.Tmux = script
	ops, _ := sessionhost.StartAt(script, r.s.Launcher.Socket) // never run: its calls by pane id need no read
	r.s.Host = typingVia{SessionHost: r.s.Host, ops: ops}
}

func TestAShipThatCannotBeTypedIntoIsMooredWithItsConflict(t *testing.T) {
	t.Parallel()
	for name, subcommand := range map[string]string{"the prompt is not pasted": "load-buffer", "the prompt is not submitted": "send-keys"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newLiveRig(t, false)
			r.failTmux(t, subcommand)
			r.gh.pollGitHub.set(livePR7, conflictingStatus())
			r.done(t, livePR7)

			r.stop(t)

			r.waitMoored(t)
		})
	}
}

func TestAShipThatStartsATurnWhileItsMooringIsReadStaysLive(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.s.MoorRetry = time.Minute
	block := make(chan struct{})
	release := sync.OnceFunc(func() { close(block) })
	t.Cleanup(release)
	r.gh.mu.Lock()
	r.gh.block = block
	r.gh.mu.Unlock()
	r.done(t, livePR7)
	r.stop(t)
	r.staysLive(t, "the ship moored without an answer about its PR")
	r.turn(t, "working", "")
	waitUntil(t, "the ship to be seen working", func() bool { s, _, _ := r.wire(t); return s.Status == StatusUnderway })

	release()

	r.staysLive(t, "the ship moored in the middle of a turn")
}

func TestAShipWithNoStopIDIsMooredRatherThanPrompted(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	r.gh.pollGitHub.set(livePR7, conflictingStatus())
	r.done(t, livePR7)

	// No stop id means no later stop could be told from this one.
	r.turn(t, "needs_you", "stop")

	r.waitMoored(t)
}

func TestTheResolvePromptLeavesOutAPRThatMergedSinceTheReport(t *testing.T) {
	t.Parallel()
	r := newLiveRig(t, false)
	merged := readyStatus()
	merged.State = "MERGED"
	r.gh.pollGitHub.set(livePR7, merged)
	r.gh.pollGitHub.set(livePR9, conflictingStatus())
	r.done(t, livePR7, livePR9)

	r.stop(t)

	r.prompted(t, livePR9, 0)
	if got := r.typed(); strings.Contains(got, livePR7) {
		t.Errorf("pane = %q, want no word of the merged %s", got, livePR7)
	}
}
