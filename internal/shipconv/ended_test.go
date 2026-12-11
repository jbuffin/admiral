// Nothing is pushed for a dismissed ship or a closed crew boat once ending it has returned.
package shipconv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

// boatFixture is a ship "s" with a crew boat "rev", whose file poll only runs when the test calls it.
type boatFixture struct {
	*fixture
	rev    map[string]sessionhost.Crew // guarded by fixture.mu
	marks  int
	shipAt string
	revAt  string
}

func newBoatFixture(t *testing.T) *boatFixture {
	t.Helper()
	f := &boatFixture{fixture: newFixture(t), rev: map[string]sessionhost.Crew{}}
	f.svc.pollEvery = time.Hour
	f.shipAt, f.revAt = f.transcript("own"), f.transcript("rev")
	f.ship("s", f.shipAt)
	f.rev["rev"] = sessionhost.Crew{Name: "rev", Harness: "claude", Launched: "B1", Transcript: f.revAt}
	f.boats["s"] = []string{"rev"}
	f.svc.crew = func(sh ships.Ship, name string) (sessionhost.Crew, string, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		b, ok := f.rev[name]
		return b, f.cfg, ok
	}
	return f
}

// transcript is a one-line transcript in its own project directory.
func (f *boatFixture) transcript(dir string) string {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Join(f.cfg, "projects", dir), 0o755); err != nil {
		f.t.Fatal(err)
	}
	appendTo(f.t, f.path(dir), line(1))
	return f.path(dir)
}

// open subscribes to the ship's conversation, or a boat's, and returns the watch the poller would hold.
func (f *boatFixture) open(s *socket, crew string) *watch {
	f.t.Helper()
	b, _ := json.Marshal(map[string]string{"type": "conversation_open", "ship": "s", "crew": crew})
	if err := s.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		f.t.Fatal(err)
	}
	s.opened("s")
	f.svc.mu.Lock()
	defer f.svc.mu.Unlock()
	w := f.svc.watches[key("s", crew)]
	if w == nil {
		f.t.Fatalf("no watch for crew %q after its open", crew)
	}
	return w
}

// pushed is every conversation message sent to s so far. A client's messages go out in order, so once a
// later open is acknowledged, whatever was pushed before it has arrived.
func (f *boatFixture) pushed(s *socket) []map[string]any {
	f.t.Helper()
	f.marks++
	marker := fmt.Sprintf("marker%d", f.marks)
	f.ship(marker, f.transcript(marker))
	s.send("conversation_open", marker)
	s.opened(marker)
	var got []map[string]any
	for {
		select {
		case m := <-s.in:
			got = append(got, m)
		default:
			return got
		}
	}
}

func TestConversationEnd_ADismissedShipPushesNothing(t *testing.T) {
	t.Parallel()
	f := newBoatFixture(t)
	base := serve(t, f.fixture)
	a, b := dial(t, base), dial(t, base)
	own, rev := f.open(a, ""), f.open(a, "rev")
	f.open(b, "")
	appendTo(t, f.shipAt, line(2))
	f.svc.poll(own)
	for name, s := range map[string]*socket{"a": a, "b": b} {
		if got := f.pushed(s); len(got) != 1 {
			t.Fatalf("before the dismissal %s was pushed %v, want the one appended item", name, got)
		}
	}

	// The ship list still shows the ship: ending it is what stops the pushes, not the next look at the list.
	f.svc.End("s", "")
	appendTo(t, f.shipAt, line(3))
	appendTo(t, f.revAt, line(3))
	f.svc.poll(own) // the poller copies the watches before it polls them, so it can still hold an ended one
	f.svc.poll(rev)

	for name, s := range map[string]*socket{"a": a, "b": b} {
		if got := f.pushed(s); len(got) != 0 {
			t.Errorf("after the dismissal %s was pushed %v, want nothing", name, got)
		}
	}
}

func TestConversationEnd_AClosedCrewBoatPushesNothing(t *testing.T) {
	t.Parallel()
	f := newBoatFixture(t)
	s := dial(t, serve(t, f.fixture))
	own, rev := f.open(s, ""), f.open(s, "rev")
	appendTo(t, f.revAt, line(2))
	f.svc.poll(rev)
	if got := f.pushed(s); len(got) != 1 || got[0]["crew"] != "rev" {
		t.Fatalf("before the close was pushed %v, want the boat's one appended item", got)
	}

	f.svc.End("s", "rev")
	appendTo(t, f.revAt, line(3))
	f.svc.poll(rev)

	if got := f.pushed(s); len(got) != 0 {
		t.Errorf("after the close was pushed %v, want nothing", got)
	}
	appendTo(t, f.shipAt, line(2))
	f.svc.poll(own)
	if got := f.pushed(s); len(got) != 1 || got[0]["crew"] != nil {
		t.Errorf("the ship's own conversation after its boat closed was pushed %v, want its one appended item", got)
	}
}

func TestConversationEnd_BetweenThePollsLastCheckAndItsPush(t *testing.T) {
	t.Parallel()
	for name, crew := range map[string]string{"ship dismissed": "", "crew boat closed": "rev"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBoatFixture(t)
			var armed atomic.Bool
			checks, locked := 0, false
			var ended chan struct{}
			// checked runs after each answer to the poll. The second answer is the one after the read: the
			// end comes in once it is given, so the poll goes on to push with a "still there" in hand.
			checked := func() {
				if checks++; checks != 2 {
					return
				}
				f.mu.Lock()
				if crew == "" {
					delete(f.harness, "s")
				} else {
					delete(f.rev, crew)
				}
				f.mu.Unlock()
				done := make(chan struct{})
				ended = done
				end := func() { f.svc.End("s", crew); close(done) }
				if f.svc.mu.TryLock() {
					f.svc.mu.Unlock()
					end()
					return
				}
				// The check shares the lock with the push, so the end can only take its turn after it.
				locked = true
				go end()
			}
			ship, boat := f.svc.ship, f.svc.crew
			f.svc.ship = func(session string) (ships.Ship, bool) {
				sh, ok := ship(session)
				if crew == "" && session == "s" && armed.Load() {
					checked()
				}
				return sh, ok
			}
			f.svc.crew = func(sh ships.Ship, name string) (sessionhost.Crew, string, bool) {
				b, dir, ok := boat(sh, name)
				if crew != "" && armed.Load() {
					checked()
				}
				return b, dir, ok
			}
			s := dial(t, serve(t, f.fixture))
			w, path := f.open(s, crew), f.shipAt
			if crew != "" {
				path = f.revAt
			}

			appendTo(t, path, line(2))
			armed.Store(true)
			f.svc.poll(w)
			armed.Store(false)

			if ended == nil {
				t.Fatalf("the end never ran: the poll asked %d times, and it is driven in on the second", checks)
			}
			<-ended
			// A push made while the end still waited for the lock came before it returned, and may arrive.
			if got := f.pushed(s); !locked && len(got) != 0 {
				t.Errorf("pushed %v after the end returned, want nothing", got)
			}
			appendTo(t, path, line(3))
			f.svc.poll(w)
			if got := f.pushed(s); len(got) != 0 {
				t.Errorf("a later poll pushed %v after the end returned, want nothing", got)
			}
		})
	}
}

func TestConversationEnd_AnOpenInFlightAcrossTheEnd(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		opens, ends string
		stored      bool
	}{
		"ship dismissed, its own open":   {opens: "", ends: ""},
		"ship dismissed, a boat's open":  {opens: "rev", ends: ""},
		"boat closed, its open":          {opens: "rev", ends: "rev"},
		"boat closed, the ship's opened": {opens: "", ends: "rev", stored: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBoatFixture(t)
			var armed atomic.Bool
			// The end comes in from the last lookup of the open, so the open stores its watch after End returned.
			end := func() {
				if armed.CompareAndSwap(true, false) {
					f.svc.End("s", tc.ends)
				}
			}
			option, boat := f.svc.option, f.svc.crew
			f.svc.option = func(sh ships.Ship) (string, string, string, bool) {
				raw, start, dir, ok := option(sh)
				end()
				return raw, start, dir, ok
			}
			f.svc.crew = func(sh ships.Ship, name string) (sessionhost.Crew, string, bool) {
				b, dir, ok := boat(sh, name)
				end()
				return b, dir, ok
			}
			s := dial(t, serve(t, f.fixture))
			path := f.shipAt
			if tc.opens != "" {
				path = f.revAt
			}
			armed.Store(true)
			b, _ := json.Marshal(map[string]string{"type": "conversation_open", "ship": "s", "crew": tc.opens})
			if err := s.c.Write(context.Background(), websocket.MessageText, b); err != nil {
				t.Fatal(err)
			}
			f.pushed(s) // the later open it waits on is handled after this one
			if armed.Load() {
				t.Fatal("the end never ran during the open")
			}

			f.svc.mu.Lock()
			w := f.svc.watches[key("s", tc.opens)]
			f.svc.mu.Unlock()
			if (w != nil) != tc.stored {
				t.Fatalf("a watch was stored: %v, want %v", w != nil, tc.stored)
			}
			// An end refuses only the opens in flight: the next one is watched as usual.
			w = f.open(s, tc.opens)
			appendTo(t, path, line(2))
			f.svc.poll(w)
			if got := f.pushed(s); len(got) != 1 {
				t.Errorf("after a later open was pushed %v, want the one appended item", got)
			}
		})
	}
}

func TestConversationEnd_ADismissedShipsLiveFrameIsNotSent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.pollEvery = time.Hour // the file poll would end the watch itself and hide what the observer sends
	fake := newLiveFake(t)
	f.liveShip(fake, false)
	next := make(chan struct{}, 1)
	f.svc.LiveFrame = func(_ string, frame []byte) {
		if bytes.Contains(frame, []byte(`"after-the-question"`)) {
			select {
			case next <- struct{}{}:
			default:
			}
		}
	}
	f.startLive()
	f.serving(fake)
	b := &boatFixture{fixture: f}
	s := dial(t, serve(t, f))
	s.send("conversation_open", "s")
	s.opened("s")
	fake.push(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"msg-1","text":"before","phase":"final_answer"},"threadId":"` + liveThread + `","turnId":"t1"}}`)
	if got := texts(s.next("the frame before the dismissal")); len(got) != 1 || got[0] != "before" {
		t.Fatalf("before the dismissal got %v, want [before]", got)
	}

	for len(fake.gone) > 0 {
		<-fake.gone // only a hang-up that follows the end counts below
	}
	f.svc.End("s", "")
	fake.push(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"msg-2","text":"after","phase":"final_answer"},"threadId":"` + liveThread + `","turnId":"t1"}}`)
	fake.push(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"after-the-question","text":"later","phase":"final_answer"},"threadId":"` + liveThread + `","turnId":"t1"}}`)
	// The observer takes frames in order, so the second one shows the first was dealt with; an observer that
	// the end stopped closes its connection instead.
	select {
	case <-next:
	case <-fake.gone:
	case <-time.After(10 * time.Second):
		t.Fatal("within 10s: the observer neither read on nor hung up")
	}

	if got := b.pushed(s); len(got) != 0 {
		t.Errorf("a live frame was sent after the dismissal returned: %v", got)
	}
}
