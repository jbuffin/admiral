package ships

// A ship that resumes a build takes on the PRs the earlier ships of that build left open.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

const (
	prEight  = "https://github.com/acme/widgets/pull/8"
	prTen    = "https://github.com/acme/widgets/pull/10"
	prTwelve = "https://github.com/acme/widgets/pull/12"

	resumeRun7 = "resume run-7\n\nThis continues a build."
)

type resumeRig struct {
	*wakeRig
	gh         *pollGitHub
	candidates map[string][]string // by session
	base       time.Time           // the first ship's launch, an hour back so no two launches share a second
}

func newResumeRig(t *testing.T) *resumeRig {
	t.Helper()
	r := &resumeRig{wakeRig: newWakeRig(t, 0), candidates: map[string][]string{}, base: time.Now().Add(-time.Hour).UTC().Truncate(time.Second)}
	r.gh = r.polling()
	r.gh.exitCheck = true
	r.s.Candidates = func(session string) []string { return r.candidates[session] }
	return r
}

// mine answers a PR the fleet's gh user opened at the offset from the first ship's launch.
func (r *resumeRig) mine(url, stateName string, after time.Duration) {
	r.gh.set(url, moor.Status{State: stateName, Author: viewer, Viewer: viewer, CreatedAt: r.base.Add(after)})
}

func viaCommodore(text string, issues ...string) func(*launcher.Request) {
	return func(q *launcher.Request) {
		q.Skill, q.Prompt, q.Text, q.Issues = launcher.Skill{Kind: "commodore"}, "", text, issues
	}
}

func (r *resumeRig) launch(t *testing.T, text string, issues ...string) Ship {
	t.Helper()
	return r.mustLaunch(t, viaCommodore(text, issues...))
}

// launchAt launches a ship as if at the given time, by the server's clock and the ship's own option.
func (r *resumeRig) launchAt(t *testing.T, at time.Time, text string, issues ...string) Ship {
	t.Helper()
	r.s.launchNow = func() time.Time { return at }
	sh := r.launch(t, text, issues...)
	r.s.launchNow = nil
	r.setOption(t, sh.Session, "launched", at.Format(time.RFC3339))
	return sh
}

func (r *resumeRig) setOption(t *testing.T, session, name, value string, flags ...string) {
	t.Helper()
	args := append([]string{"-S", r.s.Launcher.Socket, "set-option"}, flags...)
	args = append(args, "-t", session, "@admiral-"+name, value)
	if out, err := exec.Command(r.s.Launcher.Tmux, args...).CombinedOutput(); err != nil {
		t.Fatalf("set @admiral-%s: %v: %s", name, err, out)
	}
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (r *resumeRig) poll() { r.s.PollMoored(context.Background()) }

func (r *resumeRig) prs(sh Ship) []string {
	for _, got := range r.s.List() {
		if got.Session == sh.Session {
			urls := prURLs(got.PRs)
			slices.Sort(urls)
			return urls
		}
	}
	return nil
}

func (r *resumeRig) wantPRs(t *testing.T, sh Ship, when string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := r.prs(sh); !slices.Equal(got, want) {
		t.Fatalf("%s: prs = %v, want %v", when, got, want)
	}
}

// opens has the running ship print the URLs, each a PR it opened just now, and polls until it carries them.
func (r *resumeRig) opens(t *testing.T, sh Ship, urls ...string) {
	t.Helper()
	r.started(t, 1) // before anything ends it, so the harnesses number in launch order
	for _, u := range urls {
		r.mine(u, "OPEN", time.Minute)
	}
	r.candidates[sh.Session] = urls
	r.poll()
	r.wantPRs(t, sh, "the ship that opened them", slices.Clone(urls)...)
}

// loseShip ends the ship's session behind Admiral's back, which leaves the ship lost.
func (r *resumeRig) loseShip(t *testing.T, sh Ship) {
	t.Helper()
	r.s.keep() // seen running, so no longer just launched
	r.kill(t, sh.Session)
	r.s.checkLaunches(context.Background())
	delete(r.candidates, sh.Session)
	if got, ok := r.listed(sh.Session); !ok || got.Status != StatusLost {
		t.Fatalf("%s is listed %v as %q, want lost", sh.Session, ok, got.Status)
	}
}

func (r *resumeRig) dismiss(t *testing.T, sh Ship) {
	t.Helper()
	if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s, want 200", rec.Code, rec.Body)
	}
}

// gone ends the ship for good, without a report: its session is lost and the engineer dismisses it.
func (r *resumeRig) gone(t *testing.T, sh Ship) {
	t.Helper()
	r.loseShip(t, sh)
	r.dismiss(t, sh)
}

// anchor has the harness exit with an error, which leaves the session listed.
func (r *resumeRig) anchor(t *testing.T, sh Ship) {
	t.Helper()
	exit := filepath.Join(r.rec, "exit")
	if err := os.WriteFile(exit, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the ship's pane to die", func() bool {
		_ = r.s.Host.Sync(context.Background())
		return slices.ContainsFunc(r.s.sessions(), func(s sessionhost.Session) bool { return s.Name == sh.Session && s.PaneDead })
	})
	if err := os.Remove(exit); err != nil { // the next ship's harness reads the same file
		t.Fatal(err)
	}
	r.s.keep()
	delete(r.candidates, sh.Session)
}

func TestAResumedShipShowsThePRAnEarlierShipLeftOpen(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		end    func(*resumeRig, *testing.T, Ship)
		anyway bool // the ended ship is still listed and holds the issues
	}{
		{"the earlier ship is anchored", (*resumeRig).anchor, true},
		{"the earlier ship was lost and dismissed", (*resumeRig).gone, false},
		{"the engineer stopped the earlier ship", func(r *resumeRig, t *testing.T, sh Ship) {
			r.stopShip(t, sh.Session)
			delete(r.candidates, sh.Session)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newResumeRig(t)
			first := r.launchAt(t, r.base, "build the issues", keyIssueA)
			r.opens(t, first, prSeven)
			c.end(r, t, first)

			second := r.mustLaunch(t, func(q *launcher.Request) {
				viaCommodore(resumeRun7, keyIssueA)(q)
				q.Anyway = c.anyway
			})
			r.poll()
			r.wantPRs(t, second, "the resumed ship while it runs", prSeven)
		})
	}
}

func TestAResumedShipMoorsWithTheInheritedPR(t *testing.T) {
	t.Parallel()
	report := func(t *testing.T, r *resumeRig) {
		_, env := r.started(t, 2)
		if err := os.WriteFile(reportPath(env), []byte(`{"version":2,"result":"done","why":"w","prs":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		moor func(*testing.T, *resumeRig, Ship)
	}{
		{"automatically at the end of its turn", func(t *testing.T, r *resumeRig, sh Ship) {
			r.finishTurn(t, sh, 2)
		}},
		{"by hand", func(t *testing.T, r *resumeRig, sh Ship) {
			mux := http.NewServeMux()
			r.s.Routes(mux)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ships/"+sh.Session+"/return", strings.NewReader(`{"moor":true}`)))
			if rec.Code != http.StatusOK {
				t.Fatalf("return with moor = %d %s, want 200", rec.Code, rec.Body)
			}
		}},
		{"on a done report as its harness exits", func(t *testing.T, r *resumeRig, sh Ship) {
			report(t, r)
			r.exit(t, "0")
			waitUntil(t, "the ship to leave its pane", func() bool {
				_ = r.s.Host.Sync(context.Background())
				return !slices.ContainsFunc(r.s.sessions(), func(s sessionhost.Session) bool { return s.Name == sh.Session })
			})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newResumeRig(t)
			first := r.launchAt(t, r.base, "build the issues", keyIssueA)
			r.opens(t, first, prSeven)
			r.gone(t, first)
			second := r.launch(t, resumeRun7, keyIssueA)
			r.poll()
			r.wantPRs(t, second, "the resumed ship while it runs", prSeven)

			c.moor(t, r, second)

			r.wantMoored(t, second, prSeven)
		})
	}
}

func TestAThirdShipOfARunTakesThePRFromTheSecond(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.gone(t, first)
	second := r.launchAt(t, r.base.Add(10*time.Minute), resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "the second ship", prSeven)
	r.gone(t, second)

	// A wider issue set than the first ship's, so only the run's name can match.
	third := r.launch(t, resumeRun7, keyIssueA, keyIssueB)
	r.poll()
	r.wantPRs(t, third, "the third ship", prSeven)
}

// A lost ship can still be resumed, so its PRs are not free to take.
func TestAResumedShipTakesALostShipsPROnlyOnceItIsDismissed(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.loseShip(t, first)

	second := r.launchAnywayAt(t, r.base.Add(10*time.Minute), resumeRun7, keyIssueA)
	r.poll()
	r.s.keep()
	r.poll()
	r.wantPRs(t, second, "while the earlier ship is lost")

	r.dismiss(t, first)
	r.poll()
	r.wantPRs(t, second, "once the lost ship is dismissed", prSeven)
}

func TestAResumedShipLeavesAPRThatALostShipWasLaunchedOn(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.anchor(t, first)
	onIt := r.mustLaunch(t, viaCommodore("look at "+prSeven))
	r.poll()
	r.wantPRs(t, onIt, "the ship launched on the PR", prSeven)
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.s.checkLaunches(context.Background())
	r.loseShip(t, onIt)

	second := r.launchAnywayAt(t, r.base.Add(10*time.Minute), resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "while the ship on the PR is lost")

	r.dismiss(t, onIt)
	r.poll()
	r.wantPRs(t, second, "once that ship is dismissed", prSeven)
}

func TestAResumedShipTakesAPRThatAnAnchoredShipWasLaunchedOn(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.anchor(t, first)
	onIt := r.mustLaunch(t, viaCommodore("look at "+prSeven))
	r.poll()
	r.wantPRs(t, onIt, "the ship launched on the PR", prSeven)
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.s.checkLaunches(context.Background())
	r.anchor(t, onIt)

	second := r.launchAnywayAt(t, r.base.Add(10*time.Minute), resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "while the ship on the PR is anchored", prSeven)
}

func TestALostShipKeepsItsFirstLaunchWhileTheLaunchRecordsCannotBeRead(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	sh := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.loseShip(t, sh)
	dir := filepath.Join(r.home, "launched")
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	r.s.keep()

	if _, ok := r.s.State.FirstLaunch(sh.Session); !ok {
		t.Error("the lost ship's first launch is forgotten")
	}
}

func TestAResumedShipLeavesThePROfAShipWhoseOwnResumeFailed(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	r.s.Host = unkillableHost{r.s.Host, &stuck}
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.writeTranscript(t, first)
	r.loseShip(t, first)
	r.mustResume(t, first.Session)
	r.started(t, 2)
	r.anchor(t, first)

	second := r.launchAnywayAt(t, r.base.Add(10*time.Minute), resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "before a pass has judged the failed Resume")

	r.s.observe(context.Background())
	if got, ok := r.listed(first.Session); !ok || got.Status != StatusLost {
		t.Fatalf("%s is listed %v as %q, want lost", first.Session, ok, got.Status)
	}
	r.poll()
	r.wantPRs(t, second, "while the failed Resume's session is still open")
}

func TestALostShipResumedUnderItsOwnSessionStillInheritsItsBuildsPR(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	second := r.launchAnywayAt(t, r.base.Add(10*time.Minute), resumeRun7, keyIssueA)
	r.started(t, 2)
	r.writeTranscript(t, second)
	r.loseShip(t, second)
	r.gone(t, first)

	r.mustResume(t, second.Session)
	r.poll()

	r.wantPRs(t, second, "the lost ship once resumed", prSeven)
}

func TestAShipOfAnotherBuildInheritsNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                  string
		first                 string
		other                 func(*launcher.Request)
		resumesTheFirstShipAs string
	}{
		{"the same issues without a resume", "build the issues", viaCommodore("build the issues", keyIssueA), resumeRun7},
		{"a resume of another run", resumeRun7, viaCommodore("resume run-8", keyIssueA), resumeRun7},
		{"a resume with other issues and no run in common", "build the issues", viaCommodore(resumeRun7, keyIssueB), resumeRun7},
		{"another fleet", resumeRun7, func(q *launcher.Request) {
			viaCommodore(resumeRun7, keyIssueA)(q)
			q.Fleet = "home"
		}, resumeRun7},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newResumeRig(t)
			first := r.launchAt(t, r.base, c.first, keyIssueA)
			r.opens(t, first, prSeven)
			r.gone(t, first)

			other := r.mustLaunch(t, c.other)
			r.poll()
			r.wantPRs(t, other, "the ship of another build")
			r.gone(t, other)

			// The control: the PR was there to take.
			resumed := r.launch(t, c.resumesTheFirstShipAs, keyIssueA)
			r.poll()
			r.wantPRs(t, resumed, "a resume of the first ship's build", prSeven)
		})
	}
}

func TestAResumedShipDoesNotTakeAPRThatWasOnlyPrinted(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.mine(prSeven, "OPEN", time.Minute)
	r.mine(prEight, "OPEN", -time.Hour)
	r.mine(prTen, "OPEN", -time.Hour)
	r.candidates[first.Session] = []string{prSeven, prEight}
	r.poll()
	r.wantPRs(t, first, "the earlier ship", prSeven)
	r.gone(t, first)

	second := r.launch(t, resumeRun7, keyIssueA)
	r.candidates[second.Session] = []string{prTen}
	r.poll()
	r.wantPRs(t, second, "the resumed ship", prSeven)
}

func TestAResumedShipTakesOnlyOpenPRsGitHubConfirmedAndNoOtherShipHolds(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven, prNine, prTen, prEleven, prTwelve)
	r.mine(prEight, "OPEN", time.Minute)
	r.setOption(t, first.Session, "prs", strings.Join([]string{prSeven, prNine, prTen, prEleven, prTwelve, prEight}, ","))
	r.poll()
	r.wantPRs(t, first, "with a PR the ship wrote into its own option", prSeven, prNine, prTen, prEleven, prTwelve, prEight)
	r.gone(t, first)

	r.mine(prNine, "MERGED", time.Minute)
	r.mine(prTen, "CLOSED", time.Minute)
	running := r.launch(t, "something else")
	r.setOption(t, running.Session, "prs", prEleven)
	if err := moor.Write(r.home, moor.Record{Name: "Holder", Session: "holder", Fleet: "work", Harness: "claude",
		Checkout: r.checkout, PRs: []string{prTwelve}, MooredAt: time.Now().UTC().Truncate(time.Second)}); err != nil {
		t.Fatal(err)
	}
	r.s.mooredMu.Lock()
	r.s.mooredLoaded = false
	r.s.mooredMu.Unlock()

	second := r.launch(t, resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, running, "the running holder", prEleven)
	r.wantPRs(t, second, "the resumed ship", prSeven)
}

// restart is Admiral stopping and starting over the same home.
func (r *resumeRig) restart(t *testing.T) {
	t.Helper()
	if err := r.s.State.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(r.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	again := r.restarted()
	again.State, again.GitHub, again.Candidates = st, r.s.GitHub, r.s.Candidates
	t.Cleanup(again.settleWG.Wait)
	r.s = again
}

// finishTurn writes the ship's done report, ends its turn and lets auto-moor run.
func (r *resumeRig) finishTurn(t *testing.T, sh Ship, started int) {
	t.Helper()
	_, env := r.started(t, started)
	if err := os.WriteFile(reportPath(env), []byte(`{"version":2,"result":"done","why":"w","prs":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r.setOption(t, sh.Session, "state", "needs_you", "-p")
	r.setOption(t, sh.Session, "reason", "stop", "-p")
	r.s.refreshOpenPRs(r.ctx)
	r.s.settleWG.Wait()
	r.s.autoMoor(r.ctx)
	r.s.settleWG.Wait()
}

func (r *resumeRig) wantMoored(t *testing.T, sh Ship, want ...string) {
	t.Helper()
	recs, err := moor.List(r.home)
	if err != nil || len(recs) != 1 || recs[0].Session != sh.Session || !slices.Equal(recs[0].PRs, want) {
		t.Fatalf("moored records = %+v, %v; want %s with %v", recs, err, sh.Session, want)
	}
}

// asked counts the GitHub queries that named the PR.
func (r *resumeRig) asked(url string) int {
	r.gh.mu.Lock()
	defer r.gh.mu.Unlock()
	n := 0
	for _, call := range r.gh.calls {
		if slices.Contains(call, url) {
			n++
		}
	}
	return n
}

func (r *resumeRig) records(session string) []state.BuildRecord {
	out := r.s.State.BuildRecords()
	return slices.DeleteFunc(out, func(b state.BuildRecord) bool { return b.Session != session })
}

func TestAResumedShipTakesThePRAfterAnAdmiralRestart(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.gone(t, first)

	r.restart(t)

	second := r.launch(t, resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "the resumed ship", prSeven)
}

func TestAResumedShipTakesAPRAtTheNextPollWhenGitHubDidNotAnswer(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.gone(t, first)
	second := r.launch(t, resumeRun7, keyIssueA)

	unanswered := func(urls ...string) {
		r.gh.mu.Lock()
		defer r.gh.mu.Unlock()
		r.gh.un = urls
	}
	unanswered(prSeven)
	r.poll()
	r.wantPRs(t, second, "while GitHub does not answer")
	unanswered()
	r.poll()
	r.wantPRs(t, second, "at the next poll", prSeven)
}

func TestAResumedShipTakesAPRItPrintedBeforeTheEarlierShipEnded(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)

	second := r.mustLaunch(t, func(q *launcher.Request) {
		viaCommodore(resumeRun7, keyIssueA)(q)
		q.Anyway = true
	})
	r.candidates[second.Session] = []string{prSeven}
	r.poll()
	r.wantPRs(t, second, "while the earlier ship runs")

	r.stopShip(t, first.Session)
	delete(r.candidates, first.Session)
	r.poll()
	r.wantPRs(t, second, "once the earlier ship is over", prSeven)
}

func TestAResumedShipDoesNotTakeAPROlderThanTheEarlierShipsLaunch(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.setOption(t, first.Session, "launched", r.base.Add(-2*time.Hour).Format(time.RFC3339))
	r.mine(prSeven, "OPEN", time.Minute)
	r.mine(prEight, "OPEN", -time.Hour)
	r.candidates[first.Session] = []string{prSeven, prEight}
	r.poll()
	r.wantPRs(t, first, "the ship that rewrote its launch time", prSeven, prEight)
	r.gone(t, first)

	second := r.launch(t, resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "the resumed ship", prSeven)
}

// launchAnywayAt is launchAt for a ship whose issues another ship still holds.
func (r *resumeRig) launchAnywayAt(t *testing.T, at time.Time, text string, issues ...string) Ship {
	t.Helper()
	r.s.launchNow = func() time.Time { return at }
	sh := r.mustLaunch(t, func(q *launcher.Request) {
		viaCommodore(text, issues...)(q)
		q.Anyway = true
	})
	r.s.launchNow = nil
	r.setOption(t, sh.Session, "launched", at.Format(time.RFC3339))
	return sh
}

// unreadHost is a host that has not read all its servers until all is set.
type unreadHost struct {
	sessionhost.SessionHost
	all *atomic.Bool
}

func (h unreadHost) ReadAll() bool { return h.all.Load() }

func TestAResumedShipTakesNothingUntilEveryShipHasBeenRead(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.gone(t, first)
	second := r.launch(t, resumeRun7, keyIssueA)
	all := &atomic.Bool{}
	r.s.Host = unreadHost{SessionHost: r.s.Host, all: all}

	r.poll()
	r.wantPRs(t, second, "while ships are unread")
	all.Store(true)
	r.poll()
	r.wantPRs(t, second, "once every ship is read", prSeven)
}

func TestAResumedShipRecordsAPRItAlreadyCarriedFromItsLaunchText(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	second := r.launchAnywayAt(t, r.base.Add(10*time.Minute), resumeRun7+"\n\nIts PR: "+prSeven, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "carried from the text while the earlier ship runs", prSeven)
	r.gone(t, first)
	r.poll()
	r.gone(t, second)

	// A wider issue set than the first ship's, so only the second ship's record can be matched.
	third := r.launch(t, resumeRun7, keyIssueA, keyIssueB)
	r.poll()
	r.wantPRs(t, third, "the third ship", prSeven)
}

func TestAResumedShipMoorsWithAnInheritedPRAfterAnAdmiralRestart(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.gone(t, first)
	second := r.launch(t, resumeRun7, keyIssueA)
	r.poll()
	r.wantPRs(t, second, "before the restart", prSeven)

	r.restart(t)
	r.poll()
	r.finishTurn(t, second, 2)
	r.wantMoored(t, second, prSeven)
}

func TestAResumedShipTakesNoPRAnotherResumedShipHolds(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.gone(t, first)
	second := r.launch(t, resumeRun7, keyIssueA)
	third := r.launchAnywayAt(t, r.base.Add(10*time.Minute), resumeRun7, keyIssueA)

	for range 2 {
		r.poll()
		if got := slices.Concat(r.prs(second), r.prs(third)); !slices.Equal(got, []string{prSeven}) {
			t.Fatalf("the two resumed ships carry %v between them, want [%s]", got, prSeven)
		}
	}
}

func TestAResumedShipAsksAboutEveryEarlierPRInTurn(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	var urls []string
	for n := range maxFreshPerPoll + 5 {
		urls = append(urls, fmt.Sprintf("https://github.com/acme/widgets/pull/%d", 100+n))
	}
	merged, last := urls[0], urls[len(urls)-1]
	for _, u := range urls {
		r.mine(u, "CLOSED", time.Minute)
	}
	r.mine(merged, "MERGED", time.Minute)
	r.mine(last, "OPEN", time.Minute)
	if err := r.s.State.SetBuildRecord(state.BuildRecord{Session: "earlier", Launched: r.base, Fleet: "work",
		SkillKind: "commodore", Run: "run-7", PRs: urls, Updated: time.Now()}); err != nil {
		t.Fatal(err)
	}
	second := r.launch(t, resumeRun7, keyIssueA)

	r.poll()
	r.wantPRs(t, second, "after one poll")
	if got := r.asked(last); got != 0 {
		t.Fatalf("the PR past the cap was asked about %d times in the first poll, want 0", got)
	}
	r.poll()
	r.wantPRs(t, second, "after two polls", last)
	if got := r.asked(merged); got != 1 {
		t.Fatalf("the merged PR was asked about %d times, want 1", got)
	}
}

func TestAResumedShipIsPolledAsSoonAsItLaunches(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	kick := r.s.kickChan()
	kicked := func() bool {
		select {
		case <-kick:
			return true
		default:
			return false
		}
	}
	r.launch(t, "something else")
	if kicked() {
		t.Fatal("a launch that resumes nothing and names no PR asked for a poll")
	}
	r.launch(t, resumeRun7, keyIssueA)
	if !kicked() {
		t.Fatal("a resumed launch asked for no poll")
	}
}

func TestARunningShipKeepsItsBuildRecordWhileAGoneShipsOldOneIsPruned(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	sh := r.launch(t, "build the issues", keyIssueA)
	old := time.Now().Add(-31 * 24 * time.Hour).UTC().Truncate(time.Second)
	live := r.records(sh.Session)
	if len(live) != 1 {
		t.Fatalf("records of the launched ship = %+v, want one", live)
	}
	live[0].PRs, live[0].Updated = []string{prSeven}, old
	gone := live[0]
	gone.Session = "gone"
	for _, b := range []state.BuildRecord{live[0], gone} {
		if err := r.s.State.SetBuildRecord(b); err != nil {
			t.Fatal(err)
		}
	}

	r.s.keep()

	if got := r.records("gone"); len(got) != 0 {
		t.Errorf("the gone ship's month-old record stayed: %+v", got)
	}
	if got := r.records(sh.Session); len(got) != 1 {
		t.Errorf("the running ship's records = %+v, want one", got)
	}
}

func TestARunningShipThatRewroteItsFleetRecordsNoPR(t *testing.T) {
	t.Parallel()
	const elsewhere = "https://github.com/elsewhere/tools/pull/3"
	r := newResumeRig(t)
	r.s.Launcher.Config().Fleets[1].Owners = []string{"elsewhere"}
	sh := r.launch(t, "build the issues", keyIssueA)
	r.setOption(t, sh.Session, "fleet", "home")
	r.mine(elsewhere, "OPEN", 2*time.Hour)
	r.candidates[sh.Session] = []string{elsewhere}

	r.poll()

	r.wantPRs(t, sh, "polled as the other fleet", elsewhere)
	if got := r.records(sh.Session); len(got) != 1 || len(got[0].PRs) != 0 {
		t.Errorf("records = %+v, want one with no PRs", got)
	}
}
