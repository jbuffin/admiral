package sessionhost

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

// fleetRig is a station and Fleet tmux servers on private sockets under one short temp home.
type fleetRig struct {
	t           *testing.T
	tmux, home  string
	stationSock string
	station     *Host
	set         *Set
	ctx         context.Context
	stop        context.CancelFunc
	ran         sync.WaitGroup // the station's and the set's Run, which end before tmuxRig kills the servers
}

func newFleetRig(t *testing.T) *fleetRig {
	t.Helper()
	tmux := needTmux(t)
	home, stationSock := tmuxRig(t, tmux)
	station := New(tmux, stationSock)
	station.pollEvery, station.retryEvery = testPoll, testPoll
	set := NewSet(tmux, home, station)
	set.pollEvery, set.retryEvery = testPoll, testPoll
	ctx, stop := context.WithCancel(context.Background())
	r := &fleetRig{t: t, tmux: tmux, home: home, stationSock: stationSock, station: station, set: set, ctx: ctx, stop: stop}
	t.Cleanup(func() {
		stop()
		r.ran.Wait()
	})
	return r
}

// runBoth starts the station and the set under the rig's context.
func (r *fleetRig) runBoth(fleets []string) {
	station, set := r.station, r.set
	r.ran.Add(2)
	go func() { defer r.ran.Done(); station.Run(r.ctx) }()
	go func() { defer r.ran.Done(); set.Run(r.ctx, fleets) }()
}

func (r *fleetRig) fleetSock(name string) string { return filepath.Join(r.home, "tmux", name+".sock") }

func (r *fleetRig) mkTmuxDir() {
	r.t.Helper()
	if err := os.Mkdir(filepath.Join(r.home, "tmux"), 0o700); err != nil && !os.IsExist(err) {
		r.t.Fatal(err)
	}
}

func (r *fleetRig) run(sock string, args ...string) string {
	r.t.Helper()
	out, err := exec.Command(r.tmux, append([]string{"-f", "/dev/null", "-S", sock}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// kill ends the server; tmux may report its own exit as an error.
func (r *fleetRig) kill(sock string) {
	r.t.Helper()
	_ = exec.Command(r.tmux, "-f", "/dev/null", "-S", sock, "kill-server").Run()
}

// answers is true while a server listens on sock.
func (r *fleetRig) answers(sock string) bool {
	return exec.Command(r.tmux, "-f", "/dev/null", "-S", sock, "list-sessions").Run() == nil
}

// serve starts a server on sock holding one idle session per name.
func (r *fleetRig) serve(sock string, names ...string) {
	r.t.Helper()
	for _, n := range names {
		r.run(sock, "new-session", "-d", "-s", n, "sleep", "600")
	}
}

// start runs the station and the set, and returns once the set is ready and has joined the servers that were there.
func (r *fleetRig) start(fleets ...string) {
	r.t.Helper()
	r.runBoth(fleets)
	for _, ch := range []<-chan struct{}{r.station.Ready(), r.set.Ready()} {
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			r.t.Fatal("the station or the set never became ready")
		}
	}
}

func (r *fleetRig) wantUp(socks ...string) {
	r.t.Helper()
	for _, s := range socks {
		if got := r.set.State(s); got != MemberUp {
			r.t.Fatalf("State(%s) = %v after Ready, want up (%v)", s, got, MemberUp)
		}
	}
}

// names is the session names the set holds per socket.
func (r *fleetRig) names() map[string][]string {
	out := map[string][]string{}
	for _, s := range r.set.Sessions() {
		out[s.Socket] = append(out[s.Socket], s.Name)
	}
	for _, n := range out {
		slices.Sort(n)
	}
	return out
}

func within(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("within 10s: %s", what)
		}
		time.Sleep(testPoll)
	}
}

// collect reads events until one satisfies done, and returns everything it read.
func collect(t *testing.T, events <-chan Event, what string, done func(Event) bool) []Event {
	t.Helper()
	var seen []Event
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev := <-events:
			seen = append(seen, ev)
			if done(ev) {
				return seen
			}
		case <-deadline:
			t.Fatalf("within 10s: %s; saw %+v", what, seen)
		}
	}
}

func is(kind EventKind, socket string) func(Event) bool {
	return func(ev Event) bool { return ev.Kind == kind && ev.Socket == socket }
}

func indexOf(seen []Event, match func(Event) bool) int {
	return slices.IndexFunc(seen, match)
}

// killAndAwaitGone kills the server on sock and returns the events up to its Gone.
func (r *fleetRig) killAndAwaitGone(events <-chan Event, sock string) []Event {
	r.t.Helper()
	r.kill(sock)
	seen := collect(r.t, events, "a Gone for the killed server", is(Gone, sock))
	within(r.t, "State of the killed server to be gone", func() bool { return r.set.State(sock) == MemberGone })
	return seen
}

func TestAKilledFleetServerIsGoneAndTheOthersCarryOn(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a, b := r.fleetSock("a"), r.fleetSock("b")
	r.serve(r.stationSock, "st")
	r.serve(a, "a1", "a2")
	r.serve(b, "b1")
	r.start("a", "b")
	r.wantUp(a, b)
	events, cancel := r.set.Subscribe()
	defer cancel()

	seen := r.killAndAwaitGone(events, a)

	reset, gone := indexOf(seen, is(Reset, a)), indexOf(seen, is(Gone, a))
	if reset < 0 || reset > gone {
		t.Errorf("want Reset then Gone for %s, got %+v", a, seen)
	}
	got := slices.Clone(seen[gone].Sessions)
	slices.Sort(got)
	if want := []string{"a1", "a2"}; !slices.Equal(got, want) {
		t.Errorf("Gone.Sessions = %v, want %v", got, want)
	}
	for _, ev := range seen {
		if ev.Kind == SessionRemoved && ev.Socket == a {
			t.Errorf("got %+v: a dead server's sessions are not closed ships", ev)
		}
	}
	if r.answers(a) {
		t.Error("a server answers on the dead socket: something restarted it")
	}
	if got, want := r.names(), map[string][]string{r.stationSock: {"st"}, b: {"b1"}}; !slices.Equal(got[r.stationSock], want[r.stationSock]) || !slices.Equal(got[b], want[b]) || len(got[a]) != 0 {
		t.Errorf("rows by socket = %v, want %v", got, want)
	}
	if !r.set.MemberKnown(b) || !r.set.Known() {
		t.Errorf("MemberKnown(b) = %v, Known() = %v; want both true, a gone member counts as known", r.set.MemberKnown(b), r.set.Known())
	}
	// B's reads keep going: a session made now is seen on B's socket.
	r.serve(b, "b2")
	collect(t, events, "B's new session", func(ev Event) bool { return ev.Kind == SessionAdded && ev.Session == "b2" && ev.Socket == b })
}

func TestEnsureStartsAGoneMemberAgain(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "a1")
	r.start("a")
	r.wantUp(a)
	events, cancel := r.set.Subscribe()
	defer cancel()
	r.killAndAwaitGone(events, a)

	if err := r.set.Ensure(r.ctx, a); err != nil {
		t.Fatalf("Ensure on a gone member: %v", err)
	}
	collect(t, events, "Resumed for the member Ensure started", is(Resumed, a))
	if got := r.set.State(a); got != MemberUp || !r.set.MemberKnown(a) {
		t.Errorf("State = %v, MemberKnown = %v after Ensure; want up and known", got, r.set.MemberKnown(a))
	}
	r.serve(a, "a3")
	collect(t, events, "a session on the restarted server", func(ev Event) bool { return ev.Kind == SessionAdded && ev.Session == "a3" && ev.Socket == a })
	if sock, ok := r.set.SocketOf("a3"); !ok || sock != a {
		t.Errorf("SocketOf(a3) = %q, %v; want %q", sock, ok, a)
	}
}

func TestEnsureStartsAFleetServerAgainWhenItsFirstTryGotNoPty(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	fake := tmuxtest.New(t, r.home)
	fake.FailCommandOnce(a, "-C", "create window failed: "+noPty)
	r.set = NewSet(fake.Path, r.home, r.station)
	r.set.pollEvery, r.set.retryEvery = testPoll, testPoll
	r.start()

	if err := r.set.Ensure(r.ctx, a); err != nil {
		t.Fatalf("Ensure after one start that got no pty: %v", err)
	}
	if !r.answers(a) || r.set.State(a) != MemberUp {
		t.Errorf("after Ensure: answers = %v, State = %v; want a server, up", r.answers(a), r.set.State(a))
	}
}

func TestEnsureStartsAFleetServerThatIsNotThere(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	a := r.fleetSock("a")
	r.start("a")
	if r.answers(a) || r.set.State(a) != MemberAbsent {
		t.Fatalf("Run started or joined a server on %s: only Ensure starts one", a)
	}

	if err := r.set.Ensure(r.ctx, a); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if fi, err := os.Stat(filepath.Dir(a)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the socket directory is %v, %v; want it made 0700", fi, err)
	}
	if !r.answers(a) || r.set.State(a) != MemberUp || !r.set.MemberKnown(a) {
		t.Fatalf("after Ensure: answers = %v, State = %v, known = %v; want a server, up and known", r.answers(a), r.set.State(a), r.set.MemberKnown(a))
	}
	if got := r.run(a, "show-options", "-gv", "history-limit"); got != "10000" {
		t.Errorf("history-limit = %q, want the station's 10000", got)
	}
	if got := r.run(a, "list-sessions", "-F", "#{session_name}"); got != Internal {
		t.Errorf("sessions = %q, want only the keep-alive %s", got, Internal)
	}
	done := make(chan error, 1)
	go func() { done <- r.set.Ensure(r.ctx, a) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Ensure on a member that is up: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("Ensure on a member that is up did not return at once")
	}
}

func TestADroppedConnectionIsLostThenResumedEvenWithNoShips(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, Internal)
	r.start("a")
	r.wantUp(a)
	events, cancel := r.set.Subscribe()
	defer cancel()

	for _, c := range strings.Fields(r.run(a, "list-clients", "-F", "#{client_name}")) {
		r.run(a, "detach-client", "-t", c)
	}

	seen := collect(t, events, "Resumed after the connection dropped", is(Resumed, a))
	if reset := indexOf(seen, is(Reset, a)); reset < 0 {
		t.Errorf("no Reset before Resumed, saw %+v: a member with no ships still says its connection dropped", seen)
	}
	if indexOf(seen, is(Gone, a)) >= 0 || r.set.State(a) != MemberUp {
		t.Errorf("State = %v, saw %+v; a server that still answers is not gone", r.set.State(a), seen)
	}
}

func TestKillingTheStationServerRestartsOnlyTheStation(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(r.stationSock, "st")
	r.serve(a, "a1")
	r.start("a")
	r.wantUp(a)
	events, cancel := r.set.Subscribe()
	defer cancel()

	r.kill(r.stationSock)

	seen := collect(t, events, "Resumed on the station", is(Resumed, r.stationSock))
	if reset := indexOf(seen, is(Reset, r.stationSock)); reset < 0 {
		t.Errorf("no station Reset before Resumed, saw %+v", seen)
	}
	for _, ev := range seen {
		if ev.Socket != r.stationSock {
			t.Errorf("got %+v: a station restart must not touch another member", ev)
		}
	}
	if r.set.State(a) != MemberUp || !slices.Equal(r.names()[a], []string{"a1"}) {
		t.Errorf("State(a) = %v, rows = %v; want up and a1 kept", r.set.State(a), r.names()[a])
	}
}

func TestRunNeitherJoinsNorStartsWhatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "a1")
	stale, plain, missing := r.fleetSock("stale"), r.fleetSock("plain"), r.fleetSock("missing")
	l, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false) // leaves the file, as a dead server does
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	r.start("a", "stale", "missing") // plain is found by the directory scan only
	r.wantUp(a)

	for _, s := range []string{stale, plain, missing} {
		if got := r.set.State(s); got != MemberAbsent {
			t.Errorf("State(%s) = %v, want absent", s, got)
		}
		if r.answers(s) {
			t.Errorf("a server answers on %s: Run started one", s)
		}
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("Run made the socket of a fleet with no server")
	}
	if fi, err := os.Lstat(stale); err != nil || fi.Mode()&os.ModeSocket == 0 {
		t.Errorf("the stale socket is %v, %v; want it left alone", fi, err)
	}
	if b, err := os.ReadFile(plain); err != nil || string(b) != "x" {
		t.Errorf("the plain file is %q, %v; want it left alone", b, err)
	}
}

func TestTheSameSessionNameOnTwoServersKeepsBothRows(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a, b := r.fleetSock("a"), r.fleetSock("b")
	r.serve(a, "twin", "only-a")
	r.serve(b, "twin")
	r.start("a", "b")
	r.wantUp(a, b)

	got := r.names()
	if !slices.Equal(got[a], []string{"only-a", "twin"}) || !slices.Equal(got[b], []string{"twin"}) {
		t.Errorf("rows by socket = %v, want twin on both and only-a on a", got)
	}
	if sock, ok := r.set.SocketOf("twin"); ok {
		t.Errorf("SocketOf(twin) = %q, true; want ok=false for a name on two servers", sock)
	}
	if sock, ok := r.set.SocketOf("only-a"); !ok || sock != a {
		t.Errorf("SocketOf(only-a) = %q, %v; want %q", sock, ok, a)
	}
	if sock, ok := r.set.SocketOf("nowhere"); ok {
		t.Errorf("SocketOf(nowhere) = %q, true; want ok=false", sock)
	}
	if h, ok := r.set.Host(b); !ok || h.Socket() != b {
		t.Errorf("Host(b) = %v, %v; want the host on %s", h, ok, b)
	}
	if _, ok := r.set.Host(r.fleetSock("nowhere")); ok {
		t.Error("Host of an unknown socket must not guess")
	}
}

func TestABellOnOneServerMarksOnlyItsSession(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a, b := r.fleetSock("a"), r.fleetSock("b")
	gate := "'" + r.tmux + "' -S '" + a + "' wait-for ring"
	r.run(a, "new-session", "-d", "-s", "twin", "sh", "-c", gate+`; printf '\a'; sleep 600`)
	r.serve(b, "twin")
	r.start("a", "b")
	r.wantUp(a, b)
	events, cancel := r.set.Subscribe()
	defer cancel()

	r.run(a, "wait-for", "-S", "ring")

	collect(t, events, "a bell on a's twin", func(ev Event) bool { return ev.Kind == Bell && ev.Session == "twin" && ev.Socket == a })
	hb, ok := r.set.Host(b)
	if !ok {
		t.Fatal("no host for b")
	}
	if err := hb.Sync(r.ctx); err != nil { // b's own read, after a's bell was seen
		t.Fatal(err)
	}
	stamps := map[string]string{}
	for _, s := range r.set.Sessions() {
		stamps[s.Socket] = s.BellStamp
	}
	if stamps[a] == "" || stamps[b] != "" {
		t.Errorf("bell stamps by socket = %v, want a's set and b's empty", stamps)
	}
}

func TestADirectoryOthersCanWriteJoinsNothing(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "a1")
	if err := testexe.ChmodDir(filepath.Dir(a), 0o755); err != nil {
		t.Fatal(err)
	}

	r.start("a")

	if got := r.set.State(a); got != MemberAbsent || len(r.names()[a]) != 0 {
		t.Errorf("State = %v, rows = %v; a live server in a directory open to others must not be joined", got, r.names()[a])
	}
}

func TestASymlinkedSocketIsNotJoinedAsAnotherMember(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a, link := r.fleetSock("a"), r.fleetSock("x")
	r.serve(a, "a1")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}

	r.start("a")
	r.wantUp(a)

	if got := r.set.State(link); got != MemberAbsent {
		t.Errorf("State(link) = %v, want absent: a symlink would join one server twice", got)
	}
	if sock, ok := r.set.SocketOf("a1"); !ok || sock != a {
		t.Errorf("SocketOf(a1) = %q, %v; want %q once", sock, ok, a)
	}
}

// The probe answers once while the server is already dead, so the reconnect fails; what the member held must survive that.
func TestAFailedReconnectKeepsWhatTheMemberHeld(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "a1", "a2")
	calls := make(chan struct{}, 8)
	release := make(chan struct{})
	real := r.set.probe
	var armed atomic.Bool // discovery's probe is the real one
	r.set.probe = func(ctx context.Context, sock string) (probeResult, error) {
		if sock != a || !armed.Load() {
			return real(ctx, sock)
		}
		calls <- struct{}{}
		if len(calls) == 1 {
			return probeAnswers, nil // the server is dying: the probe saw it a moment ago
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return real(ctx, sock)
	}
	r.start("a")
	r.wantUp(a)
	armed.Store(true)
	events, cancel := r.set.Subscribe()
	defer cancel()

	r.kill(a)
	within(t, "the second probe, after a failed reconnect", func() bool { return len(calls) >= 2 })

	if got := r.names()[a]; !slices.Equal(got, []string{"a1", "a2"}) || r.set.State(a) != MemberLost {
		t.Errorf("rows = %v, State = %v after a failed reconnect; want a1 a2 kept while lost", got, r.set.State(a))
	}
	close(release)
	seen := collect(t, events, "Gone", is(Gone, a))
	got := slices.Clone(seen[len(seen)-1].Sessions)
	slices.Sort(got)
	if want := []string{"a1", "a2"}; !slices.Equal(got, want) {
		t.Errorf("Gone.Sessions = %v, want %v", got, want)
	}
}

// -N keeps a reconnect from reviving a dead server; without it tmux starts one on the socket.
func TestAHostThatMustNotStartAServerDoesNot(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	home, _ := tmuxRig(t, tmux)
	sock := filepath.Join(home, "tmux", "x.sock")
	if err := os.Mkdir(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	h := New(tmux, sock)
	h.home, h.pollEvery, h.noStart = home, testPoll, true
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- h.connect(ctx) }()

	select {
	case err := <-done:
		if err == nil {
			t.Error("connect to an absent server succeeded")
		}
	case <-time.After(10 * time.Second):
		stop()
		t.Fatal("within 10s: connect did not give up, so a server was started")
	}
	if _, err := os.Lstat(sock); err == nil {
		t.Error("a socket exists: connect started a server")
	}
	if exec.Command(tmux, "-f", "/dev/null", "-S", sock, "list-sessions").Run() == nil {
		t.Error("a server answers on the socket")
	}
}

func TestEnsureRefusesASocketOutsideTheTmuxDirectory(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.start()
	elsewhere := filepath.Join(r.home, "elsewhere.sock")
	if err := r.set.Ensure(r.ctx, elsewhere); err == nil || r.answers(elsewhere) {
		t.Errorf("Ensure = %v, answers = %v; want a refusal and no server", err, r.answers(elsewhere))
	}
}

func TestEnsureAfterTheSetEndedReturns(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.start()
	r.stop()
	done := make(chan error, 1)
	go func() { done <- r.set.Ensure(context.Background(), r.fleetSock("a")) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Ensure after the set ended succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("within 10s: Ensure after the set ended never returned")
	}
	if r.answers(r.fleetSock("a")) {
		t.Error("a server was started after the set ended")
	}
}

func TestAServerUnreadPastTheBoundHoldsOnlyWhoAsksAboutItAndIsNotEmpty(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "old")
	fake := tmuxtest.New(t, r.home)
	fake.Mute(a)
	r.set = NewSet(fake.Path, r.home, r.station)
	r.set.ReadBound, r.set.pollEvery, r.set.retryEvery = 50*time.Millisecond, testPoll, testPoll
	r.runBoth(nil)

	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	if err := r.set.AwaitRead(ctx, ""); err != nil {
		t.Fatal("a caller that asks about no server waited on a's:", err)
	}
	if !r.set.ReadFor("") || r.set.ReadFor(a) || r.set.ReadAll() {
		t.Errorf("ReadFor(none) %v, ReadFor(a) %v, ReadAll %v; want true, false, false", r.set.ReadFor(""), r.set.ReadFor(a), r.set.ReadAll())
	}
	ended, end := context.WithCancel(ctx)
	end()
	if err := r.set.AwaitRead(ended, a); !errors.Is(err, context.Canceled) {
		t.Errorf("AwaitRead of a = %v, want it still waiting when the request ends", err)
	}

	fake.Release(a)
	h, ok := r.set.Host(a)
	if !ok {
		t.Fatal("a is no member")
	}
	select {
	case <-h.Ready():
	case <-ctx.Done():
		t.Fatal("a was never read")
	}

	if !r.set.ReadAll() || !r.set.ReadFor(a) {
		t.Error("a read late still counts as unread")
	}
	if !r.set.TakeLate("old") || r.set.TakeLate("old") {
		t.Error("a session a late first read found must be late exactly once")
	}
}

func TestEnsureTakesNoSocketPathThatIsALinkOrAPlainFile(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	r.serve(r.stationSock, "held")
	r.start()
	link, file := r.fleetSock("link"), r.fleetSock("file")
	if err := os.Symlink(r.stationSock, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()

	for _, sock := range []string{link, file} {
		if err := r.set.Ensure(ctx, sock); err == nil || !strings.Contains(err.Error(), sock+" is not a socket") {
			t.Errorf("Ensure(%s) = %v, want it refused by name", sock, err)
		}
		if state := r.set.State(sock); state != MemberAbsent {
			t.Errorf("%s became a member (state %v)", sock, state)
		}
	}
}
