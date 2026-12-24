package actor_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
)

// While a turn that can't act runs in a fleet's chat, the guard refuses AdmiralBot's writes for that fleet only.

func cantActRig(t *testing.T) (*rig, *map[string]bool) {
	t.Helper()
	r := newRig(t)
	running := map[string]bool{}
	r.g.TurnCantAct = func(fleet string) (bool, actor.ShipRef) { return running[fleet], actor.ShipRef{} }
	return r, &running
}

var writes = []struct{ method, path, body string }{
	{"POST", "/api/ships", `{"fleet":"work"}`},
	{"POST", "/api/sources/w-src/orders", `{}`},
	{"POST", "/api/inbox/w-1/q-1/answer", `{}`},
	{"POST", "/api/ships/w-1/stop", ""},
	{"POST", "/api/ships/w-1/dismiss", ""},
	{"POST", "/api/ships/w-1/next", ""},
	{"POST", "/api/ships/w-1/admiralbot-messages", `{"text":"hi"}`},
	{"POST", "/api/ships/w-1/answer", `{}`},
	{"POST", "/api/ships/w-1/wake", ""},
	{"POST", "/api/ships/w-1/resume", ""},
	{"POST", "/api/ships/w-1/relaunch", ""},
	{"POST", "/api/fleets/work/routines/r1/off", ""},
	{"POST", "/api/fleets/work/routines/draft", `{}`},
	{"POST", "/api/fleets/work/campaign-drafts", `{"repo":"acme/widgets","title":"T","body":"B"}`},
	{"POST", "/api/fleets/work/hold-fire/on", ""},
	{"POST", "/api/chat/notes", `{}`},
	{"POST", "/api/chat/commitments", `{}`},
	{"POST", "/api/chat/campaign-commitments", `{}`},
	{"POST", "/api/fleets/work/commodore/fix", `{}`},
}

func TestEveryWriteIsRefusedForTheFleetWhoseTurnCantAct(t *testing.T) {
	r, running := cantActRig(t)
	(*running)["work"] = true
	for _, w := range writes {
		rec := r.do(w.method, w.path, w.body, "tok-work", local)
		if rec.Code != http.StatusForbidden || r.reached != 0 {
			t.Errorf("%s %s: code %d, reached %d; want 403 and the handler not reached", w.method, w.path, rec.Code, r.reached)
			continue
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"error"`) || !strings.Contains(body, "can only read and talk") || !strings.Contains(body, "ask_question") || strings.Contains(body, "plain text") {
			t.Errorf("%s %s: body %q; want a JSON error that says the turn can only read and talk and points at ask_question, not plain text", w.method, w.path, body)
		}
		if strings.Contains(strings.ToLower(body), "report") {
			t.Errorf("%s %s: body %q names a report; the gate serves every turn that can't act", w.method, w.path, body)
		}
	}
}

func TestAskingAQuestionPassesWhileATurnCantActButNothingElseNewDoes(t *testing.T) {
	r, running := cantActRig(t)
	(*running)["work"] = true
	if rec := r.do("POST", "/api/chat/questions", `{}`, "tok-work", local); rec.Code != http.StatusOK || r.reached != 1 {
		t.Errorf("POST /api/chat/questions during a turn that can't act: %d %s, reached %d; want 200 and reached", rec.Code, rec.Body, r.reached)
	}
	r.reached = 0
	if rec := r.do("POST", "/api/chat/notes", `{}`, "tok-work", local); rec.Code != http.StatusForbidden || r.reached != 0 {
		t.Errorf("POST /api/chat/notes during a turn that can't act: %d, reached %d; want 403", rec.Code, r.reached)
	}
}

func TestReadsStillPassWhileATurnCantAct(t *testing.T) {
	r, running := cantActRig(t)
	(*running)["work"] = true
	for _, path := range []string{"/api/ships", "/api/inbox", "/api/chat/questions/q1/answer", "/api/fleets/work/routines", "/api/fleets/work/commodore"} {
		if rec := r.do("GET", path, "", "tok-work", local); rec.Code != http.StatusOK || r.reached != 1 {
			t.Errorf("GET %s: code %d, reached %d; want 200 and reached", path, rec.Code, r.reached)
		}
	}
}

func TestTheGateCoversOnlyTheFleetWhoseTurnRunsAndEndsWithIt(t *testing.T) {
	r, running := cantActRig(t)
	(*running)["work"] = true
	if rec := r.do("POST", "/api/ships", `{"fleet":"personal"}`, "tok-personal", local); rec.Code != http.StatusOK {
		t.Errorf("personal's launch while work's turn runs: %d %s; want 200", rec.Code, rec.Body)
	}
	if rec := r.do("POST", "/api/ships", `{"fleet":"work"}`, "tok-work", local); rec.Code != http.StatusForbidden {
		t.Fatalf("work's launch during its turn: %d; want 403", rec.Code)
	}
	(*running)["work"] = false
	if rec := r.do("POST", "/api/ships", `{"fleet":"work"}`, "tok-work", local); rec.Code != http.StatusOK || r.reached != 1 {
		t.Errorf("work's launch after its turn: %d %s; want 200", rec.Code, rec.Body)
	}
}

func TestTheEngineersWritesAreNeverGatedByATurnThatCantAct(t *testing.T) {
	r, running := cantActRig(t)
	(*running)["work"] = true
	if rec := r.do("POST", "/api/ships", `{"fleet":"work"}`, "", local); rec.Code != http.StatusOK || r.reached != 1 {
		t.Errorf("the engineer's launch: %d %s; want 200", rec.Code, rec.Body)
	}
}

func TestInAShipsMessageTurnAdmiralBotMayAnswerThatShipAndDoNothingElse(t *testing.T) {
	r := newRig(t)
	sender := actor.ShipRef{Session: "w-1", FirstLaunched: "2026-11-17T10:00:00Z"}
	r.g.TurnCantAct = func(fleet string) (bool, actor.ShipRef) {
		if fleet != "work" {
			return false, actor.ShipRef{}
		}
		return true, sender
	}
	const reply = "/api/ships/w-1/admiralbot-messages"
	if rec := r.do("POST", reply, `{"text":"hi"}`, "tok-work", local); rec.Code != http.StatusOK || r.reached != 1 {
		t.Errorf("reply to the sender: %d %s, reached %d; want 200 and reached", rec.Code, rec.Body, r.reached)
	}
	others := append(writes[:0:0], writes...)
	others = append(others,
		struct{ method, path, body string }{"POST", "/api/ships/w-2/admiralbot-messages", `{"text":"hi"}`},
		struct{ method, path, body string }{"POST", "/api/ships/w-1x/admiralbot-messages", `{"text":"hi"}`},
		struct{ method, path, body string }{"DELETE", reply, ""},
	)
	for _, w := range others {
		if w.method == "POST" && w.path == reply {
			continue
		}
		rec := r.do(w.method, w.path, w.body, "tok-work", local)
		if rec.Code != http.StatusForbidden || r.reached != 0 {
			t.Errorf("%s %s: code %d, reached %d; want 403 and the handler not reached", w.method, w.path, rec.Code, r.reached)
		}
	}
}

func TestOutsideATurnThatCantActAdmiralBotMaySendAMessageToAnyShip(t *testing.T) {
	r, _ := cantActRig(t)
	if rec := r.do("POST", "/api/ships/w-2/admiralbot-messages", `{"text":"hi"}`, "tok-work", local); rec.Code != http.StatusOK || r.reached != 1 {
		t.Errorf("message_ship outside a turn: %d %s, reached %d; want 200 and reached", rec.Code, rec.Body, r.reached)
	}
}
