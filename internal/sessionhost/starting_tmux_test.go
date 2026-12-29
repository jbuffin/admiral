//go:build !windows

package sessionhost

import (
	"context"
	"errors"
	"os"
	"sync"
	"syscall"
	"testing"
)

// starting makes the server on sock look like one between bind and listen: sock refuses, its process is alive and
// its start lock is held. started lets it listen and drops the lock.
func starting(t *testing.T, tmux, sock string) (started func()) {
	t.Helper()
	serve(t, tmux, sock, "p")
	listening := sock + ".listening"
	if err := os.Rename(sock, listening); err != nil {
		t.Fatal(err)
	}
	deadSocket(t, sock)
	lock, err := os.OpenFile(sock+".lock", os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	started = sync.OnceFunc(func() {
		if err := os.Rename(listening, sock); err != nil {
			t.Error(err)
		}
		_ = os.Remove(sock + ".lock")
		_ = lock.Close()
	})
	t.Cleanup(started)
	return started
}

// atTheLock runs then once a call has begun to wait for a start lock.
func atTheLock(t *testing.T, then func()) {
	t.Helper()
	wait := lockFree
	t.Cleanup(func() { lockFree = wait })
	lockFree = func(path string) <-chan struct{} {
		free := wait(path)
		then()
		return free
	}
}

// Not parallel: it replaces the lock wait.
func TestACallMetByAStartingServerSucceedsOnceItListens(t *testing.T) {
	tmux := needTmux(t)
	for name, call := range map[string]func(ctx context.Context, sock string) error{
		"HasSession": func(ctx context.Context, sock string) error {
			has, err := OpenAt(tmux, sock).HasSession(ctx, "p")
			if err == nil && !has {
				return errors.New("the session is not there")
			}
			return err
		},
		"StartSession": func(ctx context.Context, sock string) error {
			_, err := OpenAt(tmux, sock).StartSession(ctx, SessionSpec{Name: "new", Dir: t.TempDir(), Argv: []string{"/bin/cat"}, Anchor: true})
			return err
		},
		"ReadSessions": func(ctx context.Context, sock string) error {
			sessions, err := OpenAt(tmux, sock).ReadSessions(ctx)
			if err == nil && len(sessions) != 1 {
				return errors.New("the session is not listed")
			}
			return err
		},
		"a one-off read": func(ctx context.Context, sock string) error {
			sessions, err := readOnce(ctx, tmux, sock)
			if err == nil && len(sessions) != 1 {
				return errors.New("the session is not listed")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, sock := tmuxRig(t, tmux)
			atTheLock(t, starting(t, tmux, sock))
			if err := call(t.Context(), sock); err != nil {
				t.Errorf("%s = %v", name, err)
			}
		})
	}
}

// Not parallel: it replaces the lock wait.
func TestAHostThatMeetsAStartingServerConnectsAtItsFirstAttempt(t *testing.T) {
	r := newStallRig(t)
	atTheLock(t, starting(t, r.tmux, r.sock("")))
	gaveUp := make(chan struct{}, 1)
	r.host.host.HoldReconnect = func(context.Context) {
		select {
		case gaveUp <- struct{}{}:
		default:
		}
	}
	r.run()

	select {
	case <-r.host.host.Ready():
	case <-gaveUp:
		t.Error("the first connect failed")
	}
}

// Not parallel: it replaces the lock wait.
func TestWaitingForAStartingServerEndsWithTheCallersContext(t *testing.T) {
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	starting(t, tmux, sock)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	atTheLock(t, cancel)

	if _, err := OpenAt(tmux, sock).HasSession(ctx, "p"); !errors.Is(err, context.Canceled) || errors.Is(err, ErrNoAnswer) {
		t.Errorf("HasSession = %v, want the caller's own cancellation", err)
	}
}
