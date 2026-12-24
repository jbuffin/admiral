// Setup and doctor on a Windows station with a Claude fleet and no Git for Windows.
package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

const installGit = "winget install Git.Git"

// windowsStation is a Windows host with a Git Bash or none, over an empty Admiral home.
func windowsStation(t *testing.T, goos, gitBash string) (admiralDir string) {
	t.Helper()
	admiralDir = t.TempDir()
	testexe.SetHome(t, t.TempDir())
	t.Setenv("ADMIRAL_HOME", admiralDir)
	t.Setenv("PATH", "")
	t.Setenv("CLAUDE_CODE_GIT_BASH_PATH", "")
	t.Setenv("ProgramFiles", `C:\Program Files`)
	t.Setenv("ProgramFiles(x86)", `C:\Program Files (x86)`)
	t.Setenv("LOCALAPPDATA", `C:\Users\me\AppData\Local`)
	pg, pl, pf := hostGOOS, doctorLookPath, hostIsFile
	t.Cleanup(func() { hostGOOS, doctorLookPath, hostIsFile = pg, pl, pf })
	hostGOOS = goos
	doctorLookPath = func(string) (string, error) { return "", errors.New("not found") }
	fold := func(p string) string { return strings.ToLower(strings.ReplaceAll(p, "/", `\`)) }
	hostIsFile = func(p string) bool { return gitBash != "" && fold(p) == fold(gitBash) }
	return admiralDir
}

// The executables don't exist, so setup's sandbox probes can never call a model.
const (
	claudeFleet = `{"name":"Work","claude":{"executable":"/nonexistent/claude"}}`
	codexFleet  = `{"name":"Work","codex":{"executable":"/nonexistent/codex"}}`
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorOnWindowsSaysHowToInstallGit(t *testing.T) {
	const installed = `C:\Program Files\Git\bin\bash.exe`
	const own = `D:\own\bin\bash.exe`
	withOwn := `{"name":"Work","claude":{"env":{"CLAUDE_CODE_GIT_BASH_PATH":"D:\\own\\bin\\bash.exe"}}}`
	for _, c := range []struct {
		name, goos, gitBash, fleet string
		warns                      bool
	}{
		{"a Claude fleet without Git Bash", "windows", "", claudeFleet, true},
		{"Git Bash installed", "windows", installed, claudeFleet, false},
		{"the dock names its own Git Bash", "windows", own, withOwn, false},
		{"no Claude dock", "windows", "", codexFleet, false},
		{"a Mac", "darwin", "", claudeFleet, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := windowsStation(t, c.goos, c.gitBash)
			writeFile(t, filepath.Join(dir, config.FileName), `{"version":1,"fleets":{"work":`+c.fleet+`}}`)
			var out bytes.Buffer
			if err := Doctor(nil, IO{Out: &out, Err: &out}); err != nil {
				t.Fatalf("Doctor: %v, want warnings only", err)
			}
			warned := false
			for _, line := range strings.Split(out.String(), "\n") {
				warned = warned || strings.HasPrefix(line, "warning: ") && strings.Contains(line, installGit)
			}
			if warned != c.warns {
				t.Errorf("output %q: warns to %s = %v, want %v", out.String(), installGit, warned, c.warns)
			}
		})
	}
}

// Doctor only warns, so a config it cannot use is no reason to fail either.
func TestDoctorOnWindowsNeverFails(t *testing.T) {
	for _, c := range []struct{ name, config string }{
		{name: "no config.json"},
		{name: "a config.json that is not JSON", config: "{"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := windowsStation(t, "windows", "")
			if c.config != "" {
				writeFile(t, filepath.Join(dir, config.FileName), c.config)
			}
			var out bytes.Buffer
			if err := Doctor(nil, IO{Out: &out, Err: &out}); err != nil {
				t.Fatalf("Doctor: %v\n%s", err, out.String())
			}
		})
	}
}

// A person may run doctor before setup, and it only reports.
func TestDoctorMakesNoHomeAndNeverFailsOnOne(t *testing.T) {
	const installed = `C:\Program Files\Git\bin\bash.exe`
	for _, c := range []struct {
		name, goos, gitBash string
		uncreatable         bool
		warns               bool
	}{
		{name: "Windows with no home and no Git Bash", goos: "windows", warns: true},
		{name: "Windows with no home and Git Bash", goos: "windows", gitBash: installed},
		{name: "a Mac with no home", goos: "darwin"},
		{name: "Windows with a home that cannot be made", goos: "windows", uncreatable: true, warns: true},
		{name: "a Mac with a home that cannot be made", goos: "darwin", uncreatable: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(windowsStation(t, c.goos, c.gitBash), "missing")
			if c.uncreatable {
				file := filepath.Join(t.TempDir(), "file")
				writeFile(t, file, "")
				dir = filepath.Join(file, "home")
			}
			t.Setenv("ADMIRAL_HOME", dir)
			var out bytes.Buffer
			if err := Doctor(nil, IO{Out: &out, Err: &out}); err != nil {
				t.Fatalf("Doctor: %v\n%s", err, out.String())
			}
			if _, err := os.Stat(dir); err == nil {
				t.Errorf("Doctor made %s", dir)
			}
			got := out.String()
			if warned := strings.Contains(got, installGit); warned != c.warns || strings.Contains(got, "fleet") {
				t.Errorf("output %q: warns to %s = %v, want %v and no fleet named", got, installGit, warned, c.warns)
			}
			if !c.warns && got != "no problems found\n" {
				t.Errorf("output %q, want only \"no problems found\"", got)
			}
		})
	}
}

func TestSetupOnWindowsRefusesAClaudeFleetWithoutGitBash(t *testing.T) {
	answers := `{"fleets":{"work":` + claudeFleet + `}}`
	// Already what setup would write, so a rerun has nothing to change.
	existing := `{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":"/nonexistent/claude","env":{"CLAUDE_CONFIG_DIR":"~/.claude"}}}}}`
	for _, c := range []struct {
		name     string
		existing string // config.json before setup, if any
		flags    []string
		stdin    string
	}{
		{name: "--yes", flags: []string{"--yes"}},
		{name: "--dry-run", flags: []string{"--dry-run"}},
		{name: "--answers, confirmed at the prompt", stdin: "y\n"},
		{name: "rerun with nothing to change", existing: existing, flags: []string{"--yes"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := windowsStation(t, "windows", "")
			path := filepath.Join(dir, config.FileName)
			if c.existing != "" {
				writeFile(t, path, c.existing)
			}
			file := filepath.Join(t.TempDir(), "answers.json")
			writeFile(t, file, answers)
			var out bytes.Buffer
			err := Setup(append([]string{"--answers", file}, c.flags...), IO{In: strings.NewReader(c.stdin), Out: &out, Err: &out})
			if err == nil || !strings.Contains(err.Error()+out.String(), installGit) {
				t.Errorf("Setup = %v, output %q; want a refusal saying %s", err, out.String(), installGit)
			}
			got, readErr := os.ReadFile(path)
			if c.existing == "" && !errors.Is(readErr, fs.ErrNotExist) {
				t.Errorf("a refused setup wrote config.json: %s", got)
			}
			if c.existing != "" && string(got) != c.existing {
				t.Errorf("a refused setup changed config.json: %s", got)
			}
		})
	}
}

// promptEdit is someone at the prompt who says yes, and changes the machine before the first answer.
type promptEdit struct{ edit func() }

func (r *promptEdit) Read(p []byte) (int, error) {
	if r.edit != nil {
		r.edit()
		r.edit = nil
	}
	return copy(p, "y\n"), nil
}

func TestSetupChecksGitBashAgainWhenItPlansAgain(t *testing.T) {
	const theirs = `{"version":1,"fleets":{"side":{"name":"Side","codex":{"executable":"/nonexistent/codex"}}}}`
	dir := windowsStation(t, "windows", `C:\Program Files\Git\bin\bash.exe`)
	path := filepath.Join(dir, config.FileName)
	file := filepath.Join(t.TempDir(), "answers.json")
	writeFile(t, file, `{"fleets":{"work":`+claudeFleet+`}}`)
	in := &promptEdit{edit: func() {
		writeFile(t, path, theirs)
		hostIsFile = func(string) bool { return false }
	}}
	var out bytes.Buffer
	err := Setup([]string{"--answers", file}, IO{In: in, Out: &out, Err: &out})
	if err == nil || !strings.Contains(err.Error(), installGit) {
		t.Errorf("Setup = %v, output %q; want a refusal saying %s", err, out.String(), installGit)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != theirs {
		t.Errorf("config.json = %s (%v), want it as the other writer left it", got, err)
	}
}

func TestSetupOnWindowsGoesAheadWhenNothingIsMissing(t *testing.T) {
	const own = `D:\own\bin\bash.exe`
	withOwn := `{"name":"Work","claude":{"executable":"/nonexistent/claude","env":{"CLAUDE_CODE_GIT_BASH_PATH":"D:\\own\\bin\\bash.exe"}}}`
	for _, c := range []struct{ name, goos, gitBash, fleet string }{
		{"the dock names its own Git Bash", "windows", own, withOwn},
		{"Git Bash installed", "windows", `C:\Program Files\Git\bin\bash.exe`, claudeFleet},
		{"a fleet without Claude", "windows", "", codexFleet},
		{"a Mac", "darwin", "", claudeFleet},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := windowsStation(t, c.goos, c.gitBash)
			file := filepath.Join(t.TempDir(), "answers.json")
			writeFile(t, file, `{"fleets":{"work":`+c.fleet+`}}`)
			var out bytes.Buffer
			if err := Setup([]string{"--answers", file, "--yes"}, IO{In: strings.NewReader(""), Out: &out, Err: &out}); err != nil {
				t.Fatalf("Setup: %v\n%s", err, out.String())
			}
			if _, err := os.Stat(filepath.Join(dir, config.FileName)); err != nil {
				t.Errorf("config.json: %v", err)
			}
		})
	}
}

func TestSetupOnWindowsOnlyWarnsAboutAFleetItLeavesAlone(t *testing.T) {
	dir := windowsStation(t, "windows", "")
	writeFile(t, filepath.Join(dir, config.FileName), `{"version":1,"fleets":{"work":`+claudeFleet+`}}`)
	file := filepath.Join(t.TempDir(), "answers.json")
	writeFile(t, file, `{"fleets":{"side":{"name":"Side","codex":{"executable":"/nonexistent/codex"}}}}`)
	var out bytes.Buffer
	if err := Setup([]string{"--answers", file, "--yes"}, IO{In: strings.NewReader(""), Out: &out, Err: &out}); err != nil {
		t.Fatalf("Setup: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), installGit) {
		t.Errorf("output %q does not say to %s", out.String(), installGit)
	}
}
