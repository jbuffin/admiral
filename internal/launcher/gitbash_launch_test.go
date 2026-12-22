// A Windows Claude launch runs in Git Bash, with every hook in exec form.
package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

type settingsFile struct {
	Env        map[string]string `json:"env"`
	StatusLine struct {
		Type, Command string
	} `json:"statusLine"`
	Hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type, Command, OnFailure string
			Args                     []string
			Timeout                  int
		} `json:"hooks"`
	} `json:"hooks"`
}

func readSettings(t *testing.T, path string) settingsFile {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s settingsFile
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// claudeSettingsFiles is every settings file an unrestricted Claude launch on goos can be given.
func claudeSettingsFiles(t *testing.T, goos string) map[string]settingsFile {
	t.Helper()
	home := t.TempDir()
	if err := writeBundle(goos, home); err != nil {
		t.Fatal(err)
	}
	return map[string]settingsFile{
		"ship and crew":    readSettings(t, ClaudeSettingsPath(home)),
		"chat":             readSettings(t, claudeChatSettingsPath(home)),
		"with allow rules": readSettings(t, ruledSettings(t, goos, home)),
	}
}

// hookCalls is what each hook of s runs; a Mac command line and a Windows exec form come out alike.
func hookCalls(t *testing.T, s settingsFile, exec bool) []string {
	t.Helper()
	var out []string
	for event, groups := range s.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				argv := strings.Fields(h.Command)
				if exec {
					if len(h.Args) == 0 {
						t.Errorf("%s hook %q has no args, so it is not exec form", event, h.Command)
						continue
					}
					name := h.Command[strings.LastIndexAny(h.Command, `/\`)+1:]
					// Exec form takes a real executable on Windows, so the suffix is spelled out.
					if name != "admiral.exe" {
						t.Errorf("%s hook command = %q, want admiral.exe", event, h.Command)
					}
					argv = append([]string{"admiral"}, h.Args...)
				}
				out = append(out, fmt.Sprintf("%s [%s] %s %q timeout=%d onFailure=%s", event, g.Matcher, h.Type, argv, h.Timeout, h.OnFailure))
			}
		}
	}
	slices.Sort(out)
	return out
}

func TestWindowsClaudeSettingsTurnOffThePowerShellTool(t *testing.T) {
	t.Parallel()
	for name, s := range claudeSettingsFiles(t, "windows") {
		if got := s.Env["CLAUDE_CODE_USE_POWERSHELL_TOOL"]; got != "0" {
			t.Errorf("%s: env CLAUDE_CODE_USE_POWERSHELL_TOOL = %q, want \"0\"", name, got)
		}
		// Set here, it would beat the value a dock sets in the launch environment.
		if got, ok := s.Env["CLAUDE_CODE_GIT_BASH_PATH"]; ok {
			t.Errorf("%s: env pins CLAUDE_CODE_GIT_BASH_PATH = %q, which belongs in the launch environment", name, got)
		}
	}
}

func TestWindowsClaudeHooksRunAdmiralInExecForm(t *testing.T) {
	t.Parallel()
	mac := claudeSettingsFiles(t, "darwin")
	for name, s := range claudeSettingsFiles(t, "windows") {
		t.Run(name, func(t *testing.T) {
			want := hookCalls(t, mac[name], false)
			for i := range want {
				want[i] = strings.Replace(want[i], "[Bash|Monitor]", "[Bash|PowerShell|Monitor]", 1)
			}
			slices.Sort(want)
			if got := hookCalls(t, s, true); !slices.Equal(got, want) {
				t.Errorf("hooks =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

// statusLine takes a command line alone, which Git Bash runs on Windows.
func TestAWindowsClaudeChatStatusLineSurvivesGitBash(t *testing.T) {
	t.Parallel()
	line := claudeSettingsFiles(t, "windows")["chat"].StatusLine
	if line.Type != "command" || !strings.Contains(line.Command, "statusline") || !strings.HasSuffix(line.Command, "--chat") {
		t.Errorf("statusLine = %+v, want the chat status line as a command", line)
	}
	if strings.Contains(line.Command, `\`) {
		t.Errorf("statusLine command %q has a backslash, which Git Bash eats", line.Command)
	}
}

func TestLaunchEnvNamesGitBashOnWindows(t *testing.T) {
	const installed = `C:\Program Files\Git\bin\bash.exe`
	const mine = `D:\mine\bin\bash.exe`
	t.Setenv("CLAUDE_CODE_GIT_BASH_PATH", "")
	t.Setenv("ProgramFiles", `C:\Program Files`)
	has := func(p string) bool {
		p = strings.ReplaceAll(p, "/", `\`)
		return strings.EqualFold(p, installed) || strings.EqualFold(p, mine)
	}
	for _, c := range []struct {
		name, goos string
		dock       map[string]string
		want       string
	}{
		{name: "windows", goos: "windows", want: installed},
		{name: "the dock's own value wins", goos: "windows", dock: map[string]string{"CLAUDE_CODE_GIT_BASH_PATH": mine}, want: mine},
		{name: "a Mac", goos: "darwin"},
		{name: "Linux", goos: "linux"},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := &Launcher{Home: t.TempDir(), Tmux: "/usr/bin/tmux", goos: c.goos, isFile: has}
			got := l.shipEnv(config.Harness{Name: "claude", Env: c.dock})["CLAUDE_CODE_GIT_BASH_PATH"]
			if !strings.EqualFold(strings.ReplaceAll(got, "/", `\`), c.want) {
				t.Errorf("CLAUDE_CODE_GIT_BASH_PATH = %q, want %q", got, c.want)
			}
		})
	}
}

// Claude Code names a Windows project's transcript folder from the whole path, drive included.
func TestAWindowsProjectSlug(t *testing.T) {
	t.Parallel()
	if got, want := ProjectSlug(`C:\Users\me\work\acme`), "C--Users-me-work-acme"; got != want {
		t.Errorf("ProjectSlug = %q, want %q", got, want)
	}
}
