package update

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func commandLines(in Install) []string {
	var out []string
	for _, c := range in.Commands {
		out = append(out, c.Command)
	}
	return out
}

const restart = "launchctl kickstart -k gui/$UID/dev.jasonbuffin.admiral"

func requireRestart(t *testing.T, in Install) {
	t.Helper()
	if len(in.Commands) == 0 {
		t.Fatal("no commands")
	}
	last := in.Commands[len(in.Commands)-1]
	if last.Command != restart {
		t.Errorf("last command %q, want the service restart %q", last.Command, restart)
	}
	if !regexp.MustCompile(`(?i)service`).MatchString(last.Label) {
		t.Errorf("the restart's label %q doesn't say it is for a service install", last.Label)
	}
	if in.RestartNote == "" {
		t.Error("no note on restarting Admiral when it didn't start as a service")
	}
}

func TestAHomebrewInstallUpgradesWithBrew(t *testing.T) {
	in := InstallForOS("darwin", "0.9.1", "/opt/homebrew/Cellar/admiral/0.9.1/bin/admiral")
	if in.Method != "homebrew" {
		t.Fatalf("method %q, want homebrew", in.Method)
	}
	cmds := commandLines(in)
	if len(cmds) != 2 || !regexp.MustCompile(`^brew upgrade (jbuffin/admiral/)?admiral$`).MatchString(cmds[0]) {
		t.Errorf("commands %q, want a brew upgrade of admiral then the restart", cmds)
	}
	requireRestart(t, in)
}

func TestAScriptInstallRerunsTheInstallScriptWithTheSamePrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Mac or Linux install's commands are built with this system's path separators")
	}
	in := InstallForOS("darwin", "0.9.1", "/Users/sam/.local/bin/admiral")
	if in.Method != "script" {
		t.Fatalf("method %q, want script", in.Method)
	}
	cmds := commandLines(in)
	if len(cmds) != 2 || !regexp.MustCompile(`^curl .*-fsSL https://github\.com/jbuffin/admiral/releases/latest/download/install\.sh \| PREFIX=/Users/sam/\.local sh$`).MatchString(cmds[0]) {
		t.Errorf("commands %q, want the install script piped to sh with PREFIX=/Users/sam/.local, then the restart", cmds)
	}
	requireRestart(t, in)
}

func TestADevBuildInACheckoutPullsAndRebuilds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Mac or Linux install's commands are built with this system's path separators")
	}
	in := InstallForOS("darwin", "dev", "/Users/sam/src/admiral/bin/admiral")
	if in.Method != "source" {
		t.Fatalf("method %q, want source", in.Method)
	}
	want := []string{"git -C /Users/sam/src/admiral pull", "make -C /Users/sam/src/admiral release", restart}
	if got := commandLines(in); !equal(got, want) {
		t.Errorf("commands %q, want %q", got, want)
	}
	requireRestart(t, in)
}

func TestAGitDescribeVersionIsASourceInstall(t *testing.T) {
	if in := InstallForOS("darwin", "0.9.1-12-gabc123-dirty", "/Users/sam/src/admiral/bin/admiral"); in.Method != "source" {
		t.Errorf("method %q, want source", in.Method)
	}
}

func TestAReleaseVersionInsideAGitCheckoutIsASourceInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Mac or Linux install's commands are built with this system's path separators")
	}
	dir := t.TempDir()
	// A worktree's .git is a file, which counts.
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := InstallForOS("darwin", "0.9.1", filepath.Join(dir, "bin", "admiral"))
	if in.Method != "source" {
		t.Fatalf("method %q, want source", in.Method)
	}
	if got := commandLines(in); len(got) == 0 || got[0] != "git -C "+dir+" pull" {
		t.Errorf("commands %q, want a pull of %s first", got, dir)
	}
}

func TestAScriptInstallOutsideABinDirectoryDoesNotGuessAPrefix(t *testing.T) {
	in := InstallForOS("darwin", "0.9.1", "/opt/admiral/admiral")
	if in.Method != "script" {
		t.Fatalf("method %q, want script", in.Method)
	}
	first := in.Commands[0]
	if strings.Contains(first.Command, "PREFIX") || !strings.HasSuffix(first.Command, "| sh") {
		t.Errorf("command %q, want the documented install line without a PREFIX", first.Command)
	}
	if !strings.Contains(first.Label, "bin") {
		t.Errorf("label %q, want a note that this Admiral is not in a bin directory", first.Label)
	}
}

func TestAPathThatNeedsQuotingIsSingleQuotedInEveryCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Mac or Linux install's commands are built with this system's path separators")
	}
	for _, c := range []struct{ name, exe, quoted string }{
		{"space", "/Users/sam/my apps/bin/admiral", "'/Users/sam/my apps'"},
		{"apostrophe", "/Users/o'neil/bin/admiral", `'/Users/o'\''neil'`},
	} {
		if got := commandLines(InstallForOS("darwin", "0.9.1", c.exe))[0]; !strings.HasSuffix(got, "PREFIX="+c.quoted+" sh") {
			t.Errorf("%s: script command %q, want PREFIX=%s", c.name, got, c.quoted)
		}
		if got := commandLines(InstallForOS("darwin", "dev", c.exe))[:2]; got[0] != "git -C "+c.quoted+" pull" || got[1] != "make -C "+c.quoted+" release" {
			t.Errorf("%s: source commands %q, want the path as %s", c.name, got, c.quoted)
		}
	}
}

func TestACellarPathIsHomebrewEvenForADevVersion(t *testing.T) {
	if in := InstallForOS("darwin", "dev", "/opt/homebrew/Cellar/admiral/0.9.1/bin/admiral"); in.Method != "homebrew" {
		t.Errorf("method %q, want homebrew", in.Method)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A script or source install may not be on PATH, or an older admiral may be first on it.
const wantSystemdRestart = "/home/sam/.local/bin/admiral service restart"

func TestALinuxScriptInstallRestartsThroughSystemd(t *testing.T) {
	in := InstallForOS("linux", "0.9.1", "/home/sam/.local/bin/admiral")
	if in.Method != "script" {
		t.Fatalf("method %q, want script", in.Method)
	}
	last := in.Commands[len(in.Commands)-1]
	if last.Command != wantSystemdRestart {
		t.Errorf("last command %q, want %q", last.Command, wantSystemdRestart)
	}
	if strings.Contains(strings.Join(commandLines(in), "\n"), "launchctl") {
		t.Errorf("a Linux install shows launchctl: %q", commandLines(in))
	}
	if !regexp.MustCompile(`(?i)service`).MatchString(last.Label) || in.RestartNote == "" {
		t.Errorf("restart label %q or note %q is missing", last.Label, in.RestartNote)
	}
}

func TestALinuxbrewInstallUpgradesWithBrewThenRestartsThroughSystemd(t *testing.T) {
	in := InstallForOS("linux", "0.9.1", "/home/linuxbrew/.linuxbrew/Cellar/admiral/0.9.1/bin/admiral")
	// Never the Cellar path, which brew cleanup deletes.
	want := []string{"brew upgrade admiral", "admiral service restart"}
	if in.Method != "homebrew" || !equal(commandLines(in), want) {
		t.Errorf("method %q commands %q, want homebrew and %q", in.Method, commandLines(in), want)
	}
}

func TestAMacInstallStillRestartsThroughLaunchd(t *testing.T) {
	in := InstallForOS("darwin", "0.9.1", "/Users/sam/.local/bin/admiral")
	requireRestart(t, in)
}

func TestALinuxSourceInstallRestartsThroughSystemd(t *testing.T) {
	in := InstallForOS("linux", "dev", "/home/sam/src/admiral/bin/admiral")
	if got, want := commandLines(in), "/home/sam/src/admiral/bin/admiral service restart"; got[len(got)-1] != want {
		t.Errorf("commands %q, want %q last", got, want)
	}
}

func TestALinuxRestartQuotesAPathThatNeedsIt(t *testing.T) {
	got := commandLines(InstallForOS("linux", "0.9.1", "/home/sam/my apps/bin/admiral"))
	if want := "'/home/sam/my apps/bin/admiral' service restart"; got[len(got)-1] != want {
		t.Errorf("commands %q, want %q last", got, want)
	}
}

// noUnixSteps fails on a command that only a Mac or Linux can run.
func noUnixSteps(t *testing.T, in Install) {
	t.Helper()
	for _, c := range commandLines(in) {
		if regexp.MustCompile(`launchctl|systemctl|\$UID|\bcurl\b|\| sh\b`).MatchString(c) {
			t.Errorf("a Windows install shows %q", c)
		}
	}
	if in.RestartNote == "" {
		t.Error("no note on restarting Admiral")
	}
}

const windowsScriptExe = `C:\Users\sam\AppData\Local\Programs\Admiral\bin\admiral.exe`

func TestAWinGetInstallStopsUpgradesWithWinGetAndStarts(t *testing.T) {
	in := InstallForOS("windows", "0.9.1", `C:\Users\sam\AppData\Local\Microsoft\WinGet\Packages\jbuffin.Admiral_Microsoft.Winget.Source_8wekyb3d8bbwe\admiral-0.9.1-windows-amd64\admiral.exe`)
	want := []string{"admiral service stop", "winget upgrade jbuffin.Admiral", "admiral service start"}
	if in.Method != "winget" || !equal(commandLines(in), want) {
		t.Errorf("method %q commands %q, want winget and %q", in.Method, commandLines(in), want)
	}
	noUnixSteps(t, in)
}

func TestAWindowsScriptInstallRunsInstallPs1AgainForTheSameDirectory(t *testing.T) {
	in := InstallForOS("windows", "0.9.1", windowsScriptExe)
	if in.Method != "script" || len(in.Commands) == 0 {
		t.Fatalf("method %q commands %q, want script", in.Method, commandLines(in))
	}
	got := in.Commands[0].Command
	for _, want := range []string{`irm https://`, `install.ps1`, `| iex`, `$env:PREFIX`, `'C:\Users\sam\AppData\Local\Programs\Admiral'`} {
		if !strings.Contains(got, want) {
			t.Errorf("command %q lacks %q", got, want)
		}
	}
	// The newest release may be a Mac-only one, which has no install.ps1.
	if strings.Contains(got, "releases/latest/download") {
		t.Errorf("command %q fetches from the latest release", got)
	}
	noUnixSteps(t, in)
}

// install.ps1 restarts the service, so only an Admiral started by hand is left to restart.
func TestAWindowsScriptInstallAsksOnlyForAHandStartedRestart(t *testing.T) {
	note := InstallForOS("windows", "0.9.1", windowsScriptExe).RestartNote
	if !strings.Contains(note, "did not start as a service") {
		t.Errorf("note %q, want one only for an Admiral that is not a service", note)
	}
}

// Outside a bin folder the script installs a second copy, which restarting this one would not run.
func TestAWindowsInstallOutsideBinSendsThePersonToTheNewCopy(t *testing.T) {
	note := InstallForOS("windows", "0.9.1", `C:\tools\admiral.exe`).RestartNote
	for _, want := range []string{"newly installed", `$env:LOCALAPPDATA\Programs\Admiral\bin\admiral.exe`, "service install"} {
		if !strings.Contains(note, want) {
			t.Errorf("note %q lacks %q", note, want)
		}
	}
	if strings.Contains(note, "the way you started it") {
		t.Errorf("note %q restarts the old copy", note)
	}
}

func TestAWindowsSourceBuildPullsAndRebuilds(t *testing.T) {
	in := InstallForOS("windows", "dev", `C:\Users\o'neil\src\admiral\bin\admiral.exe`)
	got := commandLines(in)
	// PowerShell doubles a quote inside single quotes.
	root := `'C:\Users\o''neil\src\admiral'`
	want := []string{"git -C " + root + " pull", "make -C " + root + " release GOOS=windows"}
	if in.Method != "source" || len(got) < 2 || !equal(got[:2], want) {
		t.Errorf("method %q commands %q, want source and %q first", in.Method, got, want)
	}
	noUnixSteps(t, in)
}
