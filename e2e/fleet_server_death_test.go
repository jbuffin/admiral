package e2e

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
)

// Each fleet's ships run on that fleet's own tmux server, so one server's death takes only its own ships (ADR 0070).

func twoFleetWorld(t *testing.T, before ...func(*world)) (w *world, alpha, bravo shipJSON) {
	t.Helper()
	w = newWorld(t)
	for _, set := range before {
		set(w)
	}
	w.cueFleets(map[string][]string{"alpha": inputCue, "bravo": inputCue})
	w.start()
	alpha = w.parkedShip("alpha", "ra")
	bravo = w.parkedShip("bravo", "rb")
	return w, alpha, bravo
}

// parkedShip launches a ship and waits for its cue to record input. Fleet servers number their panes alike, so the pane
// is read on its ship's server.
func (w *world) parkedShip(fleet, repo string) shipJSON {
	w.t.Helper()
	s := w.launchIn(fleet, "claude", repo)
	w.waitFile(s.Session, "recorded")
	on := w.on(s.Session)
	on.waitPaneWorking(on.mustTmux("display-message", "-p", "-t", "="+s.Session+":0", "#{pane_id}"))
	return s
}

// holdsSession is whether the server on sock answers and holds session.
func (w *world) holdsSession(sock, session string) bool {
	_, err := w.tmuxAt(sock, "has-session", "-t", "="+session)
	return err == nil
}

// silent is whether no tmux server answers on sock.
func (w *world) silent(sock string) bool {
	_, err := w.tmuxAt(sock, "list-sessions")
	return err != nil
}

// killServer ends one server only: w.tmux("kill-server") would end every server in the world.
func (w *world) killServer(sock string) {
	w.t.Helper()
	if out, err := w.tmuxAt(sock, "kill-server"); err != nil {
		w.t.Fatalf("kill-server on %s: %v\n%s", sock, err, out)
	}
}

func (w *world) underway(session string) bool {
	for _, s := range fetchShips(w.t, w.in) {
		if s.Session == session {
			return s.Status == "underway"
		}
	}
	return false
}

// sendReaches types a message to the ship through Admiral and waits for it on the ship's terminal.
func (w *world) sendReaches(session, text string) {
	w.t.Helper()
	code, body := send(w.t, http.MethodPost, w.shipURL(session, "/messages"), map[string]any{"text": text})
	if code != http.StatusOK {
		w.t.Fatalf("message to %s = %d, want 200: %s", session, code, body)
	}
	w.waitStdinOf(session, "", "\x1b[200~"+text+"\x1b[201~\r")
}

func (w *world) requireRunning() {
	w.t.Helper()
	select {
	case <-w.in.done:
		w.t.Fatalf("Admiral exited; stderr: %s", w.in.stderrBuf.String())
	default:
	}
}

func TestFleetServerDeath_OneFleetsServerSparesTheOthers(t *testing.T) {
	t.Parallel()
	w, alpha, bravo := twoFleetWorld(t)
	aSock, bSock := w.fleetSock("alpha"), w.fleetSock("bravo")

	// Each server is up before its not-holding a ship is read as anything.
	for _, s := range []string{w.sock(), aSock, bSock} {
		if !w.holdsSession(s, "_admiral") {
			t.Fatalf("no Admiral tmux server on %s", s)
		}
	}
	if !w.holdsSession(aSock, alpha.Session) || !w.holdsSession(bSock, bravo.Session) {
		t.Fatal("a ship is not on its own fleet's server")
	}
	if w.holdsSession(bSock, alpha.Session) || w.holdsSession(aSock, bravo.Session) {
		t.Error("a ship is on the other fleet's server")
	}
	if w.holdsSession(w.sock(), alpha.Session) || w.holdsSession(w.sock(), bravo.Session) {
		t.Error("a fleet ship is on the station server")
	}
	if out, err := w.tmuxAt(w.sock(), "new-session", "-d", "-s", "_setup", "sleep 300"); err != nil {
		t.Fatalf("start _setup: %v\n%s", err, out)
	}
	bravoPane := func() string {
		out, err := w.tmuxAt(bSock, "list-panes", "-s", "-t", "="+bravo.Session, "-F", "#{pane_id} #{pane_pid}")
		if err != nil {
			t.Fatalf("bravo's pane: %v\n%s", err, out)
		}
		return out
	}
	before := bravoPane()

	w.killServer(aSock)

	until(t, "alpha's ship listed as lost by GET /api/ships", func() bool {
		lost := false
		bravoListed := false
		for _, s := range fetchShips(t, w.in) {
			switch s.Session {
			case alpha.Session:
				lost = s.Status == "lost"
			case bravo.Session:
				bravoListed = s.Status == "underway"
			}
		}
		if !bravoListed {
			t.Fatal("bravo's ship left the underway list when alpha's server died")
		}
		return lost
	})
	holdThat(t, "after alpha's server died, bravo's ship stopped being underway on its server, or alpha's server came back unasked", func() bool {
		return w.underway(bravo.Session) && w.holdsSession(bSock, bravo.Session) && w.silent(aSock)
	})
	w.requireRunning()
	if !w.holdsSession(w.sock(), "_setup") {
		t.Error("the station's _setup session is gone")
	}

	r := w.admiral("ships", "--port", w.in.Port)
	w.expectExit(r, 0, "admiral ships")
	rows := shipTable(t, r.stdout)
	if rows[bravo.Session].status != "underway" {
		t.Errorf("admiral ships should show bravo underway:\n%s", r.stdout)
	}
	if rows[alpha.Session].status != "lost" {
		t.Errorf("admiral ships should show alpha, whose server is dead, as lost:\n%s", r.stdout)
	}

	dir, rec := w.installFakeTmux()
	w.expectExit(w.admiralWith(cliOpts{path: []string{dir}, env: []string{"FAKE_TMUX_RECORD=" + rec}}, "attach", bravo.Name), 0, "attach bravo")
	if calls := attachCalls(w, rec); len(calls) != 1 || !hasPair(calls[0], "-S", bSock) || !hasPair(calls[0], "-t", "="+bravo.Session+":^") {
		t.Errorf("attach = %q, want one call with -S %s and -t =%s:^", calls, bSock, bravo.Session)
	}
	w.sendReaches(bravo.Session, "still there")

	// A launch is what starts the dead fleet's server again.
	if !w.silent(aSock) {
		t.Fatal("alpha's server came back before any launch into alpha")
	}
	again := w.parkedShip("alpha", "ra2")
	if !w.holdsSession(aSock, again.Session) {
		t.Errorf("the relaunched ship %s is not on alpha's server", again.Session)
	}
	if w.holdsSession(w.sock(), again.Session) || w.holdsSession(bSock, again.Session) {
		t.Error("the relaunched ship is on another server")
	}
	w.waitShip(again.Session, "underway", func(s apiShip) bool { return s.Status == "underway" })
	if !w.underway(bravo.Session) || bravoPane() != before {
		t.Errorf("bravo's ship was touched: pane %q, was %q", bravoPane(), before)
	}
}

func TestFleetServerDeath_ARestartListsTheDeadServersShipAsLost(t *testing.T) {
	t.Parallel()
	w, alpha, bravo := twoFleetWorld(t)
	w.killServer(w.fleetSock("alpha"))
	w.restart()

	w.waitShip(alpha.Session, "lost", func(s apiShip) bool { return s.Status == "lost" })
	w.waitShip(bravo.Session, "underway", func(s apiShip) bool { return s.Status == "underway" })
	until(t, "one ended outcome for the lost ship", func() bool { return countEvent(w.shipLog(alpha.Session), "ended") == 1 })
	if log := w.shipLog(bravo.Session); countEvent(log, "ended") != 0 {
		t.Errorf("bravo's ship has an ended outcome: %v", log)
	}
}

func TestFleetServerDeath_StationServerSparesTheFleets(t *testing.T) {
	t.Parallel()
	// A lost station is not reconnected until this test opens the gate.
	var gate string
	w, alpha, bravo := twoFleetWorld(t, func(w *world) {
		gate = filepath.Join(w.root, "station-gate")
		if err := mkfifo(gate, 0o600); errors.Is(err, errors.ErrUnsupported) {
			w.t.Skip("no fifo here:", err)
		} else if err != nil {
			w.t.Fatal(err)
		}
		w.extra = append(w.extra, "ADMIRAL_E2E_STATION_GATE="+gate)
	})
	station := func() (pid string, ok bool) {
		out, err := w.tmuxAt(w.sock(), "display-message", "-p", "-t", "=_admiral:", "#{pid}")
		return strings.TrimSpace(out), err == nil && out != ""
	}
	old, ok := station()
	if !ok {
		t.Fatal("no station server")
	}
	ships := map[string]string{alpha.Session: w.fleetSock("alpha"), bravo.Session: w.fleetSock("bravo")}
	spared := func() bool {
		for session, sock := range ships {
			if !w.underway(session) || !w.holdsSession(sock, session) {
				return false
			}
		}
		return true
	}

	w.killServer(w.sock())

	until(t, "Admiral noticing the station server is gone and holding its reconnect", func() bool {
		return strings.Contains(w.in.stderrBuf.String(), "e2e: holding the station's reconnect\n")
	})
	for session := range ships {
		w.sendReaches(session, "no station")
	}
	holdThat(t, "a fleet ship stopped being underway on its server when the station server died", spared)
	// Still down, so each write above reached its ship with no station.
	if pid, ok := station(); ok {
		t.Fatalf("a station server (pid %s, was %s) answers while its reconnect is held", pid, old)
	}
	eventually(t, "Admiral waiting at the station gate", func() (bool, string) {
		// Opening to write without blocking succeeds only once Admiral is opening it to read.
		f, err := os.OpenFile(gate, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return false, err.Error()
		}
		// Kept open: macOS can leave Admiral asleep in open if the writer has already closed.
		t.Cleanup(func() { _ = f.Close() })
		return true, ""
	})
	eventually(t, "Admiral starting a new station server", func() (bool, string) {
		pid, ok := station()
		return ok && pid != old, "station server pid " + pid
	})
	w.requireRunning()
	if !spared() {
		t.Error("a fleet ship was lost when the station came back")
	}
	code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/session-host", nil)
	if code != http.StatusOK || !strings.Contains(body, `"state":"ok"`) {
		t.Fatalf("GET /api/session-host = %d %s, want 200 with state ok once the tmux servers answer", code, body)
	}
	page := w.ws()
	ctx := testCtx(t)
	for {
		_, data, err := page.Read(ctx)
		if err != nil {
			t.Fatalf("a connecting page was sent no session_host message: %v", err)
		}
		if strings.Contains(string(data), `"type":"session_host"`) {
			if !strings.Contains(string(data), `"state":"ok"`) {
				t.Errorf("session_host = %s, want state ok", data)
			}
			return
		}
	}
}

func TestFleetServerDeath_AResumedShipComesBackUnderwayInItsConversation(t *testing.T) {
	t.Parallel()
	w, alpha, _ := twoFleetWorld(t)
	argv := func() []string { return strings.Split(w.waitFile(alpha.Session, "argv"), "\x00") }
	after := func(args []string, flag string) string {
		if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	conversation := after(argv(), "--session-id")
	if conversation == "" {
		t.Fatalf("the first launch passed no --session-id: %q", argv())
	}
	cwd := strings.TrimSpace(w.waitFile(alpha.Session, "cwd"))
	transcript := launcher.ConversationPath("claude", filepath.Join(w.userHom, ".claude"), cwd, conversation)
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	w.writeRaw(transcript, "{}\n", 0o600)

	w.killServer(w.fleetSock("alpha"))
	w.restart()
	lost := w.waitShip(alpha.Session, "lost", func(s apiShip) bool { return s.Status == "lost" })
	if !strings.Contains(lost.rawAll, `"recover":"resume"`) {
		t.Errorf("the lost ship does not offer Resume: %s", lost.rawAll)
	}

	if code, body := send(t, http.MethodPost, w.shipURL(alpha.Session, "/resume"), nil); code != http.StatusCreated {
		t.Fatalf("POST resume = %d %s, want 201: a lost ship cannot be resumed", code, body)
	}
	until(t, "the harness resuming its conversation", func() bool { return after(argv(), "--resume") == conversation })
	w.waitShip(alpha.Session, "underway", func(s apiShip) bool { return s.Status == "underway" })
}
