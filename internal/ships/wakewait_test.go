package ships

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// A background wake (PollMoored) still refuses at once: moorwake_test.go and reviewing_test.go cover "Waiting for Admiral's terminal host".

// wakeCall is one request wake against a service whose host has not made its first read.
type wakeCall struct {
	name  string
	setup func(t *testing.T) (startHost func(), call func(ctx context.Context) (Ship, *launcher.Error))
}

// heldHost swaps in a host over the rig's tmux that does not read until the returned func runs.
func (r *wakeRig) heldHost() (startHost func()) {
	h := sessionhost.New(r.s.Launcher.Tmux, r.s.Launcher.Socket)
	r.s.Host = h
	return func() { go h.Run(r.ctx) }
}

func wakeCalls() []wakeCall {
	return []wakeCall{
		{"Wake", func(t *testing.T) (func(), func(context.Context) (Ship, *launcher.Error)) {
			r := newWakeRig(t, 3)
			r.moored(t, 0)
			start := r.heldHost()
			return start, func(ctx context.Context) (Ship, *launcher.Error) { return r.s.Wake(ctx, "saltpaw", "") }
		}},
		{"answerReview", func(t *testing.T) (func(), func(context.Context) (Ship, *launcher.Error)) {
			a := newAnswerRig(t, 3)
			a.reviewed(t)
			start := a.heldHost()
			return start, func(ctx context.Context) (Ship, *launcher.Error) { return a.s.answerReview(ctx, "saltpaw", wakePR) }
		}},
		{"Rereview", func(t *testing.T) (func(), func(context.Context) (Ship, *launcher.Error)) {
			spec := singlePR()
			spec.prs, spec.reviewing = []string{wakePR, ownPR}, []string{wakePR}
			r := newRereviewRig(t, spec)
			start := r.heldHost()
			return start, func(ctx context.Context) (Ship, *launcher.Error) { return r.s.Rereview(ctx, "saltpaw", wakePR) }
		}},
		{"fixWake", func(t *testing.T) (func(), func(context.Context) (Ship, *launcher.Error)) {
			a := newAnswerRig(t, 3)
			a.conflicted(t)
			start := a.heldHost()
			return start, func(ctx context.Context) (Ship, *launcher.Error) { return a.s.fixWake(ctx, "saltpaw") }
		}},
	}
}

// run starts call and answers once it has parked on ctx (the wait) or returned without waiting.
func (c wakeCall) run(call func(context.Context) (Ship, *launcher.Error), pc *parkedCtx, whenParked func()) (Ship, *launcher.Error) {
	type result struct {
		ship Ship
		lerr *launcher.Error
	}
	done := make(chan result, 1)
	go func() {
		ship, lerr := call(pc)
		done <- result{ship, lerr}
	}()
	select {
	case <-pc.parked:
		whenParked()
	case res := <-done:
		done <- res
	}
	res := <-done
	return res.ship, res.lerr
}

func TestARequestWakeBeforeTheHostsFirstReadWaitsForItAndThenWakesTheShip(t *testing.T) {
	for _, c := range wakeCalls() {
		t.Run(c.name, func(t *testing.T) {
			startHost, call := c.setup(t)
			ship, lerr := c.run(call, newParkedCtx(context.Background()), startHost)
			if lerr != nil || ship.Name != "Saltpaw" {
				t.Fatalf("%s before the host's first read = %v %v, want it to wait for the read and wake Saltpaw", c.name, ship.Name, lerr)
			}
		})
	}
}

func TestARequestWakeWhoseRequestEndsBeforeTheHostsFirstReadAnswers503WithTheContextsError(t *testing.T) {
	for _, c := range wakeCalls() {
		t.Run(c.name, func(t *testing.T) {
			_, call := c.setup(t) // the host never runs: no first read
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pc := newParkedCtx(ctx)
			_, lerr := c.run(call, pc, cancel)
			if lerr == nil || lerr.Status != http.StatusServiceUnavailable || lerr.Wait != WaitHost || lerr.Cause != launcher.CauseHost || lerr.Msg != context.Canceled.Error() {
				t.Fatalf("%s whose request ended before the first read = %+v, want 503, Wait %q, Cause %q, Msg %q", c.name, lerr, WaitHost, launcher.CauseHost, context.Canceled)
			}
		})
	}
}

// Only the first read waits: a connection lost after it must still refuse at once, as a launch does.
func TestAWakeWhileTheHostsConnectionIsLostAnswers503AtOnce(t *testing.T) {
	t.Parallel()
	r := newHostRig(t)
	r.moor(t, "Saltpaw", "work", wakePR)
	r.startHost()
	<-r.s.Host.Ready()
	if err := os.Remove(r.link); err != nil { // the next connection cannot start
		t.Fatal(err)
	}
	if out, err := exec.Command(r.tmux, "-S", r.sock, "kill-server").CombinedOutput(); err != nil {
		t.Fatalf("kill-server: %v: %s", err, out)
	}
	for r.s.Host.Known() {
		time.Sleep(5 * time.Millisecond)
	}
	_, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr == nil || lerr.Status != http.StatusServiceUnavailable || lerr.Msg != NotKnownMsg || lerr.Wait != WaitHost {
		t.Fatalf("a wake while the connection is lost = %+v, want a 503 %q that waits for the host", lerr, NotKnownMsg)
	}
}
