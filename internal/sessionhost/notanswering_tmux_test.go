//go:build !windows

// A tmux server that stops answering is noticed, its ships are kept, and it is never replaced while it lives.
package sessionhost

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// limit ends the control client's wait for a reply when the test says, per socket, in place of its time bound.
type limit struct {
	mu      sync.Mutex
	expired map[string]bool
	waits   map[string][]context.CancelFunc
}

func (l *limit) bound(parent context.Context, sock string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.expired[sock] {
		cancel()
	} else {
		l.waits[sock] = append(l.waits[sock], cancel)
	}
	return ctx, cancel
}

func (l *limit) expire(sock string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expired[sock] = true
	for _, cancel := range l.waits[sock] {
		cancel()
	}
	l.waits[sock] = nil
}

func (l *limit) rearm(sock string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expired[sock] = false
}

// stallRig is a tmux-backed SessionHost with fleets alpha and beta, on a tmux whose calls are recorded.
type stallRig struct {
	t          *testing.T
	tmux, home string
	fake       *tmuxtest.Fake
	host       *tmuxHost
	limit      *limit
	ctx        context.Context
}

func newStallRig(t *testing.T) *stallRig {
	t.Helper()
	tmux := needTmux(t)
	home, _ := tmuxRig(t, tmux)
	fake := tmuxtest.New(t, home)
	ops := newTmuxOps(home, func() []string { return []string{"alpha", "beta"} })
	ops.tmux = fake.Path
	h := hostOver(ops)
	l := &limit{expired: map[string]bool{}, waits: map[string][]context.CancelFunc{}}
	h.host.bound, h.set.bound = l.bound, l.bound
	h.host.pollEvery, h.host.retryEvery = testPoll, testPoll
	h.set.pollEvery, h.set.retryEvery = testPoll, testPoll
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return &stallRig{t: t, tmux: tmux, home: home, fake: fake, host: h, limit: l, ctx: ctx}
}

func (r *stallRig) run() { tmuxtest.Go(r.t, r.host.Run) }

func (r *stallRig) awaitReady() {
	r.t.Helper()
	select {
	case <-r.host.Ready():
	case <-time.After(10 * time.Second):
		r.t.Fatal("the host never became ready")
	}
}

func (r *stallRig) sock(fleet string) string {
	r.t.Helper()
	if fleet == "" {
		return socketIn(r.home)
	}
	if _, err := EnsureTmuxDir(r.home); err != nil {
		r.t.Fatal(err)
	}
	sock, err := FleetSocket(r.home, fleet, []string{"alpha", "beta"})
	if err != nil {
		r.t.Fatal(err)
	}
	return sock
}

// serve starts a server on sock behind the host's back, holding one session.
func serve(t *testing.T, tmux, sock, name string) {
	t.Helper()
	if out, err := exec.Command(tmux, "-f", "/dev/null", "-S", sock, "new-session", "-d", "-s", name, "/bin/cat").CombinedOutput(); err != nil {
		t.Fatalf("tmux new-session on %s: %v\n%s", sock, err, out)
	}
}

func ownServerPID(t *testing.T, tmux, sock string) int {
	t.Helper()
	out, err := exec.Command(tmux, "-S", sock, "display-message", "-p", "#{pid}").Output()
	if err != nil {
		t.Fatalf("no server on %s: %v", sock, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// stop freezes the test's own server on sock and ends the wait for it; the server is continued on cleanup.
func (r *stallRig) stop(sock string) int {
	r.t.Helper()
	pid := ownServerPID(r.t, r.tmux, sock)
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGCONT) })
	r.limit.expire(sock)
	return pid
}

func (r *stallRig) connects(sock string) int {
	n := 0
	for _, call := range r.fake.Calls(sock) {
		if strings.Contains(call, " -C new-session ") {
			n++
		}
	}
	return n
}

func awaitStatus(t *testing.T, h SessionHost, state string) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		status, changed, ok := StatusOf(h)
		if !ok {
			t.Fatalf("the tmux host reports no status, want %q", state)
		}
		if status.State == state {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("within 10s: status %q; it is %q", state, status.State)
		}
	}
}

// refused checks a call's error against the words the engineer is told.
func refused(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("%s = %v, want ErrHostUnavailable", what, err)
		return
	}
	for _, want := range []string{"stopped answering", "kept"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %q, want it to say %q", what, err, want)
		}
	}
	if strings.Contains(err.Error(), "lost") {
		t.Errorf("%s = %q, must not call anything lost", what, err)
	}
}

func rowNames(h SessionHost) []string {
	rows, _ := h.Snapshot()
	var out []string
	for _, s := range rows {
		out = append(out, s.Name)
	}
	slices.Sort(out)
	return out
}

func TestAServerThatStopsAnsweringIsNoticedKeepsItsShipsAndRecovers(t *testing.T) {
	t.Parallel()
	for name, fleet := range map[string]string{"a fleet's": "alpha", "the station's": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newStallRig(t)
			r.run()
			r.awaitReady()
			h, ctx := r.host, r.ctx
			pane := startOnFleet(t, ctx, h, fleet, "stuck")
			other := startOnFleet(t, ctx, h, "beta", "fine")
			sock := r.sock(fleet)
			events, cancel := h.Subscribe()
			defer cancel()

			pid := r.stop(sock)

			collect(t, events, "a Reset for the stopped server", is(Reset, sock))
			if _, lost := h.Snapshot(); !lost[sock] {
				t.Errorf("the stopped server's rows are not marked unreadable: %v", lost)
			}
			if names := rowNames(h); fleet != "" && !slices.Contains(names, "stuck") {
				t.Errorf("Snapshot = %v, want the stopped server's ship kept", names)
			}
			awaitStatus(t, h, HostNotAnswering)
			if got, want := NotAnsweringOf(h), []Unanswered{{Fleet: fleet, Socket: sock}}; !slices.Equal(got, want) {
				t.Errorf("not answering = %+v, want %+v", got, want)
			}

			calls := len(r.fake.Calls(sock))
			soon, done := context.WithTimeout(ctx, 5*time.Second)
			defer done()
			_, err := h.Capture(soon, pane)
			refused(t, "Capture", err)
			refused(t, "SetOptions", h.SetOptions(soon, Target{Session: "stuck", Socket: sock}, []Option{{Name: "title", Value: "x"}}))
			_, err = h.StartSession(soon, SessionSpec{Name: "new", Fleet: fleet, Dir: t.TempDir(), Argv: []string{"/bin/cat"}})
			refused(t, "StartSession", err)
			if fleet != "" {
				refused(t, "EnsureFleet", h.EnsureFleet(soon, fleet))
			} else {
				_, err = h.StartSession(soon, SessionSpec{Name: "new", Fleet: "beta", Dir: t.TempDir(), Argv: []string{"/bin/cat"}})
				refused(t, "StartSession on a healthy fleet, whose name the station may hold", err)
			}
			refused(t, "AwaitRead", h.AwaitRead(soon, fleet))
			if after := r.fake.Calls(sock); len(after) != calls {
				t.Errorf("a refused call started a tmux client: %q", after[calls:])
			}
			if _, err := h.Capture(soon, other); err != nil {
				t.Errorf("Capture on a healthy server: %v", err)
			}

			r.limit.rearm(sock)
			if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
				t.Fatal(err)
			}
			collect(t, events, "Resumed once the server answers again", is(Resumed, sock))
			awaitStatus(t, h, HostOK)
			if got := NotAnsweringOf(h); len(got) != 0 {
				t.Errorf("not answering after it recovered = %+v", got)
			}
			if _, err := h.Capture(ctx, pane); err != nil {
				t.Errorf("Capture after it recovered: %v", err)
			}
			if names := rowNames(h); !slices.Contains(names, "stuck") {
				t.Errorf("Snapshot after it recovered = %v, want stuck in it", names)
			}
			if n := r.connects(sock); n > 2 {
				t.Errorf("%d control clients were started on the server, want the first and one after it answered", n)
			}
		})
	}
}

func TestAStoppedServerThatDiesIsGoneWithTheShipsItHeld(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.run()
	r.awaitReady()
	startOnFleet(t, r.ctx, r.host, "alpha", "stuck")
	sock := r.sock("alpha")
	events, cancel := r.host.Subscribe()
	defer cancel()
	pid := r.stop(sock)
	collect(t, events, "a Reset for the stopped server", is(Reset, sock))

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	seen := collect(t, events, "a Gone for the killed server", is(Gone, sock))

	if got := seen[len(seen)-1].Sessions; !slices.Equal(got, []string{"stuck"}) {
		t.Errorf("Gone.Sessions = %v, want the ship it held", got)
	}
	awaitStatus(t, r.host, HostOK)
}

func TestAStationStoppedBeforeRunHoldsNoFleetBack(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	station, alpha := r.sock(""), r.sock("alpha")
	serve(t, r.tmux, station, "legacy")
	serve(t, r.tmux, alpha, "a1")
	r.stop(station)

	r.run()

	r.awaitReady()
	if names := rowNames(r.host); !slices.Equal(names, []string{"a1"}) {
		t.Errorf("Snapshot = %v, want the fleet's ship", names)
	}
	awaitStatus(t, r.host, HostNotAnswering)
	soon, done := context.WithTimeout(r.ctx, 5*time.Second)
	defer done()
	_, err := r.host.StartSession(soon, SessionSpec{Name: "new", Fleet: "alpha", Dir: t.TempDir(), Argv: []string{"/bin/cat"}})
	refused(t, "StartSession", err)
}

func TestAServerThatNeverAnswersItsFirstReadReleasesWhoeverWaits(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	alpha := r.sock("alpha")
	serve(t, r.tmux, alpha, "a1")
	r.fake.Mute(alpha)
	r.limit.expire(alpha)
	r.run()
	soon, done := context.WithTimeout(r.ctx, 8*time.Second)
	defer done()
	select {
	case <-r.host.Started():
	case <-soon.Done():
		t.Fatal("Run never started")
	}

	refused(t, "EnsureFleet", r.host.EnsureFleet(soon, "alpha"))

	if got, want := NotAnsweringOf(r.host), []Unanswered{{Fleet: "alpha", Socket: alpha}}; !slices.Equal(got, want) {
		t.Errorf("not answering = %+v, want %+v", got, want)
	}
}

func TestAServerStoppedWhenAdmiralStartsGetsOneWaitingProbe(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	alpha := r.sock("alpha")
	serve(t, r.tmux, alpha, "a1")
	// The first probe's bound; a stopped server answers within none.
	r.host.set.probeTimeout = 100 * time.Millisecond
	events, cancel := r.host.Subscribe()
	defer cancel()
	pid := r.stop(alpha)
	r.run()

	awaitStatus(t, r.host, HostNotAnswering)
	if got, want := NotAnsweringOf(r.host), []Unanswered{{Fleet: "alpha", Socket: alpha}}; !slices.Equal(got, want) {
		t.Errorf("not answering = %+v, want %+v", got, want)
	}
	soon, done := context.WithTimeout(r.ctx, 5*time.Second)
	defer done()
	refused(t, "EnsureFleet", r.host.EnsureFleet(soon, "alpha"))

	r.limit.rearm(alpha)
	if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	collect(t, events, "the ship of the server that answered again", func(ev Event) bool {
		return ev.Kind == SessionAdded && ev.Socket == alpha
	})
	awaitStatus(t, r.host, HostOK)
	probes := 0
	for _, call := range r.fake.Calls(alpha) {
		if strings.HasSuffix(call, " list-sessions") {
			probes++
		}
	}
	if probes > 2 {
		t.Errorf("%d probes ran against the stopped server, want the first and one left waiting", probes)
	}
}

// refusing makes the live server on sock refuse new connections, as a full listen backlog does on macOS.
// kill ends it and returns once it has gone.
func refusing(t *testing.T, tmux, sock string) (kill func()) {
	t.Helper()
	serve(t, tmux, sock, "p")
	pid := ownServerPID(t, tmux, sock)
	// Held open from before the socket goes, so its end of file is the server's exit.
	held, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	kill = sync.OnceFunc(func() {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Error(err)
			return
		}
		_ = held.SetReadDeadline(time.Now().Add(10 * time.Second))
		if _, err := held.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("the server %d outlived SIGKILL", pid)
		}
		_ = held.Close()
	})
	// Its socket is replaced below, so no kill-server on it would reach it.
	t.Cleanup(kill)
	if err := os.Remove(sock); err != nil {
		t.Fatal(err)
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return kill
}

func stillRefusing(t *testing.T, sock, after string) {
	t.Helper()
	if c, err := net.Dial("unix", sock); err == nil {
		_ = c.Close()
		t.Errorf("%s started a second server on the socket of a live one", after)
	}
}

func TestARefusedSocketOfALiveServerIsNotReadAsNoServer(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	refusing(t, tmux, sock)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ops := OpenAt(tmux, sock)

	for what, call := range map[string]func() error{
		"HasSession":     func() error { _, err := ops.HasSession(ctx, "p"); return err },
		"KillSession":    func() error { return ops.KillSession(ctx, "p") },
		"ReadSessions":   func() error { _, err := ops.ReadSessions(ctx); return err },
		"ReadLivePanes":  func() error { _, err := ops.ReadLivePanes(ctx); return err },
		"SessionRowsAt":  func() error { _, err := SessionRowsAt(tmux, sock); return err },
		"GlobalEnvNames": func() error { _, err := GlobalEnvNamesAt(ctx, tmux, sock); return err },
	} {
		if err := call(); !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%s = %v, want ErrNoAnswer", what, err)
		}
	}
}

func TestNoStartReplacesALiveServerThatRefusesAndADeadOneIsStillReplaced(t *testing.T) {
	t.Parallel()
	spec := func(t *testing.T, name string) SessionSpec {
		return SessionSpec{Name: name, Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true}
	}
	for name, start := range map[string]func(t *testing.T, ctx context.Context, tmux, home, sock string) error{
		"a start on the station": func(t *testing.T, ctx context.Context, tmux, home, sock string) error {
			_, err := OpenAt(tmux, sock).StartSession(ctx, spec(t, "new"))
			return err
		},
		"a launch from another process": func(t *testing.T, ctx context.Context, tmux, home, sock string) error {
			_, err := Open(home, nil).StartSession(ctx, spec(t, "new"))
			return err
		},
		"the setup terminal": func(t *testing.T, ctx context.Context, tmux, home, sock string) error {
			return StartSetup(ctx, Start(home, nil), nil, []string{"/bin/cat"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmux := needTmux(t)
			home, sock := tmuxRig(t, tmux)
			kill := refusing(t, tmux, sock)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			if err := start(t, ctx, tmux, home, sock); err == nil {
				t.Error("the start succeeded beside a live server that refuses")
			}
			stillRefusing(t, sock, name)
			if t.Failed() {
				return
			}

			kill()
			if err := start(t, ctx, tmux, home, sock); err != nil {
				t.Errorf("a dead server was not replaced: %v", err)
			}
		})
	}
}

func TestARunningHostStartsNothingBesideALiveServerThatRefuses(t *testing.T) {
	t.Parallel()
	for name, fleet := range map[string]string{"the station": "", "a fleet": "alpha"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newStallRig(t)
			sock := r.sock(fleet)
			refusing(t, r.tmux, sock)
			before := inode(t, sock)
			// One send for each attempt that ended: the station's connects, a fleet's probes.
			tried := make(chan struct{}, 2)
			attempted := func(context.Context) {
				select {
				case tried <- struct{}{}:
				default:
				}
			}
			if fleet == "" {
				r.host.host.HoldReconnect = attempted
			} else {
				probe := r.host.set.probe
				r.host.set.probe = func(ctx context.Context, sock string) (probeResult, error) {
					res, err := probe(ctx, sock)
					attempted(ctx)
					return res, err
				}
			}
			r.run()

			if fleet != "" {
				r.awaitReady()
				soon, done := context.WithTimeout(r.ctx, 8*time.Second)
				defer done()
				if err := r.host.EnsureFleet(soon, fleet); !errors.Is(err, ErrHostUnavailable) {
					t.Errorf("EnsureFleet = %v, want ErrHostUnavailable", err)
				}
			}
			// The second send is from a retry, made after the server was marked.
			for range 2 {
				select {
				case <-tried:
				case <-time.After(10 * time.Second):
					t.Fatal("no retry was made")
				}
			}
			awaitStatus(t, r.host, HostNotAnswering)
			if after := inode(t, sock); after != before {
				t.Errorf("the socket was replaced: inode %d, was %d", after, before)
			}
			stillRefusing(t, sock, "Admiral")
		})
	}
}
