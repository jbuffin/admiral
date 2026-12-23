// Tests that a Windows Codex approval is logged with the script inside its PowerShell wrapper.
package permlog_test

import (
	"encoding/json"
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

// Each command is written as Codex joins its argv into one string.
const pwsh = `"C:\\Program Files\\PowerShell\\7\\pwsh.exe"`

const wrapped = pwsh + ` -Command 'git status'`

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func approval(command, extra string) string {
	return `{"id":1,"method":"item/commandExecution/requestApproval","params":{"threadId":"th","itemId":"i1","command":` +
		jsonString(command) + `,"cwd":"C:\\w"` + extra + `}}`
}

func reviewed(action string) string {
	return `{"method":"item/autoApprovalReview/completed","params":{"threadId":"th","reviewId":"r1","targetItemId":"i1",` +
		`"review":{"status":"approved"},"action":` + action + `}}`
}

func reviewedCommand(command string) string {
	return reviewed(`{"type":"command","command":` + jsonString(command) + `,"cwd":"C:\\w","source":"unifiedExec"}`)
}

func asked(t *testing.T, tr *permlog.CodexTracker, lines ...string) permlog.Call {
	t.Helper()
	evs := frames(t, tr, lines...)
	if len(evs) == 0 || evs[0].Ev != "ask" || evs[0].Call == nil {
		t.Fatalf("no ask was logged: %+v", evs)
	}
	return *evs[0].Call
}

var powershellCommands = map[string]struct{ command, script string }{
	"pwsh":                 {wrapped, "git status"},
	"Windows PowerShell":   {`"C:\\WINDOWS\\System32\\WindowsPowerShell\\v1.0\\powershell.exe" -NoProfile -Command 'git status'`, "git status"},
	"by name, any case":    {`PowerShell.EXE -nologo -noprofile -command 'git status'`, "git status"},
	"a quote inside":       {pwsh + ` -Command "echo 'hi there'; git status"`, `echo 'hi there'; git status`},
	"joined quoted chunks": {pwsh + ` -Command "echo 'a' "'$env:X'`, `echo 'a' $env:X`},
	"a caret":              {pwsh + ` -Command 'git log HEAD''^'`, `git log HEAD^`},
	"a backslash":          {pwsh + ` -Command "Get-Content C:\\w\\a \"b\""`, `Get-Content C:\w\a "b"`},
	"several lines":        {pwsh + " -Command 'git fetch\ngit status'", "git fetch\ngit status"},
}

func TestAWindowsCodexApprovalLogsTheScriptInsideThePowerShellWrapper(t *testing.T) {
	for name, c := range powershellCommands {
		t.Run(name, func(t *testing.T) {
			call := asked(t, permlog.NewCodexTrackerFor("windows"), approval(c.command, ""))
			if call.Command != c.script || call.Kind != "shell" || call.Cwd != `C:\w` {
				t.Errorf("call = %+v, want the shell command %q in C:\\w", call, c.script)
			}
		})
	}
}

func TestAWindowsCodexReviewLogsTheScriptInsideThePowerShellWrapper(t *testing.T) {
	for name, c := range powershellCommands {
		t.Run(name, func(t *testing.T) {
			if call := asked(t, permlog.NewCodexTrackerFor("windows"), reviewedCommand(c.command)); call.Command != c.script {
				t.Errorf("command = %q, want %q", call.Command, c.script)
			}
		})
	}
}

// commandActions is Codex's summary of a bash command, which leaves parts of it out.
func TestAWindowsCodexBashCommandIsLoggedWhole(t *testing.T) {
	const bash = `bash -lc 'npm test | tee out'`
	c := asked(t, permlog.NewCodexTrackerFor("windows"), approval(bash, `,"commandActions":[{"type":"unknown","command":"npm test"}]`))
	if c.Command != bash {
		t.Errorf("command = %q, want %q", c.Command, bash)
	}
}

func TestAWindowsCodexCommandThatIsNotOnePowerShellScriptIsLoggedWhole(t *testing.T) {
	for name, command := range map[string]string{
		"encoded":                pwsh + ` -EncodedCommand ZwBpAHQA`,
		"a file":                 pwsh + ` -File deploy.ps1`,
		"an unknown flag":        pwsh + ` -ExecutionPolicy Bypass -Command 'git status'`,
		"after the script":       pwsh + ` -Command 'git status' extra`,
		"no script":              pwsh + ` -Command`,
		"an empty script":        pwsh + ` -Command ''`,
		"no flag":                pwsh + ` 'git status'`,
		"a broken quote":         pwsh + ` -Command 'git status`,
		"a broken double quote":  pwsh + ` -Command "git status\"`,
		"not as Codex quotes it": `C:\pwsh.exe -Command 'git status'`,
		"another program":        `cmd.exe /c 'git status'`,
		"a look-alike program":   `pwsh.cmd -Command 'git status'`,
	} {
		t.Run(name, func(t *testing.T) {
			if c := asked(t, permlog.NewCodexTrackerFor("windows"), approval(command, "")); c.Command != command {
				t.Errorf("command = %q, want it unchanged", c.Command)
			}
		})
	}
}

// One command item can raise several execve reviews, so each keeps its own program's arguments.
func TestAWindowsCodexReviewOfOneProgramKeepsItsArguments(t *testing.T) {
	c := asked(t, permlog.NewCodexTrackerFor("windows"),
		reviewed(`{"type":"execve","program":"git.exe","argv":["git","push"],"cwd":"C:\\w","source":"shell"}`))
	if c.Command != "git push" {
		t.Errorf("command = %q, want %q", c.Command, "git push")
	}
}

func TestAMacOrLinuxCodexCommandIsStillLoggedAsSent(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		for _, frame := range []string{approval(wrapped, ""), reviewedCommand(wrapped)} {
			if c := asked(t, permlog.NewCodexTrackerFor(goos), frame); c.Command != wrapped {
				t.Errorf("%s: command = %q, want it unchanged", goos, c.Command)
			}
		}
	}
}
