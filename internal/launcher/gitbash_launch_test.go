// A Windows Claude launch runs in Git Bash, with every hook in exec form.
package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/standing"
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

// oddHome holds what a Windows user name can: a space, a quote and an ampersand.
const oddHome = `C:\Users\Jo O'Neil & co\.admiral`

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

// slashes levels the separator filepath.Join adds, which is this host's.
func slashes(p string) string { return strings.ReplaceAll(p, `\`, "/") }

// hookCalls is what each hook of s runs; a Mac command line and a Windows exec form come out alike.
func hookCalls(t *testing.T, s settingsFile, binary string) []string {
	t.Helper()
	var out []string
	for event, groups := range s.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				argv := strings.Fields(h.Command)
				if binary != "" {
					if len(h.Args) == 0 {
						t.Errorf("%s hook %q has no args, so it is not exec form", event, h.Command)
						continue
					}
					// Exec form takes a real executable on Windows, so the suffix is spelled out.
					if got := slashes(h.Command); got != binary {
						t.Errorf("%s hook command = %q, want %q", event, got, binary)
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
	const binary = `C:/Users/Jo O'Neil & co/.admiral/bin/admiral.exe`
	// The two bundles are built without a disk, so their home can be a Windows one on any host.
	built := func(goos string) map[string]settingsFile {
		out := map[string]settingsFile{}
		for name, m := range map[string]map[string]any{"ship and crew": claudeSettings(goos, oddHome), "chat": claudeChatSettings(goos, oddHome)} {
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			var s settingsFile
			if err := json.Unmarshal(raw, &s); err != nil {
				t.Fatal(err)
			}
			out[name] = s
		}
		return out
	}
	ruledHome := filepath.Join(t.TempDir(), "Jo O'Neil & co")
	mac, windows := built("darwin"), built("windows")
	mac["with allow rules"] = readSettings(t, ruledSettings(t, "darwin", ruledHome))
	windows["with allow rules"] = readSettings(t, ruledSettings(t, "windows", ruledHome))
	for name, s := range windows {
		t.Run(name, func(t *testing.T) {
			want := hookCalls(t, mac[name], "")
			for i := range want {
				want[i] = strings.Replace(want[i], "[Bash|Monitor]", "[Bash|PowerShell|Monitor]", 1)
			}
			slices.Sort(want)
			full := binary
			if name == "with allow rules" {
				full = slashes(ruledHome) + "/bin/admiral.exe"
			}
			if got := hookCalls(t, s, full); !slices.Equal(got, want) {
				t.Errorf("hooks =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

func TestWindowsRestrictedShipsKeepThePinAndTheExecFormHooks(t *testing.T) {
	t.Parallel()
	const binary = `C:/Users/Jo O'Neil & co/.admiral/bin/admiral.exe`
	for _, level := range []standing.Restricted{standing.DraftFix, standing.Investigate} {
		built := func(goos string) settingsFile {
			raw := settingsJSON(t, restrictedSettings(goos, level, nestCheckout, oddHome, nestTemp, nil))
			var s settingsFile
			if err := json.Unmarshal(raw, &s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		got := built("windows")
		if got.Env["CLAUDE_CODE_USE_POWERSHELL_TOOL"] != "0" {
			t.Errorf("%v: env = %v, want the PowerShell tool off", level, got.Env)
		}
		want := hookCalls(t, built("darwin"), "")
		for i := range want {
			want[i] = strings.Replace(want[i], "[Bash|Monitor]", "[Bash|PowerShell|Monitor]", 1)
		}
		slices.Sort(want)
		if calls := hookCalls(t, got, binary); !slices.Equal(calls, want) {
			t.Errorf("%v: hooks =\n%s\nwant\n%s", level, strings.Join(calls, "\n"), strings.Join(want, "\n"))
		}
	}
}

// statusLine takes a command line alone, which Git Bash runs on Windows: it eats a bare backslash.
func TestAWindowsClaudeStatusLineSurvivesGitBash(t *testing.T) {
	t.Parallel()
	const program = `'C:/Users/Jo O'\''Neil & co/.admiral/bin/admiral.exe'`
	for name, c := range map[string]struct {
		settings map[string]any
		want     string
	}{
		"ship": {claudeSettings("windows", oddHome), program + " statusline"},
		"chat": {claudeChatSettings("windows", oddHome), program + " statusline --chat"},
	} {
		// filepath.Join leaves a backslash home as it is off Windows, so only the conversion can turn it.
		line, _ := c.settings["statusLine"].(map[string]any)
		if line["type"] != "command" || line["command"] != c.want {
			t.Errorf("%s statusLine = %v, want the command %q", name, line, c.want)
		}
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
			l := &Launcher{Home: t.TempDir(), Tmux: "/usr/bin/tmux", GOOS: c.goos, isFile: has}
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
