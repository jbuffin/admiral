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

// A tmux server that takes a respawn-pane and never answers fails the spawn, naming the command and the socket,
// at the launcher's seam and not only at the call.
func TestASpawnTmuxNeverAnswersFailsNamingRespawnPane(t *testing.T) {
	t.Parallel()
	shipSpec := func(dir string) SessionSpec {
		return SessionSpec{Name: "ship", Dir: dir, Argv: []string{"true"}, Anchor: true}
	}
	for name, spawn := range map[string]func(t *testing.T, srv Server, dir string) func() error{
		"a ship": func(t *testing.T, srv Server, dir string) func() error {
			return func() error {
				_, err := serverOps{srv: srv}.StartSession(context.Background(), shipSpec(dir))
				return err
			}
		},
		"a crew boat": func(t *testing.T, srv Server, dir string) func() error {
			if err := srv.withBound(nil).StartSession(shipSpec(dir)); err != nil {
				t.Fatal(err)
			}
			return func() error {
				_, err := serverOps{srv: srv}.StartPane(context.Background(), "ship", PaneSpec{Name: "boat", Harness: "codex", Dir: dir,
					Env: map[string]string{"PATH": os.Getenv("PATH")}, Command: []string{"true"}})
				return err
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmux := needTmux(t)
			dir, sock := tmuxRig(t, tmux)
			fake := tmuxtest.New(t, dir)
			ex := &expirer{}
			srv := NewServer(fake.Path, sock).withWaitDelay(time.Millisecond).withBound(ex.bound)
			start := spawn(t, srv, dir)
			fake.HangCommand(sock, "respawn-pane")

			done := make(chan error, 1)
			go func() { done <- start() }()
			select {
			case <-fake.Reached(sock):
				ex.expire()
			case err := <-done:
				t.Fatalf("the spawn returned before respawn-pane reached tmux: %v", err)
			}
			err := <-done

			if !errors.Is(err, ErrNoAnswer) {
				t.Errorf("the spawn's error = %v, want ErrNoAnswer", err)
			}
			if err != nil && (!strings.Contains(err.Error(), "respawn-pane") || !strings.Contains(err.Error(), sock)) {
				t.Errorf("the spawn's error = %q, want it to name respawn-pane and %s", err, sock)
			}
			if n := fake.Attempts(sock, "respawn-pane"); n != 1 {
				t.Errorf("respawn-pane was tried %d times, want once: a tmux that does not answer is not retried", n)
			}
			calls := fake.Calls(sock)
			at := -1
			for i, c := range calls {
				if strings.Contains(" "+c+" ", " respawn-pane ") {
					at = i
				}
			}
			for _, c := range calls[at+1:] {
				if strings.Contains(" "+c+" ", " list-sessions ") {
					t.Errorf("tmux was asked %q after it did not answer, want no diagnosis from a server that is stuck", c)
				}
			}
		})
	}
}

// A caller that sets its own deadline keeps it: the Server's limit is for calls that have none.
func TestACallersOwnDeadlineIsNotReplacedByTheServersLimit(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	dir, sock := tmuxRig(t, tmux)
	fake := tmuxtest.New(t, dir)
	fake.HangCommand(sock, "capture-pane")
	// The Server's limit is already up.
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
		t.Fatalf("the call returned before it reached tmux, so the Server's limit was applied to it: %v", err)
	}
	err := <-done

	if errors.Is(err, ErrNoAnswer) || !errors.Is(err, context.Canceled) {
		t.Errorf("the call's error = %v, want the caller's own cancellation and not ErrNoAnswer", err)
	}
}
