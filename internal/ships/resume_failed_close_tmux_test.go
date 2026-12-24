// Closing a failed Resume's session so that a Relaunch can take its name.
package ships

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// splitFailedResume is a failed Resume's session that no pass can close while stuck, kept alive by a second pane.
func (r *wakeRig) splitFailedResume(t *testing.T, pass func()) Ship {
	t.Helper()
	sh := r.failedResumeLeftOpen(t, pass)
	out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "split-window", "-d", "-t", sh.Session, "sleep 600").CombinedOutput()
	if err != nil {
		t.Fatalf("split-window: %v: %s", err, out)
	}
	pass()
	return sh
}

// nextStartStays lets the harness's next start run on.
func (r *wakeRig) nextStartStays(t *testing.T) {
	t.Helper()
	if err := os.Remove(filepath.Join(r.rec, "exit")); err != nil {
		t.Fatal(err)
	}
}

// overlapHost holds a request's first kill, and then a pass's first kill of a whole session. Only a request's context has a deadline.
type overlapHost struct {
	sessionhost.SessionHost
	requestHeld, passHeld *atomic.Bool
	requestIn, requestGo  chan struct{}
	passAtSession, passGo chan struct{}
}

func (h overlapHost) KillTarget(ctx context.Context, t sessionhost.Target) error {
	if _, request := ctx.Deadline(); request {
		if h.requestHeld.CompareAndSwap(false, true) {
			close(h.requestIn)
			<-h.requestGo
		}
	} else if t.Session != "" && h.requestHeld.Load() && h.passHeld.CompareAndSwap(false, true) {
		close(h.passAtSession)
		<-h.passGo
	}
	return h.SessionHost.KillTarget(ctx, t)
}

func TestARelaunchThatOverlapsAPassClosingTheFailedResumeGetsTheName(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	h := overlapHost{unkillableHost{r.s.Host, &stuck}, &atomic.Bool{}, &atomic.Bool{},
		make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})}
	requestGo := sync.OnceFunc(func() { close(h.requestGo) })
	passGo := sync.OnceFunc(func() { close(h.passGo) })
	r.s.Host = h
	pass, _ := r.running(t)
	t.Cleanup(requestGo) // after running, so both run before Run is stopped
	t.Cleanup(passGo)
	sh := r.splitFailedResume(t, pass)
	r.nextStartStays(t)
	answer := make(chan *httptest.ResponseRecorder, 1)
	go func() { answer <- r.post(t, "/api/ships/"+sh.Session+"/relaunch") }()
	<-h.requestIn
	stuck.Store(false)
	passed := make(chan struct{})
	go func() {
		defer close(passed)
		pass()
	}()
	select { // the pass either gets as far as the session's kill, or leaves the session to the Relaunch
	case <-h.passAtSession:
	case <-passed:
	}

	requestGo()
	rec := <-answer
	passGo()
	<-passed

	if rec.Code != http.StatusCreated {
		t.Fatalf("relaunch = %d %s, want 201: the failed Resume's session is the Relaunch's to close", rec.Code, rec.Body)
	}
	r.started(t, 3)
	r.wantRunningPastTwoPasses(t, sh, pass)
}

// behindHost shows the rows it was given in place of the host's, as a view does that is behind tmux.
type behindHost struct {
	sessionhost.SessionHost
	rows *atomic.Pointer[[]sessionhost.Session]
}

func (h behindHost) Snapshot() ([]sessionhost.Session, map[string]bool) {
	if rows := h.rows.Load(); rows != nil {
		return *rows, nil
	}
	return h.SessionHost.Snapshot()
}

func (h behindHost) behind() error {
	if h.rows.Load() != nil {
		return errors.New("the server did not answer")
	}
	return nil
}

func (h behindHost) Sync(ctx context.Context) error {
	return errors.Join(h.behind(), h.SessionHost.Sync(ctx))
}

func (h behindHost) SyncSocket(ctx context.Context, socket string) error {
	return errors.Join(h.behind(), h.SessionHost.SyncSocket(ctx, socket))
}

func TestARelaunchIsRefusedUntilTheViewShowsTheFailedResumesSessionClosed(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	h := behindHost{unkillableHost{r.s.Host, &stuck}, &atomic.Pointer[[]sessionhost.Session]{}}
	r.s.Host = h
	r.s.Launcher.Sessions = func() ([]sessionhost.Session, error) {
		rows, _ := h.Snapshot()
		return rows, nil
	}
	pass, _ := r.running(t)
	sh := r.failedResumeLeftOpen(t, pass)
	pass()
	r.nextStartStays(t)
	rows, _ := h.Snapshot()
	h.rows.Store(&rows)
	stuck.Store(false)

	rec := r.post(t, "/api/ships/"+sh.Session+"/relaunch")

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "could not be closed") {
		t.Fatalf("relaunch while the view cannot be read = %d %s, want 409 saying the session could not be closed", rec.Code, rec.Body)
	}
	h.rows.Store(nil)
	pass()
	r.mustRelaunch(t, sh.Session, 3)
	r.wantRunningPastTwoPasses(t, sh, pass)
}

// lateHost is behind until a request's first kill has answered.
type lateHost struct{ behindHost }

func (h lateHost) KillTarget(ctx context.Context, t sessionhost.Target) error {
	err := h.SessionHost.KillTarget(ctx, t)
	if _, request := ctx.Deadline(); request {
		h.rows.Store(nil)
	}
	return err
}

func (h lateHost) Sync(ctx context.Context) error { return h.SessionHost.Sync(ctx) }

func (h lateHost) SyncSocket(ctx context.Context, socket string) error {
	return h.SessionHost.SyncSocket(ctx, socket)
}

func TestARelaunchIsRefusedWhenTheFailedResumesPaneIsGoneAndItsSessionLives(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var stuck atomic.Bool
	stuck.Store(true)
	t.Cleanup(func() { stuck.Store(false) })
	under := r.s.Host
	h := lateHost{behindHost{unkillableHost{under, &stuck}, &atomic.Pointer[[]sessionhost.Session]{}}}
	r.s.Host = h
	pass, _ := r.running(t)
	sh := r.splitFailedResume(t, pass)
	r.nextStartStays(t)
	rows, _ := h.Snapshot()
	h.rows.Store(&rows)
	sess, ok := r.s.find(sh.Session)
	if !ok {
		t.Fatalf("no session for %s", sh.Session)
	}
	if err := under.KillTarget(context.Background(), sessionhost.PaneTarget(sessionhost.PaneID(sess.PaneID))); err != nil {
		t.Fatal(err)
	}
	stuck.Store(false)

	rec := r.post(t, "/api/ships/"+sh.Session+"/relaunch")

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "could not be closed") {
		t.Fatalf("relaunch while a second pane keeps the session = %d %s, want 409 saying it could not be closed", rec.Code, rec.Body)
	}
	pass()
	r.mustRelaunch(t, sh.Session, 3)
	r.wantRunningPastTwoPasses(t, sh, pass)
}
