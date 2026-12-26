// POST /api/session-host/restart, through the real client over a fake host.
package ships

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

type restartRig struct {
	*pipeShips
	report *HostReport
	mux    *http.ServeMux
}

// newRestartRig serves the route over pipe, with the page's token not asked for.
func newRestartRig(t *testing.T, pipe *hosttest.Host) *restartRig {
	t.Helper()
	r := &restartRig{pipeShips: newPipeShipsOn(t, pipe), mux: http.NewServeMux()}
	client := hostpipe.New(pipe.System(), "", "test")
	r.report = &HostReport{Ships: r.s, Hub: r.s.Hub, Restart: client.Restart,
		Guard: func(next http.Handler) http.Handler { return next }}
	r.report.Routes(r.mux)
	return r
}

// runUnread follows a host that gives no read until it is restarted.
func (r *restartRig) runUnread(t *testing.T) {
	done := make(chan struct{})
	ctx := t.Context()
	go func() {
		defer close(done)
		r.s.Run(ctx)
	}()
	t.Cleanup(func() { <-done })
}

func outdatedPipe(t *testing.T) *hosttest.Host {
	pipe := hosttest.New(t)
	pipe.Outdate("0.1.0")
	return pipe
}

func (r *restartRig) restart(ctx context.Context) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, "POST", "/api/session-host/restart", nil))
	return rec
}

func (r *restartRig) launch(name string) (Ship, *launcher.Error) {
	return r.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "claude", Dir: r.work, Session: name, Name: name,
		Skill: launcher.Skill{Kind: "none"}})
}

func TestRestartingAnOutdatedHostTurnsItsShipsLostAndTheyResume(t *testing.T) {
	r := newRestartRig(t, outdatedPipe(t))
	r.record(t, "alpha", firstConversation, time.Time{})
	r.runUnread(t)

	if rec := r.restart(t.Context()); rec.Code != http.StatusNoContent {
		t.Fatalf("restart = %d %s", rec.Code, rec.Body)
	}
	if r.pipe.Starts() != 0 {
		t.Errorf("the restart started %d hosts", r.pipe.Starts())
	}
	if err := r.host.AwaitRead(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	r.pass()
	if lostAt, _ := r.lost(t, "alpha"); lostAt.IsZero() {
		t.Fatal("alpha is not lost")
	}
	if _, lerr := r.s.Resume(t.Context(), "alpha"); lerr != nil {
		t.Errorf("Resume = %v", lerr)
	}
}

func TestAHostThatIsNotOutdatedIsNotRestarted(t *testing.T) {
	r := newRestartRig(t, hosttest.New(t))
	r.run(t)
	if _, lerr := r.launch("alpha"); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}

	if rec := r.restart(t.Context()); rec.Code != http.StatusConflict {
		t.Errorf("restart = %d %s", rec.Code, rec.Body)
	}
	if err := r.host.Sync(t.Context()); err != nil {
		t.Errorf("the host was ended: %v", err)
	}
}

func TestTheRestartRouteAsksForThePagesToken(t *testing.T) {
	for name, guard := range map[string]func(http.Handler) http.Handler{"no guard": nil, "the server's": (&server.Server{}).MergeGuard} {
		t.Run(name, func(t *testing.T) {
			r := newRestartRig(t, outdatedPipe(t))
			r.report.Guard, r.mux = guard, http.NewServeMux()
			r.report.Routes(r.mux)

			if rec := r.restart(t.Context()); rec.Code != http.StatusForbidden {
				t.Errorf("restart = %d %s", rec.Code, rec.Body)
			}
			select {
			case <-r.pipe.Asked():
				t.Error("the host was told to end")
			default:
			}
		})
	}
}

func TestTwoRestartsAtOnceEndOneHostOnce(t *testing.T) {
	r := newRestartRig(t, outdatedPipe(t))
	r.pipe.Lingers()
	r.runUnread(t)
	// The page hangs up once the restart has begun, which does not cancel it.
	ctx, hangUp := context.WithCancel(t.Context())
	first, second := make(chan int, 1), make(chan int, 1)
	go func() { first <- r.restart(ctx).Code }()
	<-r.pipe.Asked()
	hangUp()
	go func() { second <- r.restart(t.Context()).Code }()

	if _, lerr := r.launch("alpha"); lerr == nil {
		t.Error("a ship launched while the old host was ending")
	}
	if r.pipe.Starts() != 0 {
		t.Errorf("%d hosts started beside the old one", r.pipe.Starts())
	}
	select {
	case code := <-second:
		t.Fatalf("the second restart answered %d while the old host was ending", code)
	default:
	}
	r.pipe.Exit()

	if a, b := <-first, <-second; a != http.StatusNoContent || b != http.StatusConflict {
		t.Errorf("restarts = %d and %d, want 204 and 409", a, b)
	}
	if _, lerr := r.launch("alpha"); lerr != nil {
		t.Fatalf("LaunchOrder afterwards = %v", lerr)
	}
	if r.pipe.Starts() != 1 {
		t.Errorf("%d hosts started, want one", r.pipe.Starts())
	}
}

func TestAnOutdatedHostThatStopsAnsweringStaysOutdatedAndCanStillBeRestarted(t *testing.T) {
	r := newRestartRig(t, outdatedPipe(t))
	// Its dials run until the client gives the host up, which it does at once here.
	stalled := r.pipe.System()
	stalled.Dial = func(ctx context.Context) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	stalled.After = func(time.Duration) <-chan time.Time {
		late := make(chan time.Time)
		close(late)
		return late
	}
	r.report.Restart = hostpipe.New(stalled, "", "test").Restart
	if !errors.Is(sessionhost.Outdated(t.Context(), r.host), sessionhost.ErrHostOutdated) {
		t.Fatal("the host was not found outdated")
	}
	r.pipe.FailDials(context.DeadlineExceeded)

	if rec := r.restart(t.Context()); rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Task Manager") {
		t.Errorf("restart = %d %s", rec.Code, rec.Body)
	}
	if status, _, _ := sessionhost.StatusOf(r.host); status.State != sessionhost.HostOutdated {
		t.Errorf("state = %q", status.State)
	}
}

func TestAHostThatNeverAnswersIsDownNotOutdated(t *testing.T) {
	pipe := hosttest.New(t)
	pipe.FailDials(context.DeadlineExceeded)
	r := newRestartRig(t, pipe)

	if rec := r.restart(t.Context()); rec.Code != http.StatusConflict {
		t.Errorf("restart = %d %s", rec.Code, rec.Body)
	}
	if status, _, _ := sessionhost.StatusOf(r.host); status.State != sessionhost.HostDown {
		t.Errorf("state = %q", status.State)
	}
}

func TestAWaitForAClosingHostEndsInTheClosingRefusal(t *testing.T) {
	pipe := hosttest.New(t)
	pipe.Closing()
	p := newPipeShipsOn(t, pipe)
	// The host is met closing, and then the wait for it runs out.
	_ = sessionhost.Outdated(t.Context(), p.host)
	ctx, ranOut := context.WithCancel(t.Context())
	ranOut()

	if lerr := p.s.AwaitHost(ctx); lerr == nil || lerr.Status != http.StatusServiceUnavailable || lerr.Wait != launcher.WaitHostClosing {
		t.Errorf("AwaitHost = %+v", lerr)
	}
}

func TestAPairedStationCannotRestartTheSessionHost(t *testing.T) {
	r := newRestartRig(t, outdatedPipe(t))
	// The page's token is not asked for in this rig, as a station that read it would pass.
	r.report.StationOf = testStationOf
	req := httptest.NewRequest("POST", "/api/session-host/restart", nil)
	req.Header.Set("X-Test-Station", "station-2")
	rec := httptest.NewRecorder()

	r.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("restart = %d %s", rec.Code, rec.Body)
	}
	select {
	case <-r.pipe.Asked():
		t.Error("the host was told to end")
	default:
	}
}
