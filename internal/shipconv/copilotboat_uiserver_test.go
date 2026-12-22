package shipconv

// A Copilot crew boat's live conversation from the --ui-server of its own pane.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/proctree"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
	"github.com/jbuffin/admiral/internal/ships"
)

const (
	boatSid    = "22222222-2222-4333-8444-555555555555"
	strayedSid = "33333333-2222-4333-8444-555555555555"
)

// noProcess is a pid no process has, so nothing listens under it.
const noProcess = 1 << 30

// boatHost is a fake host whose panes have the pids a test gives them, and that records which were asked for.
type boatHost struct {
	*fakehost.Host
	ship sessionhost.PaneID

	mu    sync.Mutex
	boats map[string]sessionhost.Crew
	pids  map[sessionhost.PaneID]int
	asked []sessionhost.PaneID
}

func (h *boatHost) ReadPanePID(_ context.Context, id sessionhost.PaneID) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, id)
	if pid, ok := h.pids[id]; ok {
		return pid, nil
	}
	return noProcess, nil
}

func (h *boatHost) setPID(id sessionhost.PaneID, pid int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pids[id] = pid
}

func (h *boatHost) panesAsked() []sessionhost.PaneID {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]sessionhost.PaneID(nil), h.asked...)
}

// boatHost runs a host holding the ship "pilot", for copilotBoat to add boats to.
func (f *fixture) boatHost() *boatHost {
	f.t.Helper()
	h := &boatHost{Host: fakehost.New(), boats: map[string]sessionhost.Crew{}, pids: map[sessionhost.PaneID]int{}}
	ctx, cancel := context.WithCancel(context.Background())
	f.t.Cleanup(cancel)
	go h.Run(ctx)
	<-h.Ready()
	pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "pilot", Dir: f.dir, Argv: []string{"copilot"}, Anchor: true})
	if err != nil {
		f.t.Fatal(err)
	}
	h.ship = pane
	f.svc.Ships = &ships.Service{Host: h}
	f.mu.Lock()
	f.harness["pilot"] = "copilot"
	f.mu.Unlock()
	f.svc.crew = func(_ ships.Ship, name string) (sessionhost.Crew, string, bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		b, ok := h.boats[name]
		return b, f.cfg, ok
	}
	return h
}

// copilotBoat adds a boat of "pilot": launched is the transcript its launch option records, "" for no option,
// and hooked the one its hooks have reported, "" before its first turn ends.
func (f *fixture) copilotBoat(h *boatHost, name, launched, hooked string, argv ...string) sessionhost.PaneID {
	f.t.Helper()
	spec := sessionhost.PaneSpec{Name: name, Harness: "copilot", Dir: f.dir, Env: map[string]string{"PATH": "/bin"}, Command: argv}
	if launched != "" {
		spec.PaneOptions = [][2]string{{"transcript", "1700000000000000000 launch " + launched}}
	}
	pane, err := h.StartPane(context.Background(), "pilot", spec)
	if err != nil {
		f.t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.boats[name] = sessionhost.Crew{Session: "pilot", Name: name, Harness: "copilot", Dir: f.dir, Launched: "B1", PaneID: string(pane), Transcript: hooked}
	return pane
}

func boatArgv(session string, port int) []string {
	return strings.Fields(fmt.Sprintf("/bin/copilot --session-id %s --ui-server --port %d -- go", session, port))
}

func (f *fixture) seedSession(id string) string {
	f.t.Helper()
	path := f.copilotPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	appendTo(f.t, path, copilotUser(1))
	return path
}

func (s *socket) sendOpenBoat(crew string) {
	s.t.Helper()
	b, _ := json.Marshal(map[string]string{"type": "conversation_open", "ship": "pilot", "crew": crew})
	if err := s.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		s.t.Fatal(err)
	}
}

// attachAs is attach for a session that is not the ship's: the observer must resume that one.
func (p *wirePeer) attachAs(session string) {
	p.t.Helper()
	for _, method := range []string{"connect", "session.resume"} {
		m := p.read()
		if m == nil || m["method"] != method {
			p.t.Fatalf("observer sent %v, want %s", m, method)
		}
		if method == "session.resume" {
			if params, _ := m["params"].(map[string]any); params["sessionId"] != session {
				p.t.Fatalf("observer resumed %v, want the boat's session %s", params["sessionId"], session)
			}
		}
		p.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": map[string]any{"ok": true, "sessionId": session}})
	}
}

func (p *wirePeer) deltaOf(session, messageID, text string) {
	p.send(map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": session, "event": map[string]any{
		"type": "assistant.message_delta", "ephemeral": true, "id": "d-" + text, "timestamp": "2026-01-02T03:04:05.500Z", "parentId": nil,
		"data": map[string]any{"messageId": messageID, "deltaContent": text}}}})
}

func TestCopilotBoatUIServerShowsTheReplyBeforeItsFirstTurnEnds(t *testing.T) {
	for _, shipHarness := range []string{"copilot", "claude"} {
		t.Run("under a "+shipHarness+" ship", func(t *testing.T) {
			f := newFixture(t)
			h := f.boatHost()
			srv := newFakeUIServer(t)
			f.copilotBoat(h, "mate", f.seedSession(boatSid), "", boatArgv(boatSid, srv.port())...)
			if shipHarness == "copilot" {
				f.copilotShip("pilot", f.seedCopilot())
			} else {
				f.mu.Lock()
				f.harness["pilot"] = "claude"
				f.mu.Unlock()
			}
			base := serve(t, f)
			onBoat := dial(t, base)

			onBoat.sendOpenBoat("mate")
			peer, ok := srv.accepted(5 * time.Second)
			if !ok {
				t.Fatal("opening the boat's conversation never dialed the boat's --ui-server")
			}
			peer.attachAs(boatSid)
			onBoat.opened("pilot")
			var onShip *socket
			if shipHarness == "copilot" {
				onShip = dial(t, base)
				onShip.send("conversation_open", "pilot")
				onShip.opened("pilot")
			}

			peer.deltaOf(boatSid, "m2", "Hel")
			peer.deltaOf(boatSid, "m2", "lo")
			for {
				m := onBoat.next("the boat's live reply")
				if m["crew"] != "mate" {
					t.Fatalf("the boat's view got %v, want crew mate", m)
				}
				if got := texts(m); len(got) > 0 && got[len(got)-1] == "Hello" {
					break
				}
			}
			if onShip != nil {
				onShip.quiet("the boat's reply in the ship's view")
			}
			if _, p, _ := f.get("pilot/crew/mate", ""); len(p.Items) != 1 {
				t.Errorf("the boat's file page has %d items, want 1: the reply came from the server", len(p.Items))
			}
		})
	}
}

func TestCopilotBoatIsObservedOnlyWhenItsPaneBindsItsSessionAndPort(t *testing.T) {
	f := newFixture(t)
	h := f.boatHost()
	bound, mismatched, unrecorded, plain := newFakeUIServer(t), newFakeUIServer(t), newFakeUIServer(t), newFakeUIServer(t)
	f.copilotBoat(h, "bound", f.seedSession(boatSid), "", boatArgv(boatSid, bound.port())...)
	// The launch option and the start command name different sessions.
	f.copilotBoat(h, "mismatched", f.seedSession(strayedSid), "", boatArgv(boatSid, mismatched.port())...)
	// No launch option: the dock's args chose the session, and only a hook names the file.
	hookedPath := f.seedSession("44444444-2222-4333-8444-555555555555")
	f.copilotBoat(h, "unrecorded", "", hookedPath, "/bin/copilot", "--ui-server", "--port", fmt.Sprint(unrecorded.port()), "--", "go")
	plainPath := f.seedSession("55555555-2222-4333-8444-555555555555")
	f.copilotBoat(h, "plain", plainPath, plainPath,
		"/bin/copilot", "--session-id", "55555555-2222-4333-8444-555555555555", "--port", fmt.Sprint(plain.port()), "--", "go")
	// A launch option set above a boat's pane is not the boat's: "unrecorded" still reads its hook's file.
	record := sessionhost.Option{Name: "transcript", Value: "1700000000000000000 launch " + hookedPath}
	if err := h.SetOptions(context.Background(), sessionhost.SessionTarget("pilot"), []sessionhost.Option{record}); err != nil {
		t.Fatal(err)
	}
	base := serve(t, f)

	dial(t, base).sendOpenBoat("bound")
	if _, ok := bound.accepted(5 * time.Second); !ok {
		t.Fatal("a boat whose pane binds its session and port was never dialed")
	}
	mis := dial(t, base)
	mis.sendOpenBoat("mismatched")
	// A boat with no conversation gets no answer; one socket's messages are handled in order, so the next ack covers it.
	mis.sendOpenBoat("plain")
	mis.opened("pilot")
	if _, p, _ := f.get("pilot/crew/mismatched", ""); p.State != "none" {
		t.Errorf("the mismatched boat's conversation state = %q, want none", p.State)
	}
	for name, path := range map[string]string{"unrecorded": hookedPath, "plain": plainPath} {
		sub := dial(t, base)
		sub.sendOpenBoat(name)
		sub.opened("pilot")
		appendTo(t, path, copilotAssistant(2, "From the file of "+name+"."))
		sub.nextWith("From the file of " + name + ".")
	}
	for name, srv := range map[string]*fakeUIServer{"mismatched": mismatched, "unrecorded": unrecorded, "plain": plain} {
		if _, ok := srv.accepted(quietWindow); ok {
			t.Errorf("the %s boat was observed over its port", name)
		}
	}
}

func TestCopilotBoatUIServerMustListenUnderTheBoatsOwnPane(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake host's panes are not real processes, so Windows can't tell who owns the server and dials it either way; TestCopilotBoatUIServerThatChangesHandsAfterTheDialGetsNoSession covers which pane a boat is checked against")
	}
	for _, c := range []struct {
		name             string
		boatPID, shipPID int
		dialed           bool
	}{
		{"the boat's pane process listens", os.Getpid(), noProcess, true},
		{"a child of the boat's pane process listens", os.Getppid(), noProcess, true},
		{"only the ship's pane process listens", noProcess, os.Getpid(), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.svc.owns = nil // the real check, over the pids the host gives
			h := f.boatHost()
			srv := newFakeUIServer(t)
			path := f.seedSession(boatSid)
			pane := f.copilotBoat(h, "mate", path, path, boatArgv(boatSid, srv.port())...)
			h.setPID(pane, c.boatPID)
			h.setPID(h.ship, c.shipPID)
			sub := dial(t, serve(t, f))

			sub.sendOpenBoat("mate")
			sub.opened("pilot")
			if c.dialed {
				if _, ok := srv.accepted(5 * time.Second); !ok {
					t.Fatal("the boat's own --ui-server was never dialed")
				}
			} else {
				eventually(t, "the boat's pane to be checked", func() bool { return len(h.panesAsked()) > 0 })
				if _, ok := srv.accepted(quietWindow); ok {
					t.Fatal("the observer dialed a server the boat's pane does not own")
				}
			}
			for _, asked := range h.panesAsked() {
				if asked != pane {
					t.Errorf("port ownership was checked against pane %s, want the boat's %s", asked, pane)
				}
			}
		})
	}
}

func TestCopilotShipUIServerIsStillCheckedAgainstTheShipsPane(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("without a creation time Windows dials either way; TestWindowsAnswersAShipOnlyWithThePanesCreationTime covers it")
	}
	f := newFixture(t)
	f.svc.owns = nil
	h := f.boatHost()
	h.setPID(h.ship, os.Getpid())
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", f.seedCopilot(), srv.port())
	sub := dial(t, serve(t, f))

	sub.send("conversation_open", "pilot")
	if _, ok := srv.accepted(5 * time.Second); !ok {
		t.Fatal("a server the ship's pane owns was never dialed")
	}
}

func TestCopilotBoatUIServerThatChangesHandsAfterTheDialGetsNoSession(t *testing.T) {
	f := newFixture(t)
	h := f.boatHost()
	srv := newFakeUIServer(t)
	path := f.seedSession(boatSid)
	pane := f.copilotBoat(h, "mate", path, path, boatArgv(boatSid, srv.port())...)
	var mu sync.Mutex
	var checked []string
	f.svc.owns = func(of string, _ int, _ netip.AddrPort) proctree.Owner {
		mu.Lock()
		defer mu.Unlock()
		checked = append(checked, of)
		if len(checked) == 1 {
			return proctree.OwnerPane
		}
		return proctree.OwnerOther
	}
	sub := dial(t, serve(t, f))

	sub.sendOpenBoat("mate")
	peer, ok := srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("opening the boat's conversation never dialed the boat's --ui-server")
	}
	for m := peer.read(); m != nil; m = peer.read() {
		if m["method"] == "session.resume" {
			t.Fatal("the session id went to a server the boat's pane no longer owns")
		}
		peer.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": map[string]any{"ok": true}})
	}
	mu.Lock()
	defer mu.Unlock()
	if len(checked) < 2 {
		t.Errorf("ownership was checked %d times, want before and after the dial", len(checked))
	}
	for _, of := range checked {
		if of != string(pane) {
			t.Errorf("ownership was checked against pane %s, want the boat's %s", of, pane)
		}
	}
}
