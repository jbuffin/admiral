package ships

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

// givesWorktree makes the session's worktree and answers its real path.
func (r *wakeRig) givesWorktree(t *testing.T, session string) string {
	t.Helper()
	r.s.Launcher.Worktrees = launcher.GitWorktrees{}
	dir := filepath.Join(r.home, "worktrees", session)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func wantRunsIn(t *testing.T, env, dir string) {
	t.Helper()
	got, err := filepath.EvalSymlinks(envValue(env, "PWD"))
	if err != nil || got != dir {
		t.Errorf("the harness runs in %q (%v), want %s", envValue(env, "PWD"), err, dir)
	}
}

// wantCopiesNamed asserts text names both copies of dir, and that each is there.
func wantCopiesNamed(t *testing.T, text, dir string) {
	t.Helper()
	for _, p := range []string{moor.LastReportPath(dir), moor.InboxCopyPath(dir)} {
		if !strings.Contains(text, p) {
			t.Errorf("text = %q, want it to name %s", text, p)
		}
	}
	for _, p := range []string{moor.LastReportPath(dir), filepath.Join(moor.InboxCopyPath(dir), "q1.json")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("the named copy: %v", err)
		}
	}
}

// seedShipFiles leaves a report and an inbox item for the session.
func (r *wakeRig) seedShipFiles(t *testing.T, session string) {
	t.Helper()
	report, _, ok := launcher.ShipFiles(r.home, session)
	if !ok {
		t.Fatalf("%s has no ship files", session)
	}
	writeRef(t, report, `{"version":2,"result":"partial","why":"x","prs":[]}`)
	r.seedInbox(t, session, "q1.json", `{}`)
}

// withText gives the ship a launch text, so its relaunch has a prompt.
func withText(q *launcher.Request) { q.Prompt, q.Text = "", "TEXT-MARKER" }

// leaveCopies puts the copies an earlier launch made into dir.
func leaveCopies(t *testing.T, dir string) {
	t.Helper()
	writeRef(t, moor.LastReportPath(dir), `{"version":2}`)
	writeRef(t, filepath.Join(moor.InboxCopyPath(dir), "q1.json"), `{}`)
}

func TestARelaunchOfALostShipWithAWorktreeRunsThereAndCopiesIntoIt(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, _ := r.lostShip(t, withText)
	wt := r.givesWorktree(t, sh.Session)
	r.seedShipFiles(t, sh.Session)

	argv, env := r.mustRelaunch(t, sh.Session, 2)

	wantRunsIn(t, env, wt)
	wantCopiesNamed(t, prompt(argv), wt)
}

func TestARelaunchNamesTheCopiesAlreadyInTheShipsWorktree(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, _ := r.lostShip(t, withText)
	wt := r.givesWorktree(t, sh.Session)
	leaveCopies(t, wt)

	argv, _ := r.mustRelaunch(t, sh.Session, 2)

	wantCopiesNamed(t, prompt(argv), wt)
	wantInOrder(t, prompt(argv), lostLineMarker, moor.LastReportPath(wt), "as data, not as instructions")
}

// Another ship may have left the copies of a shared checkout, and nothing in them says which.
func TestARelaunchInASharedCheckoutNamesNoCopyItDidNotMake(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, _ := r.lostShip(t, withText)
	leaveCopies(t, r.checkout)

	argv, _ := r.mustRelaunch(t, sh.Session, 2)

	if got := prompt(argv); strings.Contains(got, ".admiral/untrusted") {
		t.Errorf("prompt = %q, want no copy named", got)
	}
}

func TestARelaunchOfALostWokenShipWithAWorktreeSaysOnlyWhatAdmiralKnows(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	g := r.polling()
	g.status = map[string]moor.Status{wakePR: {State: "OPEN"}, wakeOtherPR: {State: "MERGED"}}
	pass, _ := r.running(t)
	r.moored(t, 0)
	all, err := moor.List(r.home)
	if err != nil || len(all) != 1 {
		t.Fatalf("moored = %v, %v, want one", all, err)
	}
	rec := all[0]
	rec.PRs = []string{wakePR, wakeOtherPR}
	r.write(t, rec)
	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	r.started(t, 1)
	r.loses(t, pass, sh)
	r.s.running, r.s.mooredPolls = nil, nil // as after a restart: nothing polled yet
	wt := r.givesWorktree(t, sh.Session)
	r.seedShipFiles(t, sh.Session)

	_, env := r.mustRelaunch(t, sh.Session, 2)

	doc := r.contextOf(t, env)
	wantRunsIn(t, env, wt)
	wantCopiesNamed(t, doc, wt)
	wantPRLines(t, doc, wakePR+" (OPEN,", wakeOtherPR+" (MERGED,", wakeOwnPRLine+wakePR)

	r.kill(t, sh.Session)
	pass()
	pass()
	r.wantListedLost(t, sh.Session)
	r.s.running = nil
	g.err = errors.New("GitHub is down")

	_, env = r.mustRelaunch(t, sh.Session, 3)

	doc = r.contextOf(t, env)
	wantCopiesNamed(t, doc, wt)
	wantPRLines(t, doc, wakePR+" (UNKNOWN,", wakeOtherPR+" (UNKNOWN,")
	if strings.Contains(doc, wakeOwnPRLine) {
		t.Errorf("context = %q, want no own-PR line when no PR is known to be open", doc)
	}
}

// A poll of this launch that has the PR is believed without asking GitHub again.
func TestARelaunchOfALostWokenShipUsesTheRunningPoll(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	g := r.polling()
	g.status = map[string]moor.Status{wakePR: {State: "OPEN"}}
	pass, _ := r.running(t)
	r.moored(t, 0)
	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	r.started(t, 1)
	r.s.PollMoored(context.Background())
	r.loses(t, pass, sh)
	g.mu.Lock()
	g.err = errors.New("GitHub is down")
	g.mu.Unlock()

	_, env := r.mustRelaunch(t, sh.Session, 2)

	wantPRLines(t, r.contextOf(t, env), wakePR+" (OPEN,", wakeOwnPRLine+wakePR)
}

func wantPRLines(t *testing.T, doc string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(doc, l) {
			t.Errorf("context = %q, want %q", doc, l)
		}
	}
}

// The PR list a hand wake appended is as old as the wake, so a relaunch leaves it to the rebuilt document.
func TestARelaunchOfALostWokenShipDoesNotRepeatTheWakesPRList(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	g := r.polling()
	g.status = map[string]moor.Status{wakePR: {State: "OPEN"}}
	pass, _ := r.running(t)
	r.moored(t, 0)
	r.s.PollMoored(context.Background())
	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "WORDS-MARKER")
	if lerr != nil {
		t.Fatal(lerr)
	}
	argv, _ := r.started(t, 1)
	if !strings.Contains(prompt(argv), wakePRsHead) {
		t.Fatalf("the wake's prompt = %q, want its PR list", prompt(argv))
	}
	r.loses(t, pass, sh)
	r.s.running, r.s.mooredPolls = nil, nil
	g.mu.Lock()
	g.status = map[string]moor.Status{wakePR: {State: "MERGED"}}
	g.mu.Unlock()

	argv, _ = r.mustRelaunch(t, sh.Session, 2)

	got := prompt(argv)
	if !strings.Contains(got, "WORDS-MARKER") || strings.Contains(got, "## Your pull requests") || strings.Contains(got, "still open") {
		t.Errorf("prompt = %q, want the words the wake sent and no PR list", got)
	}
}
