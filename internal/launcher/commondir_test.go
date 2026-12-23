// A restricted clone carries a commondir of ".", because Linux's sandbox binds /dev/null over a missing denied path and git dies reading it.
package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/standing"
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
	if err := resetClonedGit(clone, objectDirsOf(p.work), "linux"); err != nil {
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
	if err := resetClonedGit(clone, objectDirsOf(p.work), "linux"); err != nil {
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
	if err := resetClonedGit(clone, objectDirsOf(p.work), "linux"); err == nil {
		t.Fatal("a symlinked commondir was accepted")
	}
	if got := readTrim(t, target); got != "x\n" {
		t.Errorf("the file the link pointed at is %q, want it untouched", got)
	}
}

func TestOnLinuxTheSandboxExcludeListsOnlyThePlaceholdersTheCloneLacks(t *testing.T) {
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
	if err := writeSandboxExclude(clone, "linux"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(readTrim(t, sandboxExcludePath(clone)), "\n")
	has := map[string]bool{}
	for _, l := range lines {
		has[l] = true
	}
	for _, want := range []string{"/.bashrc", "/.gitconfig", "/.mcp.json", "/.claude/agents", "/.claude/workflows"} {
		if !has[want] {
			t.Errorf("sandbox exclude lacks %s: %q", want, lines)
		}
	}
	for _, not := range []string{"/.vscode", "/.claude/settings.json"} {
		if has[not] {
			t.Errorf("sandbox exclude lists %s, which the clone has", not)
		}
	}
	if _, err := os.Stat(filepath.Join(clone, ".git", "info", "exclude")); err == nil {
		t.Error("the placeholders went into info/exclude, which Admiral's own git reads")
	}
}

func TestOffLinuxThereIsNoSandboxExcludeAndAStaleOneIsRemoved(t *testing.T) {
	t.Parallel()
	clone := t.TempDir()
	if err := os.MkdirAll(filepath.Join(clone, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sandboxExcludePath(clone), []byte("/stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSandboxExclude(clone, "darwin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sandboxExcludePath(clone)); err == nil {
		t.Error("a sandbox exclude is left off Linux")
	}
}

func TestANewLinuxCloneKeepsInfoExcludeToAdmiralOnly(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	commitRepo(t, p.work)
	clone, err := GitCheckouts{GOOS: "linux"}.Make(p.home, "kelpie", p.work)
	if err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, filepath.Join(clone, ".git", "info", "exclude")); strings.Contains(got, "/.bashrc") {
		t.Errorf("info/exclude = %q, want no placeholder lines", got)
	}
	if got := readTrim(t, sandboxExcludePath(clone)); !strings.Contains(got, "/.bashrc") {
		t.Errorf("sandbox exclude = %q, want the placeholders", got)
	}
}

func TestARelaunchWritesTheSandboxExcludeOnLinuxAndGivesOnlyTheShipsGitTheFile(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	commitRepo(t, p.work)
	p.l.GOOS = "linux"
	clone, err := GitCheckouts{GOOS: "linux"}.Make(p.home, "kelpie", p.work)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sandboxExcludePath(clone)); err != nil {
		t.Fatal(err)
	}
	p.l.Checkouts = GitCheckouts{GOOS: "linux"}
	p.guided(guidanceText, nil)
	if _, err := p.l.Launch(Request{Fleet: "work", Harness: "claude", Dir: p.work, Skill: Skill{Kind: "none"},
		Restricted: standing.DraftFix, Template: "Fix it.", Session: "kelpie", Name: "Kelpie"}); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, sandboxExcludePath(clone)); !strings.Contains(got, "/.bashrc") {
		t.Errorf("sandbox exclude = %q after a relaunch, want it rewritten", got)
	}
	_, env := p.shipRecord(t)
	if env["GIT_CONFIG_COUNT"] != "2" || env["GIT_CONFIG_KEY_0"] != "core.fsmonitor" || env["GIT_CONFIG_KEY_1"] != "core.excludesFile" || env["GIT_CONFIG_VALUE_1"] != sandboxExcludePath(clone) {
		t.Errorf("git config env = %v, want fsmonitor and core.excludesFile at %s", env, sandboxExcludePath(clone))
	}
}

func TestARelaunchOffLinuxGivesTheShipNoExcludesFile(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	commitRepo(t, p.work)
	p.l.GOOS = "darwin"
	clone, err := GitCheckouts{GOOS: "linux"}.Make(p.home, "kelpie", p.work)
	if err != nil {
		t.Fatal(err)
	}
	p.l.Checkouts = GitCheckouts{}
	p.guided(guidanceText, nil)
	if _, err := p.l.Launch(Request{Fleet: "work", Harness: "claude", Dir: p.work, Skill: Skill{Kind: "none"},
		Restricted: standing.DraftFix, Template: "Fix it.", Session: "kelpie", Name: "Kelpie"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sandboxExcludePath(clone)); err == nil {
		t.Error("a relaunch off Linux left the sandbox exclude")
	}
	_, env := p.shipRecord(t)
	if env["GIT_CONFIG_COUNT"] != "1" || env["GIT_CONFIG_KEY_1"] != "" {
		t.Errorf("git config env = %v, want only core.fsmonitor", env)
	}
}
