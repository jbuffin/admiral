// A pasted message and its Enter: two writes with a pause between them, against programs the test controls.
package conptyhost

import (
	"fmt"
	"testing"
	"time"
)

// held is the host's waits of one length: each is told on asked and lasts until over.
type held struct {
	asked chan struct{}
	fire  chan time.Time
}

// holdWaits gives the test the host's waits of the lengths named; any other never ends.
func holdWaits(h *Host, lengths ...time.Duration) map[time.Duration]held {
	all := map[time.Duration]held{}
	for _, d := range lengths {
		all[d] = held{asked: make(chan struct{}, 8), fire: make(chan time.Time, 1)}
	}
	h.after = func(d time.Duration) <-chan time.Time {
		w, ok := all[d]
		if !ok {
			return nil
		}
		w.asked <- struct{}{}
		return w.fire
	}
	return all
}

func (w held) awaits(t *testing.T, what string) {
	t.Helper()
	select {
	case <-w.asked:
	case <-time.After(joinDeadline):
		t.Fatalf("the host never waited on its clock %s", what)
	}
}

func (w held) over() { w.fire <- time.Time{} }

func (s *stub) nextWrite(t *testing.T) string {
	t.Helper()
	select {
	case b := <-s.began:
		return b
	case <-time.After(joinDeadline):
		t.Fatal("nothing more was written to the program")
		return ""
	}
}

// types fails at once unless the program's next writes are exactly these.
func (s *stub) types(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if got := s.nextWrite(t); got != w {
			t.Fatalf("the program was typed %q, want %q", got, w)
		}
	}
}

// release lets one write of a gated stub return.
func (s *stub) release(t *testing.T) {
	t.Helper()
	select {
	case s.gate <- struct{}{}:
	case <-time.After(joinDeadline):
		t.Fatal("no write was waiting")
	}
}

func (w *wire) message(id int, pane, text string) {
	w.t.Helper()
	w.send(fmt.Sprintf(`{"id":%d,"op":"paste_message","pane":%q,"text":%q}`, id, pane, text))
}

// replies reads until each of the calls has been answered.
func (w *wire) replies(ids ...int) map[int]answered {
	w.t.Helper()
	got := map[int]answered{}
	for {
		missing := false
		for _, id := range ids {
			if _, ok := got[id]; !ok {
				missing = true
			}
		}
		if !missing {
			return got
		}
		a := w.next()
		got[a.ID] = a
	}
}

const pastedHi = "\x1b[200~hi\x1b[201~"

// messaging is a host whose pause the test holds, and a connection to it.
func messaging(t *testing.T, programs ...*stub) (*Host, *wire, held) {
	t.Helper()
	h := stubbed(t, programs...)
	pause := holdWaits(h, enterWait)[enterWait]
	return h, attach(t, h), pause
}

func TestAMessagesEnterIsAWriteOfItsOwnAfterAPause(t *testing.T) {
	p := newStub()
	p.gate = make(chan struct{})
	_, w, pause := messaging(t, p)
	pane := w.start(1, "ship")
	w.message(10, pane, "hi")
	p.types(t, pastedHi)
	if len(pause.asked) != 0 {
		t.Error("the pause began before the paste was written")
	}
	p.release(t)
	pause.awaits(t, "between the paste and its Enter")
	if got := p.written(); len(got) != 0 {
		t.Errorf("typed %q during the pause, want nothing", got)
	}
	if _, early := w.round(2)[10]; early {
		t.Error("the call was answered before its Enter")
	}
	pause.over()
	p.types(t, "\r")
	if _, early := w.round(3)[10]; early {
		t.Error("the call was answered before its Enter was written")
	}
	p.release(t)
	if a := w.replies(10)[10]; a.Error != nil {
		t.Errorf("paste_message: %s", a.Error.Message)
	}
}

func TestNothingTypedComesBetweenAMessageAndItsEnter(t *testing.T) {
	p := newStub()
	h, w, pause := messaging(t, p)
	pane := w.start(1, "ship")
	other := attach(t, h)
	w.message(10, pane, "hi")
	p.types(t, pastedHi)
	pause.awaits(t, "between the paste and its Enter")
	w.text(11, pane, "same connection")
	w.round(2)
	other.text(20, pane, "another connection")
	other.round(3)
	if got := p.written(); len(got) != 0 {
		t.Fatalf("typed %q during the pause, want nothing", got)
	}
	pause.over()
	p.types(t, "\r", "same connection", "another connection")
}

func TestATerminalQueryIsAnsweredDuringAMessagesPause(t *testing.T) {
	p := newTalker()
	h := New("v")
	h.spawn = func(Command) (Process, error) { return p, nil }
	t.Cleanup(h.Close)
	pause := holdWaits(h, enterWait)[enterWait]
	w := attach(t, h)
	pane := w.start(1, "ship")
	w.message(10, pane, "hi")
	p.types(t, pastedHi)
	pause.awaits(t, "between the paste and its Enter")
	w.text(11, pane, "typed")
	w.round(2)
	p.emit(t, []byte("\x1b[6n"))
	p.types(t, "\x1b[1;1R")
	if got := p.written(); len(got) != 0 {
		t.Fatalf("typed %q during the pause, want only the answer", got)
	}
	pause.over()
	p.types(t, "\r", "typed")
	if len(pause.asked) != 0 {
		t.Error("the answer began the pause again")
	}
}

func TestAMessageGivenUpByItsCallerStillGetsItsEnterOnceThePasteHasStarted(t *testing.T) {
	for name, giveUp := range map[string]func(*testing.T, *wire){
		"canceled": func(_ *testing.T, w *wire) {
			w.send(`{"op":"cancel","request":10}`)
			w.round(2)
		},
		"its connection dropped": func(t *testing.T, w *wire) {
			_ = w.conn.Close()
			select {
			case <-w.served:
			case <-time.After(joinDeadline):
				t.Fatal("the host still holds the connection")
			}
		},
	} {
		for _, during := range []string{"the paste's write", "the pause"} {
			t.Run(name+" during "+during, func(t *testing.T) {
				p := newStub()
				p.gate = make(chan struct{})
				_, w, pause := messaging(t, p)
				w.message(10, w.start(1, "ship"), "hi")
				p.types(t, pastedHi)
				if during == "the pause" {
					p.release(t)
					pause.awaits(t, "between the paste and its Enter")
					giveUp(t, w)
				} else {
					giveUp(t, w)
					p.release(t)
					pause.awaits(t, "between the paste and its Enter")
				}
				pause.over()
				p.types(t, "\r")
				p.release(t)
			})
		}
	}
}

func TestAMessageCanceledBeforeItsFirstByteTypesNothing(t *testing.T) {
	p := newStub()
	p.gate = make(chan struct{})
	_, w, _ := messaging(t, p)
	pane := w.start(1, "ship")
	w.text(10, pane, "first")
	p.types(t, "first")
	w.message(11, pane, "hi")
	w.send(`{"op":"cancel","request":11}`)
	w.round(2)
	p.release(t)
	w.text(12, pane, "next")
	p.types(t, "next")
	p.release(t)
}

func TestAPaneThatEndsDuringAMessagesPauseEndsTheCall(t *testing.T) {
	for name, c := range map[string]struct {
		request string
		end     func(*stub)
	}{
		"the program ends": {end: func(p *stub) { _ = p.Kill() }},
		"kill_pane":        {request: `{"id":20,"op":"kill_pane","pane":"%1@host"}`},
		"kill_session":     {request: `{"id":20,"op":"kill_session","session":"ship"}`},
		"end_harness":      {request: `{"id":20,"op":"end_harness","session":"ship","reason":"stop","grace_ms":0}`},
	} {
		t.Run(name, func(t *testing.T) {
			p := newStub()
			_, w, pause := messaging(t, p)
			w.message(10, w.start(1, "ship"), "hi")
			p.types(t, pastedHi)
			pause.awaits(t, "between the paste and its Enter")
			want := []int{10}
			if c.request != "" {
				w.send(c.request)
				want = append(want, 20)
			} else {
				c.end(p)
			}
			if a := w.replies(want...)[20]; a.Error != nil {
				t.Errorf("%s: %s", name, a.Error.Message)
			}
			if got := p.written(); len(got) != 0 {
				t.Errorf("typed %q into an ended pane, want nothing", got)
			}
		})
	}
}

func TestAMessagesPauseHoldsUpNoOtherPane(t *testing.T) {
	paused, other := newStub(), newStub()
	_, w, pause := messaging(t, paused, other)
	first, second := w.start(1, "a"), w.start(2, "b")
	w.message(10, first, "hi")
	paused.types(t, pastedHi)
	pause.awaits(t, "between the paste and its Enter")
	w.text(11, second, "typed")
	if a := w.replies(11)[11]; a.Error != nil {
		t.Errorf("input to the other pane: %s", a.Error.Message)
	}
	other.types(t, "typed")
	w.send(`{"id":12,"op":"kill_session","session":"b"}`)
	if a := w.replies(12)[12]; a.Error != nil {
		t.Errorf("killing the other session: %s", a.Error.Message)
	}
	pause.over()
	paused.types(t, "\r")
}
