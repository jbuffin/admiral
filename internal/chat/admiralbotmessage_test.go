// AdmiralBot's message to a ship in the chat: its log entry with the status merged in, and who a ship message turn may answer.
package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/server"
)

type servedEntry struct {
	ID   string         `json:"id"`
	Kind string         `json:"kind"`
	Text string         `json:"text"`
	At   string         `json:"at"`
	Card map[string]any `json:"card"`
}

// served is work's AdmiralBot messages as GET /api/chat/work/session gives them.
func served(t *testing.T, mux *http.ServeMux) []servedEntry {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/chat/work/session", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("session = %d %s", rec.Code, rec.Body)
	}
	var s struct {
		Messages []servedEntry `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("session is not JSON: %v", err)
	}
	var out []servedEntry
	for _, m := range s.Messages {
		if m.Kind == "admiralbot_message" {
			out = append(out, m)
		}
	}
	return out
}

func TestAMessageAdmiralBotSendsAShipIsInTheChatWithItsStatusOfTheMoment(t *testing.T) {
	t.Parallel()
	r := newShipMessageRig(t)
	var mu sync.Mutex
	statuses := map[string]string{"calm-otter/m-1": "waiting", "brisk-heron/m-2": "waiting"}
	set := func(key, status string) { mu.Lock(); defer mu.Unlock(); statuses[key] = status }
	r.AdmiralBotMessageStatus = func(session, id string) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		s, ok := statuses[session+"/"+id]
		return s, ok
	}
	at := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)

	if err := r.PostAdmiralBotMessage("work", "calm-otter", "m-1", "rebase on main first", "", at); err != nil {
		t.Fatal(err)
	}
	if err := r.PostAdmiralBotMessage("work", "brisk-heron", "m-2", "hold on", "", at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	got := served(t, r.mux)
	if len(got) != 2 {
		t.Fatalf("%d admiralbot_message entries served, want 2", len(got))
	}
	e := got[0]
	if e.ID != "m-1" || e.Text != "rebase on main first" || e.At != "2026-11-17T12:00:00Z" {
		t.Errorf("entry = id %q text %q at %q, want the message's id, text and time", e.ID, e.Text, e.At)
	}
	for key, want := range map[string]string{"ship": "calm-otter", "name": "Calm Otter", "first_launched": "2026-11-17T10:00:00Z", "status": "waiting"} {
		if e.Card[key] != want {
			t.Errorf("card[%q] = %v, want %q", key, e.Card[key], want)
		}
	}

	set("calm-otter/m-1", "delivered")
	set("brisk-heron/m-2", "undelivered")
	got = served(t, r.mux)
	if len(got) != 2 || got[0].Card["status"] != "delivered" || got[1].Card["status"] != "undelivered" {
		t.Errorf("served = %+v, want delivered and undelivered", got)
	}

	// The log is append-only: the status is not written into it.
	logged, err := r.history().Recent("work", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(logged) != 2 {
		t.Fatalf("%d entries logged, want 2", len(logged))
	}
	for _, l := range logged {
		if strings.Contains(string(l.Card), "status") {
			t.Errorf("logged card = %s, want no status in the log", l.Card)
		}
	}
}

// cannotAct is the first half of TurnCantAct, for tests that only ask whether the gate is closed.
func cannotAct(s *Service, fleet string) bool {
	cant, _ := s.TurnCantAct(fleet)
	return cant
}

// answerable is the ship work's running turn may answer, if it can't act.
func answerable(s *Service) actor.ShipRef {
	_, to := s.TurnCantAct("work")
	return to
}

func TestAShipMessageTurnMayAnswerOnlyTheShipThatSentIt(t *testing.T) {
	t.Parallel()
	turns := newTurnRig(t, "claude")
	rig := newShipMessageRig(t)
	rig.wire(turns.svc)
	mux := http.NewServeMux()
	turns.svc.Routes(mux)
	runTurn := func(words string, check func()) {
		t.Helper()
		turns.tickUntil(words+" typed", turns.typedOnce(words))
		turns.promptStarts()
		turns.ticks(1)
		if !cannotAct(turns.svc, "work") {
			t.Fatalf("AdmiralBot can act during the %s turn", words)
		}
		check()
		turns.turnEnds()
		turns.tickUntil("the gate opening after "+words, func() bool { return !cannotAct(turns.svc, "work") })
	}

	if code, msg := postShipMessage(mux, "work", "calm-otter", "%7", "OTTER-WORDS"); code/100 != 2 {
		t.Fatalf("the message answered %d %q, want it accepted", code, msg)
	}
	// The name is taken by a later ship before the turn runs: the answer is for the one that sent.
	rig.mu.Lock()
	rig.fleetShips[0].FirstLaunched = "2026-11-18T00:00:00Z"
	rig.mu.Unlock()
	runTurn("OTTER-WORDS", func() {
		want := actor.ShipRef{Session: "calm-otter", FirstLaunched: "2026-11-17T10:00:00Z"}
		if got := answerable(turns.svc); got != want {
			t.Errorf("answerable = %+v, want %+v", got, want)
		}
	})
	if got := answerable(turns.svc); got != (actor.ShipRef{}) {
		t.Errorf("answerable after the turn = %+v, want none", got)
	}

	if err := turns.svc.EnqueueTurn("work", "report-1", "REPORT-WORDS"); err != nil {
		t.Fatal(err)
	}
	runTurn("REPORT-WORDS", func() {
		if got := answerable(turns.svc); got != (actor.ShipRef{}) {
			t.Errorf("a report turn may answer %+v, want no ship", got)
		}
	})
}

func TestAShipMessageTurnSaysAdmiralBotMayAnswerTheShipOrSayNothing(t *testing.T) {
	t.Parallel()
	r := newShipMessageRig(t)
	outside, _ := fenceLines(r.turnText("SHIP-WORDS"))
	frame := strings.Join(outside, "\n")
	for _, want := range []string{`message_ship`, `(?i)say nothing`, `(?i)no (other )?action|cannot act|do not act`} {
		if !regexp.MustCompile(want).MatchString(frame) {
			t.Errorf("Admiral's words around the fence lack %s:\n%s", want, frame)
		}
	}
}

// A chat that is off is not on the watch tick, yet a window may have it open.
func TestAChangeInAMessagesStatusReachesAnOpenWindowEvenOfAChatThatIsOff(t *testing.T) {
	t.Parallel()
	r := newShipMessageRig(t)
	if _, off, _ := r.Config().ChatFleet("quiet"); off == "" {
		t.Fatal("the quiet fleet's chat is on")
	}
	var status atomic.Value
	status.Store("waiting")
	r.AdmiralBotMessageStatus = func(string, string) (string, bool) { return status.Load().(string), true }
	if err := r.PostAdmiralBotMessage("quiet", "calm-otter", "m-1", "hold on", "", r.now); err != nil {
		t.Fatal(err)
	}
	r.Hub = server.NewHub()
	srv := httptest.NewServer((&server.Server{Hub: r.Hub, Modules: []server.Module{r.Service}}).Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	// chatOf reads up to the next chat message of a fleet; "" is any fleet's.
	chatOf := func(fleet string) []servedEntry {
		t.Helper()
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("no chat message for fleet %q came on the socket: %v", fleet, err)
			}
			var m struct {
				Type     string        `json:"type"`
				Fleet    string        `json:"fleet"`
				Messages []servedEntry `json:"messages"`
			}
			if json.Unmarshal(raw, &m) == nil && m.Type == "chat" && (fleet == "" || m.Fleet == fleet) {
				return m.Messages
			}
		}
	}
	chatOf("") // the chats sent on connecting: the window is on the hub

	status.Store("delivered")
	r.MessageStatusChanged("quiet")

	if got := chatOf("quiet"); len(got) != 1 || got[0].Card["status"] != "delivered" {
		t.Errorf("sent = %+v, want the message delivered", got)
	}
}

func TestOnlyANudgesEntryCarriesItsStallSign(t *testing.T) {
	t.Parallel()
	r := newShipMessageRig(t)
	at := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)

	if err := r.PostAdmiralBotMessage("work", "calm-otter", "m-1", "carry on", "no_report", at); err != nil {
		t.Fatal(err)
	}
	if err := r.PostAdmiralBotMessage("work", "calm-otter", "m-2", "rebase on main first", "", at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	got := served(t, r.mux)
	if len(got) != 2 {
		t.Fatalf("%d admiralbot_message entries served, want 2", len(got))
	}
	if sign := got[0].Card["nudge"]; sign != "no_report" {
		t.Errorf("the nudge's card nudge = %v, want no_report", sign)
	}
	if sign, ok := got[1].Card["nudge"]; ok {
		t.Errorf("an ordinary message's card has nudge = %q, want no such field", sign)
	}
}
