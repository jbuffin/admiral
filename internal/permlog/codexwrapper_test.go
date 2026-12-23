// Tests that a Windows Codex approval is logged with the command inside its pwsh wrapper.
package permlog_test

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

// wrapped is a command as a JSON string's content, the way Codex on Windows hands it to pwsh.
const wrapped = `\"C:\\Program Files\\PowerShell\\7\\pwsh.exe\" -Command 'git status'`

const unwrapped = `"C:\Program Files\PowerShell\7\pwsh.exe" -Command 'git status'`

func approval(actions string) string {
	return `{"id":1,"method":"item/commandExecution/requestApproval","params":{"threadId":"th","itemId":"i1","command":"` + wrapped + `","cwd":"C:\\w"` + actions + `}}`
}

func asked(t *testing.T, tr *permlog.CodexTracker, lines ...string) permlog.Call {
	t.Helper()
	evs := frames(t, tr, lines...)
	if len(evs) == 0 || evs[0].Ev != "ask" || evs[0].Call == nil {
		t.Fatalf("no ask was logged: %+v", evs)
	}
	return *evs[0].Call
}

func TestAWindowsCodexApprovalLogsTheCommandInsideThePwshWrapper(t *testing.T) {
	c := asked(t, permlog.NewCodexTrackerFor("windows"), approval(`,"commandActions":[{"type":"unknown","command":"git status"}]`))
	if c.Command != "git status" || c.Kind != "shell" || c.Cwd != `C:\w` {
		t.Errorf("call = %+v, want the shell command %q in C:\\w", c, "git status")
	}
}

func TestAWindowsCodexApprovalOfSeveralCommandsLogsEachInOrder(t *testing.T) {
	c := asked(t, permlog.NewCodexTrackerFor("windows"),
		approval(`,"commandActions":[{"type":"unknown","command":"git fetch"},{"type":"unknown","command":"git status"}]`))
	first, second := strings.Index(c.Command, "git fetch"), strings.Index(c.Command, "git status")
	if first < 0 || second < first || strings.Contains(c.Command, "pwsh") {
		t.Errorf("command = %q, want git fetch then git status without the wrapper", c.Command)
	}
}

func TestAWindowsCodexApprovalWithNoReadableActionKeepsTheWholeCommand(t *testing.T) {
	for name, actions := range map[string]string{
		"missing":       ``,
		"null":          `,"commandActions":null`,
		"empty":         `,"commandActions":[]`,
		"no command":    `,"commandActions":[{"type":"unknown"}]`,
		"another shape": `,"commandActions":"git status"`,
	} {
		t.Run(name, func(t *testing.T) {
			if c := asked(t, permlog.NewCodexTrackerFor("windows"), approval(actions)); c.Command != unwrapped {
				t.Errorf("command = %q, want the request's own %q", c.Command, unwrapped)
			}
		})
	}
}

func TestAMacOrLinuxCodexApprovalStillLogsTheRequestsCommand(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		c := asked(t, permlog.NewCodexTrackerFor(goos),
			`{"id":1,"method":"item/commandExecution/requestApproval","params":{"itemId":"i1","command":"/bin/zsh -lc 'echo hello'","commandActions":[{"type":"unknown","command":"echo hello"}]}}`)
		if c.Command != "/bin/zsh -lc 'echo hello'" {
			t.Errorf("%s: command = %q, want it unchanged", goos, c.Command)
		}
	}
}

// The reviewer's frame carries no commandActions of its own: only the item it names does.
func started(item string) string {
	return `{"method":"item/started","params":{"threadId":"th","item":{"type":"commandExecution","id":"` + item + `","command":"` + wrapped +
		`","cwd":"C:\\w","status":"inProgress","commandActions":[{"type":"unknown","command":"git status"}]}}}`
}

func reviewed(target, action string) string {
	return `{"method":"item/autoApprovalReview/completed","params":{"threadId":"th","reviewId":"r1",` + target +
		`"review":{"status":"approved"},"action":` + action + `}}`
}

const reviewedCommand = `{"type":"command","command":"` + wrapped + `","cwd":"C:\\w","source":"shell"}`

func TestAWindowsCodexReviewLogsTheCommandOfTheItemItReviewed(t *testing.T) {
	c := asked(t, permlog.NewCodexTrackerFor("windows"), started("i1"), reviewed(`"targetItemId":"i1",`, reviewedCommand))
	if c.Command != "git status" {
		t.Errorf("command = %q, want %q", c.Command, "git status")
	}
}

func TestAWindowsCodexReviewOfAnUnseenItemKeepsTheActionsCommand(t *testing.T) {
	for name, target := range map[string]string{"no target": `"targetItemId":null,`, "another item": `"targetItemId":"i2",`} {
		t.Run(name, func(t *testing.T) {
			c := asked(t, permlog.NewCodexTrackerFor("windows"), started("i1"), reviewed(target, reviewedCommand))
			if c.Command != unwrapped {
				t.Errorf("command = %q, want the action's own %q", c.Command, unwrapped)
			}
		})
	}
}

// One command item can raise several execve reviews, so each keeps its own program's arguments.
func TestAWindowsCodexReviewOfOneProgramKeepsItsArguments(t *testing.T) {
	c := asked(t, permlog.NewCodexTrackerFor("windows"), started("i1"),
		reviewed(`"targetItemId":"i1",`, `{"type":"execve","program":"git.exe","argv":["git","push"],"cwd":"C:\\w","source":"shell"}`))
	if c.Command != "git push" {
		t.Errorf("command = %q, want %q", c.Command, "git push")
	}
}

func TestAMacCodexReviewStillLogsTheActionsCommand(t *testing.T) {
	c := asked(t, permlog.NewCodexTrackerFor("darwin"), started("i1"), reviewed(`"targetItemId":"i1",`, reviewedCommand))
	if c.Command != unwrapped {
		t.Errorf("command = %q, want it unchanged", c.Command)
	}
}
