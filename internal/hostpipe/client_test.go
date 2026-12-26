package hostpipe

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// machine is the system a Client runs on: at most one host, reached over net.Pipe.
type machine struct {
	t  *testing.T
	mu sync.Mutex
	// serve answers one connection; nil is no host.
	serve    func(net.Conn)
	image    string
	exited   chan struct{}
	exitOnce *sync.Once
	stuck    bool // the process outlives its shutdown
	dialErr  error
	// frozen is a host that lets no new connection in; a dial says so on dialing and waits.
	frozen   bool
	dialing  chan struct{}
	gone     bool // the process is gone by the time it is asked for
	restore  func(copied string) error
	launched []string
	start    func(*machine) error
	killed   int
	waiting  chan struct{}
	bound    chan time.Time
	conns    sync.WaitGroup
}

func newMachine(t *testing.T) *machine {
	m := &machine{t: t, dialing: make(chan struct{}, 8), waiting: make(chan struct{}, 8), bound: make(chan time.Time, 1)}
	t.Cleanup(m.conns.Wait)
	return m
}

func (m *machine) run(image string, serve func(net.Conn)) (exit func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	exited, once := make(chan struct{}), &sync.Once{}
	m.serve, m.image, m.exited, m.exitOnce = serve, image, exited, once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			m.serve = nil
			m.mu.Unlock()
			close(exited)
		})
	}
}

// host runs a real host core from image, which exits once asked to.
func (m *machine) host(image string) *conptyhost.Host {
	h := conptyhost.New("v")
	exit := m.run(image, func(c net.Conn) { h.ServeConn(context.Background(), c) })
	m.t.Cleanup(h.Close)
	stuck, ended := m.stuck, make(chan struct{})
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		select {
		case <-h.ShutdownAsked():
			if !stuck {
				exit()
			}
		case <-ended:
		}
	}()
	m.t.Cleanup(func() { close(ended); <-gone })
	return h
}

func (m *machine) system() System {
	return System{
		Dial: func(ctx context.Context) (net.Conn, error) {
			m.mu.Lock()
			frozen := m.frozen
			m.mu.Unlock()
			if frozen {
				m.dialing <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.dialErr != nil {
				return nil, m.dialErr
			}
			if m.serve == nil {
				return nil, sessionhost.ErrNoHost
			}
			serve := m.serve
			client, server := net.Pipe()
			m.conns.Add(1)
			go func() { defer m.conns.Done(); serve(server) }()
			m.t.Cleanup(func() { _ = client.Close() })
			return client, nil
		},
		Launch: func(_ context.Context, exe string) error {
			m.launched = append(m.launched, exe)
			return m.start(m)
		},
		Server: func(net.Conn) (Process, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.gone {
				return nil, sessionhost.ErrNoHost
			}
			return &process{m: m, image: m.image, exited: m.exited, once: m.exitOnce}, nil
		},
		After: func(time.Duration) <-chan time.Time { return m.bound },
		Restore: func(copied string) error {
			if m.restore == nil {
				return nil
			}
			return m.restore(copied)
		},
	}
}

type process struct {
	m      *machine
	image  string
	exited chan struct{}
	once   *sync.Once
}

func (p *process) Image() (string, error) { return p.image, nil }
func (p *process) Close() error           { return nil }

func (p *process) Wait(ctx context.Context) error {
	// As the real one: a process already gone says so whatever ctx does.
	select {
	case <-p.exited:
		return nil
	default:
	}
	p.m.waiting <- struct{}{}
	select {
	case <-p.exited:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *process) Kill() error {
	p.m.killed++
	p.once.Do(func() {
		p.m.mu.Lock()
		p.m.serve = nil
		p.m.mu.Unlock()
		close(p.exited)
	})
	return nil
}

// files are two builds' executables: this server's copy and another.
func files(t *testing.T) (ours, other string) {
	t.Helper()
	dir := t.TempDir()
	ours, other = filepath.Join(dir, "ours.exe"), filepath.Join(dir, "other.exe")
	for _, f := range []string{ours, other} {
		if err := os.WriteFile(f, []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return ours, other
}

func TestDialOrStartUsesTheHostThatIsThere(t *testing.T) {
	m := newMachine(t)
	m.host("x")
	conn, err := New(m.system(), "copy.exe", "v").DialOrStart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if len(m.launched) != 0 {
		t.Errorf("launched %q with a host already running", m.launched)
	}
}

func TestDialOrStartStartsTheCopyWhenNoHostServes(t *testing.T) {
	m := newMachine(t)
	m.start = func(m *machine) error { m.host("x"); return nil }
	conn, err := New(m.system(), "copy.exe", "v").DialOrStart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if len(m.launched) != 1 || m.launched[0] != "copy.exe" {
		t.Errorf("launched %q, want copy.exe once", m.launched)
	}
}

func TestTheLoserOfTwoStartsUsesTheWinner(t *testing.T) {
	m := newMachine(t)
	lost := errors.New("the host exited")
	m.start = func(m *machine) error { m.host("x"); return lost }
	conn, err := New(m.system(), "copy.exe", "v").DialOrStart(t.Context())
	if err != nil {
		t.Fatalf("DialOrStart = %v, want the other start's host", err)
	}
	_ = conn.Close()
}

func TestAFailedStartSaysWhy(t *testing.T) {
	m := newMachine(t)
	broken := errors.New("it would not run")
	m.start = func(*machine) error { return broken }
	_, err := New(m.system(), "copy.exe", "v").DialOrStart(t.Context())
	if !errors.Is(err, broken) || !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("DialOrStart = %v, want ErrNoHost and why the start failed", err)
	}
}

func TestOnlyAMissingPipeStartsAHost(t *testing.T) {
	for name, cause := range map[string]error{
		"someone else's pipe": sessionhost.ErrNotOurHost,
		"a busy pipe":         context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.dialErr = cause
			_, err := New(m.system(), "copy.exe", "v").DialOrStart(t.Context())
			if !errors.Is(err, cause) || len(m.launched) != 0 {
				t.Errorf("DialOrStart = %v after %d starts, want %v and none", err, len(m.launched), cause)
			}
		})
	}
}

func TestWhyNoHostAnsweredSurvivesThePipeClient(t *testing.T) {
	for _, cause := range []error{sessionhost.ErrNoHost, sessionhost.ErrNotOurHost} {
		m := newMachine(t)
		m.dialErr = cause
		pipe, err := sessionhost.NewPipeHost(New(m.system(), "c", "v").Dial, "v")
		if err != nil {
			t.Fatal(err)
		}
		_, err = pipe.ReadSession(t.Context(), "alpha")
		if !errors.Is(err, cause) || !errors.Is(err, sessionhost.ErrHostUnavailable) {
			t.Errorf("Session = %v, want %v wrapped as unavailable", err, cause)
		}
	}
}

func TestRetireReplacesAnEmptyHostOfAnotherBuild(t *testing.T) {
	ours, other := files(t)
	m := newMachine(t)
	m.host(other)
	c := New(m.system(), ours, "v")
	if err := c.Retire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dial(t.Context()); !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("Dial after Retire = %v, want the old host gone", err)
	}
}

func TestRetireKeepsTheHostOfThisBuild(t *testing.T) {
	ours, _ := files(t)
	m := newMachine(t)
	h := m.host(ours)
	if err := New(m.system(), ours, "v").Retire(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.ShutdownAsked():
		t.Error("the host of this build was told to shut down")
	default:
	}
}

func TestRetireKeepsAnotherBuildsHostThatHasWork(t *testing.T) {
	ours, other := files(t)
	m := newMachine(t)
	asked := make(chan map[string]json.RawMessage, 1)
	old := olderHost{protocol: 1, asked: asked, reply: map[string]any{"error": map[string]any{"code": "not_empty", "message": "busy"}}}
	m.run(other, old.serve)
	if err := New(m.system(), ours, "v").Retire(t.Context()); err != nil {
		t.Fatalf("Retire = %v, want the host kept without complaint", err)
	}
	if req := <-asked; string(req["op"]) != `"`+pipeproto.OpShutdown+`"` || string(req["only_if_empty"]) != "true" {
		t.Errorf("asked %s, want a shutdown only if the host is empty", req)
	}
}

func TestRetireLeavesAHostItCannotIdentify(t *testing.T) {
	ours, _ := files(t)
	m := newMachine(t)
	h := m.host(filepath.Join(t.TempDir(), "unreadable.exe"))
	if err := New(m.system(), ours, "v").Retire(t.Context()); err == nil {
		t.Error("Retire said nothing about a host it could not compare")
	}
	select {
	case <-h.ShutdownAsked():
		t.Error("a host that could not be identified was told to shut down")
	default:
	}
}

func TestRestartEndsAHostOlderThanThisClientCanUse(t *testing.T) {
	m := newMachine(t)
	var exit func()
	old := olderHost{protocol: 0, reply: map[string]any{}, then: func() { exit() }}
	exit = m.run("x", old.serve)
	if err := New(m.system(), "c", "v").Restart(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.killed != 0 {
		t.Error("a host that left when asked was terminated")
	}
}

func TestRestartTerminatesAHostThatDoesNotGoInTime(t *testing.T) {
	m := newMachine(t)
	m.stuck = true
	m.host("x")
	done := make(chan error, 1)
	go func() { done <- New(m.system(), "c", "v").Restart(context.Background()) }()
	<-m.waiting
	m.bound <- time.Time{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if m.killed != 1 {
		t.Errorf("terminated %d times, want once", m.killed)
	}
}

func TestRestartRemovesTheCopyTheHostRan(t *testing.T) {
	for name, stuck := range map[string]bool{"it goes when asked": false, "it is terminated": true} {
		t.Run(name, func(t *testing.T) {
			ours, _ := files(t)
			old := filepath.Join(filepath.Dir(ours), "admiral-old-00000000.exe")
			if err := os.WriteFile(old, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			m := newMachine(t)
			m.stuck = stuck
			m.host(old)
			done := make(chan error, 1)
			go func() { done <- New(m.system(), ours, "v").Restart(context.Background()) }()
			// A host that goes when asked may have gone before it is waited for.
			if stuck {
				<-m.waiting
				m.bound <- time.Time{}
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(old); !os.IsNotExist(err) {
				t.Errorf("the old copy is still there (%v)", err)
			}
		})
	}
}

func TestRestartDoesNotTerminateForACallerThatGaveUp(t *testing.T) {
	m := newMachine(t)
	m.stuck = true
	m.host("x")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- New(m.system(), "c", "v").Restart(ctx) }()
	<-m.waiting
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || m.killed != 0 {
		t.Errorf("Restart = %v with %d terminations, want the cancellation and none", err, m.killed)
	}
}

func TestRestartWithNoHostHasNothingToDo(t *testing.T) {
	m := newMachine(t)
	if err := New(m.system(), "c", "v").Restart(t.Context()); err != nil {
		t.Errorf("Restart = %v", err)
	}
}

// restartFrozen restarts through c while no new connection gets in, and lets the time run out.
func (m *machine) restartFrozen(c *Client) error {
	m.mu.Lock()
	m.frozen = true
	m.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- c.Restart(context.Background()) }()
	<-m.dialing
	m.bound <- time.Time{}
	return <-done
}

func reached(t *testing.T, c *Client) {
	t.Helper()
	conn, err := c.Dial(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
}

func TestRestartTerminatesAHostThatStopsAnswering(t *testing.T) {
	m := newMachine(t)
	m.stuck = true
	m.host("x")
	c := New(m.system(), "c", "v")
	reached(t, c)
	if err := m.restartFrozen(c); err != nil {
		t.Fatal(err)
	}
	if m.killed != 1 {
		t.Errorf("terminated %d times, want once", m.killed)
	}
}

func TestRestartSaysWhenItCannotReachTheHost(t *testing.T) {
	m := newMachine(t)
	m.host("x")
	if err := m.restartFrozen(New(m.system(), "c", "v")); !errors.Is(err, sessionhost.ErrHostUnreached) || errors.Is(err, context.Canceled) || m.killed != 0 {
		t.Errorf("Restart = %v with %d terminations, want ErrHostUnreached and none", err, m.killed)
	}
}

func TestRestartDoesNotTakeAnEarlierHostForTheOneNotAnswering(t *testing.T) {
	m := newMachine(t)
	exit := m.run("x", func(net.Conn) {})
	c := New(m.system(), "c", "v")
	reached(t, c)
	exit()
	m.host("x")
	if err := m.restartFrozen(c); !errors.Is(err, sessionhost.ErrHostUnreached) || errors.Is(err, context.Canceled) || m.killed != 0 {
		t.Errorf("Restart = %v with %d terminations, want ErrHostUnreached and none", err, m.killed)
	}
}

func TestACallerThatGivesUpOnAFrozenHostTerminatesNothing(t *testing.T) {
	m := newMachine(t)
	m.host("x")
	c := New(m.system(), "c", "v")
	reached(t, c)
	m.frozen = true
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Restart(ctx) }()
	<-m.dialing
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || m.killed != 0 {
		t.Errorf("Restart = %v with %d terminations, want the cancellation and none", err, m.killed)
	}
}

func TestRetireSaysWhenTheHostTookTooLong(t *testing.T) {
	for name, frozen := range map[string]bool{"to let it in": true, "to go": false} {
		t.Run(name, func(t *testing.T) {
			ours, other := files(t)
			m := newMachine(t)
			m.stuck, m.frozen = true, frozen
			m.host(other)
			done := make(chan error, 1)
			go func() { done <- New(m.system(), ours, "v").Retire(context.Background()) }()
			if frozen {
				<-m.dialing
			} else {
				<-m.waiting
			}
			m.bound <- time.Time{}
			if err := <-done; !errors.Is(err, sessionhost.ErrHostStayed) || errors.Is(err, context.Canceled) {
				t.Errorf("Retire = %v, want ErrHostStayed and not a cancellation", err)
			}
		})
	}
}

func TestAHostGoneByTheTimeItIsLookedForIsNoHost(t *testing.T) {
	ours, other := files(t)
	m := newMachine(t)
	m.host(other)
	m.gone = true
	c := New(m.system(), ours, "v")
	if err := c.Retire(t.Context()); err != nil {
		t.Errorf("Retire = %v, want nothing to do", err)
	}
	if err := c.Restart(t.Context()); err != nil {
		t.Errorf("Restart = %v, want nothing to do", err)
	}
}

// removed is a client whose copy of the executable at source has gone, as another build's start removes it.
func removed(t *testing.T, m *machine) (c *Client, copied, source string) {
	t.Helper()
	dir, source := t.TempDir(), build(t, "one")
	copied, err := Prepare(dir, source, "v")
	if err != nil {
		t.Fatal(err)
	}
	m.restore = func(want string) error { return Restore(dir, source, "v", want) }
	c = New(m.system(), copied, "v")
	if err := os.Remove(copied); err != nil {
		t.Fatal(err)
	}
	return c, copied, source
}

func TestACopyAnotherBuildRemovedIsBackForTheStart(t *testing.T) {
	m := newMachine(t)
	c, copied, _ := removed(t, m)
	var started []byte
	m.start = func(m *machine) error {
		m.host(copied)
		var err error
		started, err = os.ReadFile(copied)
		return err
	}
	conn, err := c.DialOrStart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if string(started) != "one" {
		t.Errorf("started a copy holding %q", started)
	}
}

func TestANewerExecutableIsNotStartedUnderThisBuildsName(t *testing.T) {
	m := newMachine(t)
	m.start = func(*machine) error { return nil }
	c, _, source := removed(t, m)
	if err := os.WriteFile(source, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DialOrStart(t.Context()); !errors.Is(err, sessionhost.ErrNoHost) || len(m.launched) != 0 {
		t.Errorf("DialOrStart = %v after %d starts, want a failure and none", err, len(m.launched))
	}
}

func TestRetireComparesAgainstACopyThatWasRemoved(t *testing.T) {
	_, other := files(t)
	m := newMachine(t)
	c, _, _ := removed(t, m)
	m.host(other)
	if err := c.Retire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dial(t.Context()); !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("Dial after Retire = %v, want the old host gone", err)
	}
}

// olderHost says hello with protocol and gives the next request reply.
type olderHost struct {
	protocol int
	reply    map[string]any
	then     func()
	// asked, if set, is given the request.
	asked chan map[string]json.RawMessage
}

func (o olderHost) serve(conn net.Conn) {
	defer conn.Close()
	send := func(v map[string]any) bool {
		body, err := json.Marshal(v)
		return err == nil && pipeproto.WriteFrame(conn, pipeproto.KindJSON, body) == nil
	}
	if _, err := pipeproto.ReadMessage(conn); err != nil || !send(map[string]any{"op": "hello", "protocol": o.protocol}) {
		return
	}
	req, err := pipeproto.ReadMessage(conn)
	if err != nil {
		return
	}
	if o.asked != nil {
		o.asked <- req
	}
	reply := map[string]any{"id": req["id"]}
	for k, v := range o.reply {
		reply[k] = v
	}
	if send(reply) && o.then != nil {
		o.then()
	}
}
