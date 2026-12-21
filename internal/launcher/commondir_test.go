// A restricted clone carries a commondir of ".", because Linux's sandbox binds /dev/null over a missing denied path and git dies reading it.
package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readTrim(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestANewRestrictedCloneHasACommondirOfDot(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	commitRepo(t, p.work)
	clone := keptDraftFixClone(t, p, p.work, "kelpie")
	if got := readTrim(t, filepath.Join(clone, ".git", "commondir")); got != ".\n" {
		t.Errorf("commondir = %q, want %q", got, ".\n")
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(clone, ".git"))
	if got := git(t, clone, "rev-parse", "--git-common-dir"); got != want {
		t.Errorf("git common dir = %q, want %q", got, want)
	}
	git(t, clone, "status")
}

func TestAKeptCloneGetsItsCommondirRewrittenToDot(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	commitRepo(t, p.work)
	clone := keptDraftFixClone(t, p, p.work, "kelpie")
	path := filepath.Join(clone, ".git", "commondir")
	if err := os.WriteFile(path, []byte("/Users/x/.ssh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := resetClonedGit(clone, objectDirsOf(p.work)); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, path); got != ".\n" {
		t.Errorf("commondir = %q, want %q", got, ".\n")
	}
}

func TestAKeptCloneWithoutACommondirGetsOne(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	commitRepo(t, p.work)
	clone := keptDraftFixClone(t, p, p.work, "kelpie")
	path := filepath.Join(clone, ".git", "commondir")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := resetClonedGit(clone, objectDirsOf(p.work)); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, path); got != ".\n" {
		t.Errorf("commondir = %q, want %q", got, ".\n")
	}
}

func TestAKeptCloneWithASymlinkedCommondirIsRefused(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	commitRepo(t, p.work)
	clone := keptDraftFixClone(t, p, p.work, "kelpie")
	path := filepath.Join(clone, ".git", "commondir")
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := resetClonedGit(clone, objectDirsOf(p.work)); err == nil {
		t.Fatal("a symlinked commondir was accepted")
	}
	if got := readTrim(t, target); got != "x\n" {
		t.Errorf("the file the link pointed at is %q, want it untouched", got)
	}
}

func TestOnLinuxTheExcludeListsOnlyTheSandboxPlaceholdersTheCloneLacks(t *testing.T) {
	t.Parallel()
	clone := t.TempDir()
	if err := os.MkdirAll(filepath.Join(clone, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(clone, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(clone, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, ".claude", "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := excludeSandboxPlaceholders(clone, "linux"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(readTrim(t, filepath.Join(clone, ".git", "info", "exclude")), "\n")
	has := map[string]bool{}
	for _, l := range lines {
		has[l] = true
	}
	for _, want := range []string{"/.bashrc", "/.gitconfig", "/.mcp.json", "/.claude/agents", "/.claude/workflows"} {
		if !has[want] {
			t.Errorf("exclude lacks %s: %q", want, lines)
		}
	}
	for _, not := range []string{"/.vscode", "/.claude/settings.json"} {
		if has[not] {
			t.Errorf("exclude lists %s, which the clone has", not)
		}
	}
}

func TestOffLinuxTheExcludeGetsNothing(t *testing.T) {
	t.Parallel()
	clone := t.TempDir()
	if err := os.MkdirAll(filepath.Join(clone, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := excludeSandboxPlaceholders(clone, "darwin"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(clone, ".git", "info", "exclude")); err == nil && len(b) > 0 {
		t.Errorf("exclude = %q, want nothing added", b)
	}
}
