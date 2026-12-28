package shipconv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/ships"
)

func copilotAsked(req, call string) string {
	return `{"type":"tool.execution_start","id":"ev-` + call + `","data":{"toolCallId":"` + call + `","toolName":"bash","arguments":{}}}` + "\n" +
		`{"type":"permission.requested","id":"p-` + req + `","data":{"requestId":"` + req + `","permissionRequest":{"toolCallId":"` + call + `"}}}` + "\n"
}

func TestACopilotShipWithoutAServerSaysWhatItsTranscriptHasOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.liveRound = func(ships.Ship) int { return 2 }
	path := f.copilotPath(sid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	appendTo(t, path, copilotAsked("req-1", "c1"))
	f.copilotShip("pilot", path)

	p, applies := f.svc.TranscriptPrompts("pilot", "")
	if !applies || !p.Known || len(p.Open) != 1 || p.Open[0].Request != "req-1" || p.Open[0].Item != "r2:ev-c1" {
		t.Fatalf("TranscriptPrompts = %+v, %v; want req-1 against the item as the page names it", p, applies)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if p, applies := f.svc.TranscriptPrompts("pilot", ""); !applies || p.Known || !p.Absent {
		t.Errorf("TranscriptPrompts of an unreadable transcript = %+v, %v; want unknown", p, applies)
	}
}

func TestACopilotShipWithAServerLeavesItsPromptsToTheServer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.copilotPath(sid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	appendTo(t, path, copilotAsked("req-1", "c1"))
	f.copilotShip("pilot", path)
	f.mu.Lock()
	f.starts["pilot"] = "'/bin/copilot' '--session-id' '" + sid + "' '--ui-server' '--port' '4000' '--' 'go'"
	f.mu.Unlock()
	if p, applies := f.svc.TranscriptPrompts("pilot", ""); applies {
		t.Errorf("TranscriptPrompts = %+v, want the server to answer for the ship", p)
	}
}

func TestACopilotBoatWithAServerAndNoTranscriptYetLeavesItsPromptsToTheServer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.boatHost()
	const boatSID = "0f9e8d7c-6b5a-4321-9876-543210fedcba"
	f.copilotBoat(h, "mate", "", "", "/bin/copilot", "--session-id", boatSID, "--ui-server", "--port", "4000", "--", "go")
	if p, applies := f.svc.TranscriptPrompts("pilot", "mate"); applies {
		t.Errorf("TranscriptPrompts = %+v, want the server to answer for the boat", p)
	}
}

func TestACopilotBoatWithoutAServerSaysWhatItsTranscriptHasOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.boatHost()
	const boatSID = "0f9e8d7c-6b5a-4321-9876-543210fedcba"
	path := f.copilotPath(boatSID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	appendTo(t, path, copilotAsked("req-1", "c1")+copilotAsked("req-2", "c2"))
	f.copilotBoat(h, "mate", path, path, "/bin/copilot", "--session-id", boatSID, "--", "go")

	p, applies := f.svc.TranscriptPrompts("pilot", "mate")
	if !applies || !p.Known || len(p.Open) != 2 || p.Open[0].Item != "ev-c1" {
		t.Errorf("TranscriptPrompts = %+v, %v; want both of the boat's prompts", p, applies)
	}
}

func TestACopilotPromptRaisedBeforeThisLaunchIsNotOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	launched := "2026-12-27T19:53:54Z"
	f.svc.ship = func(session string) (ships.Ship, bool) {
		return ships.Ship{Session: session, Harness: "copilot", Launched: launched}, true
	}
	path := f.copilotPath(sid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	at := func(line, when string) string {
		return strings.Replace(line, `,"data":`, `,"timestamp":"`+when+`","data":`, 1)
	}
	appendTo(t, path, at(`{"type":"tool.execution_start","id":"ev-q","data":{"toolCallId":"q","toolName":"ask_user","arguments":{"question":"Which?"}}}`+"\n", "2026-12-27T19:52:28.000Z"))
	appendTo(t, path, at(`{"type":"permission.requested","id":"p-old","data":{"requestId":"old","permissionRequest":{"toolCallId":"c1"}}}`+"\n", "2026-12-27T19:52:29.926Z"))
	f.copilotShip("pilot", path)
	open := func() (requests []string, asking bool) {
		p, _ := f.svc.TranscriptPrompts("pilot", "")
		if held := len(f.svc.PendingQuestions("pilot", "")) > 0; held != (p.Question > 0) {
			t.Errorf("PendingQuestions holds %v, TranscriptPrompts asks %v", held, p.Question > 0)
		}
		for _, o := range p.Open {
			requests = append(requests, o.Request)
		}
		return requests, p.Question > 0
	}

	if got, asking := open(); len(got) != 0 || asking {
		t.Errorf("after a resume, open = %v, question %v; want nothing the dead process asked", got, asking)
	}

	// The launch stamp drops the fraction of its second.
	appendTo(t, path, at(`{"type":"permission.requested","id":"p-new","data":{"requestId":"new","permissionRequest":{"toolCallId":"c2"}}}`+"\n", "2026-12-27T19:53:54.400Z"))
	if got, _ := open(); !slices.Equal(got, []string{"new"}) {
		t.Errorf("open = %v, want the resumed process's request", got)
	}

	// An Admiral restart leaves Copilot and its launch stamp as they were.
	launched = "2026-12-27T19:51:48Z"
	if got, asking := open(); !slices.Equal(got, []string{"old", "new"}) || !asking {
		t.Errorf("open = %v, question %v; want all the running process asked", got, asking)
	}
}

func TestACrewBoatsQuestionsFollowItsOwnLaunch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := f.boatHost()
	path := f.seedSession(boatSid)
	f.copilotBoat(h, "mate", path, "", "/bin/copilot", "--session-id", boatSid, "--", "go")
	appendTo(t, path, `{"type":"tool.execution_start","id":"ev-q","timestamp":"2026-12-27T19:52:28.000Z","data":{"toolCallId":"q","toolName":"ask_user","arguments":{"question":"Which?"}}}`+"\n")
	launched := func(at string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		b := h.boats["mate"]
		b.Launched = at
		h.boats["mate"] = b
	}

	launched("2026-12-27T19:52:28Z")
	if got := f.svc.PendingQuestions("pilot", "mate"); len(got) != 1 {
		t.Errorf("pending = %d, want the boat's question", len(got))
	}
	launched("2026-12-27T19:53:54Z")
	if got := f.svc.PendingQuestions("pilot", "mate"); len(got) != 0 {
		t.Errorf("pending = %d after the boat was launched again, want none", len(got))
	}
}
