package cli

import (
	"os"

	"github.com/jbuffin/admiral/internal/launcher"
)

// execCopilot replaces this process with Copilot; a test swaps it.
var execCopilot = execReplace

// CopilotPane is the command a Copilot chat's pane runs when the engineer's login is a token in their config.json; the
// launcher writes its arguments, so it is not for typing. It starts Copilot with that token in its environment alone:
// tmux would carry it on its command line if the launcher set it, and a file would keep it.
func CopilotPane(args []string, _ IO) error {
	var home string
	var command []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			command = args[i+1:]
			break
		}
		if args[i] == "--home" && i+1 < len(args) {
			home = args[i+1]
			i++
			continue
		}
		return usagef("%s", Usage("copilot-pane"))
	}
	if home == "" || len(command) == 0 {
		return usagef("%s", Usage("copilot-pane"))
	}
	env := os.Environ()
	if token := launcher.CopilotRunToken(home, env); token != "" {
		env = append(env, launcher.CopilotTokenEnv+"="+token)
	}
	return execCopilot(command[0], command, env)
}
