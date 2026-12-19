package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// CopilotPlaintextLogin reports whether the engineer's Copilot home keeps a login in config.json, which is where Copilot
// on Linux writes it when no Secret Service keyring answers. A run in a home of its own cannot see that file, and
// copying a login into Admiral's files is not allowed, so a run that fails there says how to sign in once, in the keyring.
func CopilotPlaintextLogin(goos, home string) bool {
	if goos != "linux" || home == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(home, "config.json"))
	if err != nil {
		return false
	}
	var body []string
	for _, l := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			body = append(body, l)
		}
	}
	var m struct {
		Users []json.RawMessage `json:"loggedInUsers"`
	}
	return json.Unmarshal([]byte(strings.Join(body, "\n")), &m) == nil && len(m.Users) > 0
}

// CopilotLoginHint is the clause (short, since a probe's detail is cut) to add to a signed-out Copilot run in a home of its own, or "".
func CopilotLoginHint(goos, engineerHome string) string {
	if !CopilotPlaintextLogin(goos, engineerHome) {
		return ""
	}
	return "log in again with a keyring running: this run cannot read the login in config.json"
}
