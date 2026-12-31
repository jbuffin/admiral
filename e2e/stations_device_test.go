package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// device is a phone paired to one station, which holds nothing but its bearer token and that station's address.
type device struct {
	t            *testing.T
	front, token string
}

func pairDevice(t *testing.T, s *station) *device {
	t.Helper()
	phone := tailnetNode{dns: "phone.tailnet-fake.ts.net", ip: "100.64.0.53", login: s.node.login, displayName: s.node.displayName}
	putWhois(t, s.rig.dir, phone)
	front := serveFront(t, s.base(), phone)
	return &device{t: t, front: front, token: pairThrough(t, s.tsProc, front)}
}

func (d *device) send(method, path string, body any) (int, string) {
	d.t.Helper()
	raw := ""
	if body != nil {
		raw = string(mustJSON(d.t, body))
	}
	code, got := through(d.t, method, d.front+path, d.token, raw, nil)
	return code, string(got)
}

// ok is send for a call that must succeed, decoding the answer into into unless it is nil.
func (d *device) ok(method, path string, body, into any) {
	d.t.Helper()
	code, got := d.send(method, path, body)
	if !ok2xx(code) {
		d.t.Fatalf("the device's %s %s = %d: %s", method, path, code, got)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(got), into); err != nil {
			d.t.Fatalf("the device's %s %s is not JSON: %v\n%s", method, path, err, got)
		}
	}
}

func (d *device) dial() *websocket.Conn {
	d.t.Helper()
	c, _, err := wsDialAt(d.t, d.front, "/ws/v1", "", http.Header{"Authorization": {"Bearer " + d.token}}, "")
	if err != nil {
		d.t.Fatalf("the device's websocket dial: %v", err)
	}
	c.SetReadLimit(-1)
	return c
}

type deviceSession struct {
	Running   bool
	State     string
	Error     string
	Questions []struct{ ID string }
	Messages  []struct {
		needCardMsg
		Text string
	}
}

type deviceAttention struct{ Count, Badge int }

// deviceStartsChatOnB finds B's chat stopped, as after a restart of B, and starts it through station A.
func deviceStartsChatOnB(d *device, idB string) {
	d.t.Helper()
	chat := "/api/v1/stations/" + idB + "/chat/w"
	var s deviceSession
	d.ok(http.MethodGet, chat+"/session", nil, &s)
	if s.Running {
		d.t.Fatalf("the device reads B's chat as running before anyone started it")
	}
	if code, body := d.send(http.MethodPost, chat+"/messages", map[string]any{"text": "too soon"}); code != http.StatusConflict {
		d.t.Errorf("a message to B's stopped chat = %d %s, want 409", code, body)
	}
	d.ok(http.MethodPost, chat+"/start", nil, nil)
	eventually(d.t, "B's chat being ready for the device", func() (bool, string) {
		var s deviceSession
		d.ok(http.MethodGet, chat+"/session", nil, &s)
		return s.Running && s.Error == "", fmt.Sprintf("%+v", s)
	})
}

// deviceUsesStationB does through station A what the engineer at station B could do with B's fleet w and its ship.
func deviceUsesStationB(d *device, wb *world, chat *chatDock, idB string) {
	t := d.t
	t.Helper()
	onB := "/api/v1/stations/" + idB
	if code, body := through(t, http.MethodGet, d.front+onB+"/chat/w/session", "", "", nil); code != http.StatusUnauthorized {
		t.Errorf("B's chat through A with no token: %d %s, want 401", code, body)
	}

	type fleet struct{ Key string }
	var listed struct {
		Self     struct{ Fleets []fleet }
		Stations []struct {
			ID      string
			Online  bool
			Missing []string
			Fleets  []fleet
		}
	}
	d.ok(http.MethodGet, "/api/v1/stations", nil, &listed)
	if !slices.Equal(listed.Self.Fleets, []fleet{{"w"}}) || len(listed.Stations) != 1 {
		t.Fatalf("the device lists %+v, want A's fleet w and one paired station", listed)
	}
	if b := listed.Stations[0]; b.ID != idB || !b.Online || slices.Contains(b.Missing, "fleet-relay") || !slices.Equal(b.Fleets, []fleet{{"w"}}) {
		t.Errorf("the device lists station B as %+v, want it online with the fleet relay and fleet w", b)
	}
	session := func() deviceSession {
		t.Helper()
		var s deviceSession
		d.ok(http.MethodGet, onB+"/chat/w/session", nil, &s)
		return s
	}
	if s := session(); !s.Running {
		t.Errorf("the device reads B's chat as %+v, want it running", s)
	}

	live := d.dial()
	if err := live.Write(testCtx(t), websocket.MessageText, mustJSON(t, map[string]any{"type": "fleet_open", "fleet": "w", "station": idB})); err != nil {
		t.Fatal(err)
	}
	awaitFleetPush(t, live, "chat", idB, "a snapshot of B's chat", func(p fleetPush) bool { return p.Fleet == "w" })
	awaitFleetPush(t, live, "fleet_opened", idB, "the open being answered", func(p fleetPush) bool { return p.Fleet == "w" })
	awaitChat := func(what string, match func(fleetPush) bool) {
		t.Helper()
		awaitFleetPush(t, live, "chat", idB, what, func(p fleetPush) bool { return p.Fleet == "w" && match(p) })
	}

	const spoken = "[Voice call] what is waiting on me?"
	d.ok(http.MethodPost, onB+"/chat/w/messages", map[string]any{"text": spoken}, nil)
	eventually(t, "B's chat receiving the spoken message", func() (bool, string) {
		in := chat.stdin()
		return strings.Contains(in, spoken), fmt.Sprintf("it has %q", in)
	})
	appendLines(t, chat.transcript("t1"), userLine("v-1", spoken, nil))
	awaitChat("the spoken message", func(p fleetPush) bool {
		return slices.ContainsFunc(p.Messages, func(m fleetPushMessage) bool { return m.Text == spoken })
	})

	chat.touch("go-work")
	awaitChat("B's chat working", func(p fleetPush) bool { return p.State == "working" })
	var stopped struct{ Interrupted bool }
	d.ok(http.MethodPost, onB+"/chat/w/interrupt", nil, &stopped)
	if !stopped.Interrupted {
		t.Errorf("interrupting B's working chat answered interrupted false")
	}
	eventually(t, "B's chat receiving Escape", func() (bool, string) {
		in := chat.stdin()
		return strings.HasSuffix(in, "\x1b"), fmt.Sprintf("it has %q", in)
	})
	// Claude Code writes its Escape record as a text block; a plain string would be the engineer typing those words.
	appendLines(t, chat.transcript("t1"), userLine("i-1", []any{map[string]any{"type": "text", "text": "[Request interrupted by user]"}}, nil))
	awaitChat("the turn shown as stopped", func(p fleetPush) bool {
		return slices.ContainsFunc(p.Messages, func(m fleetPushMessage) bool { return m.Kind == "interrupted" })
	})

	asking := wb.botStart(wb.botEnvFor("w"), askStdin("Where does it go?"), "chat", "ask")
	var question string
	eventually(t, "the device reading B's chat question", func() (bool, string) {
		asking.failIfExited("its question")
		s := session()
		if len(s.Questions) != 1 {
			return false, fmt.Sprintf("%+v", s)
		}
		question = s.Questions[0].ID
		return true, ""
	})
	d.ok(http.MethodPost, onB+"/chat/w/questions/"+question+"/answer", botAnswer("Freeform"), nil)
	if r := asking.wait(); r.code != 0 || !strings.Contains(r.stdout, "Freeform") {
		t.Errorf("B's chat ask exited %d with %q %q, want the answer Freeform", r.code, r.stdout, r.stderr)
	}

	// The chat's harness read the cue when it started, so the ship can have its own.
	chat.writeCue("hook working", "wait go", "hook needs_you", "wait done")
	sh := wb.launch(map[string]any{"fleet": "w", "harness": "claude", "dir": wb.checkout("proj"), "skill": noSkill})
	_, inbox := shipPaths(wb.record(sh.Session))
	items := []string{"q-card", "q-answer", "q-remove"}
	for i, id := range items {
		seedItem(t, inbox, id, questionItem(id, fmt.Sprintf("2026-10-22T10:0%d:00Z", i)))
	}
	socketUntil(t, live, "of the device with B's three items", "inbox", func(data []byte) bool {
		var m struct {
			Items []struct{ ID, Station string }
		}
		if json.Unmarshal(data, &m) != nil {
			return false
		}
		return !slices.ContainsFunc(items, func(id string) bool {
			return !slices.Contains(m.Items, struct{ ID, Station string }{id, idB})
		})
	})
	answered := func(id string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(inbox, id+".answer.json"))
		if err != nil || !strings.Contains(string(raw), `"Alpha"`) {
			t.Errorf("B's ship got %q for %s (%v), want the choice Alpha", raw, id, err)
		}
	}

	var card string
	eventually(t, "the device reading B's need card", func() (bool, string) {
		s := session()
		for _, m := range s.Messages {
			if m.Kind == "need_card" && m.Card.Item == "q-card" {
				card = m.ID
				return true, ""
			}
		}
		return false, fmt.Sprintf("%+v", s)
	})
	d.ok(http.MethodPost, onB+"/chat/w/need-cards/"+card+"/answer", answerBody(), nil)
	answered("q-card")
	d.ok(http.MethodPost, onB+"/inbox/"+sh.Session+"/q-answer/answer", answerBody(), nil)
	answered("q-answer")
	d.ok(http.MethodPost, onB+"/inbox/"+sh.Session+"/q-remove/remove", nil, nil)
	wb.in.waitInbox(t)

	wb.touch(sh.Session, "go")
	ships := d.dial()
	var stop string
	shipOnB := func(what string, match func(status, since string, seen bool) bool) {
		t.Helper()
		socketUntil(t, ships, what, "ships", func(data []byte) bool {
			var m struct {
				Ships []struct {
					Station, Session, Status string
					StopSince                string `json:"stop_since"`
					Seen                     bool
				}
			}
			if json.Unmarshal(data, &m) != nil {
				return false
			}
			for _, s := range m.Ships {
				if s.Station == idB && s.Session == sh.Session {
					return match(s.Status, s.StopSince, s.Seen)
				}
			}
			return false
		})
	}
	shipOnB("of the device with B's ship stopped", func(status, since string, seen bool) bool {
		stop = since
		return status == "needs_you" && since != "" && !seen
	})
	d.ok(http.MethodPost, onB+"/ships/"+sh.Session+"/seen", map[string]any{"stop_since": stop}, nil)
	shipOnB("of the device with B's stop seen", func(_, _ string, seen bool) bool { return seen })

	badge := d.dial()
	attention := func(what string, want deviceAttention) {
		t.Helper()
		socketUntil(t, badge, what, "attention", func(data []byte) bool {
			var got deviceAttention
			return json.Unmarshal(data, &got) == nil && got == want
		})
	}
	attention("of the device with B's stop not viewed", deviceAttention{Count: 1, Badge: 1})
	d.ok(http.MethodPost, "/api/v1/inbox/viewed", nil, nil)
	attention("of the device after viewing the Inbox", deviceAttention{Count: 1, Badge: 0})
}
