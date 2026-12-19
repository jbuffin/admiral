package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// CopilotLoginHint is the clause to add to a Copilot run that failed in a home of its own, or "". On Linux a login
// kept in the engineer's config.json (where Copilot writes it when no Secret Service keyring answers) is not in that
// home. The docs do not say which key holds the token, so the hint is conditional and nothing is read from the file but
// whether it names a user.
func CopilotLoginHint(goos, engineerHome, failure string) string {
	low := strings.ToLower(failure)
	if goos != "linux" || engineerHome == "" || !(strings.Contains(low, "log in") || strings.Contains(low, "login") || strings.Contains(low, "logged in")) {
		return ""
	}
	if !copilotConfigNamesAUser(filepath.Join(engineerHome, "config.json")) {
		return ""
	}
	return "when the login is stored in config.json, this run cannot read it: log in with a keyring running"
}

func copilotConfigNamesAUser(file string) bool {
	raw, err := os.ReadFile(file)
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
