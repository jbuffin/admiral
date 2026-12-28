package shipconv

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

const boatGreeting = "hello from " + otherThread

// liveBoat makes a running Codex crew boat "mate" of ship "s", on an app-server of its own.
func (f *fixture) liveBoat(ship *liveFake) *liveFake {
	f.t.Helper()
	boat := newLiveFakeIn(f.t, ship.dir, "b.sock")
	boat.setLoaded(otherThread)
	boat.facts = map[string]string{otherThread: `,"cwd":"` + strings.ReplaceAll(f.dir, `\`, `\\`) + `"`}

	f.mu.Lock()
	f.boats["s"] = []string{"mate"}
	f.mu.Unlock()
	f.svc.crew = func(_ ships.Ship, name string) (sessionhost.Crew, string, bool) {
		return sessionhost.Crew{Session: "s", Name: "mate", Harness: "codex", Dir: f.dir, Launched: codexLaunched}, f.codex, name == "mate"
	}
	shipSocket := f.svc.liveSocket
	start := "'/bin/admiral' 'codex-pane' '--socket' '" + boat.sock + "' '--' '/bin/codex' '--fa-codex'"
	f.svc.liveSocket = func(sh ships.Ship, crew string) (string, string) {
		if crew == "mate" {
			return boat.sock, start
		}
		return shipSocket(sh, crew)
	}
	return boat
}

// runBoat adds the boat to what the server sees running, or takes it away.
func runBoat(ship *liveFake, running bool) {
	ship.mu.Lock()
	defer ship.mu.Unlock()
	sh := ship.running[0]
	sh.Crew = nil
	if running {
		sh.Crew = []ships.CrewBoat{{Name: "mate", Harness: "codex", Dir: ship.running[0].Dir, Status: ships.StatusUnderway, Launched: codexLaunched}}
	}
	ship.running = []ships.Ship{sh}
}

func (f *fixture) servingBoat(boat *liveFake) {
	f.t.Helper()
	eventually(f.t, "the boat's conversation from its own app-server", func() bool {
		code, p, _ := f.get("s/crew/mate", "")
		return code == 200 && p.State == "ok" && len(p.Items) >= 1 && p.Items[0].Text == boatGreeting && boat.resumes() >= 1
	})
}

// liveShipAndBoat is a Codex ship and its Codex boat, both observed.
func liveShipAndBoat(t *testing.T, stub func(f *fixture)) (f *fixture, ship, boat *liveFake) {
	t.Helper()
	f = newFixture(t)
	ship = newLiveFake(t)
	f.liveShip(ship, false)
	ship.facts = map[string]string{liveThread: `,"cwd":"` + strings.ReplaceAll(f.dir, `\`, `\\`) + `"`}
	boat = f.liveBoat(ship)
	if stub != nil {
		stub(f)
	}
	f.startLive()
	f.serving(ship)
	runBoat(ship, true)
	// Served, so the observer is idle: Windows may never report a socket closed right after a write.
	f.servingBoat(boat)
	return f, ship, boat
}

func (s *socket) openBoat(ship, crew string) {
	s.t.Helper()
	b, _ := json.Marshal(map[string]string{"type": "conversation_open", "ship": ship, "crew": crew})
	if err := s.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		s.t.Fatal(err)
	}
	s.opened(ship)
}

func agentMessage(thread, id, text string) string {
	return `{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"` + id + `","text":"` + text + `","phase":"final_answer"},"threadId":"` + thread + `","turnId":"t1"}}`
}

func TestLiveCodexShipAndItsCrewBoatEachServeTheirOwnThread(t *testing.T) {
	t.Parallel()
	f, ship, boat := liveShipAndBoat(t, nil)

	if code, p, body := f.get("s", ""); code != 200 || len(p.Items) != 1 || p.Items[0].Text != "hello from the server" {
		t.Errorf("the ship's conversation = %d %s, want its own server's thread", code, body)
	}
	if n, m := ship.connections(), boat.connections(); n != 1 || m != 1 {
		t.Errorf("connections = ship %d, boat %d, want one observer each", n, m)
	}
	if got, _ := f.threads.CodexThread("s", codexLaunched); got != liveThread {
		t.Errorf("the ship's recorded thread = %q, want its own %q, not the boat's", got, liveThread)
	}

	base := serve(t, f)
	onShip, onBoat := dial(t, base), dial(t, base)
	onShip.send("conversation_open", "s")
	onShip.opened("s")
	onBoat.openBoat("s", "mate")

	boat.push(agentMessage(otherThread, "msg-b", "from the boat"))
	m := onBoat.next("the boat's live message")
	if got := texts(m); m["crew"] != "mate" || !slices.Equal(got, []string{"from the boat"}) {
		t.Errorf("the boat's view got %v, want [from the boat] under crew mate", m)
	}
	onShip.quiet("the boat's message in the ship's view")
	ship.push(agentMessage(liveThread, "msg-s", "from the ship"))
	m = onShip.next("the ship's live message")
	if got := texts(m); m["crew"] != nil || !slices.Equal(got, []string{"from the ship"}) {
		t.Errorf("the ship's view got %v, want [from the ship]", m)
	}
}

func TestLiveCodexCrewBoatUnderAClaudeShipIsServedFromItsOwnServer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ship := newLiveFake(t)
	f.liveShip(ship, false)
	f.mu.Lock()
	f.harness["s"] = "claude"
	f.mu.Unlock()
	ship.running[0].Harness = "claude"
	f.svc.liveSocket = func(ships.Ship, string) (string, string) { return "", "" }
	boat := f.liveBoat(ship)
	runBoat(ship, true)
	f.startLive()
	f.servingBoat(boat)
	if n := ship.connections(); n != 0 {
		t.Errorf("%d connections for the Claude ship, want none", n)
	}
}

func TestLiveRemovingACrewBoatEndsOnlyItsObserver(t *testing.T) {
	t.Parallel()
	f, ship, boat := liveShipAndBoat(t, nil)

	runBoat(ship, false)
	eventually(t, "the boat's observer to disconnect", func() bool {
		boat.mu.Lock()
		defer boat.mu.Unlock()
		return boat.closed >= 1
	})
	ship.push(agentMessage(liveThread, "msg-s", "still serving"))
	eventually(t, "the ship's conversation to go on", func() bool {
		_, p, _ := f.get("s", "")
		return len(p.Items) == 2 && p.Items[1].Text == "still serving"
	})
	ship.mu.Lock()
	defer ship.mu.Unlock()
	if ship.closed != 0 {
		t.Errorf("the ship's observer disconnected %d times, want none", ship.closed)
	}
}

func TestLiveRelaunchingACrewBoatReplacesItsObserver(t *testing.T) {
	t.Parallel()
	f, ship, boat := liveShipAndBoat(t, nil)

	ship.mu.Lock()
	sh := ship.running[0]
	sh.Crew = slices.Clone(sh.Crew)
	sh.Crew[0].Launched = "2026-11-11T16:00:00Z"
	ship.running = []ships.Ship{sh}
	ship.mu.Unlock()

	eventually(t, "the old observer gone and a new one attached", func() bool {
		boat.mu.Lock()
		closed := boat.closed
		boat.mu.Unlock()
		return closed >= 1 && boat.resumes() >= 2
	})
	f.servingBoat(boat)
	ship.mu.Lock()
	defer ship.mu.Unlock()
	if ship.closed != 0 {
		t.Errorf("the ship's observer disconnected %d times, want none", ship.closed)
	}
}

func TestLiveQuestionOnACrewBoatsServerIsTheBoatsOwn(t *testing.T) {
	t.Parallel()
	type told struct {
		session, crew string
		asking        bool
	}
	var mu sync.Mutex
	var got []told
	boatCalls := func() []told {
		mu.Lock()
		defer mu.Unlock()
		return slices.DeleteFunc(slices.Clone(got), func(c told) bool { return c.crew != "mate" })
	}
	f, _, boat := liveShipAndBoat(t, func(f *fixture) {
		f.svc.Asking = func(session, crew string, asking bool) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, told{session, crew, asking})
		}
	})

	boat.push(`{"method":"item/tool/requestUserInput","id":0,"params":{"threadId":"` + otherThread + `","turnId":"t1","itemId":"call_q1","questions":[{"id":"colour","header":"Colour","question":"Pick a colour","isSecret":false,"options":[{"label":"Red","description":""},{"label":"Blue","description":""}]}]}}`)
	eventually(t, "the boat's pending question", func() bool {
		q := f.svc.PendingQuestions("s", "mate")
		return len(q) == 1 && q[0].ID == "call_q1#0"
	})
	if q := f.svc.PendingQuestions("s", ""); len(q) != 0 {
		t.Errorf("the ship's pending questions = %v, want none: the boat asks", q)
	}
	eventually(t, "the boat to be told it asks", func() bool { return slices.Equal(boatCalls(), []told{{"s", "mate", true}}) })

	boat.push(`{"method":"serverRequest/resolved","params":{"threadId":"` + otherThread + `","requestId":0}}`)
	eventually(t, "the boat to be told it does not", func() bool {
		return slices.Equal(boatCalls(), []told{{"s", "mate", true}, {"s", "mate", false}})
	})
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(got, told{"s", "", true}) {
		t.Error("the ship was told it asks for a question that is the boat's")
	}
}

func TestLiveApprovalsOnACrewBoatsServerReachThePermissionLogUnderTheBoat(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var evs []permlog.Event
	f, _, boat := liveShipAndBoat(t, func(f *fixture) {
		f.svc.Permissions = func(session string, got []permlog.Event) {
			mu.Lock()
			defer mu.Unlock()
			if session == "s" {
				evs = append(evs, got...)
			}
		}
	})

	boat.push(`{"method":"item/commandExecution/requestApproval","id":4,"params":{"threadId":"` + otherThread + `","turnId":"t1","itemId":"call_a","command":"gh pr create","cwd":"/w"}}`)
	eventually(t, "the boat's approval to be pending", func() bool { return f.svc.ApprovalPending("s", "mate") })
	if f.svc.ApprovalPending("s", "") {
		t.Error("the ship reads as waiting on an approval that is the boat's")
	}
	boat.push(`{"method":"serverRequest/resolved","params":{"threadId":"` + otherThread + `","requestId":4}}`)
	boat.push(`{"method":"item/completed","params":{"threadId":"` + otherThread + `","turnId":"t1","item":{"type":"commandExecution","id":"call_a","command":"gh pr create","status":"completed"}}}`)
	boat.push(`{"method":"item/autoApprovalReview/completed","params":{"threadId":"` + otherThread + `","turnId":"t1","reviewId":"r1","review":{"status":"approved"},"action":{"type":"command","command":"ls","cwd":"/w","source":"shell"}}}`)
	eventually(t, "a person's allow and the reviewer's, both the boat's", func() bool {
		mu.Lock()
		defer mu.Unlock()
		recs := permlog.Fold("s", evs)
		return len(recs) == 2 && recs[0].Crew == "mate" && recs[0].Call.Command == "gh pr create" && recs[0].Answer == permlog.Allow && recs[0].By == permlog.Person &&
			recs[1].Crew == "mate" && recs[1].Call.Command == "ls" && recs[1].By == permlog.Reviewer
	})
	eventually(t, "nothing left pending", func() bool { return !f.svc.ApprovalPending("s", "mate") })
	mu.Lock()
	defer mu.Unlock()
	for _, e := range evs {
		if want := map[string]string{"ask": "codex"}[e.Ev]; e.Harness != want {
			t.Errorf("%s line's harness = %q, want %q", e.Ev, e.Harness, want)
		}
	}
}

func TestLiveFramesOfACrewBoatReachTheUsageSinkUnderItsOwnKey(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	got := map[string][]string{}
	_, ship, boat := liveShipAndBoat(t, func(f *fixture) {
		f.svc.LiveFrame = func(session string, frame []byte) {
			mu.Lock()
			defer mu.Unlock()
			got[session] = append(got[session], string(frame))
		}
	})

	usage := func(thread string) string {
		return `{"method":"thread/tokenUsage/updated","params":{"threadId":"` + thread + `","turnId":"t1","tokenUsage":{"total":{"totalTokens":10,"inputTokens":8,"cachedInputTokens":0,"outputTokens":2,"reasoningOutputTokens":0},"modelContextWindow":1000}}}`
	}
	boat.push(usage(otherThread))
	ship.push(usage(liveThread))
	eventually(t, "each frame at the sink", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(got["s/crew/mate"], usage(otherThread)) && slices.Contains(got["s"], usage(liveThread))
	})
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(got["s"], usage(otherThread)) {
		t.Error("the boat's usage reached the sink under the ship's name, which would replace the ship's figures")
	}
}
