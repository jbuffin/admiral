package ships

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// fleetLaunch is a fleetFixture whose Launcher starts ships through the Set, with a claude that stays up.
type fleetLaunch struct {
	*fleetFixture
	l        *launcher.Launcher
	checkout string
}

func newFleetLaunch(t *testing.T, wrap ...func(short string) string) *fleetLaunch {
	t.Helper()
	return launchOn(t, newFleetFixture(t, wrap...))
}

// launchOn puts a Launcher with a stand-in claude and two fleets on f.
func launchOn(t *testing.T, f *fleetFixture) *fleetLaunch {
	t.Helper()
	exe := filepath.Join(f.short, "fake-claude")
	script := "#!/bin/sh\ncase \"$1\" in --version) echo \"2.1.300 (Claude Code)\"; exit 0;; esac\nexec cat\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(f.short, "src")
	checkout := filepath.Join(root, "widgets")
	if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	dock := config.Harness{Name: "claude", Executable: exe, Found: true, Env: claudeEnv(t)}
	cfg := &config.Config{MaxShips: 20, Fleets: []config.Fleet{
		{Key: "work", Name: "Work", SearchRoots: []string{root}, Harnesses: []config.Harness{dock}},
		{Key: "home", Name: "Home", SearchRoots: []string{root}, Harnesses: []config.Harness{dock}}}}
	// The records and the fleet sockets share the Set's home.
	f.home = f.short
	l := &launcher.Launcher{Home: f.short, Tmux: f.path, Socket: f.stationSock, Fleets: f.s.Host,
		Config: func() *config.Config { return cfg }}
	f.s.Launcher, f.s.Orders = l, stubOrder{}
	t.Cleanup(f.s.settleWG.Wait)
	return &fleetLaunch{fleetFixture: f, l: l, checkout: checkout}
}

func (f *fleetLaunch) request(fleet string) launcher.Request {
	return launcher.Request{Fleet: fleet, Harness: "claude", Dir: f.checkout, Skill: launcher.Skill{Kind: "none"}}
}

func (f *fleetLaunch) launch(t *testing.T, fleet string) string {
	t.Helper()
	got, lerr := f.l.Launch(f.request(fleet))
	if lerr != nil {
		t.Fatalf("launch into %s: %v", fleet, lerr)
	}
	return got.Session
}

// onlyOn fails unless session is on sock and not on the station.
func (f *fleetLaunch) onlyOn(t *testing.T, sock, session string) {
	t.Helper()
	if !f.hasSession(sock, session) {
		t.Errorf("%s is not on %s", session, sock)
	}
	if f.hasSession(f.stationSock, session) {
		t.Errorf("%s started on the station, %s", session, f.stationSock)
	}
}

func TestALaunchStartsOnItsFleetsServer(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)

	a, b := f.launch(t, "work"), f.launch(t, "home")

	f.onlyOn(t, f.fleetSock("work"), a)
	f.onlyOn(t, f.fleetSock("home"), b)
	f.isListed(t, a, b)
}

func TestAFleetShipsPaneAndCrewWindowNameItsFleetsSocket(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	say := `echo "sock=$ADMIRAL_TMUX_SOCKET;"; exec cat`
	exe := filepath.Join(f.short, "fake-claude")
	script := "#!/bin/sh\ncase \"$1\" in --version) echo \"2.1.300 (Claude Code)\"; exit 0;; esac\n" + say + "\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	work := f.fleetSock("work")

	session := f.launch(t, "work")
	err := sessionhost.NewServer(f.tmux, work).StartCrew(sessionhost.CrewSpec{Session: session, Name: "scout", Harness: "claude", Dir: f.short, Command: []string{"sh", "-c", say}})
	if err != nil {
		t.Fatal(err)
	}

	for what, target := range map[string]string{"ship": "=" + session + ":^", "crew window": "=" + session + ":scout"} {
		waitUntil(t, "the "+what+"'s pane to name "+work, func() bool {
			return strings.Contains(f.tmuxOn(t, work, "capture-pane", "-p", "-J", "-t", target), "sock="+work+";")
		})
	}
}

func TestALauncherWithNoFleetsStartsOnItsSocket(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	f.l.Fleets = nil

	session := f.launch(t, "work")

	if !f.hasSession(f.stationSock, session) || f.hasSession(f.fleetSock("work"), session) {
		t.Errorf("%s is not on the launcher's own socket alone", session)
	}
}

func TestAResumedStationShipComesBackOnItsFleetsServer(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	err := sessionhost.NewServer(f.tmux, f.stationSock).StartSession(sessionhost.SessionSpec{Name: "legacy", Dir: f.checkout, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "Legacy"}, {"fleet", "work"}, {"harness", "claude"}, {"dir", f.checkout}}})
	if err != nil {
		t.Fatal(err)
	}
	f.isListed(t, "legacy")
	sess, _ := f.s.find("legacy")
	// The request a hand makes to resume this ship's conversation.
	req := handLaunch(sess, "11111111-1111-4111-8111-111111111111")
	f.tmuxOn(t, f.stationSock, "kill-session", "-t", "=legacy")
	waitUntil(t, "the station ship to be gone", func() bool { _, ok := f.listed("legacy"); return !ok })

	if _, lerr := f.s.LaunchOrder(req); lerr != nil {
		t.Fatalf("resume: %v", lerr)
	}

	f.onlyOn(t, f.fleetSock("work"), "legacy")
}

func TestAWokenShipResumesOnItsFleetsServer(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	err := moor.Write(f.short, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude",
		Skill: moor.Skill{Kind: "none"}, Checkout: f.checkout, Resume: "/commodore resume run-7", MooredAt: time.Now().UTC().Truncate(time.Second)})
	if err != nil {
		t.Fatal(err)
	}

	if _, lerr := f.s.Wake(context.Background(), "saltpaw", ""); lerr != nil {
		t.Fatalf("wake: %v", lerr)
	}

	f.onlyOn(t, f.fleetSock("work"), "saltpaw")
}

func TestARelaunchIsRefusedWhileItsNameIsLiveOnAnotherFleetsServer(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	f.ship(t, f.fleetSock("home"), "beta")
	f.isListed(t, "beta")
	req := f.request("work")
	req.Session, req.Name = "beta", "Beta"

	_, err := f.l.Launch(req)

	var lerr *launcher.Error
	if !errors.As(err, &lerr) || lerr.Status != http.StatusConflict {
		t.Errorf("relaunch of a name live on another server = %v, want 409", err)
	}
}

func TestALaunchStartsAFleetsServerAndRestartsADeadOne(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	work, home := f.fleetSock("work"), f.fleetSock("home")
	other := f.launch(t, "home")
	f.onlyOn(t, home, other)
	pid := func() string { return f.tmuxOn(t, home, "display-message", "-p", "-t", "="+other+":", "#{pane_pid}") }
	before := pid()
	if got := f.set.State(work); got != sessionhost.MemberAbsent {
		t.Fatalf("work's server is %v before its first launch, want absent", got)
	}

	first := f.launch(t, "work")
	f.onlyOn(t, work, first)
	f.tmuxOn(t, work, "kill-server")
	waitUntil(t, "work's server to be gone", func() bool { return f.set.State(work) == sessionhost.MemberGone })

	again := f.launch(t, "work")

	f.onlyOn(t, work, again)
	// An unset hook is listed by name alone; a set one carries its index.
	waitUntil(t, "the restarted server to have its bell hook", func() bool {
		return strings.Contains(f.tmuxOn(t, work, "show-hooks", "-g"), "alert-bell[0]")
	})
	if after := pid(); after != before {
		t.Errorf("the other fleet's ship was restarted: pane %s, then %s", before, after)
	}
}

func TestALaunchBeforeTheSetRunsIsRefused(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	f.l.Fleets, _ = sessionhost.StartAt(f.tmux, f.stationSock, func() []string { return []string{"work", "home"} })

	got, err := f.l.Launch(f.request("work"))

	var lerr *launcher.Error
	if !errors.As(err, &lerr) || lerr.Status != http.StatusServiceUnavailable || !strings.Contains(lerr.Msg, "not running") {
		t.Fatalf("launch before Run = %+v, %v; want 503 saying the set is not running", got, err)
	}
}

// deadlineFleets records the deadline each EnsureFleet was given and refuses it.
type deadlineFleets struct {
	sessionhost.SessionHost
	got chan time.Duration
}

func (d deadlineFleets) EnsureFleet(ctx context.Context, _ string) error {
	left := time.Duration(0)
	if end, ok := ctx.Deadline(); ok {
		left = time.Until(end)
	}
	select {
	case d.got <- left:
	default: // Only the first call is read.
	}
	return errors.New("refused")
}

func TestALaunchBoundsItsWaitForTheFleetsServer(t *testing.T) {
	t.Parallel()
	f := newFleetLaunch(t)
	for _, c := range []struct{ set, over, upTo time.Duration }{
		{0, 5 * time.Second, 10 * time.Second},
		{time.Hour, 59 * time.Minute, time.Hour},
	} {
		d := deadlineFleets{SessionHost: f.s.Host, got: make(chan time.Duration, 1)}
		f.l.Fleets, f.l.EnsureTimeout = d, c.set

		_, lerr := f.l.Launch(f.request("work"))

		if lerr == nil || len(d.got) == 0 {
			t.Fatalf("EnsureTimeout %v: launch = %v with %d Ensure calls, want it refused by Ensure", c.set, lerr, len(d.got))
		}
		if left := <-d.got; left <= c.over || left > c.upTo {
			t.Errorf("EnsureTimeout %v: Ensure had %v left, want over %v and at most %v", c.set, left, c.over, c.upTo)
		}
	}
}

// fakedFleetLaunch is a fleetLaunch whose tmux can be made to hang on one socket.
func fakedFleetLaunch(t *testing.T) (*fleetLaunch, *tmuxtest.Fake) {
	t.Helper()
	var fake *tmuxtest.Fake
	f := newFleetLaunch(t, func(short string) string {
		fake = tmuxtest.New(t, short)
		return fake.Path
	})
	return f, fake
}

// completes fails when work has not returned though nothing it needs is hung; the cap only bounds a failing run.
func completes(t *testing.T, what string, work func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- work() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s waited on the other fleet's hung server", what)
	}
}

func TestALaunchIntoAHungFleetDoesNotHoldAnotherFleetsLaunch(t *testing.T) {
	t.Parallel()
	f, fake := fakedFleetLaunch(t)
	work := f.fleetSock("work")
	if err := f.set.Ensure(f.ctx, work); err != nil {
		t.Fatal(err)
	}
	f.l.EnsureTimeout = time.Hour
	fake.Hang(work)
	var hung *launcher.Launched
	done := make(chan error, 1)
	go func() {
		var lerr error
		hung, lerr = f.l.Launch(f.request("work"))
		done <- lerr
	}()
	waitUntil(t, "work's server to be reached", func() bool { return fake.Blocked(work) || len(done) > 0 })

	var other string
	completes(t, "a launch into home", func() error {
		got, lerr := f.l.Launch(f.request("home"))
		if lerr != nil {
			return lerr
		}
		other = got.Session
		return nil
	})
	if len(done) > 0 {
		t.Error("the launch into work returned while work's server hung")
	}
	fake.Release(work)
	if lerr := <-done; lerr != nil {
		t.Fatalf("the launch into work, once its server answered: %v", lerr)
	}

	f.onlyOn(t, work, hung.Session)
	f.onlyOn(t, f.fleetSock("home"), other)
}

func TestACrewWindowClosingOnAHungServerHoldsNeitherAnotherCloseNorALaunch(t *testing.T) {
	t.Parallel()
	f, fake := fakedFleetLaunch(t)
	home, hungSock := f.fleetSock("home"), filepath.Join(f.short, "hung.sock")
	f.ship(t, home, "beta")
	window := strings.TrimSpace(f.tmuxOn(t, home, "new-window", "-d", "-P", "-F", "#{window_id}", "-t", "=beta:", "cat"))
	pane := strings.TrimSpace(f.tmuxOn(t, home, "display-message", "-p", "-t", window, "#{pane_id}"))
	// hung.sock is no member's, so only the close below can be what blocks on it.
	fake.Hang(hungSock)
	// Each close gets the host of its own server, on copies that share the launcher's locks.
	onHung, onHome := f.l.On(hungSock), f.l.On(home)
	onHung.Ops, onHome.Ops = sessionhost.OpenAt(f.path, hungSock), sessionhost.OpenAt(f.path, home)
	ctx, cancel := context.WithCancel(context.Background())
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = onHung.CloseCrew(ctx, sessionhost.Crew{WindowID: "@1", PaneID: "%1"})
	}()
	t.Cleanup(func() {
		cancel()
		fake.Release(hungSock)
		<-closed
	})
	waitUntil(t, "the hung close to reach its server", func() bool { return fake.Blocked(hungSock) })

	completes(t, "closing a crew window on home", func() error {
		return onHome.CloseCrew(context.Background(), sessionhost.Crew{WindowID: window, PaneID: pane})
	})
	completes(t, "a launch into home", func() error {
		if _, lerr := f.l.Launch(f.request("home")); lerr != nil {
			return lerr
		}
		return nil
	})

	if got := f.tmuxOn(t, home, "list-windows", "-a", "-F", "#{window_id}"); strings.Contains(got, window+"\n") {
		t.Errorf("window %s is still open:\n%s", window, got)
	}
}

func TestAnUnreadFleetsServerHoldsOnlyTheDedupeThatCouldNeedIt(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		bound time.Duration
		past  bool
	}{
		"before the bound": {time.Hour, false},
		"past the bound":   {50 * time.Millisecond, true},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			var fake *tmuxtest.Fake
			var home string
			f := launchOn(t, newBoundFixture(t, c.bound, func(short string) string {
				real, err := exec.LookPath("tmux")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(short, "tmux"), 0o700); err != nil {
					t.Fatal(err)
				}
				home = filepath.Join(short, "tmux", "home.sock")
				if out, err := exec.Command(real, "-f", "/dev/null", "-S", home, "new-session", "-d", "-s", "old", "cat").CombinedOutput(); err != nil {
					t.Fatalf("start home's server: %v: %s", err, out)
				}
				fake = tmuxtest.New(t, short)
				fake.Mute(home)
				return fake.Path
			}))
			waitUntil(t, "the set to reach home's server", func() bool { return fake.Blocked(home) })
			issue := func(fleet string) launcher.Request {
				req := f.request(fleet)
				req.Issues = []string{"https://github.com/acme/widgets/issues/1"}
				return req
			}
			ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
			defer cancel()
			refused := func(lerr *launcher.Error) bool { return lerr != nil && lerr.Status == http.StatusServiceUnavailable }

			if !c.past {
				// The message tells the dedupe's refusal from the later wait for work's server, which decides nothing.
				if _, lerr := f.s.LaunchOrder(issue("work")); !refused(lerr) || lerr.Msg != NotKnownMsg {
					t.Errorf("a dedupe on a list missing home's ships = %v, want 503 %q", lerr, NotKnownMsg)
				}
				if _, lerr := f.s.ClaimOrder(launcher.OrderAsk{Source: "gh", OrderID: "o1"}); !refused(lerr) {
					t.Errorf("an order claim on a list missing home's ships = %v, want 503", lerr)
				}
				return
			}
			if lerr := f.s.AwaitHost(ctx); lerr != nil {
				t.Fatal("a request waited past the bound for home's server:", lerr)
			}
			if afloat, _, err := f.s.TypeResume("old", "x"); err != nil || !afloat {
				t.Errorf("a ship that may be on home's server reads as gone: afloat %v, %v", afloat, err)
			}
			// It waits on home's server until the request ends.
			short, end := context.WithTimeout(ctx, 200*time.Millisecond)
			defer end()
			if _, lerr := f.s.Launch(short, issue("home")); !refused(lerr) {
				t.Errorf("a launch into the unread fleet = %v, want 503", lerr)
			}
			if _, lerr := f.s.Launch(ctx, issue("work")); lerr != nil {
				t.Error("a launch into work waited on home's server:", lerr)
			}
		})
	}
}
