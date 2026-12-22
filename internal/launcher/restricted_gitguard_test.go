package launcher

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/standing"
	"github.com/jbuffin/admiral/internal/testexe"
)

const gitGuardMessage = "fatal: admiral: "

func needShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the git guard is a /bin/sh script")
	}
}

// runGuard runs the installed git guard in dir and returns its exit code and stderr.
func runGuard(t *testing.T, guard, dir string, env []string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(guard, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running the git guard: %v", err)
	}
	return code, stdout.String(), stderr.String()
}

func TestTheGitGuardIsInstalledExecutableUnderItsOwnDirOfTheHome(t *testing.T) {
	needShell(t)
	t.Parallel()
	home := t.TempDir()
	dir, err := InstallGitGuard(home)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "restricted", "git-guard"); dir != want {
		t.Errorf("dir = %s, want %s", dir, want)
	}
	fi, err := os.Stat(filepath.Join(dir, "git"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", fi.Mode().Perm())
	}
}

func TestTheGitGuardRefusesEveryCallWithOneFixedLineAndExit128(t *testing.T) {
	needShell(t)
	t.Parallel()
	dir, err := InstallGitGuard(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	guard := filepath.Join(dir, "git")
	var first string
	for _, args := range [][]string{nil, {"status"}, {"-C", "/", "log", "-1"}, {"--no-optional-locks", "status", "--short"}, {"commit", "-m", "x y"}} {
		code, stdout, stderr := runGuard(t, guard, t.TempDir(), []string{"PATH=/usr/bin:/bin"}, args...)
		if code != 128 {
			t.Errorf("git %q exit = %d, want 128", args, code)
		}
		if stdout != "" {
			t.Errorf("git %q stdout = %q, want none", args, stdout)
		}
		if !strings.HasPrefix(stderr, gitGuardMessage) || strings.Count(stderr, "\n") != 1 || !strings.HasSuffix(stderr, "\n") {
			t.Errorf("git %q stderr = %q, want one %q line", args, stderr, gitGuardMessage)
		}
		if first == "" {
			first = stderr
		} else if stderr != first {
			t.Errorf("git %q stderr = %q, want the same line as before: %q", args, stderr, first)
		}
	}
}

func TestTheGitGuardLogsItsCwdAndArgvOnlyWhenTheLogVariableNamesAFile(t *testing.T) {
	needShell(t)
	t.Parallel()
	dir, err := InstallGitGuard(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	guard := filepath.Join(dir, "git")
	cwd := t.TempDir()
	unlogged := filepath.Join(t.TempDir(), "log")
	runGuard(t, guard, cwd, []string{"PATH=/usr/bin:/bin"}, "status")
	if _, err := os.Stat(unlogged); err == nil {
		t.Fatal("a log appeared without ADMIRAL_GIT_GUARD_LOG")
	}
	log := filepath.Join(t.TempDir(), "calls.log")
	env := []string{"PATH=/usr/bin:/bin", "ADMIRAL_GIT_GUARD_LOG=" + log}
	for _, args := range [][]string{{"status", "--short"}, {"log", "-n", "5"}} {
		if code, _, stderr := runGuard(t, guard, cwd, env, args...); code != 128 || !strings.HasPrefix(stderr, gitGuardMessage) {
			t.Errorf("logging changed the refusal: exit %d, stderr %q", code, stderr)
		}
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("log = %q, want one line per call", b)
	}
	real, _ := filepath.EvalSymlinks(cwd)
	for i, want := range []string{"status --short", "log -n 5"} {
		if !strings.Contains(lines[i], cwd) && !strings.Contains(lines[i], real) {
			t.Errorf("line %d = %q, want the cwd %s", i, lines[i], cwd)
		}
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d = %q, want the argv %q", i, lines[i], want)
		}
	}
}

func TestTheGitGuardIsRewrittenToItsFixedContentAndLeavesNoTempFileBehind(t *testing.T) {
	needShell(t)
	t.Parallel()
	home := t.TempDir()
	dir, err := InstallGitGuard(home)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(dir, "git"))
	if err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, filepath.Join(dir, "git"), "#!/bin/sh\nexec /usr/bin/git \"$@\"\n")
	if _, err := InstallGitGuard(home); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "git"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("content after a reinstall = %q (%v), want the fixed content %q", got, err, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the git guard's dir holds %d entries, want only git", len(entries))
	}
}

func TestTheGitGuardFailsToInstallWhereItsDirCannotBeMade(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "restricted"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "restricted", "git-guard"), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	if dir, err := InstallGitGuard(home); err == nil {
		t.Errorf("InstallGitGuard = %q, nil; want an error", dir)
	}
}

func TestTheSessionSweepsLeaveTheGitGuardAlone(t *testing.T) {
	needShell(t)
	t.Parallel()
	home := t.TempDir()
	dir, err := InstallGitGuard(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MakeRestrictedTemp(home, "kelpie"); err != nil {
		t.Fatal(err)
	}
	RemoveRestrictedTemp(home, "kelpie")
	SweepRestrictedLinks(home)
	RemoveRestrictedFiles(home, "kelpie")
	if _, err := os.Stat(filepath.Join(dir, "git")); err != nil {
		t.Errorf("a sweep removed the git guard: %v", err)
	}
}

func (p *pinRig) pathOfRestrictedLaunch(t *testing.T, goos string) []string {
	t.Helper()
	p.l.GOOS = goos
	commitRepo(t, p.work)
	_, _, _, env := p.mustRestricted(t, standing.DraftFix)
	return filepath.SplitList(env["PATH"])
}

func TestARestrictedLaunchOnLinuxPutsTheGitGuardFirstOnPathAheadOfHomeBin(t *testing.T) {
	needShell(t)
	t.Parallel()
	p := newPinRig(t, nil)
	path := p.pathOfRestrictedLaunch(t, "linux")
	if len(path) < 2 || path[0] != filepath.Join(p.home, "restricted", "git-guard") || path[1] != filepath.Join(p.home, "bin") {
		t.Errorf("PATH = %q, want the git guard's dir, then %s", path, filepath.Join(p.home, "bin"))
	}
	if _, err := os.Stat(filepath.Join(path[0], "git")); err != nil {
		t.Errorf("the git guard is not installed where PATH says: %v", err)
	}
}

func TestInstallGitGuardWithARelativeHomeReturnsAnAbsoluteDirWhereTheGuardIsInstalled(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	dir, err := InstallGitGuard("rel-home")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(dir) {
		t.Errorf("dir = %q, want an absolute path", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "git")); err != nil {
		t.Errorf("the git guard is not installed in %s: %v", dir, err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(root, "rel-home", "restricted", "git-guard"))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.EvalSymlinks(dir); got != want {
		t.Errorf("dir = %q, want %q", got, want)
	}
}

func TestARestrictedLaunchOnLinuxNeverSetsTheGitGuardLogVariable(t *testing.T) {
	needShell(t)
	t.Parallel()
	p := newPinRig(t, map[string]string{"ADMIRAL_GIT_GUARD_LOG": "/tmp/fleet-set-this"})
	p.l.GOOS = "linux"
	commitRepo(t, p.work)
	_, _, _, env := p.mustRestricted(t, standing.DraftFix)
	if v, ok := env["ADMIRAL_GIT_GUARD_LOG"]; ok {
		t.Errorf("ADMIRAL_GIT_GUARD_LOG = %q in a production ship's env, want it unset", v)
	}
}

func TestARestrictedLaunchOffLinuxHasNoGitGuardOnPath(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	path := p.pathOfRestrictedLaunch(t, "darwin")
	if len(path) == 0 || path[0] != filepath.Join(p.home, "bin") {
		t.Errorf("PATH = %q, want %s first as on main", path, filepath.Join(p.home, "bin"))
	}
	for _, e := range path {
		if strings.Contains(e, "git-guard") {
			t.Errorf("PATH = %q holds the git guard off Linux", path)
		}
	}
	if _, err := os.Stat(filepath.Join(p.home, "restricted", "git-guard")); err == nil {
		t.Error("a macOS launch installed the git guard")
	}
}

func TestAnUnrestrictedLaunchOnLinuxHasNoGitGuardOnPath(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	p.l.GOOS = "linux"
	if _, err := p.l.Launch(Request{Fleet: "work", Harness: "claude", Dir: p.work, Skill: Skill{Kind: "none"}}); err != nil {
		t.Fatal(err)
	}
	for _, e := range filepath.SplitList(p.recorded(t, "claude")["PATH"]) {
		if strings.Contains(e, "git-guard") {
			t.Errorf("an unrestricted ship's PATH holds the git guard: %s", e)
		}
	}
}

func TestARestrictedLaunchOnLinuxFailsNamingTheGitGuardWhenItCannotBeInstalled(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	p.l.GOOS = "linux"
	commitRepo(t, p.work)
	if err := os.MkdirAll(filepath.Join(p.home, "restricted"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.home, "restricted", "git-guard"), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	req, fc := p.restricted(standing.DraftFix)
	fc.t = t
	out, err := p.l.Launch(req)
	if err == nil {
		t.Fatalf("Launch = %+v, nil; want an error: a restricted ship never runs unguarded on Linux", out)
	}
	if !strings.Contains(err.Error(), "git guard") {
		t.Errorf("error = %q, want it to name the git guard", err)
	}
}
