// Joins of panes whose programs the test controls: what a joiner is given, and that no joiner holds the pane up.
package conptyhost

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

const joinDeadline = 30 * time.Second

// talker is a program that prints what the test hands it, and exits apart from closing its output.
type talker struct {
	*stub
	out     chan []byte
	exited  chan struct{}
	pending []byte
}

func newTalker() *talker {
	return &talker{stub: newStub(), out: make(chan []byte), exited: make(chan struct{})}
}

func (p *talker) Read(b []byte) (int, error) {
	for len(p.pending) == 0 {
		select {
		case chunk, open := <-p.out:
			if !open {
				return 0, io.EOF
			}
			p.pending = chunk
		case <-p.ended:
			return 0, io.EOF
		}
	}
	n := copy(b, p.pending)
	p.pending = p.pending[n:]
	return n, nil
}

func (p *talker) Wait() (int, string) {
	select {
	case <-p.exited:
	case <-p.ended:
	}
	return 0, ""
}

// emit returns once the host has read b and come back for more.
func (p *talker) emit(t *testing.T, b []byte) {
	t.Helper()
	// An empty chunk is taken only by the read after the one that took b.
	for _, chunk := range [][]byte{b, nil} {
		select {
		case p.out <- chunk:
		case <-time.After(joinDeadline):
			t.Fatal("the host has stopped reading the pane")
		}
	}
}

type joining struct {
	ctx  context.Context
	host *Host
	ship sessionhost.SessionHost
	pane string
}

func (j *joining) dial(context.Context) (net.Conn, error) {
	client, server := net.Pipe()
	go j.host.ServeConn(context.Background(), server)
	return client, nil
}

// talking is a ship whose one pane runs the talker, and a client of its host.
func talking(t *testing.T, p *talker) *joining {
	t.Helper()
	h := New("v")
	h.spawn = func(Command) (Process, error) { return p, nil }
	t.Cleanup(h.Close)
	ctx, cancel := context.WithTimeout(t.Context(), joinDeadline)
	t.Cleanup(cancel)
	j := &joining{ctx: ctx, host: h, pane: attach(t, h).start(1, "ship")}
	ship, err := sessionhost.NewPipeHost(j.dial, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	j.ship = ship
	return j
}

func (j *joining) join(t *testing.T) sessionhost.View {
	t.Helper()
	v, err := j.ship.Join(j.ctx, sessionhost.PaneID(j.pane))
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	t.Cleanup(v.Leave)
	return v
}

func (j *joining) readUntil(t *testing.T, v sessionhost.View, want string) string {
	t.Helper()
	var got strings.Builder
	for !strings.Contains(got.String(), want) {
		select {
		case b, open := <-v.Output():
			if !open {
				t.Fatalf("the output closed after %q, before %q", got.String(), want)
			}
			got.Write(b)
		case <-j.ctx.Done():
			t.Fatalf("read %q and never %q", got.String(), want)
		}
	}
	return got.String()
}

func firstRow(v sessionhost.View) string {
	row, _, _ := strings.Cut(v.Snapshot().Screen, "\n")
	return strings.TrimRight(row, " ")
}

func TestAJoinInTheMiddleOfACharacterOrAnEscapeSequenceLosesNothing(t *testing.T) {
	for name, c := range map[string]struct{ before, after, shown, streamed string }{
		"a character":        {"caf\xc3", "\xa9!", "caf", "é!"},
		"an escape sequence": {"ab\x1b[3", "1mred", "ab", "\x1b[31mred"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTalker()
			j := talking(t, p)
			j.join(t).Leave()
			p.emit(t, []byte(c.before))
			v := j.join(t)
			if got := firstRow(v); got != c.shown {
				t.Fatalf("the snapshot shows %q, want %q", got, c.shown)
			}
			p.emit(t, []byte(c.after))
			// The whole of what was cut comes in the output, since the screen could not show half of it.
			j.readUntil(t, v, c.streamed)
		})
	}
}

func TestATerminalQueryDoesNotStopThePaneBeingRead(t *testing.T) {
	p := newTalker()
	j := talking(t, p)
	v := j.join(t)
	p.emit(t, []byte("\x1b[6n\x1b[c\x1b[5n\x1b]10;?\x07\x1b]11;?\x07"))
	p.emit(t, []byte("after"))
	j.readUntil(t, v, "after")
	if got := firstRow(j.join(t)); got != "after" {
		t.Errorf("a later join shows %q, want %q", got, "after")
	}
}

func TestAResizeReachesAJoinedView(t *testing.T) {
	j := talking(t, newTalker())
	v := j.join(t)
	if _, err := j.ship.Resize(j.ctx, sessionhost.PaneID(j.pane), 100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	select {
	case got := <-v.Sized():
		if got != (sessionhost.Size{Cols: 100, Rows: 30}) {
			t.Errorf("Sized gave %+v, want 100 by 30", got)
		}
	case <-j.ctx.Done():
		t.Fatal("the view was never told the new size")
	}
}

// dead returns once the client sees the ship's pane as exited.
func (j *joining) dead(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(j.ctx)
	done := make(chan struct{})
	go func() { defer close(done); j.ship.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-j.ship.Ready():
	case <-ctx.Done():
		t.Fatal("the client was not ready by the deadline")
	}
	for ctx.Err() == nil {
		if err := j.ship.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		if all, _ := j.ship.Snapshot(); len(all) == 1 && all[0].PaneDead {
			return
		}
	}
	t.Fatal("the pane never read as dead")
}

func TestWhatAProgramPrintedLastIsOnTheScreenOfItsDeadPane(t *testing.T) {
	p := newTalker()
	j := talking(t, p)
	// The program is gone before its last words are read.
	close(p.exited)
	select {
	case p.out <- []byte("last words"):
	case <-j.ctx.Done():
		t.Fatal("the host does not read the output of a program that has exited")
	}
	close(p.out)
	j.dead(t)
	if got := firstRow(j.join(t)); got != "last words" {
		t.Errorf("the dead pane shows %q, want %q", got, "last words")
	}
}

func TestAPaneReadsDeadThoughSomethingStillHoldsItsOutputOpen(t *testing.T) {
	p := newTalker()
	j := talking(t, p)
	close(p.exited)
	j.dead(t)
}

func TestASlowJoinIsClosedWithLaggedAndThePaneIsStillRead(t *testing.T) {
	p := newTalker()
	j := talking(t, p)
	slow, _ := j.dial(j.ctx)
	t.Cleanup(func() { _ = slow.Close() })
	_ = slow.SetDeadline(time.Now().Add(joinDeadline))
	// read gives the next JSON message, past any output.
	read := func() (map[string]json.RawMessage, error) {
		for {
			kind, payload, err := pipeproto.ReadFrame(slow)
			if err != nil {
				return nil, err
			}
			if kind != pipeproto.KindJSON {
				continue
			}
			var msg map[string]json.RawMessage
			return msg, json.Unmarshal(payload, &msg)
		}
	}
	for _, request := range []string{`{"op":"hello","protocol":1}`, `{"id":1,"op":"join","pane":"` + j.pane + `"}`} {
		if err := pipeproto.WriteFrame(slow, pipeproto.KindJSON, []byte(request)); err != nil {
			t.Fatal(err)
		}
		msg, err := read()
		if err != nil || msg["error"] != nil {
			t.Fatalf("%s answered %s, %v", request, msg["error"], err)
		}
	}
	// Twice the 16 MiB a join may leave unread, with nobody reading it.
	chunk := []byte(strings.Repeat(strings.Repeat("x", 62)+"\r\n", 1024))
	for range 512 {
		p.emit(t, chunk)
	}
	var last string
	for {
		msg, err := read()
		if err != nil {
			if err != io.EOF {
				t.Fatalf("the slow join was not closed: %v", err)
			}
			break
		}
		last = string(msg["event"])
	}
	if last != `"lagged"` {
		t.Errorf("the slow join ended with %q, want lagged", last)
	}
	v := j.join(t)
	p.emit(t, []byte("still read"))
	j.readUntil(t, v, "still read")
}

func TestOneTerminalQueryGetsOneAnswerHoweverManyWatch(t *testing.T) {
	p := newTalker()
	j := talking(t, p)
	j.join(t)
	j.join(t)
	p.emit(t, []byte("\x1b[6n"))
	if err := j.ship.SendBytes(j.ctx, sessionhost.PaneID(j.pane), []byte("next")); err != nil {
		t.Fatalf("SendBytes: %v", err)
	}
	if first, second := <-p.began, <-p.began; first != "\x1b[1;1R" || second != "next" {
		t.Errorf("the program was typed %q then %q, want the cursor report and then next", first, second)
	}
}

func TestABellMarksACodexBoatThatIsNotAlreadyResting(t *testing.T) {
	j := talking(t, newTalker())
	for name, c := range map[string]struct{ state, want string }{
		"running": {"", "needs_you"},
		"idle":    {sessionhost.CrewIdle, sessionhost.CrewIdle},
	} {
		boat := newTalker()
		j.host.mu.Lock()
		j.host.spawn = func(Command) (Process, error) { return boat, nil }
		j.host.mu.Unlock()
		id, err := j.ship.StartPane(j.ctx, "ship", sessionhost.PaneSpec{Name: name, Harness: "codex", Dir: t.TempDir(), Env: map[string]string{"PATH": "bin"}, Role: "builder", Command: []string{"codex"}})
		if err != nil {
			t.Fatalf("StartPane: %v", err)
		}
		if c.state != "" {
			if err := j.ship.SetOptions(j.ctx, sessionhost.PaneTarget(id), []sessionhost.Option{{Name: "state", Value: c.state}}); err != nil {
				t.Fatalf("SetOptions: %v", err)
			}
		}
		boat.emit(t, []byte("\a"))
		if got, err := j.ship.ReadOwnOption(j.ctx, id, "state"); err != nil || got != c.want {
			t.Errorf("a %s boat reads state %q, %v after a bell, want %q", name, got, err, c.want)
		}
	}
}
