package sessionhost

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A job command holds tmux's queue until the server collects the job's child, which is the very
// signal a reap exists for: here it is never answered, and nor is anything sent after it.
type stallJobs struct {
	io.Writer
	stalled chan struct{}
	stuck   bool
}

func (s *stallJobs) Write(p []byte) (int, error) {
	if !s.stuck && strings.HasPrefix(string(p), "run-shell") {
		s.stuck = true
		close(s.stalled)
	}
	if s.stuck {
		return len(p), nil
	}
	return s.Writer.Write(p)
}

// unstalled runs read and fails the test if it sends a job, releasing it so the test still ends.
func unstalled(t *testing.T, stalled <-chan struct{}, release func(), read func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		read()
	}()
	select {
	case <-done:
	case <-stalled:
		t.Error("the read sent tmux a job and waits on it")
		release()
		<-done
	}
}

func TestAHostReadOfAnUnreapedPaneCannotStallItsConnection(t *testing.T) {
	t.Parallel()
	h, f, _ := knownShip(t, dead("", ""))
	tmux := &stallJobs{Writer: f, stalled: make(chan struct{})}
	h.stdin = tmux
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	unstalled(t, tmux.stalled, cancel, func() { _ = h.Sync(ctx) })
	if t.Failed() {
		return
	}
	if !slices.Equal(f.signaled, []int{serverPID}) {
		t.Errorf("signaled %v, want the unreaped pane's server %d once", f.signaled, serverPID)
	}
	if got, err := h.command(ctx, "list-sessions -F '#{session_name}'"); err != nil || len(got) != 1 {
		t.Errorf("the next command = %q, %v; want the fake's one session", got, err)
	}
}

// stallingRun answers a one-shot read of one unreaped pane, and never a job until release.
func stallingRun(stalled, release chan struct{}) func(args ...string) ([]string, error) {
	return func(args ...string) ([]string, error) {
		switch args[0] {
		case "list-sessions":
			return []string{"ship"}, nil
		case "run-shell":
			close(stalled)
			<-release
			return nil, context.Canceled
		}
		nonce, _, _ := strings.Cut(args[len(args)-1], sep)
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[len(f)-1] = strconv.Itoa(serverPID)
		f[0], f[1] = "ship", "1"
		return []string{nonce + sep + strings.Join(f, sep) + sep + nonce}, nil
	}
}

func TestAOneShotReadOfAnUnreapedPaneReturns(t *testing.T) {
	t.Parallel()
	stalled, release := make(chan struct{}), make(chan struct{})
	unstalled(t, stalled, func() { close(release) }, func() {
		var signaled []int
		reap := func(pid int) error {
			signaled = append(signaled, pid)
			return nil
		}
		sessions, err := readSessions(stallingRun(stalled, release), reap)
		if err != nil || len(sessions) != 1 || !slices.Equal(signaled, []int{serverPID}) {
			t.Errorf("sessions %+v, %v, signaled %v; want the one ship and %d once", sessions, err, signaled, serverPID)
		}
	})
}

func TestACrewReadOfAnUnreapedPaneReturns(t *testing.T) {
	t.Parallel()
	stalled, release := make(chan struct{}), make(chan struct{})
	unstalled(t, stalled, func() { close(release) }, func() {
		var signaled []int
		reap := func(pid int) error {
			signaled = append(signaled, pid)
			return nil
		}
		_, err := crewFrom(stallingRun(stalled, release), "ship", reap)
		if err != nil || !slices.Equal(signaled, []int{serverPID}) {
			t.Errorf("%v, signaled %v; want %d once", err, signaled, serverPID)
		}
	})
}
