package sessionhost

import (
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
)

// ClaudeSessionVars describe one Claude Code session. No pane gets them unless its launch sets them; an engineer's own settings don't belong here.
var ClaudeSessionVars = []string{"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION",
	"CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_CHILD_NOTES_DIR", "CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS", "CLAUDE_PID", "AI_AGENT"}

// clientEnv is Admiral's environment for a tmux client: a server it starts copies it into every later pane.
func clientEnv(drop ...string) []string {
	env := []string{}
	for _, kv := range childenv.Base() {
		if name, _, _ := strings.Cut(kv, "="); !childenv.Listed(ClaudeSessionVars, name) && !childenv.Listed(drop, name) {
			env = append(env, kv)
		}
	}
	return env
}
