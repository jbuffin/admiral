package ships

// The folder a ship's "Open in VS Code" button opens, read from the ship JSON over real tmux and git.

import (
	"context"
	"encoding/json"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	pre := []string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}
	out, err := exec.Command("git", append(pre, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Call gitCheckoutWith before any ship is listed, so a cached worktree list is never older than its worktrees.
func gitCheckoutWith(t *testing.T, r *wakeRig, branches ...string) map[string]string {
	t.Helper()
	gitIn(t, r.checkout, "init", "-q")
	gitIn(t, r.checkout, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, r.checkout, "remote", "add", "origin", "https://github.com/acme/widgets.git")
	paths := map[string]string{}
	for _, b := range branches {
		p := filepath.Join(r.checkout, ".claude", "worktrees", b)
		gitIn(t, r.checkout, "worktree", "add", "-q", "-b", b, p)
		paths[b] = realPath(t, p)
	}
	listed := gitIn(t, r.checkout, "worktree", "list", "--porcelain")
	for b, p := range paths {
		if !strings.Contains(listed, "worktree "+p+"\n") || !strings.Contains(listed, "branch refs/heads/"+b+"\n") {
			t.Fatalf("git worktree list lacks %s on %s:\n%s", p, b, listed)
		}
	}
	return paths
}

func serve(r *wakeRig, g *openGH) *liveRig {
	mux := http.NewServeMux()
	r.s.Routes(mux)
	r.s.GitHub = func(string) moor.GitHub { return g }
	r.s.baselineAll()
	return &liveRig{nextRig: &nextRig{wakeRig: r, mux: mux}, gh: g, stamp: time.Now()}
}

// launchIn launches saltpaw in dir, a ship with no Admiral worktree.
func launchIn(t *testing.T, r *wakeRig, dir, text string) *liveRig {
	t.Helper()
	req := launcher.Request{Fleet: "work", Harness: "claude", Dir: dir, Model: "opus", Name: "Saltpaw", Session: "saltpaw",
		Skill: launcher.Skill{Kind: "none"}, Text: text}
	if text == "" {
		req.Prompt = "go"
	}
	if _, lerr := r.s.LaunchOrder(req); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	r.started(t, 1)
	lr := serve(r, &openGH{open: map[string]bool{livePR7: true, livePR8: true}})
	if _, raw, ok := lr.wire(t); !ok || raw["worktree"] != nil {
		t.Fatalf("wire = %s (listed %v), want a ship with no Admiral worktree", raw, ok)
	}
	return lr
}

// windows returns only once tmux reports every pane's directory, which lags new-window.
func (r *liveRig) windows(t *testing.T, paths ...string) []string {
	t.Helper()
	tmux := func(args ...string) string {
		out, err := exec.Command(r.s.Launcher.Tmux, append([]string{"-S", r.s.Launcher.Socket}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	read := func() []string {
		var got []string
		for _, p := range strings.Split(tmux("list-panes", "-s", "-t", "saltpaw:", "-F", "#{pane_current_path}"), "\n") {
			real, _ := filepath.EvalSymlinks(p)
			got = append(got, real)
		}
		return got
	}
	want := read()
	var ids []string
	for _, p := range paths {
		ids = append(ids, tmux("new-window", "-d", "-P", "-F", "#{window_id}", "-t", "saltpaw:", "-c", p, "sleep", "600"))
		want = append(want, realPath(t, p))
	}
	waitUntil(t, "tmux to report each pane's directory", func() bool { return slices.Equal(read(), want) })
	return ids
}

func (r *liveRig) crewBoat(t *testing.T, window string) {
	t.Helper()
	args := []string{"-S", r.s.Launcher.Socket, "set-option", "-w", "-t", window, "@admiral-crew-name", "u1-boat"}
	if out, err := exec.Command(r.s.Launcher.Tmux, args...).CombinedOutput(); err != nil {
		t.Fatalf("set the crew name: %v: %s", err, out)
	}
}

// openDir reads the ship's open_dir after a fresh look at tmux.
func (r *liveRig) openDir(t *testing.T) string {
	t.Helper()
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, raw, ok := r.wire(t)
	if !ok {
		t.Fatal("the ship is not listed")
	}
	var got string
	if raw["open_dir"] != nil {
		if err := json.Unmarshal(raw["open_dir"], &got); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

func samePath(a, b string) bool {
	ra, aerr := filepath.EvalSymlinks(a)
	rb, berr := filepath.EvalSymlinks(b)
	return aerr == nil && berr == nil && ra == rb
}

// wantOpenDir reads once, because waiting for the checkout fallback would prove nothing.
func (r *liveRig) wantOpenDir(t *testing.T, want, why string) {
	t.Helper()
	if got := r.openDir(t); !samePath(got, want) {
		t.Errorf("%s: open_dir = %q, want %q", why, got, want)
	}
}

func (r *liveRig) waitOpenDir(t *testing.T, want, why string) {
	t.Helper()
	var got string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("last open_dir = %q", got)
		}
	})
	waitUntil(t, why+": open_dir to be "+want, func() bool {
		got = r.openDir(t)
		return samePath(got, want)
	})
}

func TestOpenDirIsTheWorktreeOfTheFirstPaneThatIsInOne(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	wt := gitCheckoutWith(t, r, "u1", "u2")
	root := filepath.Dir(r.checkout)
	notAWorktree := mkdir(t, filepath.Join(root, "w2"))
	sub := mkdir(t, filepath.Join(wt["u1"], "sub"))
	lr := launchIn(t, r, r.checkout, "")

	ids := lr.windows(t, notAWorktree, sub, wt["u2"])
	lr.crewBoat(t, ids[1])

	lr.waitOpenDir(t, wt["u1"], "a crew boat's pane in u1/sub, ahead of a pane in u2")
}

func TestOpenDirIgnoresAPaneThatOnlySharesAWorktreesPathPrefix(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	wt := gitCheckoutWith(t, r, "u1")
	twin := mkdir(t, wt["u1"]+"x")
	lr := launchIn(t, r, r.checkout, "")

	lr.windows(t, twin)

	lr.wantOpenDir(t, r.checkout, "a pane in u1x, which is not inside u1")
}

func TestOpenDirOfAShipLaunchedInALinkedWorktreeSkipsThatWorktreeItself(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	wt := gitCheckoutWith(t, r, "u1")
	own := filepath.Join(filepath.Dir(r.checkout), "widgets-own")
	gitIn(t, r.checkout, "worktree", "add", "-q", "-b", "own", own)
	lr := launchIn(t, r, own, "")

	lr.windows(t, r.checkout, wt["u1"])

	lr.waitOpenDir(t, wt["u1"], "panes in the ship's own worktree and in the main checkout come before one in u1")
}

func TestOpenDirIsTheCheckoutWhenItHasNoLinkedWorktrees(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	gitCheckoutWith(t, r)
	lr := launchIn(t, r, r.checkout, "")

	lr.wantOpenDir(t, r.checkout, "no linked worktrees and no PR")
}

func TestOpenDirOfALiveShipIsTheWorktreeOnItsOwnPRsHeadBranch(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	wt := gitCheckoutWith(t, r, "theirs", "mine")
	lr := launchIn(t, r, r.checkout, "compare "+livePR8+" and "+livePR7)
	lr.gh.pollGitHub.set(livePR8, moor.Status{State: "OPEN", Author: author, Viewer: viewer, HeadBranch: "theirs"})
	lr.gh.pollGitHub.set(livePR7, moor.Status{State: "OPEN", Author: viewer, Viewer: viewer, HeadBranch: "mine"})
	lr.poll()
	lr.wantPRs(t, []string{livePR8, livePR7}, []string{livePR8})

	lr.waitOpenDir(t, wt["mine"], "the first PR is only reviewed, the second is the ship's own")
}

func TestOpenDirOfALiveShipUsesTheHeadBranchOfAPRThatOnlyItsReportNames(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	wt := gitCheckoutWith(t, r, "theirs", "mine")
	lr := launchIn(t, r, r.checkout, livePR8)
	lr.gh.heads = map[string]string{livePR8: "theirs", livePR7: "mine"}
	lr.gh.pollGitHub.set(livePR8, moor.Status{State: "OPEN", Author: author, Viewer: viewer, HeadBranch: "theirs"})
	lr.poll()
	lr.wantPRs(t, []string{livePR8}, []string{livePR8})
	tmuxtest.Go(t, lr.s.Run)

	lr.writeReport(t, "partial", livePR8, livePR7)
	waitUntil(t, "GitHub to confirm both report PRs", func() bool {
		s, _, _ := lr.wire(t)
		return slices.Contains(s.OpenPRs, livePR7) && slices.Contains(s.OpenPRs, livePR8)
	})
	lr.wantPRs(t, []string{livePR8}, []string{livePR8})

	lr.waitOpenDir(t, wt["mine"], "the carried PR is only reviewed, the report's other PR is the ship's own")
}

func TestOpenDirIsTheCheckoutWhenThePRsHeadBranchIsCheckedOutNowhere(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	gitCheckoutWith(t, r, "unrelated")
	lr := launchIn(t, r, r.checkout, livePR7)
	lr.gh.pollGitHub.set(livePR7, moor.Status{State: "OPEN", Author: viewer, Viewer: viewer, HeadBranch: "gone"})
	lr.poll()

	lr.wantOpenDir(t, r.checkout, "no worktree has the head branch")
}

func TestOpenDirOfAMooredShipWithNoHeadBranchIsItsCheckout(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	gitCheckoutWith(t, r, "unrelated")
	err := moor.Write(r.home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude", Model: "opus",
		Checkout: r.checkout, MooredAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}

	serve(r, &openGH{}).wantOpenDir(t, r.checkout, "a moored ship with no PR")
}

func TestOpenDirOfAMooredShipIsTheWorktreeOnItsOwnPRsHeadBranch(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	wt := gitCheckoutWith(t, r, "theirs", "mine")
	err := moor.Write(r.home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude", Model: "opus",
		Checkout: r.checkout, PRs: []string{livePR8, livePR7}, Reviewing: []string{livePR8}, MooredAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	lr := serve(r, &openGH{})
	lr.gh.pollGitHub.set(livePR8, moor.Status{State: "OPEN", Author: author, Viewer: viewer, HeadBranch: "theirs"})
	lr.gh.pollGitHub.set(livePR7, moor.Status{State: "OPEN", Author: viewer, Viewer: viewer, HeadBranch: "mine"})
	lr.poll()

	lr.waitOpenDir(t, wt["mine"], "a moored ship whose first PR is only reviewed")
}
