// A ship whose tmux session disappears stays listed as lost, with its launch record, until it is dismissed.
package ships

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// running runs the service's loop and returns pass, which reads the sessions and lets one whole tick act on them.
func (r *wakeRig) running(t *testing.T) (pass, halt func()) {
	t.Helper()
	ticks := make(chan time.Time)
	r.s.ticks = ticks
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.s.Run(ctx)
	}()
	halt = func() {
		cancel()
		<-done
	}
	t.Cleanup(halt)
	pass = func() {
		t.Helper()
		if err := r.s.Host.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		ticks <- time.Time{}
		ticks <- time.Time{} // taken only once the pass before it is done
	}
	return pass, halt
}

func (r *wakeRig) launchRecord(t *testing.T, name string) (moor.LaunchRecord, bool) {
	t.Helper()
	all, err := moor.ListLaunches(r.home)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range all {
		if rec.Name == name {
			return rec, true
		}
	}
	return moor.LaunchRecord{}, false
}

func (r *wakeRig) wantRecord(t *testing.T, sh Ship) {
	t.Helper()
	if _, ok := r.launchRecord(t, sh.Name); !ok {
		t.Errorf("%s has no launch record", sh.Name)
	}
}

func (r *wakeRig) wantNoRecord(t *testing.T, sh Ship, when string) {
	t.Helper()
	if rec, ok := r.launchRecord(t, sh.Name); ok {
		t.Errorf("%s still has a launch record %s: %+v", sh.Name, when, rec)
	}
}

func (r *wakeRig) listed(session string) (Ship, bool) {
	for _, sh := range r.s.List() {
		if sh.Session == session {
			return sh, true
		}
	}
	return Ship{}, false
}

// wantLost asserts the ship is listed as lost with exactly one outcome, an `ended` that says so.
func (r *wakeRig) wantLost(t *testing.T, sh Ship) {
	t.Helper()
	got, ok := r.listed(sh.Session)
	if !ok {
		t.Errorf("%s left the list, want it listed as lost", sh.Session)
	} else if got.Status != StatusLost || got.Name != sh.Name {
		t.Errorf("%s is listed as %q named %q, want lost named %q", sh.Session, got.Status, got.Name, sh.Name)
	}
	r.s.Outcomes.Flush()
	ended := outcomeLines(t, r.home, sh.Session, "ended")
	if len(ended) != 1 {
		t.Errorf("%s has %d ended outcomes, want one: %v", sh.Session, len(ended), ended)
		return
	}
	for _, k := range []string{"exit_code", "signal", "result"} {
		if v := ended[0][k]; v != nil {
			t.Errorf("the lost ended carries %s = %v, want none", k, v)
		}
	}
	if ended[0]["reason"] != "lost" {
		t.Errorf("ended reason = %v, want lost", ended[0]["reason"])
	}
}

func TestAShipWhoseSessionDisappearsIsListedAsLostWithOneOutcome(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)

	r.kill(t, sh.Session)
	pass()
	pass()

	r.wantLost(t, sh)
}

func TestALaunchRecordHoldsWhatTheShipWasLaunchedWith(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 1)
	sh := r.mustLaunch(t, func(q *launcher.Request) {
		q.Effort, q.ExtraArgs = "high", []string{"--verbose"}
		q.Prompt, q.Text, q.Note = "", "fix the flaky thing", "start with the logs"
		q.Autopilot, q.ChatMessage, q.Issues = true, "m1", []string{keyIssueA, keyIssueB}
	})
	argv, _ := r.started(t, 1)
	o := r.options(t, sh.Session)
	issues := []string{keyIssueA, keyIssueB}
	if o["chat"] != "chat:work:m1" || o["issues"] != strings.Join(issues, ",") {
		t.Fatalf("the launch wrote chat %q and issues %q", o["chat"], o["issues"])
	}

	rec, ok := r.launchRecord(t, sh.Name)
	if !ok {
		t.Fatalf("%s has no launch record", sh.Name)
	}
	got := []any{rec.Session, rec.Fleet, rec.Harness, rec.Model, rec.Effort, rec.ExtraArgs, rec.Dir, rec.Socket,
		rec.LaunchText, rec.Note, rec.Autopilot, rec.Chat, rec.Issues, rec.Launched, rec.FirstLaunched, rec.Conversation, rec.Unknown}
	want := []any{sh.Session, "work", "claude", "opus", "high", []string{"--verbose"}, o["dir"], r.s.Launcher.Socket,
		"fix the flaky thing", "start with the logs", true, "chat:work:m1", issues, o["launched"], o["launched"], sessionIDOf(t, argv), []string(nil)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("launch record = %v\nwant            %v", got, want)
	}
}

func TestALaunchRecordFollowsTheShipsStatusTitleAndCrew(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	target := "=" + sh.Session + ":"
	r.tmux(t, "new-window", "-d", "-t", target, "-n", "mate", "sleep 600")
	r.tmux(t, "set-option", "-w", "-t", target+"mate", "@admiral-crew-name", "mate")
	r.tmux(t, "set-option", "-w", "-t", target+"mate", "@admiral-role", "reviewer")
	// A boat with no activity reads as not started once NoHookWait passes, which a slow machine can reach.
	r.tmux(t, "set-option", "-p", "-t", target+"mate", sessionhost.ActivityOption, time.Now().UTC().Format(time.RFC3339))
	r.tmux(t, "set-option", "-t", target, "@admiral-title", "Read the logs")
	r.turnEnds(t, sh.Session)
	pass()

	if got, _ := r.listed(sh.Session); got.Status != StatusStandingBy || got.Reason != "stop" || got.Title != "Read the logs" ||
		len(got.Crew) != 1 || got.Crew[0].Name != "mate" || got.Crew[0].Role != "reviewer" {
		t.Fatalf("the list does not show the setup: %+v", got)
	}
	rec, ok := r.launchRecord(t, sh.Name)
	if !ok {
		t.Fatalf("%s has no launch record", sh.Name)
	}
	if rec.Status != StatusNeedsYou || rec.Reason != "stop" || rec.Title != "Read the logs" {
		t.Errorf("record status %q reason %q title %q, want needs_you, stop, Read the logs", rec.Status, rec.Reason, rec.Title)
	}
	if want := []moor.Boat{{Name: "mate", Role: "reviewer"}}; !reflect.DeepEqual(rec.CrewBoats, want) {
		t.Errorf("record crew boats = %v, want %v", rec.CrewBoats, want)
	}
}

func TestALaunchRecordListsABoatOnceUnderItsNewestRole(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	target := "=" + sh.Session + ":"
	for _, b := range []moor.Boat{{Name: "gull", Role: "scribe"}, {Name: "mate", Role: "reviewer"}} {
		r.tmux(t, "new-window", "-d", "-t", target, "-n", b.Name, "sleep 600")
		r.tmux(t, "set-option", "-w", "-t", target+b.Name, "@admiral-role", b.Role)
		r.tmux(t, "set-option", "-w", "-t", target+b.Name, "@admiral-crew-name", b.Name)
	}
	pass()
	rec, _ := r.launchRecord(t, sh.Name)
	if want := []moor.Boat{{Name: "gull", Role: "scribe"}, {Name: "mate", Role: "reviewer"}}; !reflect.DeepEqual(rec.CrewBoats, want) {
		t.Fatalf("record crew boats = %v, want %v", rec.CrewBoats, want)
	}

	r.tmux(t, "set-option", "-w", "-t", target+"gull", "@admiral-role", "tester")
	r.tmux(t, "kill-window", "-t", target+"mate")
	pass()

	rec, _ = r.launchRecord(t, sh.Name)
	if want := []moor.Boat{{Name: "gull", Role: "tester"}, {Name: "mate", Role: "reviewer"}}; !reflect.DeepEqual(rec.CrewBoats, want) {
		t.Errorf("record crew boats = %v, want %v", rec.CrewBoats, want)
	}
}

func (r *wakeRig) tmux(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command(r.s.Launcher.Tmux, append([]string{"-S", r.s.Launcher.Socket}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
}

// turnEnds writes what the harness's stop hook would.
func (r *wakeRig) turnEnds(t *testing.T, session string) {
	t.Helper()
	r.tmux(t, "set-option", "-p", "-t", "="+session+":", "@admiral-reason", "stop")
	r.tmux(t, "set-option", "-p", "-t", "="+session+":", "@admiral-state", "needs_you")
}

func (r *wakeRig) post(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	r.s.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
	return rec
}

// passUntilGone runs passes until the ship is gone from the list and what ended it has finished: the row can go first.
func (r *wakeRig) passUntilGone(t *testing.T, pass func(), session string) {
	t.Helper()
	waitUntil(t, session+" to be gone", func() bool {
		pass()
		_, listed := r.listed(session)
		return !listed && !r.ending(session)
	})
}

// ending says a sail-off, a return or a kill of the ship is still running.
func (r *wakeRig) ending(session string) bool {
	r.s.mu.Lock()
	settling := r.s.settling[session]
	r.s.mu.Unlock()
	_, returning := r.s.returning.Load(session)
	return settling || returning || r.s.isKilling(session)
}

func sailsOff(t *testing.T, r *wakeRig, pass func(), sh Ship) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.passUntilGone(t, pass, sh.Session)
}

func returnsToPort(t *testing.T, r *wakeRig, pass func(), sh Ship) {
	t.Helper()
	if rec := r.post(t, "/api/ships/"+sh.Session+"/return"); rec.Code != http.StatusOK {
		t.Fatalf("return = %d %s", rec.Code, rec.Body)
	}
	turnEnds := func() { r.turnEnds(t, sh.Session) }
	turnEnds()
	waitUntil(t, "the clean-up prompt", func() bool {
		pass()
		return r.options(t, sh.Session)[sessionhost.OptReturning] == "sent"
	})
	turnEnds()
	r.passUntilGone(t, pass, sh.Session)
}

// The row goes when tmux drops the session, which can be before the kill returns and the record goes.
func TestAShipsEndIsNotOverWhileItsKillIsStillRunning(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *wakeRig, func(), Ship){"sails off": sailsOff, "returns to port": returnsToPort} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			g := newGate(t)
			r.s.Host = stoppingHost{r.s.Host, g}
			pass, _ := r.running(t)
			t.Cleanup(g.open)
			sh := r.mustLaunch(t, nil)
			r.started(t, 1)
			r.wantRecord(t, sh)

			gone := false
			end(t, r, func() {
				if gone {
					g.open() // the ship left the list on an earlier pass
				}
				pass()
				_, listed := r.listed(sh.Session)
				gone = gone || !listed
			}, sh)

			r.wantNoRecord(t, sh, "after a clean end")
		})
	}
}

func TestACleanEndLeavesNoLaunchRecord(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		end  func(t *testing.T, r *wakeRig, pass func(), sh Ship)
	}{
		{"stopped", func(t *testing.T, r *wakeRig, _ func(), sh Ship) { r.stopShip(t, sh.Session) }},
		{"sails off", sailsOff},
		{"anchored and dismissed", func(t *testing.T, r *wakeRig, pass func(), sh Ship) {
			if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte("1"), 0o600); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the ship to anchor", func() bool {
				pass()
				got, ok := r.listed(sh.Session)
				return ok && got.Status == StatusAnchored
			})
			if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != http.StatusOK {
				t.Fatalf("dismiss = %d %s", rec.Code, rec.Body)
			}
		}},
		{"returns to port", returnsToPort},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, _ := r.running(t)
			sh := r.mustLaunch(t, nil)
			r.started(t, 1)
			r.wantRecord(t, sh)

			c.end(t, r, pass, sh)
			pass()

			r.wantNoRecord(t, sh, "after a clean end")
			if _, ok := r.listed(sh.Session); ok {
				t.Errorf("%s is still listed after a clean end", sh.Session)
			}
		})
	}
}

func TestMooringHandsTheLaunchRecordToTheMooredFile(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, halt := r.running(t)
	sh := r.mustLaunch(t, func(q *launcher.Request) { q.Name, q.Session = "Saltpaw", "saltpaw" })
	r.wantRecord(t, sh)
	halt() // the poll would sail the ship off before the test moors it

	r.exitAndMoor(t)
	r.wantNoRecord(t, sh, "once it is moored")
	r.kill(t, sh.Session)
	pass, _ = r.running(t)
	pass()

	if got, ok := r.listed(sh.Session); !ok || got.Status != StatusMoored {
		t.Errorf("the moored ship is listed as %+v (%v), want moored", got, ok)
	}
	r.s.Outcomes.Flush()
	for _, e := range outcomeLines(t, r.home, sh.Session, "ended") {
		if e["reason"] == "lost" {
			t.Errorf("a moored ship was logged as lost: %v", e)
		}
	}
}

func TestAWakeWritesANewLaunchRecord(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.moored(t, 0)
	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	rec, ok := r.launchRecord(t, sh.Name)
	if !ok {
		t.Fatalf("the woken %s has no launch record", sh.Name)
	}
	if rec.Round != 1 || rec.Source != "s" || rec.OrderID != "o1" || !reflect.DeepEqual(rec.Resources, []string{"phone"}) {
		t.Errorf("record = %+v, want round 1 with the moored ship's order and resources", rec)
	}
}

func TestAShipLaunchedBeforeRecordsGetsOneAtStartupWithTheUnknownMarked(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh := r.mustLaunch(t, func(q *launcher.Request) { q.Effort = "high" })
	if err := os.RemoveAll(filepath.Join(r.home, "launched")); err != nil {
		t.Fatal(err)
	}
	pass, _ := r.running(t)
	pass()

	rec, ok := r.launchRecord(t, sh.Name)
	if !ok {
		t.Fatalf("%s got no launch record at startup", sh.Name)
	}
	if rec.Session != sh.Session || rec.Fleet != "work" || rec.Harness != "claude" || rec.Model != "opus" || rec.Socket != r.s.Launcher.Socket {
		t.Errorf("record = %+v, want the session's own name, fleet, harness, model and server", rec)
	}
	for _, field := range []string{"effort", "extra_args", "launch_text", "note", "context", "restricted", "event", "promoted",
		"crew", "member", "own_session", "by", "pr", "stack", "on_instruction", "wake_text", "layers"} {
		if !slices.Contains(rec.Unknown, field) {
			t.Errorf("unknown = %v, want %s in it", rec.Unknown, field)
		}
	}
}

// veiledHost hides what the real host knows, one way at a time.
type veiledHost struct {
	sessionhost.SessionHost
	mu   sync.Mutex
	veil string
	sock string
	name string
}

func (h *veiledHost) set(veil string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.veil = veil
}

func (h *veiledHost) is(veil string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.veil == veil
}

func (h *veiledHost) Snapshot() ([]sessionhost.Session, map[string]bool) {
	rows, lost := h.SessionHost.Snapshot()
	switch {
	case h.is("lost server"):
		out := map[string]bool{h.sock: true}
		maps.Copy(out, lost)
		return rows, out
	case h.is("hidden row"):
		rows = slices.DeleteFunc(slices.Clone(rows), func(s sessionhost.Session) bool { return s.Name == h.name })
	}
	return rows, lost
}

func (h *veiledHost) Unreadable() []string {
	if h.is("unreadable") {
		return []string{h.name}
	}
	return h.SessionHost.Unreadable()
}

func (h *veiledHost) ReadFor(fleet string) bool {
	return !h.is("unread") && h.SessionHost.ReadFor(fleet)
}

func (h *veiledHost) ReadAll() bool { return !h.is("unread") && h.SessionHost.ReadAll() }

func TestAShipAdmiralCannotBeSureIsGoneIsNotLost(t *testing.T) {
	t.Parallel()
	for _, veil := range []string{"lost server", "unreadable", "unread", "hidden row"} {
		t.Run(veil, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			host := &veiledHost{SessionHost: r.s.Host, sock: r.s.Launcher.Socket}
			r.s.Host = host
			pass, _ := r.running(t)
			sh := r.mustLaunch(t, nil)
			r.wantRecord(t, sh)
			host.name = sh.Session

			host.set(veil)
			if veil != "hidden row" { // that one is a session tmux still has
				r.kill(t, sh.Session)
			}
			pass()
			pass()
			r.s.Outcomes.Flush()
			if ended := outcomeLines(t, r.home, sh.Session, "ended"); len(ended) != 0 {
				t.Errorf("ended = %v while the host shows %s, want none", ended, veil)
			}
			if got, ok := r.listed(sh.Session); ok && got.Status == StatusLost {
				t.Errorf("listed as lost while the host shows %s", veil)
			}

			host.set("")
			if veil == "hidden row" {
				r.kill(t, sh.Session)
			}
			pass()
			pass()
			r.wantLost(t, sh)
		})
	}
}

// lateLossHost holds its first snapshot once armed, after reading it.
type lateLossHost struct {
	*veiledHost
	gate  *gate
	armed atomic.Bool
}

func (h *lateLossHost) Snapshot() ([]sessionhost.Session, map[string]bool) {
	rows, lost := h.veiledHost.Snapshot()
	if h.armed.Load() {
		h.gate.hold(context.Background())
	}
	return rows, lost
}

func TestAShipWhoseServerIsLostMidPassIsNotLost(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	g := newGate(t)
	veil := &veiledHost{SessionHost: r.s.Host, sock: r.s.Launcher.Socket}
	host := &lateLossHost{veiledHost: veil, gate: g}
	r.s.Host = host
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)

	host.armed.Store(true)
	checked := behind(t, g, func() bool { return r.s.checkLaunches(context.Background()) })
	waitUntil(t, "the pass to read the sessions", func() bool { return closed(g.held) })
	veil.set("lost server")
	r.kill(t, sh.Session)
	g.open()
	<-checked
	r.wantNotLost(t, sh.Session, "when its server was lost mid-pass")

	veil.set("")
	r.s.checkLaunches(context.Background())
	r.wantLost(t, sh)
}

// gate holds the first caller until open, or until that caller's context ends.
type gate struct {
	held, release chan struct{}
	claimed       atomic.Bool
	open          func()
}

func newGate(t *testing.T) *gate {
	g := &gate{held: make(chan struct{}), release: make(chan struct{})}
	g.open = sync.OnceFunc(func() { close(g.release) })
	t.Cleanup(g.open)
	return g
}

func (g *gate) hold(ctx context.Context) {
	if !g.claimed.CompareAndSwap(false, true) {
		return
	}
	close(g.held)
	select {
	case <-g.release:
	case <-ctx.Done():
	}
}

// behind runs call on its own goroutine, which cleanup releases from g and waits for.
func behind[T any](t *testing.T, g *gate, call func() T) <-chan T {
	out, done := make(chan T, 1), make(chan struct{})
	go func() {
		defer close(done)
		out <- call()
	}()
	t.Cleanup(func() {
		g.open()
		<-done
	})
	return out
}

// stoppingHost holds a kill open after tmux has done it, so a pass sees the session gone while the stop is under way.
type stoppingHost struct {
	sessionhost.SessionHost
	gate *gate
}

func (h stoppingHost) KillTarget(ctx context.Context, target sessionhost.Target) error {
	err := h.SessionHost.KillTarget(ctx, target)
	h.gate.hold(ctx)
	return err
}

func TestAShipBeingStoppedIsNeverLost(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	g := newGate(t)
	r.s.Host = stoppingHost{r.s.Host, g}
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)

	stopped := behind(t, g, func() int { return r.post(t, "/api/ships/"+sh.Session+"/stop").Code })
	waitUntil(t, "the ship to be stopped", func() bool { return closed(g.held) })
	pass()
	pass()
	if got, ok := r.listed(sh.Session); ok && got.Status == StatusLost {
		t.Errorf("a ship being stopped is listed as lost: %+v", got)
	}
	g.open()
	if code := <-stopped; code != http.StatusOK {
		t.Fatalf("stop = %d", code)
	}
	pass()
	r.s.Outcomes.Flush()
	for _, e := range outcomeLines(t, r.home, sh.Session, "ended") {
		if e["reason"] == "lost" {
			t.Errorf("a stopped ship was logged as lost: %v", e)
		}
	}
	r.wantNoRecord(t, sh, "after the stop")
}

// syncingHost holds the first read a launch asks for once it has kept the ship's record.
type syncingHost struct {
	sessionhost.SessionHost
	gate     *gate
	recorded func() bool
}

func (h syncingHost) Sync(ctx context.Context) error {
	if h.recorded() {
		h.gate.hold(ctx)
	}
	return h.SessionHost.Sync(ctx)
}

func closed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// wantNotLost asserts no pass so far has called the session lost.
func (r *wakeRig) wantNotLost(t *testing.T, session, while string) {
	t.Helper()
	if got, ok := r.listed(session); ok && got.Status == StatusLost {
		t.Errorf("%s is listed as lost %s", session, while)
	}
	r.s.Outcomes.Flush()
	for _, e := range outcomeLines(t, r.home, session, "ended") {
		if e["reason"] == "lost" {
			t.Errorf("%s was logged as lost %s: %v", session, while, e)
		}
	}
}

// Each case holds its call once the record is kept, where only that call's own mark says the ship is moving.
func TestAShipBeingLaunchedOrWokenIsNeverLost(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, r *wakeRig)
		hold  func(r *wakeRig, g *gate, recorded func() bool)
		start func(r *wakeRig) *launcher.Error
	}{
		{"launched", func(*testing.T, *wakeRig) {}, func(r *wakeRig, g *gate, recorded func() bool) {
			r.s.Host = syncingHost{r.s.Host, g, recorded}
		}, func(r *wakeRig) *launcher.Error {
			_, lerr := r.s.Launch(context.Background(), r.keyReq(func(q *launcher.Request) { q.Name, q.Session = "Saltpaw", "saltpaw" }))
			return lerr
		}},
		// The launch is over here and the ship still moored: only the wake's mark is left.
		{"woken", func(t *testing.T, r *wakeRig) { r.moored(t, 0) }, func(r *wakeRig, g *gate, recorded func() bool) {
			r.s.RiskAccepted = func(string, string) (string, bool, error) {
				if recorded() {
					g.hold(context.Background())
				}
				return "", true, nil
			}
		}, func(r *wakeRig) *launcher.Error {
			_, lerr := r.s.Wake(context.Background(), "saltpaw", "")
			return lerr
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			c.setup(t, r)
			g := newGate(t)
			c.hold(r, g, func() bool {
				_, ok := r.launchRecord(t, "Saltpaw")
				return ok
			})
			pass, _ := r.running(t)
			sh := Ship{Session: "saltpaw", Name: "Saltpaw"}

			started := behind(t, g, func() *launcher.Error { return c.start(r) })
			select {
			case <-g.held:
			case lerr := <-started:
				t.Fatalf("nothing was held, the call returned: %v", lerr)
			}
			r.kill(t, sh.Session)
			pass()
			pass()
			r.wantNotLost(t, sh.Session, "while it starts")
			r.wantRecord(t, sh)

			g.open()
			if lerr := <-started; lerr != nil {
				t.Fatal(lerr)
			}
			if c.name != "launched" { // the wake starts a new session
				return
			}
			// The launch never saw its ship listed, so it waits out listedWithin before the ship is lost.
			r.s.mu.Lock()
			r.s.unseen[sh.Session] = time.Now().Add(-listedWithin)
			r.s.mu.Unlock()
			pass()
			r.wantLost(t, sh)
		})
	}
}

func TestAShipBeingHandedOverIsNeverLost(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	g := newGate(t)
	r.s.Host = stoppingHost{r.s.Host, g}
	sh := Ship{Session: "saltpaw", Name: "Saltpaw"}
	r.wantRecord(t, sh)
	writeRef(t, r.queue(t, `{"kind":"issue"}`), "https://github.com/Acme/Widgets/issues/9\n")
	pass, _ := r.running(t)
	r.turn(t, "needs_you", "stop")
	pass()
	t.Cleanup(func() {
		g.open()
		r.s.settleWG.Wait()
	})
	waitUntil(t, "the ship to be stopped", func() bool { return closed(g.held) })
	pass()
	pass()
	r.wantNotLost(t, sh.Session, "between its stop and its relaunch")
	g.open()
	r.s.settleWG.Wait()
	pass()

	r.wantNotLost(t, sh.Session, "once relaunched")
	if _, ok := r.listed(sh.Session); !ok {
		t.Errorf("the handed ship is not listed")
	}
	r.wantRecord(t, sh)
}

func TestAShipLostWhileAdmiralWasDownIsLostOnceWithOneOutcome(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	_, halt := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)
	halt()
	r.kill(t, sh.Session)

	for range 2 { // a second restart adds no second outcome
		r.s = r.restarted()
		pass, stop := r.running(t)
		select {
		case <-r.s.Started():
		case <-time.After(10 * time.Second):
			t.Fatal("the startup never finished")
		}
		r.wantLost(t, sh) // a reader that waited for the startup sees no gap
		pass()
		pass()
		r.wantLost(t, sh)
		stop()
	}
}

func TestALossMarkedButNotLoggedIsLoggedOnceAtStartup(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	for _, logged := range []bool{false, true} {
		t.Run(fmt.Sprintf("logged=%v", logged), func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			rec := moor.LaunchRecord{Record: moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude",
				Launched: "2026-11-17T09:00:00Z"}, Socket: r.s.Launcher.Socket, Dir: r.checkout, LostAt: at}
			if err := moor.WriteLaunch(r.home, rec); err != nil {
				t.Fatal(err)
			}
			if logged {
				r.s.Outcomes.Now = func() time.Time { return at }
				r.s.Outcomes.Enqueue(outcomes.Record{Ship: "saltpaw", Event: "ended", Fields: map[string]any{"reason": "lost", "launched": rec.Launched}}, nil)
				r.s.Outcomes.Flush()
				r.s.Outcomes.Now = time.Now
			}
			pass, _ := r.running(t)
			pass()

			r.wantLost(t, Ship{Session: "saltpaw", Name: "Saltpaw"})
			ended := outcomeLines(t, r.home, "saltpaw", "ended")
			if len(ended) == 1 && ended[0]["ts"] != at.Format(time.RFC3339) {
				t.Errorf("ended at %v, want the time the loss was marked, %s", ended[0]["ts"], at.Format(time.RFC3339))
			}
		})
	}
}

func TestAnAnchoredShipWhoseSessionDisappearsJustGoes(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.wantRecord(t, sh)
	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the ship to anchor", func() bool {
		pass()
		r.s.Outcomes.Flush()
		return len(outcomeLines(t, r.home, sh.Session, "ended")) == 1
	})

	r.kill(t, sh.Session)
	pass()
	pass()

	if got, ok := r.listed(sh.Session); ok {
		t.Errorf("the anchored ship is listed as %q after its session went, want gone", got.Status)
	}
	r.wantNoRecord(t, sh, "once its anchored session is gone")
	r.s.Outcomes.Flush()
	if ended := outcomeLines(t, r.home, sh.Session, "ended"); len(ended) != 1 || ended[0]["reason"] == "lost" {
		t.Errorf("ended = %v, want the anchoring's one outcome", ended)
	}
}

func TestALostShipKeepsItsOrderButNoShipSlot(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 1)
	pass, _ := r.running(t)
	order := func(q *launcher.Request) { q.Source, q.OrderID = "s", "o1" }
	sh := r.mustLaunch(t, func(q *launcher.Request) { order(q); q.Autopilot = true })
	r.kill(t, sh.Session)
	pass()
	pass()
	r.wantLost(t, sh)

	r.wantHeld(t, order, sh)
	r.mustLaunch(t, func(q *launcher.Request) { q.Autopilot = true })
}

func TestDismissingALostShipRemovesItAndFreesItsNameAndOrder(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	order := func(q *launcher.Request) { q.Name, q.Session, q.Source, q.OrderID = "Saltpaw", "saltpaw", "s", "o1" }
	sh := r.mustLaunch(t, order)
	r.kill(t, sh.Session)
	pass()
	pass()
	r.wantLost(t, sh)
	if err := moor.WriteWake(r.home, "Saltpaw", moor.WakeState{PRs: map[string]moor.PRWake{"https://github.com/o/r/pull/1": {}}}); err != nil {
		t.Fatal(err)
	}
	if !r.s.Exists(sh.Session) {
		t.Error("a lost ship does not exist")
	}
	if fleet, ok := r.s.FleetOf(sh.Session); !ok || fleet != "work" {
		t.Errorf("FleetOf a lost ship = %q, %v, want work", fleet, ok)
	}

	if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s, want 200", rec.Code, rec.Body)
	}
	pass()

	if got, ok := r.listed(sh.Session); ok {
		t.Errorf("the dismissed ship is still listed as %q", got.Status)
	}
	r.wantNoRecord(t, sh, "after Dismiss")
	if got, err := moor.ReadWake(r.home, "Saltpaw"); err != nil || !reflect.DeepEqual(got, moor.WakeState{}) {
		t.Errorf("wake state after Dismiss = %+v, %v, want none", got, err)
	}
	r.s.Outcomes.Flush()
	if got := outcomeLines(t, r.home, sh.Session, "dismissed"); len(got) != 1 {
		t.Errorf("dismissed outcomes = %v, want one", got)
	}
	if got := outcomeLines(t, r.home, sh.Session, "ended"); len(got) != 1 {
		t.Errorf("ended outcomes = %v, want only the lost one", got)
	}
	r.mustLaunch(t, order)
}

func TestALostShipIsStillKnownByNameTitleAndFleetUntilDismissed(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.s.Launcher.Config().Fleets[0].Color = "#123456"
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, func(q *launcher.Request) { q.Name, q.Session = "Saltpaw", "saltpaw" })
	r.tmux(t, "set-option", "-t", "="+sh.Session+":", "@admiral-title", "Read the logs")
	pass()
	if got, ok := r.s.Known(sh.Session); !ok || got.Name != "Saltpaw" || got.Status == StatusLost {
		t.Errorf("Known of a live ship = %q %q, %v, want Saltpaw, not lost", got.Name, got.Status, ok)
	}
	r.loses(t, pass, sh)

	got, ok := r.s.Known(sh.Session)
	want := []string{"Saltpaw", "Read the logs", "claude", "work", "Work", "#123456"}
	if have := []string{got.Name, got.Title, got.Harness, got.Fleet, got.FleetName, got.FleetColor}; !ok || !reflect.DeepEqual(have, want) {
		t.Errorf("Known of a lost ship = %q, %v, want %q", have, ok, want)
	}

	if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s, want 200", rec.Code, rec.Body)
	}
	if got, ok := r.s.Known(sh.Session); ok {
		t.Errorf("Known of a dismissed ship = %+v, want none", got)
	}
}

func TestOneFleetsLostServerDoesNotStopAnotherFleetsLossBeingSeen(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	work, home := f.fleetSock("work"), f.fleetSock("home")
	f.ship(t, work, "alpha")
	f.ship(t, home, "beta")
	f.ship(t, home, "keel")
	for _, name := range []string{"beta", "keel"} {
		f.tmuxOn(t, home, "set-option", "-t", "="+name+":", "@admiral-fleet", "home")
	}
	if err := f.s.Host.Sync(f.ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	host := &veiledHost{SessionHost: f.s.Host, sock: work}
	f.s.Host = host
	ticks := make(chan time.Time)
	f.s.ticks = ticks
	ctx, stop := context.WithCancel(f.ctx)
	ran := make(chan struct{})
	t.Cleanup(func() { stop(); <-ran })
	go func() { defer close(ran); f.s.Run(ctx) }()
	pass := func() {
		if err := f.s.Host.Sync(f.ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		ticks <- time.Now()
		ticks <- time.Now()
	}
	pass()

	host.set("lost server")
	f.tmuxOn(t, work, "kill-server")
	waitUntil(t, "work's server to be gone", func() bool { return f.set.State(work) == sessionhost.MemberGone })
	f.tmuxOn(t, home, "kill-session", "-t", "=beta")
	pass()

	lost := func(session string) []map[string]any {
		f.s.Outcomes.Flush()
		return outcomeLines(t, f.home, session, "ended")
	}
	if got, ok := f.listed("beta"); !ok || got.Status != StatusLost {
		t.Errorf("beta is listed as %q (%v), want lost while work's server is lost", got.Status, ok)
	}
	if ended := lost("beta"); len(ended) != 1 || ended[0]["reason"] != "lost" {
		t.Errorf("beta's ended = %v, want one, lost", ended)
	}
	if ended := lost("alpha"); len(ended) != 0 {
		t.Errorf("alpha's ended = %v while its server is lost, want none", ended)
	}

	host.set("") // now the server reads as dead, so its ship is lost too
	pass()

	if got, ok := f.listed("alpha"); !ok || got.Status != StatusLost {
		t.Errorf("alpha is listed as %q (%v), want lost once its server is known dead", got.Status, ok)
	}
	if ended := lost("alpha"); len(ended) != 1 || ended[0]["reason"] != "lost" {
		t.Errorf("alpha's ended = %v, want one, lost", ended)
	}
}

func TestALaunchRecordFollowsACodexShipsThread(t *testing.T) {
	t.Parallel()
	const thread = "01a1cc45-4c41-7913-b762-947f749d8821"
	r := newDraftRig(t)
	codexHome := t.TempDir()
	cfg := r.s.Launcher.Config()
	cfg.Fleets[0].Harnesses = append(cfg.Fleets[0].Harnesses, config.Harness{Name: "codex", Env: map[string]string{"CODEX_HOME": codexHome}})
	o := r.options(t, "saltpaw")
	dir, err := filepath.EvalSymlinks(o["dir"])
	if err != nil {
		t.Fatal(err)
	}
	r.s.saveLaunch(moor.LaunchRecord{Record: moor.Record{Name: "saltpaw", Session: "saltpaw", Harness: "codex", Launched: o["launched"]}})
	if err := r.s.State.SetCodexThread("saltpaw", o["launched"], thread); err != nil {
		t.Fatal(err)
	}
	path := writeTranscript(t, filepath.Join(codexHome, "sessions", "2026", "11", "11", "rollout-2026-11-11T15-22-11-"+thread+".jsonl"),
		fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"timestamp":"2026-11-11T20:20:56.023Z"}}`, thread, dir))
	for option, value := range map[string]string{"@admiral-harness": "codex", "@admiral-fleet": "work", "@admiral-transcript": "1 startup " + path} {
		if out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "set-option", "-p", "-t", "saltpaw", option, value).CombinedOutput(); err != nil {
			t.Fatalf("set-option: %v: %s", err, out)
		}
	}
	if err := r.s.Host.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.s.updateLaunches(context.Background(), map[string]bool{})

	if rec, ok := r.s.launchRecord("saltpaw"); !ok || rec.Conversation != thread {
		t.Errorf("conversation = %q, want the ship's thread %s", rec.Conversation, thread)
	}
}

// listingHost runs check at every read a launch asks for, before the read finds the new session.
type listingHost struct {
	sessionhost.SessionHost
	check func()
}

func (h listingHost) Sync(ctx context.Context) error {
	h.check()
	return h.SessionHost.Sync(ctx)
}

func TestALostShipStaysListedWhileItIsBroughtBack(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"resume", "relaunch"} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, halt := r.running(t)
			sh := r.mustLaunch(t, nil)
			if way == "resume" {
				r.writeTranscript(t, sh)
			}
			r.loses(t, pass, sh)
			halt()
			checked := false
			r.s.Host = listingHost{r.s.Host, func() {
				checked = true
				if _, ok := r.listed(sh.Session); !ok {
					t.Errorf("%s is not listed while its %s is under way", sh.Session, way)
				}
				if got, ok := r.s.Known(sh.Session); !ok || got.Name != sh.Name {
					t.Errorf("Known while the %s is under way = %q, %v, want %q", way, got.Name, ok, sh.Name)
				}
			}}
			if rec := r.post(t, "/api/ships/"+sh.Session+"/"+way); rec.Code != http.StatusCreated {
				t.Fatalf("POST %s = %d %s, want 201", way, rec.Code, rec.Body)
			}
			if !checked {
				t.Fatal("the launch asked for no read")
			}
		})
	}
}
