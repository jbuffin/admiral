// A ship's hooks keep the conversation its lead harness is in on the ship's own pane.
package cli

import (
	"regexp"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

const (
	convA = "0b7c1a52-9d3e-4f61-8a2c-5e1d9b7f3a10"
	convB = "6f2e8c41-1a5b-4d97-b3c0-2a9e7d4f8b21"
)

func conversationRig(t *testing.T) *leadAndBoat {
	t.Helper()
	r := newLeadAndBoat(t)
	for _, name := range []string{"ADMIRAL_TMUX_SOCKET", "ADMIRAL_PORT"} {
		t.Setenv(name, "")
	}
	return r
}

func claudeStart(source, id string) string {
	return `{"source":"` + source + `","transcript_path":"/h/.claude/projects/-w/` + id + `.jsonl"}`
}

func (r *leadAndBoat) conversation(t *testing.T, pane string) string {
	t.Helper()
	return r.option(t, pane, sessionhost.ConversationOption)
}

func wantConversation(t *testing.T, got, source, id string) {
	t.Helper()
	if !regexp.MustCompile(`^\d+ ` + source + ` ` + id + `$`).MatchString(got) {
		t.Errorf("conversation option = %q, want \"<unix ns> %s %s\"", got, source, id)
	}
}

func TestAShipsHooksWriteTheConversationItsHarnessIsIn(t *testing.T) {
	for _, c := range []struct{ name, event, payload, source string }{
		{"claude clear", "ShipSessionStart", claudeStart("clear", convB), "clear"},
		{"claude resume", "ShipSessionStart", claudeStart("resume", convB), "resume"},
		{"copilot resume", "sessionStart", `{"source":"resume","sessionId":"` + convB + `"}`, "resume"},
		{"copilot start with no source", "sessionStart", `{"sessionId":"` + convB + `"}`, "unknown"},
		{"copilot prompt", "userPromptSubmitted", `{"sessionId":"` + convB + `","prompt":"go on"}`, "prompt"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := conversationRig(t)

			r.hook(t, r.lead, c.event, c.payload)

			wantConversation(t, r.conversation(t, r.lead), c.source, convB)
		})
	}
}

func TestTheConversationIsRewrittenOnlyWhenItsIDChanges(t *testing.T) {
	r := conversationRig(t)
	r.hook(t, r.lead, "sessionStart", `{"source":"new","sessionId":"`+convA+`"}`)
	first := r.conversation(t, r.lead)
	wantConversation(t, first, "new", convA)

	r.hook(t, r.lead, "userPromptSubmitted", `{"sessionId":"`+convA+`","prompt":"go on"}`)
	if got := r.conversation(t, r.lead); got != first {
		t.Errorf("conversation option = %q after the same id, want it left as %q", got, first)
	}

	r.hook(t, r.lead, "userPromptSubmitted", `{"sessionId":"`+convB+`","prompt":"go on"}`)
	wantConversation(t, r.conversation(t, r.lead), "prompt", convB)
}

func TestACrewBoatAChatAndASubagentLeaveTheConversationAlone(t *testing.T) {
	for _, c := range []struct{ name, event, lead, other string }{
		{"claude", "ShipSessionStart", claudeStart("startup", convA), claudeStart("startup", convB)},
		{"copilot", "sessionStart", `{"source":"new","sessionId":"` + convA + `"}`, `{"source":"new","sessionId":"` + convB + `"}`},
	} {
		t.Run(c.name+" crew boat", func(t *testing.T) {
			r := conversationRig(t)
			r.hook(t, r.lead, c.event, c.lead)
			first := r.conversation(t, r.lead)

			r.hook(t, r.boat, c.event, c.other)

			wantConversation(t, first, `\w+`, convA)
			if got := r.conversation(t, r.lead); got != first {
				t.Errorf("the lead's option = %q after a crew boat's hook, want %q", got, first)
			}
			if got := r.conversation(t, r.boat); got != "" {
				t.Errorf("the crew boat's pane holds %q, want none", got)
			}
		})
		t.Run(c.name+" chat", func(t *testing.T) {
			r := conversationRig(t)
			r.hook(t, r.lead, c.event, c.lead)
			first := r.conversation(t, r.lead)

			t.Setenv("ADMIRAL_CHAT_FLEET", "work")
			r.hook(t, r.lead, c.event, c.other)

			wantConversation(t, first, `\w+`, convA)
			if got := r.conversation(t, r.lead); got != first {
				t.Errorf("the option = %q after a chat's hook, want %q", got, first)
			}
		})
	}
	for _, event := range []string{"sessionStart", "userPromptSubmitted"} {
		t.Run("copilot subagent "+event, func(t *testing.T) {
			r := conversationRig(t)
			r.hook(t, r.lead, "sessionStart", `{"source":"new","sessionId":"`+convA+`"}`)
			first := r.conversation(t, r.lead)

			r.hook(t, r.lead, event, `{"source":"new","sessionId":"`+convB+`","agentId":"sub-1","prompt":"go"}`)

			wantConversation(t, first, "new", convA)
			if got := r.conversation(t, r.lead); got != first {
				t.Errorf("the option = %q after a subagent's hook, want %q", got, first)
			}
		})
	}
}
