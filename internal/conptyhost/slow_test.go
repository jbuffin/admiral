// A spawn, resize or kill that is slow in one session holds up no other.
package conptyhost

import (
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// sticking is a stub whose resize or kill waits for the test.
type sticking struct {
	*stub
	resize, kill     bool
	entered, release chan struct{}
}

func (p *sticking) wait() {
	select {
	case p.entered <- struct{}{}:
	default:
	}
	<-p.release
}

func (p *sticking) Resize(sessionhost.Size) error {
	if p.resize {
		p.wait()
	}
	return nil
}

func (p *sticking) Kill() error {
	if p.kill {
		p.wait()
	}
	return p.stub.Kill()
}

// stuck is a host whose program "slow" runs on p.
func stuck(t *testing.T, p *sticking) *wire {
	t.Helper()
	h := New("v")
	h.spawn = func(c Command) (Process, error) {
		if c.Argv[0] != "slow" {
			return newStub(), nil
		}
		return p, nil
	}
	t.Cleanup(h.Close)
	// Registered after Close so it runs before it.
	t.Cleanup(func() { close(p.release) })
	return attach(t, h)
}

func newSticking() *sticking {
	return &sticking{stub: newStub(), entered: make(chan struct{}, 1), release: make(chan struct{})}
}

func TestASlowSpawnHoldsUpNoOtherSession(t *testing.T) {
	p := newSticking()
	h := New("v")
	h.spawn = func(c Command) (Process, error) {
		if c.Argv[0] != "slow" {
			return newStub(), nil
		}
		p.wait()
		return p, nil
	}
	released := false
	t.Cleanup(h.Close)
	t.Cleanup(func() {
		if !released {
			close(p.release)
		}
	})
	w := attach(t, h)
	w.send(`{"id":1,"op":"start_session","spec":{"name":"a","argv":["slow"]}}`)
	<-p.entered
	w.send(`{"id":2,"op":"start_session","spec":{"name":"a","argv":["quick"]}}`)
	w.send(`{"id":3,"op":"start_session","spec":{"name":"b","argv":["quick"]}}`)
	answers, other := w.until(3)
	if other.Error != nil {
		t.Fatalf("start_session of another name: %s", other.Error.Message)
	}
	close(p.release)
	released = true
	for len(answers) < 2 {
		a := w.next()
		answers[a.ID] = a
	}
	// Either call may win the name; only one does.
	won, lost := answers[1], answers[2]
	if won.Error != nil {
		won, lost = lost, won
	}
	if won.Error != nil || lost.Error == nil || lost.Error.Code != pipeproto.CodeSessionExists {
		t.Errorf("two starts of one name answered %+v and %+v; want one pane and one %s", answers[1], answers[2], pipeproto.CodeSessionExists)
	}
}

func TestASlowResizeHoldsUpNoOtherSession(t *testing.T) {
	p := newSticking()
	p.resize = true
	w := stuck(t, p)
	w.send(`{"id":1,"op":"start_session","spec":{"name":"a","argv":["slow"]}}`)
	_, a := w.until(1)
	w.send(`{"id":2,"op":"start_session","spec":{"name":"b","argv":["quick"]}}`)
	_, b := w.until(2)
	w.send(`{"id":3,"op":"resize","pane":"` + a.Pane + `","cols":100,"rows":30}`)
	<-p.entered
	if got := w.sent(4, "resize", map[string]any{"pane": b.Pane, "cols": 90, "rows": 20}); got.Error != nil {
		t.Errorf("resizing the other session's pane: %s", got.Error.Message)
	}
}

func TestASlowKillHoldsUpNoOtherSession(t *testing.T) {
	p := newSticking()
	p.kill = true
	w := stuck(t, p)
	w.send(`{"id":1,"op":"start_session","spec":{"name":"a","argv":["slow"]}}`)
	w.until(1)
	w.send(`{"id":2,"op":"start_session","spec":{"name":"b","argv":["quick"]}}`)
	_, b := w.until(2)
	w.send(`{"id":3,"op":"kill_session","session":"a"}`)
	<-p.entered
	if got := w.sent(4, "resize", map[string]any{"pane": b.Pane, "cols": 90, "rows": 20}); got.Error != nil {
		t.Errorf("resizing the other session's pane: %s", got.Error.Message)
	}
}

func TestAKillSentWhileAPaneIsStartingEndsItsProgramOnceItHasStarted(t *testing.T) {
	for name, kill := range map[string]func(pane string) string{
		"its pane":    func(pane string) string { return `"op":"kill_pane","pane":"` + pane + `"` },
		"its session": func(string) string { return `"op":"kill_session","session":"a"` },
	} {
		t.Run(name, func(t *testing.T) {
			p := newSticking()
			panes := make(chan string, 1)
			h := New("v")
			h.spawn = func(c Command) (Process, error) {
				if c.Argv[0] != "slow" {
					return newStub(), nil
				}
				// The id as a client in the pane spells it.
				panes <- c.Env["ADMIRAL_PANE"] + "@" + pipeproto.Socket
				p.wait()
				return p, nil
			}
			released := false
			t.Cleanup(h.Close)
			t.Cleanup(func() {
				if !released {
					close(p.release)
				}
			})
			w := attach(t, h)
			w.send(`{"id":1,"op":"start_session","spec":{"name":"a","argv":["slow"]}}`)
			pane := <-panes
			<-p.entered
			w.send(`{"id":2,` + kill(pane) + `}`)
			// The host reads in order, so once this is answered it has read the kill.
			w.send(`{"id":3,"op":"start_session","spec":{"name":"b","argv":["quick"]}}`)
			answers, _ := w.until(3)
			if early, answered := answers[2]; answered {
				t.Fatalf("the kill was answered before the pane had started: %+v", early.Error)
			}
			close(p.release)
			released = true
			for len(answers) < 2 {
				a := w.next()
				answers[a.ID] = a
			}
			for id, a := range answers {
				if a.Error != nil {
					t.Errorf("request %d: %s", id, a.Error.Message)
				}
			}
			<-p.ended
		})
	}
}
