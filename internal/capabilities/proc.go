package capabilities

import "github.com/jbuffin/admiral/internal/sessionhost"

// ScrubbedEnv are the variables that would tie a probe or judge call to a real ship or
// pane: the guard would record an outcome against the ship, and the bundle's hook would
// mark the pane.
var ScrubbedEnv = append([]string{"ADMIRAL_SHIP", "ADMIRAL_REPORT", "ADMIRAL_FINDINGS", "ADMIRAL_CONTEXT", "ADMIRAL_INBOX", "ADMIRAL_LOW_STAKES",
	"ADMIRAL_AUTO_MERGE", "ADMIRAL_PORT", "ADMIRAL_AUTOPILOT", "ADMIRAL_SCOUT", "ADMIRAL_PROBE_NONCE", "ADMIRAL_PROBE_DIR",
	"ADMIRAL_SETUP_TERMINAL", "ADMIRAL_HOME", "TMUX", "TMUX_PANE", "TMUX_TMPDIR", sessionhost.SocketEnv, sessionhost.PaneEnv, sessionhost.SessionHostEnv},
	// Claude Code refuses to start inside another Claude Code session when it sees some of these.
	sessionhost.ClaudeSessionVars...)
