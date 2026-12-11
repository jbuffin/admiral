// The journey of a ship message: a ship runs the command and its fleet's chat gets it.
package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShipMessageReachesAdmiralBot(t *testing.T) {
	t.Parallel()
	c := newBotWorld(t, botOpts{chatShipCue: []string{}})
	w := c.world
	w.proveGuard(chatFleet)
	w.start()

	const text = "the migration needs your call"
	// A ship has no ADMIRAL_PORT, so the test names this Admiral's: the default port is the engineer's own.
	cue := "sh env ADMIRAL_PORT=" + w.in.Port + " '" + binaryPath(t) + "' message admiralbot '" + text + "'\n"
	if err := os.WriteFile(filepath.Join(w.root, "cue-chat-ship"), []byte(cue), 0o600); err != nil {
		t.Fatal(err)
	}
	ship := w.launch(w.order(chatFleet, "claude", "repo1", noSkill, "send AdmiralBot a message"))
	rec := filepath.Join(w.rec, ship.Session)
	eventually(t, "the ship's command finishing", func() (bool, string) {
		_, err := os.Stat(filepath.Join(rec, "sh-done"))
		return err == nil, rec
	})
	status, _ := os.ReadFile(filepath.Join(rec, "sh-status"))
	out, _ := os.ReadFile(filepath.Join(rec, "sh-out"))
	if strings.TrimSpace(string(status)) != "0" {
		t.Fatalf("admiral message admiralbot exited %s: %s", strings.TrimSpace(string(status)), out)
	}

	type entry struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
		Card struct {
			Ship string `json:"ship"`
		} `json:"card"`
	}
	messages := func() []entry {
		code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/chat/"+chatFleet+"/session", nil)
		var s struct {
			Messages []entry `json:"messages"`
		}
		if code != http.StatusOK || json.Unmarshal([]byte(body), &s) != nil {
			t.Fatalf("GET session = %d: %s", code, body)
		}
		var got []entry
		for _, m := range s.Messages {
			if m.Kind == "ship_message" {
				got = append(got, m)
			}
		}
		return got
	}
	if got := messages(); len(got) != 1 || got[0].Text != text || got[0].Card.Ship != ship.Session {
		t.Fatalf("ship_message entries = %+v, want one from %s saying %q", got, ship.Session, text)
	}

	// The chat is not running yet, so the turn waits in the fleet's queue.
	raw, err := os.ReadFile(filepath.Join(w.home, "chat", chatFleet, "turns.json"))
	var turns struct {
		Queue []struct {
			Text string `json:"text"`
		} `json:"queue"`
	}
	if err != nil || json.Unmarshal(raw, &turns) != nil || len(turns.Queue) != 1 ||
		!strings.HasPrefix(turns.Queue[0].Text, "[Ship message: ") || !strings.Contains(turns.Queue[0].Text, text) {
		t.Fatalf("the chat turn queue = %s (%v), want the ship message's turn", raw, err)
	}

	// AdmiralBot's own token is refused the route, with a body the ship itself was just accepted with.
	var pane string
	env, err := os.ReadFile(filepath.Join(rec, "env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(env), "\n") {
		if v, ok := strings.CutPrefix(l, "ADMIRAL_PANE="); ok {
			pane = v
		}
	}
	c.start()
	var mcp struct {
		Servers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	eventually(t, "the chat's mcp.json", func() (bool, string) {
		raw, err = os.ReadFile(mcpConfigPath(w))
		return err == nil && json.Unmarshal(raw, &mcp) == nil && mcp.Servers["admiral"].Env["ADMIRAL_ACTOR_TOKEN"] != "", string(raw)
	})
	body, _ := json.Marshal(map[string]string{"ship": ship.Session, "pane": pane, "text": "from AdmiralBot"})
	post := func(token string) (int, string) {
		req, err := http.NewRequestWithContext(testCtx(t), http.MethodPost, w.in.LocalURL+"/api/chat/"+chatFleet+"/ship-messages", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("X-Admiral-Actor", token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		got, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(got)
	}
	if code, got := post(mcp.Servers["admiral"].Env["ADMIRAL_ACTOR_TOKEN"]); code != http.StatusForbidden || !strings.Contains(got, "is not one of its routes") {
		t.Errorf("AdmiralBot posting a ship message = %d %s, want the guard's 403", code, got)
	}
	if got := messages(); len(got) != 1 {
		t.Errorf("%d ship messages after AdmiralBot's attempt, want 1", len(got))
	}
}
