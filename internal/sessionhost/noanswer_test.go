package sessionhost

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// expirer gives each call its own bounded context and ends them when the test says the limit is up, so no test waits on
// a timer. A call made after that gets its parent, so what the failure leads to runs against the fake.
type expirer struct {
	mu      sync.Mutex
	cancels []context.CancelCauseFunc
	expired bool
}

func (e *expirer) bound(parent context.Context) (context.Context, context.CancelFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.expired {
		return parent, func() {}
	}
	ctx, cancel := context.WithCancelCause(parent)
	e.cancels = append(e.cancels, cancel)
	return ctx, func() { cancel(nil) }
}

func (e *expirer) expire() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expired = true
	for _, cancel := range e.cancels {
		cancel(context.DeadlineExceeded)
	}
}

// A tmux server that takes a command and never answers fails the call, naming the command and the socket, at the
// caller's seam and not only at the call.
func TestATmuxThatNeverAnswersFailsNamingTheCommand(t *testing.T) {
	t.Parallel()
	shipSpec := func(dir string) SessionSpec {
		return SessionSpec{Name: "ship", Dir: dir, Argv: []string{"true"}, Anchor: true}
	}
	for name, c := range map[string]struct {
		command string
		call    func(t *testing.T, srv Server, dir string) func() error
	}{
		"a ship": {"respawn-pane", func(t *testing.T, srv Server, dir string) func() error {
			return func() error {
				_, err := serverOps{srv: srv}.StartSession(context.Background(), shipSpec(dir))
				return err
			}
		}},
		"a crew boat": {"respawn-pane", func(t *testing.T, srv Server, dir string) func() error {
			if err := srv.withBound(nil).StartSession(shipSpec(dir)); err != nil {
				t.Fatal(err)
			}
			return func() error {
				_, err := serverOps{srv: srv}.StartPane(context.Background(), "ship", PaneSpec{Name: "boat", Harness: "codex", Dir: dir,
					Env: map[string]string{"PATH": os.Getenv("PATH")}, Command: []string{"true"}})
				return err
			}
		}},
		"a setup terminal": {"respawn-pane", func(t *testing.T, srv Server, dir string) func() error {
			return func() error { return srv.StartDetached("setup", 80, 24, nil, []string{"true"}) }
		}},
		"a ship whose pane is never read": {"display-message", func(t *testing.T, srv Server, dir string) func() error {
			return func() error {
				_, err := serverOps{srv: srv}.StartSession(context.Background(), shipSpec(dir))
				return err
			}
		}},
		"a crew boat whose pane is never read": {"display-message", func(t *testing.T, srv Server, dir string) func() error {
			if err := srv.withBound(nil).StartSession(shipSpec(dir)); err != nil {
				t.Fatal(err)
			}
			return func() error {
				_, err := serverOps{srv: srv}.StartPane(context.Background(), "ship", PaneSpec{Name: "boat", Harness: "codex", Dir: dir,
					Env: map[string]string{"PATH": os.Getenv("PATH")}, Command: []string{"true"}})
				return err
			}
		}},
		"a setup terminal whose pane is never read": {"display-message", func(t *testing.T, srv Server, dir string) func() error {
			return func() error { return srv.StartDetached("setup", 80, 24, nil, []string{"true"}) }
		}},
		"a session list": {"list-sessions", func(t *testing.T, srv Server, dir string) func() error {
			if err := srv.withBound(nil).StartSession(shipSpec(dir)); err != nil {
				t.Fatal(err)
			}
			return func() error { _, err := srv.SessionRows(); return err }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmux := needTmux(t)
			dir, sock := tmuxRig(t, tmux)
			fake := tmuxtest.New(t, dir)
			ex := &expirer{}
			srv := NewServer(fake.Path, sock).withBound(ex.bound)
			// Started first, so the timed call never waits on the pipe it would share with a server it forked.
			if err := srv.withBound(nil).StartSession(SessionSpec{Name: "warm", Dir: dir, Argv: []string{"true"}, Anchor: true}); err != nil {
				t.Fatal(err)
			}
			start := c.call(t, srv, dir)
			windows := func() string {
				out, err := NewServer(tmux, sock).run(call{args: []string{"list-windows", "-a", "-F", "#{session_name}:#{window_name}"}})
				if err != nil {
					t.Fatalf("list-windows: %v: %s", err, out)
				}
				return out
			}
			before := windows()
			fake.HangCommand(sock, c.command)

			done := make(chan error, 1)
			go func() { done <- start() }()
			select {
			case <-fake.Reached(sock):
				ex.expire()
			case err := <-done:
				t.Fatalf("the call returned before %s reached tmux: %v", c.command, err)
			}
			err := <-done

			if got := windows(); got != before {
				t.Errorf("windows after the failure = %q, want %q: nothing of the launch left", got, before)
			}
			if !errors.Is(err, ErrNoAnswer) {
				t.Errorf("the call's error = %v, want ErrNoAnswer", err)
			}
			if err != nil && (!strings.Contains(err.Error(), c.command) || !strings.Contains(err.Error(), sock)) {
				t.Errorf("the call's error = %q, want it to name %s and %s", err, c.command, sock)
			}
			if n := fake.Attempts(sock, c.command); n != 1 {
				t.Errorf("%s was tried %d times, want once: a tmux that does not answer is not retried", c.command, n)
			}
			calls := fake.Calls(sock)
			at := -1
			for i, call := range calls {
				if strings.Contains(" "+call+" ", " "+c.command+" ") {
					at = i
				}
			}
			for _, call := range calls[at+1:] {
				if strings.Contains(" "+call+" ", " list-sessions ") {
					t.Errorf("tmux was asked %q after it did not answer, want no diagnosis from a server that is stuck", call)
				}
			}
		})
	}
}

// A caller that sets its own deadline keeps it: the Server's answerWithin is for calls that have none.
func TestACallersOwnDeadlineIsNotReplacedByTheServersLimit(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	dir, sock := tmuxRig(t, tmux)
	fake := tmuxtest.New(t, dir)
	fake.HangCommand(sock, "capture-pane")
	// The Server's answerWithin is already up.
	srv := NewServer(fake.Path, sock).withWaitDelay(time.Millisecond).withBound(func(parent context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancelCause(parent)
		cancel(context.DeadlineExceeded)
		return ctx, func() {}
	})
	ctx, stop := context.WithTimeout(context.Background(), time.Hour)
	defer stop()

	done := make(chan error, 1)
	go func() { _, err := srv.CapturePane(ctx, "%1"); done <- err }()
	select {
	case <-fake.Reached(sock):
		stop()
	case err := <-done:
		t.Fatalf("the call returned before it reached tmux, so the Server's answerWithin was applied to it: %v", err)
	}
	err := <-done

	if errors.Is(err, ErrNoAnswer) || !errors.Is(err, context.Canceled) {
		t.Errorf("the call's error = %v, want the caller's own cancellation and not ErrNoAnswer", err)
	}
}

// With no seam and no deadline of its own, a call is bounded by answerWithin: whether that ran out before the client
// started or while tmux held it, the call fails with ErrNoAnswer.
func TestACallWithNoDeadlineIsBoundedByAnswerWithin(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	dir, sock := tmuxRig(t, tmux)
	fake := tmuxtest.New(t, dir)
	fake.HangCommand(sock, "capture-pane")
	srv := NewServer(fake.Path, sock).withWaitDelay(time.Millisecond).withAnswerWithin(time.Nanosecond)

	_, err := srv.CapturePane(context.Background(), "%1")

	if !errors.Is(err, ErrNoAnswer) {
		t.Errorf("the call's error = %v, want ErrNoAnswer", err)
	}
}
