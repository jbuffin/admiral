package launcher

// The pull request commands a ship is given work in a real worktree whose branch another worktree holds.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheLaunchTextsPullRequestCommandsReadAndUpdateABranchAnotherWorktreeHolds(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	bare, clone := filepath.Join(root, "origin.git"), filepath.Join(root, "clone")
	holder, ship := filepath.Join(root, "holder"), filepath.Join(root, "ship")
	git(t, root, "init", "-q", "--bare", "-b", "trunk", bare)
	git(t, root, "clone", "-q", bare, clone)
	git(t, clone, "checkout", "-q", "-B", "trunk")
	writeFile(t, filepath.Join(clone, "a.txt"), "trunk\n")
	git(t, clone, "add", "a.txt")
	git(t, clone, "commit", "-q", "-m", "first")
	git(t, clone, "push", "-q", "origin", "trunk")
	git(t, clone, "checkout", "-q", "-b", "pr-branch")
	writeFile(t, filepath.Join(clone, "b.txt"), "the pull request\n")
	git(t, clone, "add", "b.txt")
	git(t, clone, "commit", "-q", "-m", "second")
	git(t, clone, "push", "-q", "origin", "pr-branch")
	git(t, clone, "checkout", "-q", "trunk")
	git(t, clone, "worktree", "add", "-q", holder, "pr-branch")
	git(t, clone, "worktree", "add", "-q", "-b", "admiral/ship", ship, "trunk")
	pr := git(t, bare, "rev-parse", "pr-branch")
	git(t, bare, "update-ref", "refs/pull/7/head", pr)

	// git() fails the test on a non-zero exit, and this refusal is the point.
	refused := exec.Command("git", "-C", ship, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "maintenance.auto=false", "-c", "commit.gpgsign=false", "switch", "pr-branch")
	refused.Env = append(os.Environ(), "LC_ALL=C")
	if out, err := refused.CombinedOutput(); err == nil || !strings.Contains(string(out), "already") {
		t.Fatalf("git switch pr-branch = %v %s, want git to refuse a branch another worktree holds", err, out)
	}

	run := func(command string) {
		t.Helper()
		args := strings.Fields(prCommand(command, 7, "pr-branch"))
		if len(args) < 2 || args[0] != "git" {
			t.Fatalf("prCommand(%q, 7, \"pr-branch\") = %q, want a git command", command, strings.Join(args, " "))
		}
		git(t, ship, args[1:]...)
	}
	run(prFetchCommand)
	run(prDetachCommand)
	if got := git(t, ship, "rev-parse", "HEAD"); got != pr {
		t.Fatalf("HEAD = %s, want the pull request's commit %s", got, pr)
	}
	writeFile(t, filepath.Join(ship, "c.txt"), "a change\n")
	git(t, ship, "add", "c.txt")
	git(t, ship, "commit", "-q", "-m", "third")
	run(prPushCommand)
	if got, want := git(t, bare, "rev-parse", "pr-branch"), git(t, ship, "rev-parse", "HEAD"); got != want || got == pr {
		t.Errorf("origin's pr-branch = %s, want the ship's new commit %s", got, want)
	}
}
