package allowrules

import (
	"encoding/json"
	"slices"
)

// Match is the allow rule that lets Admiral allow a Copilot prompt, given the two requests the ui-server sends for it.
// A rule edited into the store by hand has passed no check, so each is judged against the never list again.
func Match(rules []Rule, permissionRequest, promptRequest json.RawMessage, home, ship string) (string, bool) {
	var req struct {
		Kind     string `json:"kind"`
		FileName string `json:"fileName"`
		Commands []struct {
			Identifier string `json:"identifier"`
		} `json:"commands"`
		Redirects    *bool             `json:"hasWriteFileRedirection"`
		ParseErrors  *bool             `json:"hasParseErrors"`
		PossibleURLs []json.RawMessage `json:"possibleUrls"`
	}
	var prompt struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(permissionRequest, &req) != nil || json.Unmarshal(promptRequest, &prompt) != nil {
		return "", false
	}
	at := place{home: home, ship: ship}
	has := func(text string) bool {
		return slices.ContainsFunc(rules, func(r Rule) bool { return r.Rule == text })
	}
	switch {
	case req.Kind == "shell" && prompt.Kind == "commands":
		// A request that leaves either flag out is one Admiral can't vouch for.
		if req.Redirects == nil || *req.Redirects || req.ParseErrors == nil || *req.ParseErrors || len(req.PossibleURLs) > 0 || len(req.Commands) == 0 {
			return "", false
		}
		for _, c := range req.Commands {
			if !has("shell("+c.Identifier+")") || refuseIdentifier(c.Identifier, at) != "" {
				return "", false
			}
		}
		return "shell(" + req.Commands[0].Identifier + ")", true
	case req.Kind == "write" && prompt.Kind == "write":
		text := "write(" + req.FileName + ")"
		if req.FileName == "" || !has(text) || refusePath("", req.FileName, at) != "" {
			return "", false
		}
		return text, true
	}
	return "", false
}
