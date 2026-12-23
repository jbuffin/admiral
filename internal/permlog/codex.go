package permlog

import (
	"encoding/json"
	"runtime"
	"strings"
)

// CodexTracker turns a Codex ship's app-server frames into log events. A request for approval reaches the TUI only
// when the reviewer left it to a person, so its answer is a person's; the reviewer's own verdicts come as reviews.
// It is not safe for concurrent use.
type CodexTracker struct {
	goos    string
	pending map[string]string // item id -> the ask waiting on a person
	started map[string]string // item id -> a Windows item's command, which its review does not carry
}

func NewCodexTracker() *CodexTracker { return NewCodexTrackerFor(runtime.GOOS) }

// NewCodexTrackerFor is the tracker for a Codex running on goos.
func NewCodexTrackerFor(goos string) *CodexTracker {
	return &CodexTracker{goos: goos, pending: map[string]string{}, started: map[string]string{}}
}

const maxCodexPending = 64

// Frame reads one frame and gives the events it makes.
func (t *CodexTracker) Frame(raw []byte) []Event {
	var f struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(raw, &f) != nil || f.Method == "" {
		return nil
	}
	var p struct {
		ItemID  string          `json:"itemId"`
		Actions json.RawMessage `json:"commandActions"`
		Item    struct {
			ID      string          `json:"id"`
			Status  string          `json:"status"`
			Actions json.RawMessage `json:"commandActions"`
		} `json:"item"`
		TargetItemID string `json:"targetItemId"`
		ReviewID     string `json:"reviewId"`
		Review       struct {
			Status string `json:"status"`
		} `json:"review"`
		Action struct {
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Program string   `json:"program"`
			Argv    []string `json:"argv"`
			Cwd     string   `json:"cwd"`
		} `json:"action"`
	}
	_ = json.Unmarshal(f.Params, &p)
	switch {
	case strings.HasSuffix(f.Method, "/requestApproval"):
		call, ok := CodexApproval(f.Method, f.Params)
		if !ok || p.ItemID == "" || len(t.pending) >= maxCodexPending {
			return nil
		}
		if real := t.realCommand(p.Actions); real != "" && call.Kind == "shell" {
			call.Command = real
		}
		id := "codex-" + p.ItemID + "-" + strings.Trim(string(f.ID), `"`)
		t.pending[p.ItemID] = id
		return []Event{{Ev: "ask", At: Now(), ID: id, Call: &call}}
	case f.Method == "item/started":
		if real := t.realCommand(p.Item.Actions); real != "" && p.Item.ID != "" && len(t.started) < maxCodexPending {
			t.started[p.Item.ID] = real
		}
	case f.Method == "item/completed":
		delete(t.started, p.Item.ID)
		id, ok := t.pending[p.Item.ID]
		if !ok {
			return nil
		}
		delete(t.pending, p.Item.ID)
		ans := Allow
		if p.Item.Status == "declined" {
			ans = Deny
		}
		return []Event{{Ev: "answer", At: Now(), ID: id, Answer: ans, By: Person}}
	case f.Method == "turn/completed":
		// A turn that ends with a prompt still open was stopped from the prompt.
		clear(t.started)
		var out []Event
		for item, id := range t.pending {
			out = append(out, Event{Ev: "answer", At: Now(), ID: id, Answer: Deny, By: Person})
			delete(t.pending, item)
		}
		return out
	case f.Method == "item/autoApprovalReview/completed":
		var ans Answer
		by := Reviewer
		switch p.Review.Status {
		case "approved":
			ans = Allow
		case "denied":
			ans = Deny
		case "timedOut":
			ans, by = Deny, Timeout
		default:
			return nil
		}
		if p.ReviewID == "" {
			return nil
		}
		call := Call{Tool: "Bash", Kind: "shell", Command: p.Action.Command, Cwd: p.Action.Cwd}
		switch p.Action.Type {
		case "command":
			if real := t.started[p.TargetItemID]; real != "" {
				call.Command = real
			}
		case "execve":
			call.Command = strings.Join(p.Action.Argv, " ")
			if call.Command == "" {
				call.Command = p.Action.Program
			}
		default:
			call = Call{Tool: p.Action.Type, Kind: "other", Cwd: p.Action.Cwd}
		}
		id := "codex-review-" + p.ReviewID
		now := Now()
		return []Event{{Ev: "ask", At: now, ID: id, Call: &call}, {Ev: "answer", At: now, ID: id, Answer: ans, By: by}}
	}
	return nil
}

// realCommand is what a Windows Codex runs inside its pwsh wrapper, one action to a line. It is "" on another OS, or
// when any action can't be read, so the log never shows part of a command as the whole.
func (t *CodexTracker) realCommand(raw json.RawMessage) string {
	var actions []struct {
		Command string `json:"command"`
	}
	if t.goos != "windows" || json.Unmarshal(raw, &actions) != nil {
		return ""
	}
	lines := make([]string, len(actions))
	for i, a := range actions {
		if a.Command == "" {
			return ""
		}
		lines[i] = a.Command
	}
	return strings.Join(lines, "\n")
}
