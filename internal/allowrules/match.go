package allowrules

import (
	"encoding/json"
	"slices"
)

// needsPerson is what either request of a prompt can hold that no rule may answer past.
type needsPerson struct {
	SandboxBypass     *bool `json:"requestSandboxBypass"`
	SandboxPermissive *bool `json:"requestSandboxPermissive"`
	ManagedApproval   *bool `json:"managedApprovalRequired"`
	SandboxPathGrant  any   `json:"sandboxPathGrant"`
}

func (n needsPerson) any() bool {
	set := func(b *bool) bool { return b != nil && *b }
	return set(n.SandboxBypass) || set(n.SandboxPermissive) || set(n.ManagedApproval) || n.SandboxPathGrant != nil
}

// hostMayApprove reads a prompt event's approvalPolicy. One left out leaves the checks on the requests to decide.
func hostMayApprove(approvalPolicy json.RawMessage) bool {
	var policy struct {
		Allowed *bool `json:"hostAutoApprovalAllowed"`
	}
	if len(approvalPolicy) == 0 {
		return true
	}
	return json.Unmarshal(approvalPolicy, &policy) == nil && (policy.Allowed == nil || *policy.Allowed)
}

// Match is the allow rule that lets Admiral allow a Copilot prompt, given what the ui-server's event sends for it.
// A rule edited into the store by hand has passed no check, so each is judged against the never list again.
func Match(rules []Rule, permissionRequest, promptRequest, approvalPolicy json.RawMessage, home, ship string) (string, bool) {
	var req struct {
		needsPerson
		Kind     string `json:"kind"`
		FileName string `json:"fileName"`
		Commands []struct {
			Identifier string `json:"identifier"`
		} `json:"commands"`
		Segments []struct {
			Identifier string `json:"identifier"`
			Text       string `json:"fullCommandText"`
			Unbound    *bool  `json:"hasUnboundExecutableContent"`
		} `json:"commandSegments"`
		Redirects    *bool             `json:"hasWriteFileRedirection"`
		ParseErrors  *bool             `json:"hasParseErrors"`
		PossibleURLs []json.RawMessage `json:"possibleUrls"`
	}
	var prompt struct {
		needsPerson
		Kind string `json:"kind"`
	}
	if json.Unmarshal(permissionRequest, &req) != nil || json.Unmarshal(promptRequest, &prompt) != nil {
		return "", false
	}
	if req.any() || prompt.any() || !hostMayApprove(approvalPolicy) {
		return "", false
	}
	at := place{home: home, ship: ship}
	has := func(text string) bool {
		return slices.ContainsFunc(rules, func(r Rule) bool { return r.Rule == text })
	}
	switch {
	case req.Kind == "shell" && prompt.Kind == "commands":
		// A request that leaves either flag out is one Admiral can't vouch for.
		if req.Redirects == nil || *req.Redirects || req.ParseErrors == nil || *req.ParseErrors || len(req.PossibleURLs) > 0 || len(req.Commands) == 0 || len(req.Segments) == 0 {
			return "", false
		}
		named := map[string]bool{}
		for _, c := range req.Commands {
			if !has("shell("+c.Identifier+")") || refuseIdentifier(c.Identifier, at) != "" {
				return "", false
			}
			named[c.Identifier] = true
		}
		read := map[string]bool{}
		for _, seg := range req.Segments {
			// A segment of a command no rule was asked about is as unknown as a command whose text never came.
			if seg.Unbound == nil || *seg.Unbound || !named[seg.Identifier] || refuseCommandText(seg.Identifier, seg.Text) != "" {
				return "", false
			}
			read[seg.Identifier] = true
		}
		if len(read) != len(named) {
			return "", false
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
