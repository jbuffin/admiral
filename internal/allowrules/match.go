package allowrules

import "encoding/json"

// Match is the allow rule that lets Admiral allow a Copilot prompt, given the two requests the ui-server sends for it.
func Match(rules []Rule, permissionRequest, promptRequest json.RawMessage, home, ship string) (string, bool) {
	return "", false
}
