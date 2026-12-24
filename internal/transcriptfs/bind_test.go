package transcriptfs

import (
	"github.com/jbuffin/admiral/internal/testexe"
	"path/filepath"
	"testing"
)

const bindID = "0f8fad5b-d9cb-469f-a165-70867728950e"

var bindCfg = testexe.Abs("/srv/cfg")
var bindPath = filepath.Join(bindCfg, "projects", "zz", bindID+".jsonl")

func TestBindAcceptsOnlyAPathTheLaunchRecordedForItsOwnSession(t *testing.T) {
	path, id, ok := Bind("1700000000000000000 launch "+bindPath, "'/bin/claude' '--session-id' '"+bindID+"' '--' 'go'")
	if !ok || path != bindPath || id != bindID {
		t.Errorf("Bind = %q, %q, %v; want %q, %q, true", path, id, ok, bindPath, bindID)
	}

	cmd := "'/bin/claude' '--session-id' '" + bindID + "' '--' 'go'"
	for name, c := range map[string]struct{ raw, cmd string }{
		"another session than the start command gave": {"1 launch " + bindPath, "'/bin/claude' '--session-id' '11111111-2222-4333-8444-555555555555' '--' 'go'"},
		"a start command with no session id":          {"1 launch " + bindPath, "'/bin/claude' '--settings' 's.json' '--' 'go'"},
		"a hook's option, not a launch's":             {"1 hook " + bindPath, cmd},
		"an option without a source":                  {bindPath, cmd},
		"an empty option":                             {"", cmd},
		"a relative path":                             {"1 launch projects/zz/" + bindID + ".jsonl", cmd},
		"a path that is not a transcript":             {"1 launch " + filepath.Join(bindCfg, "projects", "zz", bindID+".txt"), cmd},
		"a file name that is not a session id":        {"1 launch " + filepath.Join(bindCfg, "projects", "zz", "notes.jsonl"), cmd},
	} {
		if path, id, ok := Bind(c.raw, c.cmd); ok || path != "" || id != "" {
			t.Errorf("Bind with %s = %q, %q, %v; want it refused", name, path, id, ok)
		}
	}
}

func TestBindForResumedClaudeShip(t *testing.T) {
	resumed := "'/bin/claude' '--resume' '" + bindID + "' '--settings' 's.json' '--' 'go'"
	if path, id, ok := BindFor("claude", "1 launch "+bindPath, resumed); !ok || path != bindPath || id != bindID {
		t.Errorf("BindFor(claude) = %q, %q, %v; want %q, %q, true", path, id, ok, bindPath, bindID)
	}
	other := "'/bin/claude' '--resume' '11111111-2222-4333-8444-555555555555' '--' 'go'"
	if _, _, ok := BindFor("claude", "1 launch "+bindPath, other); ok {
		t.Error("BindFor(claude) bound a path for another conversation than the one resumed")
	}
}

func TestStartedSessionIgnoresAnOrdersText(t *testing.T) {
	other := "11111111-2222-4333-8444-555555555555"
	for name, c := range map[string]struct{ harness, cmd, want string }{
		"flag":              {"copilot", "'/bin/copilot' '--session-id' '" + bindID + "' '--' 'go'", bindID},
		"in an order":       {"copilot", "'/bin/copilot' '--interactive=fix --session-id " + other + "' '--session-id' '" + bindID + "'", bindID},
		"only in an order":  {"copilot", "'/bin/copilot' '--interactive=fix --session-id " + other + "'", ""},
		"after the order's": {"copilot", "copilot -i 'a' --session-id " + bindID, bindID},
		"resumed":           {"claude", "'/bin/claude' '--resume' '" + bindID + "' '--' 'fix --session-id " + other + "'", bindID},
		"a prompt's flag":   {"claude", "'/bin/claude' '--session-id' '" + bindID + "' '--' 'fix --session-id " + other + "'", bindID},
	} {
		if got, _ := StartedSession(c.harness, c.cmd); got != c.want {
			t.Errorf("%s: StartedSession = %q, want %q", name, got, c.want)
		}
	}
}

func TestStartedSessionReadsTheThreadACodexShipResumed(t *testing.T) {
	const thread = "01a1cc45-4c41-7913-b762-947f749d8821"
	wrapped := "'/home/a/bin/admiral' 'codex-pane' '--socket' '/tmp/admiral-501/ab.sock' '--' '/bin/codex' "
	for name, c := range map[string]struct{ args, want string }{
		"resumed":                         {"'resume' '" + thread + "' '-c' 'tui.resume_cwd=\"session\"' '--' 'go'", thread},
		"after a remote address":          {"'--remote' 'unix:///tmp/a.sock' 'resume' '" + thread + "'", thread},
		"after --no-daemon":               {"'--no-daemon' 'resume' '" + thread + "'", thread},
		"a new ship":                      {"'-c' 'x=1' '--' 'go'", ""},
		"a prompt that says resume":       {"'-c' 'x=1' '--' 'resume' '" + thread + "'", ""},
		"a profile named resume":          {"'-p' 'resume' '" + thread + "'", ""},
		"resume that does not come first": {"'--search' 'resume' '" + thread + "'", ""},
		"resume of a name, not an id":     {"'resume' 'my-thread'", ""},
	} {
		if got, ok := StartedSession("codex", wrapped+c.args); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: StartedSession = %q, %v; want %q", name, got, ok, c.want)
		}
	}
}

func TestBindIgnoresASessionFlagInThePrompt(t *testing.T) {
	const other = "11111111-2222-4333-8444-555555555555"
	otherPath := filepath.Join(bindCfg, "projects", "zz", other+".jsonl")
	for _, flag := range []string{"--resume", "--session-id"} {
		cmd := "'/bin/claude' '" + flag + "' '" + bindID + "' '--' 'file it; --session-id " + other + "'"
		if _, _, ok := BindFor("claude", "1 launch "+otherPath, cmd); ok {
			t.Errorf("%s: bound the session id written in the prompt", flag)
		}
		if path, id, ok := BindFor("claude", "1 launch "+bindPath, cmd); !ok || path != bindPath || id != bindID {
			t.Errorf("%s: BindFor = %q, %q, %v; want %q, %q, true", flag, path, id, ok, bindPath, bindID)
		}
	}
}
