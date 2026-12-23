package ships

// A ship that resumes a build takes on the PRs the earlier ships of that build left open.

import (
	"context"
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

func commodore(text string, issues ...string) func(*launcher.Request) {
	return func(q *launcher.Request) {
		q.Skill, q.Prompt, q.Text, q.Issues = launcher.Skill{Kind: "commodore"}, "", text, issues
	}
}

func (r *resumeRig) launch(t *testing.T, text string, issues ...string) Ship {
	t.Helper()
	return r.mustLaunch(t, commodore(text, issues...))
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

// gone ends the ship with its session, without a report.
func (r *resumeRig) gone(t *testing.T, sh Ship) {
	t.Helper()
	r.kill(t, sh.Session)
	r.s.keep()
	delete(r.candidates, sh.Session)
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
		{"the earlier ship's session is gone", (*resumeRig).gone, false},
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
				commodore(resumeRun7, keyIssueA)(q)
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
			report(t, r)
			r.setOption(t, sh.Session, "state", "needs_you", "-p")
			r.setOption(t, sh.Session, "reason", "stop", "-p")
			r.s.refreshOpenPRs(r.ctx)
			r.s.settleWG.Wait()
			r.s.autoMoor(r.ctx)
			r.s.settleWG.Wait()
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

			recs, err := moor.List(r.home)
			if err != nil || len(recs) != 1 || recs[0].Session != second.Session || !slices.Equal(recs[0].PRs, []string{prSeven}) {
				t.Fatalf("moored records = %+v, %v; want the resumed ship with [%s]", recs, err, prSeven)
			}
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

func TestAShipOfAnotherBuildInheritsNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                  string
		first                 string
		other                 func(*launcher.Request)
		resumesTheFirstShipAs string
	}{
		{"the same issues without a resume", "build the issues", commodore("build the issues", keyIssueA), resumeRun7},
		{"a resume of another run", resumeRun7, commodore("resume run-8", keyIssueA), resumeRun7},
		{"a resume with other issues and no run in common", "build the issues", commodore(resumeRun7, keyIssueB), resumeRun7},
		{"another fleet", resumeRun7, func(q *launcher.Request) {
			commodore(resumeRun7, keyIssueA)(q)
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

func TestAResumedShipTakesThePRAfterAnAdmiralRestart(t *testing.T) {
	t.Parallel()
	r := newResumeRig(t)
	first := r.launchAt(t, r.base, "build the issues", keyIssueA)
	r.opens(t, first, prSeven)
	r.gone(t, first)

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
		commodore(resumeRun7, keyIssueA)(q)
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
