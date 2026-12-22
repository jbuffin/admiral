// git records a worktree with forward slashes, which is still the ship's worktree.
package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsRemoveWorktreeDropsTheRegistrationGitCouldNotRemove(t *testing.T) {
	home, checkout := t.TempDir(), t.TempDir()
	const session = "work-ship"
	path := worktreePath(home, session)
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "first"},
		{"worktree", "add", "-q", "--detach", path},
		// A locked worktree survives one --force, so only the registration cleanup can drop it.
		{"worktree", "lock", path},
	} {
		if out, err := exec.Command("git", append([]string{"-C", checkout}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}

	RemoveWorktree(home, session, checkout)

	left, err := os.ReadDir(filepath.Join(checkout, ".git", "worktrees"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("registrations left = %v, want none", left)
	}
}
