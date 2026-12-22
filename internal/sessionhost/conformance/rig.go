package conformance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

type rig struct {
	t     *testing.T
	ctx   context.Context
	h     sessionhost.SessionHost
	crash func()
	bot   string
	// end, goneFrom, noProgram and typed are Subject.End, Missing, NoProgram and Typed.
	end       func(sessionhost.PaneID, string)
	goneFrom  func(sessionhost.PaneID) sessionhost.PaneID
	noProgram string
	typed     func(sessionhost.PaneID) string
	// run connects the host of an idle rig; nil once newRig has run it.
	run func()

	fleets     []string
	ops        func() sessionhost.Ops
	plant      func(fleet, name string)
	crashFleet func(fleet string)
	stranger   func(*testing.T, string) (string, func(string) string)
	hold       func()

	ownWindowSize    func(*testing.T, sessionhost.PaneID) string
	setOwnWindowSize func(*testing.T, sessionhost.PaneID, string)
	cutRows          func() func(string, string, int) func() int
	selectWindow     func(*testing.T, sessionhost.PaneID)
	dropViewers      func(*testing.T, sessionhost.PaneID)
	noFocusReports   string
	noTerminal       string
}

func (r *rig) needTerminal() {
	r.t.Helper()
	if r.noTerminal != "" {
		r.t.Skip(r.noTerminal)
	}
}

func (r *rig) needFocus() {
	r.t.Helper()
	if r.noFocusReports != "" {
		r.t.Skip(r.noFocusReports)
	}
}

func (r *rig) needProgram() {
	r.t.Helper()
	if r.noProgram != "" {
		r.t.Skip(r.noProgram)
	}
}

// idleRig is a host that has not been run.
func idleRig(t *testing.T, factory Factory, bot string) (*rig, context.CancelFunc) {
	t.Helper()
	s := factory(t)
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	t.Cleanup(cancel)
	return &rig{t: t, ctx: ctx, h: s.Host, crash: s.Crash, bot: bot,
		end: s.End, goneFrom: s.Missing, noProgram: s.NoProgram, typed: s.Typed,
		fleets: s.Fleets, ops: s.Ops, plant: s.Plant, crashFleet: s.CrashFleet, stranger: s.Stranger, hold: s.Hold,
		ownWindowSize: s.OwnWindowSize, setOwnWindowSize: s.SetOwnWindowSize, cutRows: s.CutRows,
		selectWindow: s.SelectWindow, dropViewers: s.DropViewers, noFocusReports: s.NoFocusReports,
		noTerminal: s.NoTerminal}, cancel
}

// newRig runs the host and waits until it has read once.
func newRig(t *testing.T, factory Factory, bot string) *rig {
	t.Helper()
	r, cancel := idleRig(t, factory, bot)
	done := make(chan struct{})
	go func() { r.h.Run(r.ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-r.h.Ready():
	case <-done:
		t.Fatal("Run returned before the host was ready")
	case <-r.ctx.Done():
		t.Fatal("the host was not ready by the deadline")
	}
	return r
}

type ship struct {
	name string
	pane sessionhost.PaneID
	gate string
}

// startShip starts a session whose pane runs the pane program until finish opens its gate.
func (r *rig) startShip(name string, anchor bool, opts ...[2]string) ship {
	r.t.Helper()
	gate := filepath.Join(r.t.TempDir(), "gate")
	pane, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: name, Dir: r.t.TempDir(),
		Options: append([][2]string{{"name", name}}, opts...), Argv: []string{r.bot, gate}, Anchor: anchor})
	if err != nil {
		r.t.Fatalf("StartSession(%q): %v", name, err)
	}
	if pane == "" {
		r.t.Fatalf("StartSession(%q) gave an empty pane id", name)
	}
	return ship{name, pane, gate}
}

// finish ends the pane program: "3" exits with status 3, "kill" dies by SIGKILL.
func (r *rig) finish(pane sessionhost.PaneID, gate, how string) {
	r.t.Helper()
	if r.end != nil {
		r.end(pane, how)
		return
	}
	if err := os.WriteFile(gate, []byte(how+"\n"), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) sync() {
	r.t.Helper()
	if err := r.h.Sync(r.ctx); err != nil {
		r.t.Fatalf("Sync: %v", err)
	}
}

// session is the snapshot's session, after a Sync.
func (r *rig) session(name string) (sessionhost.Session, bool) {
	r.t.Helper()
	r.sync()
	return r.cached(name)
}

func (r *rig) cached(name string) (sessionhost.Session, bool) {
	all, _ := r.h.Snapshot()
	for _, s := range all {
		if s.Name == name {
			return s, true
		}
	}
	return sessionhost.Session{}, false
}

func (r *rig) mustSession(name string) sessionhost.Session {
	r.t.Helper()
	s, ok := r.session(name)
	if !ok {
		r.t.Fatalf("Snapshot after Sync has no session %q", name)
	}
	return s
}

// until reads again until cond holds; each Sync waits on the host, so there is no pacing to tune.
func (r *rig) until(what string, cond func() bool) {
	r.t.Helper()
	for !cond() {
		if r.ctx.Err() != nil {
			r.t.Fatalf("by the deadline: %s", what)
		}
		r.sync()
	}
}

func (r *rig) set(target sessionhost.Target, opts ...sessionhost.Option) {
	r.t.Helper()
	if err := r.h.SetOptions(r.ctx, target, opts); err != nil {
		r.t.Fatalf("SetOptions(%+v, %+v): %v", target, opts, err)
	}
}

func set(name, value string) sessionhost.Option { return sessionhost.Option{Name: name, Value: value} }

func (r *rig) subscribe() <-chan sessionhost.Event {
	ch, cancel := r.h.Subscribe()
	r.t.Cleanup(cancel)
	return ch
}

// expect reads events until one matches.
func (r *rig) expect(ch <-chan sessionhost.Event, what string, match func(sessionhost.Event) bool) sessionhost.Event {
	r.t.Helper()
	var seen []string
	for {
		select {
		case ev := <-ch:
			if match(ev) {
				return ev
			}
			seen = append(seen, describe(ev))
		case <-r.ctx.Done():
			r.t.Fatalf("no event by the deadline: %s; the events seen: %v", what, seen)
		}
	}
}

func describe(ev sessionhost.Event) string {
	kind := map[sessionhost.EventKind]string{sessionhost.SessionAdded: "SessionAdded", sessionhost.SessionRemoved: "SessionRemoved",
		sessionhost.OptionChanged: "OptionChanged", sessionhost.PaneDied: "PaneDied", sessionhost.Bell: "Bell",
		sessionhost.Resumed: "Resumed", sessionhost.Reset: "Reset", sessionhost.Gone: "Gone", sessionhost.Lagged: "Lagged"}[ev.Kind]
	return fmt.Sprintf("%s{%s %s=%q status=%d signal=%q}", kind, ev.Session, ev.Option, ev.Value, ev.Status, ev.Signal)
}

func changed(session, option, value string) func(sessionhost.Event) bool {
	return func(ev sessionhost.Event) bool {
		return ev.Kind == sessionhost.OptionChanged && ev.Session == session && ev.Option == option && ev.Value == value
	}
}

// clientEnv is the PATH StartPane requires: the spawning client's.
func clientEnv() map[string]string { return map[string]string{"PATH": os.Getenv("PATH")} }
