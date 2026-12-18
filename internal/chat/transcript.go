// Package chat runs one AdmiralBot chat session per fleet, follows the transcript Claude Code
// writes for it, keeps the fleet's history in its log and serves it.
package chat

import (
	"encoding/json"

	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/conversation"
)

// Message is one entry of the fleet's history: text, a question card or a New chat marker.
type Message struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`           // "message", "question", "reset", "interrupted", "commitment", "event_card", "launch_card", "ship_card", "launch_line", "ship_message", "admiralbot_message", "campaign_draft_card" or "stall"
	Role string `json:"role,omitempty"` // "user" or "assistant", for a message
	Text string `json:"text"`           // a card's title; a marker's "New chat"
	At   string `json:"at"`
	// Card is a question's item as it was asked, without its answer, an event card's {routine, routine_name, tier, sender, link, metadata, mute_by} (its text is untrusted), or a launch card's event card fields plus {ship, level, restricted}, or a ship card's {ship, fleet, skill, skill_kind, result, prs}, or a commitment card's {commitment, outcome, ship, reason}, or a campaign draft card's {title, url, created, failed}; outcome is launched, reminded, cant_run, dropped or aged (a no-trigger commitment 14 days old).
	Card json.RawMessage `json:"card,omitempty"`
	// Thread is the id of the ship card whose report turn this entry is, or whose reply it is.
	Thread string `json:"thread,omitempty"`
	notice bool   // a subagent's report or another session's message, which isn't the engineer
}

// A notice (a subagent's report, or another Claude session's message) shows as the user's message.
func messages(items []conversation.Item) []Message {
	out := make([]Message, 0, len(items))
	for _, it := range items {
		if it.Kind == conversation.KindInterrupted {
			out = append(out, Message{ID: it.ID, Kind: chatlog.KindInterrupted, Text: it.Text, At: it.At})
			continue
		}
		role := "user"
		if it.Kind == conversation.KindAssistant {
			role = "assistant"
		}
		out = append(out, Message{ID: it.ID, Kind: chatlog.KindMessage, Role: role, Text: it.Text, At: it.At, notice: it.Kind == conversation.KindNotice})
	}
	return out
}
