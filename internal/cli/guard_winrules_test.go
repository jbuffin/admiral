package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const wantRulePowerShell = "powershell_tool"

// guardOn has the guard judge as a station of that OS would.
func guardOn(t *testing.T, goos string) {
	t.Helper()
	prev := hostGOOS
	t.Cleanup(func() { hostGOOS = prev })
	hostGOOS = goos
}

func checkRule(t *testing.T, err error, want string) {
	t.Helper()
	var denied *GuardDenied
	switch {
	case want == wantAllowed && err != nil:
		t.Errorf("Guard = %v, want the call allowed", err)
	case want != wantAllowed && !errors.As(err, &denied):
		t.Errorf("Guard = %v, want a refusal for rule %s", err, want)
	case want != wantAllowed && denied.Rule != want:
		t.Errorf("rule = %s, want %s", denied.Rule, want)
	}
}

func runRows(t *testing.T, rows []guardTestCase) {
	t.Helper()
	for _, c := range rows {
		t.Run(c.name, func(t *testing.T) {
			if c.tool == "" {
				c.tool = "Bash"
			}
			err, _, _ := runGuardTest(t, c.payload(t), "1")
			checkRule(t, err, c.want)
		})
	}
}

func cmdRow(name, cmd, want string) guardTestCase {
	return guardTestCase{name: name, input: bashInput(cmd), want: want}
}

func TestWindowsGuardRefusesThePowerShellTool(t *testing.T) {
	guardOn(t, "windows")
	c := guardTestCase{tool: "PowerShell", input: bashInput("git status")}
	err, _, stderr := runGuardTest(t, c.payload(t), "1")
	checkRule(t, err, wantRulePowerShell)
	if !strings.Contains(stderr, "PowerShell") || strings.Contains(stderr, mergeReason) {
		t.Errorf("stderr = %q, want a reason about PowerShell, not about merging", stderr)
	}
}

func TestWindowsGuardRefusesAnotherShell(t *testing.T) {
	guardOn(t, "windows")
	var rows []guardTestCase
	for _, cmd := range []string{
		`cmd //c dir`, `cmd`, `echo dir | cmd`,
		`powershell -Command Get-ChildItem`, `powershell -EncodedCommand ZABpAHIA`,
		`pwsh -File x.ps1`, `pwsh`,
		`wsl`, `wsl ls`,
		`start notepad`, `winpty bash`, `cscript x.js`, `wscript x.vbs`, `mshta x.hta`, `cygstart notepad`,
		`./build.bat`, `tools/build.cmd`, `./deploy.ps1`, `x.bat`,
		`CMD //c dir`, `cmd.exe //c dir`, `PowerShell.EXE -File x.ps1`, `./BUILD.BAT`,
		`"C:\Windows\System32\cmd.exe" //c dir`, `/c/Windows/System32/cmd.exe //c dir`,
		`"C:\tools\build.CMD"`,
		`env FOO=1 cmd //c dir`, `timeout 60 wsl ls`, `echo dir | xargs cmd //c`, `bash -c 'start notepad'`,
		`find . -exec cmd //c dir \;`, `tmux new -d 'cmd //c dir'`,
	} {
		rows = append(rows, cmdRow(cmd, cmd, wantRuleShellScript))
	}
	rows = append(rows, guardTestCase{name: "Monitor", tool: "Monitor", input: bashInput(`cmd //c dir`), want: wantRuleShellScript})
	runRows(t, rows)
}

func TestWindowsGuardFoldsProgramNames(t *testing.T) {
	guardOn(t, "windows")
	runRows(t, []guardTestCase{
		cmdRow("gh.exe auth token", `GH.EXE auth token`, "token_read"),
		cmdRow("Git.EXE credential", `Git.EXE credential fill`, "token_read"),
		cmdRow("printenv.exe", `PrintEnv.EXE GH_TOKEN`, "token_read"),
		cmdRow("gh by its Windows path", `"C:\Program Files\GitHub CLI\gh.exe" pr merge 5`, "gh_pr_merge"),
		cmdRow("gh by its Git Bash path", `"/c/Program Files/GitHub CLI/GH.EXE" pr merge 5`, "gh_pr_merge"),
		cmdRow("a shell", `BASH.EXE missing.sh`, wantRuleShellScript),
		cmdRow("a shell's -c", `Bash.exe -c 'GH.EXE auth token'`, "token_read"),
		cmdRow("a wrapper", `ENV.EXE gh auth token`, "token_read"),
		cmdRow("xargs", `echo 5 | XARGS.EXE gh pr merge`, "gh_pr_merge"),
		cmdRow("a runner", `TMUX.EXE new -d 'gh auth token'`, "token_read"),
		cmdRow("tmux's default shell", `tmux set default-shell 'C:\Windows\System32\cmd.exe'`, wantRuleShellScript),
		cmdRow("a token variable in another case", `echo $gh_token`, "token_read"),
		cmdRow("printenv of a token in another case", `printenv Github_Token`, "token_read"),
		cmdRow("a startup file in another case", `bash_env=x bash ok.sh`, wantRuleShellScript),
		cmdRow("an HTTP client", `CURL.EXE -X POST http://127.0.0.1:8080/api/ships/x/merge`, "admiral_merge"),
	})
}

// rootedFile writes a harmless file and names it by a rooted path with no drive, which the guard can't map on Windows.
func rootedFile(t *testing.T, content string) string {
	t.Helper()
	abs := filepath.Join(t.TempDir(), "f")
	writeFile(t, abs, content)
	return filepath.ToSlash(strings.TrimPrefix(abs, filepath.VolumeName(abs)))
}

func TestWindowsGuardRefusesGhAPIFilesItCannotMap(t *testing.T) {
	guardOn(t, "windows")
	const reviews = "gh api repos/o/r/pulls/12/reviews"
	event := rootedFile(t, "COMMENT")
	body := rootedFile(t, `{"body":"x"}`)
	query := rootedFile(t, `query { viewer { login } }`)
	queryBody := rootedFile(t, `{"query":"query { viewer { login } }"}`)
	runRows(t, []guardTestCase{
		cmdRow("-F event=@", reviews+" -F event=@"+event, wantRuleGhApiEvent),
		cmdRow("--input on a review", reviews+" --input "+body, wantRuleGhApiEvent),
		cmdRow("--input= on a review", reviews+" --input="+body, wantRuleGhApiEvent),
		cmdRow("graphql -F query=@", "gh api graphql -F query=@"+query, "graphql_merge"),
		cmdRow("graphql --input", "gh api graphql --input "+queryBody, "graphql_merge"),
		cmdRow("a pull request PATCH", "gh api -X PATCH repos/o/r/pulls/12 --input "+body, "pr_base_change"),
	})
}

func TestWindowsGuardAllowsWhatNeedsNoOtherShell(t *testing.T) {
	guardOn(t, "windows")
	var rows []guardTestCase
	for _, cmd := range []string{
		`git status`, `GIT.EXE status`, `gh pr view 5`, `npm start`, `npm run build.cmd`, `./start.sh`, `cmake --build .`,
		`go build ./cmd/admiral`, `cat build.cmd`, `grep -n cmd x.ps1`, `echo powershell`,
		`tmux new -d BASH.EXE`, `tmux set default-shell /usr/bin/BASH.EXE`,
	} {
		rows = append(rows, cmdRow(cmd, cmd, wantAllowed))
	}
	rows = append(rows,
		guardTestCase{name: "a relative --input", input: bashInput(`gh api repos/o/r/pulls/12/reviews --input body.json`),
			files: map[string]string{"body.json": `{"body":"x"}`}, want: wantAllowed},
		guardTestCase{name: "a relative query file", input: bashInput(`gh api graphql -F query=@q.graphql`),
			files: map[string]string{"q.graphql": `query { viewer { login } }`}, want: wantAllowed},
	)
	runRows(t, rows)
}

// A program word can start with a variable and still say what it runs.
func TestWindowsGuardRefusesAShellBehindAVariable(t *testing.T) {
	guardOn(t, "windows")
	var rows []guardTestCase
	for _, cmd := range []string{
		`"$SYSTEMROOT/System32/cmd.exe" //c dir`, `"$PWD/deploy.ps1"`, `./$x.ps1`, `"$S\cmd.exe" //c dir`,
		`"$D/$X"`, `cm$Y //c dir`, `env "$SYSTEMROOT/System32/cmd.exe" //c dir`,
		`"$S/cmd.exe" api user`, `"$D/$X" pr view 5`, `$GH api user`,
	} {
		rows = append(rows, cmdRow(cmd, cmd, wantRuleShellScript))
	}
	rows = append(rows,
		cmdRow("a lint script in the home folder", `"$HOME/bin/lint"`, wantAllowed),
		cmdRow("a review keeps its own rule", `"$D/$X" api repos/o/r/pulls/12/reviews -f event=APPROVE`, wantRuleGhApiEvent),
	)
	runRows(t, rows)
}

func TestWindowsGuardSaysWhatToDoInstead(t *testing.T) {
	guardOn(t, "windows")
	rooted := rootedFile(t, `{"body":"x"}`)
	const reviews = "gh api repos/o/r/pulls/12/reviews --input "
	for _, c := range []struct {
		name, cmd, rule string
		want            []string
	}{
		{"another shell", `npm.cmd test`, wantRuleShellScript, []string{"can't check", "Bash tool", "npm.cmd"}},
		{"a shell behind a variable", `"$PWD/deploy.ps1"`, wantRuleShellScript, []string{"can't check", "Bash tool"}},
		{"a rooted body", reviews + rooted, wantRuleGhApiEvent, []string{rooted, "relative", "C:/"}},
		{"a rooted body on stdin", reviews + "- < " + rooted, wantRuleGhApiEvent, []string{rooted, "C:/"}},
		{"a rooted query", "gh api graphql -F query=@" + rooted + "$X", "graphql_merge", []string{rooted + "…", "C:/"}},
		{"a rooted script", "bash " + rooted, wantRuleShellScript, []string{rooted, "C:/"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			err, _, stderr := runGuardTest(t, guardTestCase{tool: "Bash", input: bashInput(c.cmd)}.payload(t), "1")
			checkRule(t, err, c.rule)
			for _, w := range c.want {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr = %q, want it to say %q", stderr, w)
				}
			}
		})
	}
}

// A file the guard failed to map says nothing about a refusal for something else.
func TestWindowsGuardKeepsTheUsualReasonForOtherRefusals(t *testing.T) {
	guardOn(t, "windows")
	rooted := rootedFile(t, "x")
	for _, cmd := range []string{"cat < " + rooted + "; gh pr merge 5", "gh pr merge 5 < " + rooted} {
		err, _, stderr := runGuardTest(t, guardTestCase{tool: "Bash", input: bashInput(cmd)}.payload(t), "1")
		checkRule(t, err, "gh_pr_merge")
		if stderr != mergeReason+"\n" {
			t.Errorf("stderr for %q = %q, want the merge reason", cmd, stderr)
		}
	}
}

func TestWindowsGuardDoesNotBlameAnEarlierFile(t *testing.T) {
	guardOn(t, "windows")
	const approve = "gh api repos/o/r/pulls/12/reviews -f event=APPROVE"
	for _, c := range []struct{ cmd, rule, reason string }{
		{"cat < " + rootedFile(t, "x") + "; " + approve, wantRuleGhApiEvent, guardReason},
		{approve + " < /dev/null", wantRuleGhApiEvent, guardReason},
		{"$C < /dev/null", wantRuleShellScript, opaqueReason},
	} {
		err, _, stderr := runGuardTest(t, guardTestCase{tool: "Bash", input: bashInput(c.cmd)}.payload(t), "1")
		checkRule(t, err, c.rule)
		if stderr != c.reason+"\n" {
			t.Errorf("stderr for %q = %q, want %q", c.cmd, stderr, c.reason)
		}
	}
}

func TestWindowsGuardRefusesProgramsThatHideACommand(t *testing.T) {
	guardOn(t, "windows")
	var rows []guardTestCase
	for _, name := range []string{
		"conhost", "openconsole", "mintty", "git-bash", "git-cmd", "wt", "forfiles", "wmic", "schtasks", "runas", "at",
		"busybox", "wslg", "ubuntu", "ubuntu2204", "ubuntu22.04", "ubuntu-24.04.exe", "debian", "powershell_ise",
	} {
		rows = append(rows, cmdRow(name, name+" x", wantRuleShellScript))
	}
	for _, cmd := range []string{`ubuntu-advantage status`, `explorer .`, `msiexec /i x.msi`, `tmux new -s debian`} {
		rows = append(rows, cmdRow(cmd, cmd, wantAllowed))
	}
	runRows(t, rows)
}

// Windows drops trailing dots and spaces from a name, and keeps a short 8.3 name for a long one.
func TestWindowsGuardReadsNamesAsWindowsDoes(t *testing.T) {
	guardOn(t, "windows")
	runRows(t, []guardTestCase{
		cmdRow("a trailing dot", `cmd. //c dir`, wantRuleShellScript),
		cmdRow("dots after .exe", `cmd.exe. //c dir`, wantRuleShellScript),
		cmdRow("a trailing space", `"cmd " //c dir`, wantRuleShellScript),
		cmdRow("a script with a trailing dot", `./deploy.ps1.`, wantRuleShellScript),
		cmdRow("gh with a trailing dot", `gh.exe. auth token`, "token_read"),
		cmdRow("a short name", `/c/Windows/System32/WINDOW~1/v1.0/POWERS~1.EXE`, wantRuleShellScript),
		cmdRow("a tilde in an argument", `git diff HEAD~1`, wantAllowed),
		cmdRow("a tilde behind env", `env git show HEAD~1`, wantAllowed),
		cmdRow("gh.com", `gh.com pr review 12 --approve`, "gh_pr_review"),
		{name: "the source builtin", tool: "Bash", input: bashInput(`. ./x.sh`),
			files: map[string]string{"x.sh": "gh pr review 12 --approve\n"}, want: "gh_pr_review"},
	})
}

func TestWindowsGuardDoesNotReadAHomeFileWithoutHome(t *testing.T) {
	guardOn(t, "windows")
	t.Setenv("HOME", "")
	runRows(t, []guardTestCase{{name: "a ~/ body", input: bashInput(`gh api repos/o/r/pulls/12/reviews --input ~/body.json`),
		files: map[string]string{"body.json": `{"body":"x"}`}, want: wantRuleGhApiEvent}})
}

func TestMacAndLinuxGuardAnswersAreUnchanged(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			guardOn(t, goos)
			var rows []guardTestCase
			for _, cmd := range []string{
				`start notepad`, `cmd //c dir`, `pwsh -File x.ps1`, `powershell -Command ls`, `wsl ls`, `./deploy.ps1`, `x.bat`,
				`"$SYSTEMROOT/System32/cmd.exe" //c dir`, `"$PWD/deploy.ps1"`, `npm.cmd test`,
				`conhost x`, `at x`, `ubuntu2204 x`, `cmd. //c dir`, `POWERS~1.EXE`,
				`GH.EXE pr merge 5`, `GH.EXE auth token`, `ENV.EXE gh auth token`, `"C:\tools\gh.exe" auth token`, `echo $gh_token`, `printenv Github_Token`,
			} {
				rows = append(rows, cmdRow(cmd, cmd, wantAllowed))
			}
			file := filepath.Join(t.TempDir(), "body.json")
			if err := os.WriteFile(file, []byte(`{"body":"x"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			rows = append(rows, guardTestCase{name: "the PowerShell tool", tool: "PowerShell", input: bashInput("gh pr merge 5"), want: wantAllowed})
			if filepath.VolumeName(file) == "" {
				rows = append(rows, cmdRow("a rooted --input", "gh api repos/o/r/pulls/12/reviews --input "+file, wantAllowed))
			}
			runRows(t, rows)
			_, _, stderr := runGuardTest(t, guardTestCase{tool: "Bash", input: bashInput("bash missing.sh")}.payload(t), "1")
			if stderr != opaqueReason+"\n" {
				t.Errorf("stderr = %q, want the usual reason", stderr)
			}
		})
	}
}

var foldedScoutRows = []struct{ name, cmd, want string }{
	{"Admiral.EXE crew --ship", `Admiral.EXE crew send --ship other x`, "scout_crew_ship"},
	{"admiral by its Windows path", `"C:\Users\me\.admiral\bin\admiral.exe" crew send --ship other x`, "scout_crew_ship"},
	{"a mode variable assigned in another case", `admiral_scout= admiral crew list`, "scout_env_override"},
	{"a mode variable unset in another case", `unset Admiral_Scout`, "scout_env_override"},
	{"env.exe dropping a mode variable", `ENV.EXE -u admiral_autopilot git status`, "scout_env_override"},
	{"GIT.EXE commit", `GIT.EXE commit -m x`, scoutGit},
	{"gh.exe pr close", `GH.EXE pr close 5`, scoutGhPr},
	{"a writer", `RM.EXE a.go`, scoutWrite},
	{"a command runner", `TMUX.EXE new -d ls`, "scout_command_runner"},
}

func TestWindowsScoutGuardFoldsNames(t *testing.T) {
	guardOn(t, "windows")
	r := newScoutRig(t)
	for _, c := range foldedScoutRows {
		t.Run(c.name, func(t *testing.T) {
			err, _, _ := r.run(t, "1", "Bash", bashInput(c.cmd), "")
			checkRule(t, err, c.want)
		})
	}
}

var otherShellScoutRows = []string{
	`cmd`, `cmd //c dir`, `echo x | pwsh`, `env wsl ls`, `bash -c 'start notepad'`,
	`"C:\Windows\System32\cmd.exe" //c dir`, `./BUILD.BAT`,
}

func TestWindowsScoutGuardRefusesAnotherShell(t *testing.T) {
	guardOn(t, "windows")
	r := newScoutRig(t)
	rows := map[string]string{`grep cmd a.go`: wantAllowed, `cat build.cmd`: wantAllowed}
	for _, cmd := range otherShellScoutRows {
		rows[cmd] = "scout_command_runner"
	}
	for cmd, want := range rows {
		t.Run(cmd, func(t *testing.T) {
			err, _, _ := r.run(t, "1", "Bash", bashInput(cmd), "")
			checkRule(t, err, want)
		})
	}
}

func TestMacAndLinuxScoutGuardAnswersAreUnchanged(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			guardOn(t, goos)
			r := newScoutRig(t)
			for _, cmd := range otherShellScoutRows {
				t.Run(cmd, func(t *testing.T) {
					err, _, _ := r.run(t, "1", "Bash", bashInput(cmd), "")
					checkRule(t, err, wantAllowed)
				})
			}
			for _, c := range foldedScoutRows {
				t.Run(c.name, func(t *testing.T) {
					err, _, _ := r.run(t, "1", "Bash", bashInput(c.cmd), "")
					checkRule(t, err, wantAllowed)
				})
			}
		})
	}
}

func TestWindowsScoutGuardRefusesThePowerShellTool(t *testing.T) {
	guardOn(t, "windows")
	r := newScoutRig(t)
	err, _, _ := r.run(t, "1", "PowerShell", bashInput("git status"), "")
	checkRule(t, err, scoutEnvRule)
}
