// The journey of AdmiralBot's message to a ship: it waits out the ship's turn, is typed once, and can be answered.
package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMessageShipWaitsForTheTurnThenAdmiralBotMayAnswerTheShipThatReplies(t *testing.T) {
	t.Parallel()
	c := newBotWorld(t, botOpts{chatShipCue: []string{}})
	w := c.world
	transcript := filepath.Join(c.cfgDir, "projects", "p", "t1.jsonl")
	if err := os.WriteFile(transcript, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.writeCue("record", "bracketedpaste", sessionStartCue(transcript, "startup"), "mcp send", "mcp other", "mcp reply", "mcp after")
	w.proveGuard(chatFleet)
	w.start()
	// A ship has no ADMIRAL_PORT, so the test names this Admiral's: the default port is the engineer's own.
	cue := strings.Join([]string{"record", "bracketedpaste", "hook working", "wait go", "event Stop {}", "wait say",
		"sh env ADMIRAL_PORT=" + w.in.Port + " '" + binaryPath(t) + "' message admiralbot 'done, it is rebased'"}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(w.root, "cue-chat-ship"), []byte(cue), 0o600); err != nil {
		t.Fatal(err)
	}
	ship := w.launch(w.order(chatFleet, "claude", "repo1", noSkill, "work"))
	other := w.launch(w.order(chatFleet, "claude", "repo2", noSkill, "other work"))
	w.waitFile(ship.Session, "recording")
	w.waitFile(other.Session, "recording")
	c.start()

	statuses := func() []string {
		code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/chat/"+chatFleet+"/session", nil)
		var s struct {
			Messages []struct {
				Kind string `json:"kind"`
				Card struct {
					Ship   string `json:"ship"`
					Status string `json:"status"`
				} `json:"card"`
			} `json:"messages"`
		}
		if code != http.StatusOK || json.Unmarshal([]byte(body), &s) != nil {
			t.Fatalf("GET session = %d: %s", code, body)
		}
		var got []string
		for _, m := range s.Messages {
			if m.Kind == "admiralbot_message" {
				got = append(got, m.Card.Ship+" "+m.Card.Status)
			}
		}
		return got
	}
	wantStatuses := func(want ...string) {
		eventually(t, "the chat's admiralbot_message entries reading "+strings.Join(want, ", "), func() (bool, string) {
			got := statuses()
			return strings.Join(got, ",") == strings.Join(want, ","), strings.Join(got, ",")
		})
	}

	if r := c.mcpCall("send", "message_ship", map[string]any{"ship": ship.Session, "text": "rebase on main first"}); r.IsError {
		t.Fatalf("message_ship to a ship mid-turn was refused: %s", r.text())
	}
	holdThat(t, "the message was typed while the ship was mid-turn", func() bool { return w.stdinOf(ship.Session) == "" })
	wantStatuses(ship.Session + " waiting")

	w.touch(ship.Session, "go") // the turn ends: Stop
	typed := "\x1b[200~[Message from AdmiralBot, not the engineer] rebase on main first\nReply with: admiral message admiralbot \"<your reply>\"\x1b[201~\r"
	w.waitStdin(t, ship.Session, typed)
	w.waitEvent(ship.Session, "resumed", 1)
	wantStatuses(ship.Session + " delivered")

	w.touch(ship.Session, "say") // the ship answers
	eventually(t, "the ship's message being typed to the chat", func() (bool, string) {
		return strings.Contains(c.stdin(), "[Ship message: "), quote(c.stdin())
	})
	if r := c.mcpCall("other", "message_ship", map[string]any{"ship": other.Session, "text": "and you?"}); !r.IsError || !strings.Contains(r.text(), "can only read and talk") {
		t.Errorf("message_ship to another ship in a ship message's turn = %+v, want the turn's refusal", r)
	}
	if r := c.mcpCall("reply", "message_ship", map[string]any{"ship": ship.Session, "text": "thank you"}); r.IsError {
		t.Errorf("message_ship to the sender in its message's turn was refused: %s", r.text())
	}
	// Still refused after the reply, so the turn was running when the reply was accepted.
	if r := c.mcpCall("after", "message_ship", map[string]any{"ship": other.Session, "text": "and you?"}); !r.IsError || !strings.Contains(r.text(), "can only read and talk") {
		t.Errorf("message_ship to another ship after the reply = %+v, want the turn still refusing it", r)
	}
	wantStatuses(ship.Session+" delivered", ship.Session+" waiting")
	holdThat(t, "the answer was typed into the sender's answered stop, or something reached the other ship", func() bool {
		return w.stdinOf(ship.Session) == typed && w.stdinOf(other.Session) == ""
	})
}
