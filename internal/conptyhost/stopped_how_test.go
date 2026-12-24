// Which step of ending a harness ended its program, as the pane's own option.
package conptyhost

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// Short, so a host that waits it out on the wall clock fails at once; unlike any other wait of the host's.
const harnessGrace = 70 * time.Millisecond

// heedful is a program whose answer to the close of its terminal the test chooses.
type heedful struct {
	*talker
	onClose func(*talker) error
}

func (c heedful) Stop() error { return c.onClose(c.talker) }

func heeds(p *talker) error       { return p.Kill() }
func ignores(*talker) error       { return nil }
func refusesIt(*talker) error     { return errors.New("the close failed") }
func holdsOutput(p *talker) error { close(p.exited); return nil }

type ending struct {
	*joining
	program      *talker
	watch        *wire
	grace, drain held
	ended        chan error
}

// endingWith is an anchored ship running the program, a subscriber that has its snapshot, and the clock.
func endingWith(t *testing.T, onClose func(*talker) error) *ending {
	t.Helper()
	p := newTalker()
	h := New("v")
	h.spawn = func(Command) (Process, error) { return heedful{p, onClose}, nil }
	t.Cleanup(h.Close)
	waits := holdWaits(h, harnessGrace, drainWait)
	ctx, cancel := context.WithTimeout(t.Context(), joinDeadline)
	t.Cleanup(cancel)
	j := &joining{ctx: ctx, host: h, pane: attach(t, h).start(1, "ship")}
	ship, err := sessionhost.NewPipeHost(j.dial, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	j.ship = ship
	watch := attach(t, h)
	watch.send(`{"id":1,"op":"subscribe"}`)
	watch.changes(t, func(c pipeproto.Change) bool { return c.Event == pipeproto.EventReady })
	return &ending{joining: j, program: p, watch: watch, grace: waits[harnessGrace], drain: waits[drainWait], ended: make(chan error, 1)}
}

// changes reads what a subscriber is pushed until one of them is the last wanted.
func (w *wire) changes(t *testing.T, last func(pipeproto.Change) bool) {
	t.Helper()
	for {
		_, payload, err := pipeproto.ReadFrame(w.conn)
		if err != nil {
			t.Fatalf("reading the subscription: %v", err)
		}
		var c pipeproto.Change
		if err := json.Unmarshal(payload, &c); err != nil {
			t.Fatalf("reading %s: %v", payload, err)
		}
		if last(c) {
			return
		}
	}
}

func (e *ending) end() {
	go func() { e.ended <- e.ship.EndHarness(e.ctx, "ship", "wall_clock:60", harnessGrace) }()
}

func (e *ending) returned(t *testing.T) {
	t.Helper()
	select {
	case err := <-e.ended:
		if err != nil {
			t.Fatalf("EndHarness: %v", err)
		}
	case <-e.ctx.Done():
		t.Fatal("EndHarness never returned")
	}
}

func (e *ending) waitsTheGrace(t *testing.T) {
	t.Helper()
	select {
	case <-e.grace.asked:
	case err := <-e.ended:
		t.Fatalf("EndHarness returned (%v) without waiting the grace on the host's clock", err)
	case <-e.ctx.Done():
		t.Fatal("EndHarness neither waited the grace nor returned")
	}
}

// readsDead checks the first change that says the pane is dead, so a note that comes later is too late.
func (e *ending) readsDead(t *testing.T, how string) {
	t.Helper()
	e.watch.changes(t, func(c pipeproto.Change) bool {
		for _, s := range c.Sessions {
			if len(s.Panes) == 0 || !s.Panes[0].Dead {
				continue
			}
			if got := s.Panes[0].Options[sessionhost.OptStoppedHow]; got != how {
				t.Errorf("the dead pane's %s = %q, want %q", sessionhost.OptStoppedHow, got, how)
			}
			if got := s.Options[sessionhost.OptStoppedBy]; got != "wall_clock:60" {
				t.Errorf("the session's %s = %q, want the caller's reason", sessionhost.OptStoppedBy, got)
			}
			return true
		}
		return false
	})
}

func TestAHarnessThatHeedsTheCloseIsNotedAsClosed(t *testing.T) {
	e := endingWith(t, heeds)
	e.end()
	e.returned(t)
	e.readsDead(t, sessionhost.StoppedHowClosed)
}

func TestAHarnessThatOutlastsTheGraceIsNotedAsTerminated(t *testing.T) {
	e := endingWith(t, ignores)
	e.end()
	e.waitsTheGrace(t)
	e.grace.over()
	e.returned(t)
	e.readsDead(t, sessionhost.StoppedHowTerminated)
}

func TestAHarnessWhoseCloseFailsIsNotedAsTerminated(t *testing.T) {
	e := endingWith(t, refusesIt)
	e.end()
	e.returned(t)
	if len(e.grace.asked) != 0 {
		t.Error("the host waited the grace for a close that failed")
	}
	e.readsDead(t, sessionhost.StoppedHowTerminated)
}

func TestAHarnessThatEndedInTimeButLeftItsOutputOpenIsNotedAsClosed(t *testing.T) {
	e := endingWith(t, holdsOutput)
	e.end()
	// The program is gone, and the host is still reading what it left.
	e.drain.awaits(t, "for the last output")
	e.waitsTheGrace(t)
	e.grace.over()
	e.returned(t)
	e.readsDead(t, sessionhost.StoppedHowClosed)
}

// diesUnnoted reads up to the first change that says the pane is dead, which must carry no note.
func (e *ending) diesUnnoted(t *testing.T) {
	t.Helper()
	e.watch.changes(t, func(c pipeproto.Change) bool {
		for _, s := range c.Sessions {
			if len(s.Panes) == 0 || !s.Panes[0].Dead {
				continue
			}
			if how, noted := s.Panes[0].Options[sessionhost.OptStoppedHow]; noted {
				t.Errorf("the pane notes %q", how)
			}
			return true
		}
		return false
	})
}

func TestAHarnessThatHadEndedBeforeTheCloseIsNotNoted(t *testing.T) {
	e := endingWith(t, heeds)
	close(e.program.exited)
	// The program is gone, and the pane does not read dead yet.
	e.drain.awaits(t, "for the last output")
	e.end()
	e.returned(t)
	e.diesUnnoted(t)
}

func TestAHarnessThatEndsByItselfIsNotNoted(t *testing.T) {
	e := endingWith(t, heeds)
	close(e.program.exited)
	e.drain.awaits(t, "for the last output")
	e.drain.over()
	e.diesUnnoted(t)
}

func TestOnlyEndingAHarnessNotesHowItsProgramStopped(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *ending){
		"KillPane": func(t *testing.T, e *ending) {
			if err := e.ship.KillPane(e.ctx, sessionhost.PaneID(e.pane)); err != nil {
				t.Fatal(err)
			}
		},
		"KillSession": func(t *testing.T, e *ending) {
			if err := e.ship.KillSession(e.ctx, "ship"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := endingWith(t, heeds)
			end(t, e)
			e.watch.send(`{"id":2,"op":"sync"}`)
			e.watch.changes(t, func(c pipeproto.Change) bool {
				for _, s := range c.Sessions {
					for _, p := range s.Panes {
						if how, noted := p.Options[sessionhost.OptStoppedHow]; noted {
							t.Errorf("the pane notes %q", how)
						}
					}
				}
				return c.Event == pipeproto.EventSynced
			})
		})
	}
}
