package ships

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// fleetFixture is a Service over a Set: the station and Fleet tmux servers on private sockets under one short home.
// Routing is under test here, not launching, so a fleet's ships are started on its server directly.
type fleetFixture struct {
	*mooredFixture
	tmux, short, stationSock string
	path                     string // the tmux the Set runs; tmux itself unless wrapped
	station                  *sessionhost.Host
	set                      *sessionhost.Set
	ctx                      context.Context
}

// newFleetFixture runs the Set on the tmux binary wrap answers for the short home, so a test can put a fake in its way.
func newFleetFixture(t *testing.T, wrap ...func(short string) string) *fleetFixture {
	t.Helper()
	return newBoundFixture(t, 0, wrap...)
}

// newBoundFixture with a bound waits for the station alone, since a test that sets one holds a server unread.
func newBoundFixture(t *testing.T, bound time.Duration, wrap ...func(short string) string) *fleetFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	// Short, because a socket path past 103 bytes can't be bound on macOS; mooredService's home is too long.
	// Made before wrap makes a fake, so a failed test releases the fake's gates before its servers are killed.
	short := tmuxtest.Dir(t, "fs")
	stationSock := filepath.Join(short, "tmux.sock")
	path := tmux
	for _, w := range wrap {
		path = w(short)
	}
	f := &fleetFixture{mooredFixture: mooredService(t, nil), tmux: tmux, short: short, stationSock: stationSock, path: path}
	host, station := sessionhost.StartAt(path, f.stationSock, func() []string { return []string{"work", "home"} })
	view, _, ok := sessionhost.TmuxServers(host)
	if !ok {
		t.Fatal("StartAt's host has no tmux servers")
	}
	f.station, f.set, f.s.Host = station, view.(*sessionhost.Set), host
	f.s.Launcher.Tmux, f.s.Launcher.Socket = tmux, f.stationSock
	waits := []<-chan struct{}{f.station.Ready(), f.set.Ready()}
	if bound > 0 {
		f.set.ReadBound, waits = bound, waits[:1]
	}
	f.ctx = tmuxtest.Go(t, host.Run)
	for _, ch := range waits {
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("the station or the set never became ready")
		}
	}
	return f
}

func (f *fleetFixture) fleetSock(name string) string {
	return filepath.Join(f.short, "tmux", name+".sock")
}

// ship starts a live ship named name on sock, a fleet's server or the station's, running cat so a pasted message shows.
func (f *fleetFixture) ship(t *testing.T, sock, name string) {
	t.Helper()
	if sock != f.stationSock {
		if err := f.set.Ensure(f.ctx, sock); err != nil {
			t.Fatalf("Ensure %s: %v", sock, err)
		}
	}
	err := sessionhost.NewServer(f.tmux, sock).StartSession(sessionhost.SessionSpec{Name: name, Dir: f.short, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", name}, {"fleet", "work"}, {"harness", "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
}

// isListed is the first assertion of each routing test: until the list shows a fleet's ship, the steps after it have
// not been proven red, because they never run.
func (f *fleetFixture) isListed(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		waitUntil(t, name+" to be listed (a fleet ship is not yet listed, so the steps after this are unchecked)", func() bool { _, ok := f.listed(name); return ok })
	}
}

func (f *fleetFixture) listed(session string) (Ship, bool) {
	for _, sh := range f.s.List() {
		if sh.Session == session {
			return sh, true
		}
	}
	return Ship{}, false
}

func (f *fleetFixture) tmuxOn(t *testing.T, sock string, args ...string) string {
	t.Helper()
	out, err := exec.Command(f.tmux, append([]string{"-f", "/dev/null", "-S", sock}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v on %s: %v\n%s", args, sock, err, out)
	}
	return string(out)
}

func (f *fleetFixture) hasSession(sock, name string) bool {
	return exec.Command(f.tmux, "-f", "/dev/null", "-S", sock, "has-session", "-t", "="+name+":").Run() == nil
}

func (f *fleetFixture) postJSON(path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *fleetFixture) screenHas(t *testing.T, sock, session, text string) bool {
	t.Helper()
	return strings.Contains(f.tmuxOn(t, sock, "capture-pane", "-p", "-t", "="+session+":"), text)
}

func TestAFleetShipIsListedAndGetsInputOnItsOwnServer(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	a := f.fleetSock("a")
	f.ship(t, a, "alpha")
	f.isListed(t, "alpha")

	rec := f.postJSON("/api/ships/alpha/messages", `{"text":"hello fleet a"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("input to a fleet ship = %d %s, want 200", rec.Code, rec.Body)
	}
	waitUntil(t, "the message on the fleet server's pane", func() bool { return f.screenHas(t, a, "alpha", "hello fleet a") })
}

func TestAFleetShipsCrewWindowClosesOnItsOwnServer(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	a := f.fleetSock("a")
	f.s.Launcher.Ops = f.s.Host
	f.ship(t, a, "alpha")
	f.isListed(t, "alpha")
	err := sessionhost.NewServer(f.tmux, a).StartCrew(sessionhost.CrewSpec{Session: "alpha", Name: "scout", Harness: "claude", Dir: f.short, Command: []string{"cat"}})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the crew boat to be listed", func() bool { l, _ := f.s.Crew("alpha"); return len(l) == 1 })

	rec := f.post("/api/ships/alpha/crew/scout/close")

	if rec.Code != http.StatusOK {
		t.Fatalf("closing a fleet ship's crew boat = %d %s, want 200", rec.Code, rec.Body)
	}
	if windows := f.tmuxOn(t, a, "list-windows", "-t", "=alpha:", "-F", "#{window_name}"); strings.Contains(windows, "scout") {
		t.Errorf("the crew window is still open on the fleet server: %q", windows)
	}
}

func TestAFleetShipIsEndedOnItsOwnServerAndAStationShipStaysOnTheStation(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	a := f.fleetSock("a")
	f.ship(t, a, "alpha")
	f.ship(t, f.stationSock, "legacy")
	f.isListed(t, "alpha", "legacy")

	if err := f.s.Stop("alpha"); err != nil {
		t.Fatalf("Stop a fleet ship: %v", err)
	}

	if f.hasSession(a, "alpha") {
		t.Error("alpha still runs on the fleet server")
	}
	if !f.hasSession(f.stationSock, "legacy") {
		t.Error("stopping a fleet ship ended the station's ship")
	}
}

// A5: a ship on the station socket works as it does today.
func TestALegacyStationShipIsListedGetsInputAndIsEnded(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	f.ship(t, f.stationSock, "legacy")
	f.isListed(t, "legacy")

	if rec := f.postJSON("/api/ships/legacy/messages", `{"text":"hello station"}`); rec.Code != http.StatusOK {
		t.Fatalf("input to a station ship = %d %s, want 200", rec.Code, rec.Body)
	}
	waitUntil(t, "the message on the station's pane", func() bool { return f.screenHas(t, f.stationSock, "legacy", "hello station") })
	if err := f.s.Stop("legacy"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if f.hasSession(f.stationSock, "legacy") {
		t.Error("legacy still runs on the station")
	}
}

// A station ship of a Service whose Host has no fleet servers up is listed and written as it always was.
func TestAStationShipOfAServiceWithNoServersViewIsStillListedAndGetsInput(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	f.ship(t, f.stationSock, "legacy")
	f.isListed(t, "legacy")

	rec := f.postJSON("/api/ships/legacy/messages", `{"text":"hello alone"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("input = %d %s, want 200", rec.Code, rec.Body)
	}
	waitUntil(t, "the message on the station's pane", func() bool { return f.screenHas(t, f.stationSock, "legacy", "hello alone") })
}

// A3 at the ships layer: one fleet's server dying leaves the other fleet's ship alone.
func TestAKilledFleetServersShipIsLostAndTheOtherFleetCarriesOn(t *testing.T) {
	t.Parallel()
	killFleetAServer(t, nil)
}

// A ship whose `ended` is already recorded goes with its server, and nothing is written for it again.
func TestAGoneServersShipWithARecordedOutcomeIsPrunedWithNoNewOutcome(t *testing.T) {
	t.Parallel()
	killFleetAServer(t, &endState{written: true})
}

func killFleetAServer(t *testing.T, endA *endState) {
	t.Helper()
	f := newFleetFixture(t)
	a, b := f.fleetSock("a"), f.fleetSock("b")
	f.ship(t, a, "alpha")
	f.ship(t, b, "beta")
	f.isListed(t, "alpha", "beta")
	if endA != nil {
		// A pass reads Ended off the pane, so the seeded record holds only for a dead one; exit 3 keeps it from sailing off.
		tmuxtest.Respawn(t, f.tmux, a, "=alpha:", "exit 3")
		// The pane Respawn ends reads as anchored too, so only the exit status shows the new program is over.
		waitUntil(t, "alpha to be anchored", func() bool {
			sess, _ := f.s.find("alpha")
			got, _ := f.listed("alpha")
			return sess.ExitStatus == 3 && got.Status == StatusAnchored
		})
	}
	f.s.mu.Lock()
	if f.s.tracks == nil {
		f.s.tracks = map[string]*track{}
	}
	if endA != nil {
		rec := moor.LaunchRecord{Record: moor.Record{Name: "alpha", Session: "alpha", Fleet: "work", Harness: "claude"}, Socket: a, Ended: true}
		if err := moor.WriteLaunch(f.home, rec); err != nil {
			t.Fatal(err)
		}
	}
	trA, trB := &track{seen: true, end: endA}, &track{seen: true}
	f.s.tracks["alpha"], f.s.tracks["beta"] = trA, trB
	f.s.mu.Unlock()
	ctx, stop := context.WithCancel(f.ctx)
	ran := make(chan struct{})
	defer func() { stop(); <-ran }()
	go func() { defer close(ran); f.s.Run(ctx) }()

	if endA == nil {
		waitUntil(t, "the startup to record alpha", func() bool { _, ok := f.s.launchRecord("alpha"); return ok })
	}
	_ = exec.Command(f.tmux, "-f", "/dev/null", "-S", a, "kill-server").Run()
	waitUntil(t, "A's member to be gone", func() bool { return f.set.State(a) == sessionhost.MemberGone })
	if endA != nil {
		waitUntil(t, "alpha to leave the list", func() bool { _, ok := f.listed("alpha"); return !ok })
	} else {
		waitUntil(t, "alpha to be listed as lost", func() bool { got, _ := f.listed("alpha"); return got.Status == StatusLost })
	}
	waitUntil(t, "alpha's track to be dropped", func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.tracks["alpha"] == nil
	})

	f.s.mu.Lock()
	kept := f.s.tracks["beta"]
	f.s.mu.Unlock()
	if kept != trB {
		t.Error("beta's track was replaced or dropped when fleet A's server died")
	}
	if _, ok := f.listed("beta"); !ok {
		t.Error("beta left the list when fleet A's server died")
	}
	if rec := f.postJSON("/api/ships/beta/messages", `{"text":"still here"}`); rec.Code != http.StatusOK {
		t.Errorf("a write to beta = %d %s, want 200", rec.Code, rec.Body)
	}
	stop()
	<-ran
	f.s.Outcomes.Close()
	logs, _ := filepath.Glob(filepath.Join(f.home, "outcomes", "*"))
	var alpha []string
	for _, p := range logs {
		b, _ := os.ReadFile(p)
		for _, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, `"alpha"`) {
				alpha = append(alpha, line)
			}
			if strings.Contains(line, `"beta"`) {
				t.Errorf("%s holds an outcome for beta, whose server lives: %s", p, line)
			}
		}
	}
	switch {
	case endA != nil && len(alpha) > 0:
		t.Errorf("outcomes for alpha = %v, want none: its `ended` was already recorded", alpha)
	case endA == nil && (len(alpha) != 1 || !strings.Contains(alpha[0], `"event":"ended"`) || !strings.Contains(alpha[0], `"reason":"lost"`)):
		t.Errorf("outcomes for alpha = %v, want one `ended` with reason lost", alpha)
	}
}

// lostHost is a host whose fleet A is lost and holds no rows, as a server whose first connect failed does.
type lostHost struct {
	sessionhost.SessionHost
	lostSock string
	ready    chan struct{}
}

func (v lostHost) Snapshot() ([]sessionhost.Session, map[string]bool) {
	return nil, map[string]bool{v.lostSock: true}
}
func (v lostHost) Unreadable() []string   { return nil }
func (v lostHost) Known() bool            { return false }
func (v lostHost) Ready() <-chan struct{} { return v.ready }
func (v lostHost) StationKnown() bool     { return true }

func TestKeepPrunesNoShipStateWhileAMemberIsLost(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	f.s.Host = lostHost{SessionHost: f.s.Host, lostSock: "/home/tmux/a.sock"}
	at := time.Now()
	if err := f.s.State.SetFirstLaunch("alpha", at); err != nil {
		t.Fatal(err)
	}

	f.s.keep()

	if _, ok := f.s.State.FirstLaunch("alpha"); !ok {
		t.Error("keep pruned alpha's state while its fleet's server was only lost: its ships may be back")
	}
}

// A wake or a sent order on the station is gated on the station alone: a hung fleet must not hold it.
func TestAStationGatedPathIsNotBlockedWhileAFleetIsLost(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	closed := make(chan struct{})
	close(closed)
	f.s.Host = lostHost{SessionHost: f.s.Host, lostSock: f.fleetSock("a"), ready: closed}

	afloat, typed, err := f.s.TypeResume("nobody", "go")

	if afloat || typed || err != nil {
		t.Errorf("TypeResume of an unlisted ship = %v, %v, %v; want false, false, nil: the station is known, so the ship is not afloat", afloat, typed, err)
	}
}

// The host refuses a fleet session by name while the station is lost, and the titler never tries again.
func TestSetShipOptionsWritesAFleetShipWhileTheStationIsLost(t *testing.T) {
	t.Parallel()
	var deaf string
	f := newFleetFixture(t, func(short string) string {
		deaf = filepath.Join(short, "deaf")
		tmux, err := exec.LookPath("tmux")
		if err != nil {
			t.Fatal(err)
		}
		fake := filepath.Join(short, "faketmux")
		script := "#!/bin/sh\ncase \"$*\" in *\"" + filepath.Join(short, "tmux.sock") + "\"*) if [ -e \"" + deaf + "\" ]; then echo deaf >&2; exit 1; fi;; esac\nexec \"" + tmux + "\" \"$@\"\n"
		testexe.Write(t, fake, script)
		return fake
	})
	f.ship(t, f.fleetSock("a"), "alpha")
	// A station with no session sends no Reset, which is what the test waits on below.
	f.ship(t, f.stationSock, "keel")
	// Sync reads every server before it returns, so the list is complete without a wait.
	if err := f.s.Host.Sync(f.ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	for _, name := range []string{"alpha", "keel"} {
		if _, ok := f.listed(name); !ok {
			t.Fatalf("%s is not listed after Sync", name)
		}
	}
	if err := os.WriteFile(deaf, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := f.s.Host.Subscribe()
	defer unsubscribe()
	f.tmuxOn(t, f.stationSock, "kill-server")
	// The host marks the station lost before it sends the Reset.
	for ev := range events {
		if ev.Kind == sessionhost.Reset && ev.Socket == f.stationSock {
			break
		}
	}
	if f.s.Host.StationKnown() {
		t.Fatal("the station is known after its Reset")
	}
	opts := map[string]string{"title": "Fix the bell"}
	if err := f.s.Host.SetOptions(f.ctx, sessionhost.SessionTarget("alpha"), sessionhost.MapOptions(opts)); !errors.Is(err, sessionhost.ErrHostUnavailable) {
		t.Fatalf("by name = %v, want it refused, or this test shows nothing", err)
	}

	if err := f.s.SetShipOptions(f.ctx, "alpha", opts); err != nil {
		t.Fatalf("SetShipOptions: %v", err)
	}

	if got := f.tmuxOn(t, f.fleetSock("a"), "show-options", "-t", "=alpha:", "@admiral-title"); !strings.Contains(got, "Fix the bell") {
		t.Errorf("the title was not written on the ship's server: %q", got)
	}
}

var _ = slices.Contains[[]string]
var _ = state.Open
