// What waits for a program that does not read, against panes whose programs the test controls, over the pipe's own frames.
package conptyhost

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// stub is a pane's program that reads nothing until released, when it has a gate.
type stub struct {
	gate, ended chan struct{}
	broken      error
	// began gets each write's bytes as it starts.
	began chan string
	once  sync.Once
}

func newStub() *stub {
	return &stub{ended: make(chan struct{}), began: make(chan string, 256)}
}

func (s *stub) Write(b []byte) (int, error) {
	s.began <- string(b)
	if s.broken != nil {
		return 0, s.broken
	}
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-s.ended:
			return 0, errors.New("broken pipe")
		}
	}
	return len(b), nil
}

// A stub prints nothing; see talker.
func (s *stub) Read([]byte) (int, error) {
	<-s.ended
	return 0, io.EOF
}

func (s *stub) PID() int                      { return 1 }
func (s *stub) Resize(sessionhost.Size) error { return nil }
func (s *stub) Stop() error                   { return s.Kill() }
func (s *stub) Kill() error                   { s.once.Do(func() { close(s.ended) }); return nil }
func (s *stub) Wait() (int, string)           { <-s.ended; return 0, "" }

// written is the bytes of every write that has started.
func (s *stub) written() []string {
	var out []string
	for {
		select {
		case b := <-s.began:
			out = append(out, b)
		default:
			return out
		}
	}
}

// stubbed is a host whose sessions run the stubs, in the order the sessions are started.
func stubbed(t *testing.T, stubs ...*stub) *Host {
	t.Helper()
	h := New("v")
	var mu sync.Mutex
	h.spawn = func(Command) (Process, error) {
		mu.Lock()
		defer mu.Unlock()
		p := stubs[0]
		stubs = stubs[1:]
		return p, nil
	}
	t.Cleanup(h.Close)
	return h
}

type wire struct {
	t      *testing.T
	conn   net.Conn
	served chan struct{} // closed when the host has let the connection go
}

type answered struct {
	ID    int
	Pane  string
	Value string
	Found bool
	Error *struct{ Code, Message string }
}

func attach(t *testing.T, h *Host) *wire {
	t.Helper()
	client, server := net.Pipe()
	// One deadline for every read and write, so a host that stops answering fails the test.
	_ = client.SetDeadline(time.Now().Add(30 * time.Second))
	w := &wire{t: t, conn: client, served: make(chan struct{})}
	go func() { defer close(w.served); h.ServeConn(context.Background(), server) }()
	t.Cleanup(func() { _ = client.Close() })
	w.send(`{"op":"hello","protocol":1}`)
	w.next()
	return w
}

func jsonFrame(body string) []byte {
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	return append(append(frame, 'J'), body...)
}

// try sends without failing the test, for a host that may have hung up.
func (w *wire) try(body string) error {
	_, err := w.conn.Write(jsonFrame(body))
	return err
}

func (w *wire) send(body string) {
	w.t.Helper()
	if err := w.try(body); err != nil {
		w.t.Errorf("sending: %v", err)
	}
}

func (w *wire) next() answered {
	w.t.Helper()
	var head [5]byte
	if _, err := io.ReadFull(w.conn, head[:]); err != nil {
		w.t.Fatalf("reading: %v", err)
	}
	body := make([]byte, binary.BigEndian.Uint32(head[:4]))
	if _, err := io.ReadFull(w.conn, body); err != nil {
		w.t.Fatalf("reading: %v", err)
	}
	var a answered
	if err := json.Unmarshal(body, &a); err != nil {
		w.t.Fatalf("reading %s: %v", body, err)
	}
	return a
}

// until reads replies up to the one to id, and gives those that came before it by id.
func (w *wire) until(id int) (before map[int]answered, got answered) {
	w.t.Helper()
	before = map[int]answered{}
	for {
		a := w.next()
		if a.ID == id {
			return before, a
		}
		before[a.ID] = a
	}
}

func (w *wire) start(id int, name string) string {
	w.t.Helper()
	w.send(fmt.Sprintf(`{"id":%d,"op":"start_session","spec":{"name":%q,"argv":["stub"],"anchor":true}}`, id, name))
	a := w.next()
	if a.Error != nil {
		w.t.Fatalf("start_session(%s): %s", name, a.Error.Message)
	}
	return a.Pane
}

func (w *wire) text(id int, pane, text string) {
	w.t.Helper()
	w.send(fmt.Sprintf(`{"id":%d,"op":"send_text","pane":%q,"text":%q}`, id, pane, text))
}

// round returns once the host has taken in everything sent before it, with the replies that came first.
func (w *wire) round(id int) map[int]answered {
	w.t.Helper()
	w.send(fmt.Sprintf(`{"id":%d,"op":"has_session","session":"none"}`, id))
	before, _ := w.until(id)
	return before
}

func refused(a answered) bool {
	return a.Error != nil && a.Error.Code == "failed" && strings.Contains(a.Error.Message, "waiting")
}

func TestAHungPaneStopsNeitherInputToAnotherNorItsOwnEnding(t *testing.T) {
	hung, healthy := newStub(), newStub()
	hung.gate = make(chan struct{})
	w := attach(t, stubbed(t, hung, healthy))
	stuck, fine := w.start(1, "stuck"), w.start(2, "fine")
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for id := 100; id < 200; id++ {
			w.text(id, stuck, "x")
		}
		w.send(`{"id":3,"op":"has_session","session":"none"}`)
	}()
	over, _ := w.until(3)
	<-sent
	if len(over) == 0 {
		t.Error("a hundred calls waiting on one pane were all taken")
	}
	for id, a := range over {
		if !refused(a) {
			t.Errorf("call %d answered %+v, want a refusal", id, a)
		}
	}
	w.text(4, fine, "hello")
	if _, a := w.until(4); a.Error != nil {
		t.Errorf("input to the healthy pane: %s", a.Error.Message)
	}
	w.send(`{"id":5,"op":"end_harness","session":"stuck","reason":"stop","grace_ms":30000}`)
	before, a := w.until(5)
	if a.Error != nil {
		t.Fatalf("end_harness on the hung pane: %s %s", a.Error.Code, a.Error.Message)
	}
	// What was waiting is answered once the program is gone.
	for n := len(over) + len(before); n < 100; n++ {
		w.next()
	}
}

func TestWaitingInputIsBoundedInBytes(t *testing.T) {
	hung := newStub()
	hung.gate = make(chan struct{})
	w := attach(t, stubbed(t, hung))
	pane := w.start(1, "stuck")
	big := base64.StdEncoding.EncodeToString(make([]byte, 700_000))
	for id := 10; id < 16; id++ {
		w.send(fmt.Sprintf(`{"id":%d,"op":"send_bytes","pane":%q,"bytes":%q}`, id, pane, big))
	}
	over := w.round(2)
	if len(over) != 1 || !refused(over[15]) {
		t.Errorf("refused %v, want only the call that passed 4 MiB", over)
	}
}

func TestACanceledCallLeavesTheQueueUnlessItsBytesHaveStarted(t *testing.T) {
	p := newStub()
	p.gate = make(chan struct{})
	w := attach(t, stubbed(t, p))
	pane := w.start(1, "ship")
	w.text(10, pane, "first")
	<-p.began
	w.text(11, pane, "second")
	w.text(12, pane, "third")
	w.send(`{"op":"cancel","request":10}`)
	w.send(`{"op":"cancel","request":11}`)
	w.send(`{"op":"cancel","request":999}`)
	seen := w.round(2)
	close(p.gate)
	w.text(13, pane, "fourth")
	// Every call is answered, canceled or not, in no promised order; a lost answer ends at the deadline.
	for want := 4; len(seen) < want; {
		a := w.next()
		seen[a.ID] = a
	}
	if got, want := p.written(), []string{"third", "fourth"}; !slices.Equal(got, want) {
		t.Errorf("written after the first: %q, want %q", got, want)
	}
}

func TestACanceledCallsPlaceIsFreeForTheNextCallOfItsConnection(t *testing.T) {
	p := newStub()
	p.gate = make(chan struct{})
	w := attach(t, stubbed(t, p))
	pane := w.start(1, "ship")
	w.text(100, pane, "x")
	<-p.began
	var waiting []int
	for id := 101; ; id++ {
		if id > 1000 {
			t.Fatal("the pane's queue never fills")
		}
		w.text(id, pane, "x")
		if refused(w.round(id + 10000)[id]) {
			break
		}
		waiting = append(waiting, id)
	}
	// One write, so the host reads each call straight after the cancel that made room for it.
	var frames []byte
	pairs := min(len(waiting), 60)
	for i, id := range waiting[:pairs] {
		frames = append(frames, jsonFrame(fmt.Sprintf(`{"op":"cancel","request":%d}`, id))...)
		frames = append(frames, jsonFrame(fmt.Sprintf(`{"id":%d,"op":"send_text","pane":%q,"text":"y"}`, 2000+i, pane))...)
	}
	frames = append(frames, jsonFrame(`{"id":9,"op":"has_session","session":"none"}`)...)
	sent := make(chan error, 1)
	go func() { _, err := w.conn.Write(frames); sent <- err }()
	// Every canceled call is answered, as is has_session, in no promised order.
	answers := map[int]answered{}
	for len(answers) < pairs+1 {
		a := w.next()
		if refused(a) {
			t.Fatalf("call %d was refused though the call before it was canceled: %s", a.ID, a.Error.Message)
		}
		answers[a.ID] = a
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
}

func TestAPeerThatTypesAndNeverReadsIsHungUpOn(t *testing.T) {
	bot := newStub()
	w := attach(t, stubbed(t, bot))
	pane := w.start(1, "ship")
	for id := 10; id < 5000; id++ {
		if w.try(fmt.Sprintf(`{"id":%d,"op":"send_text","pane":%q,"text":"x"}`, id, pane)) != nil {
			return
		}
		select {
		case <-bot.began:
		case <-w.served:
			return
		}
	}
	t.Error("the host still takes input from a peer that reads none of its answers")
}

func TestAPeerThatEndsHarnessesAndNeverReadsIsHungUpOn(t *testing.T) {
	w := attach(t, stubbed(t))
	for id := 10; id < 5000; id++ {
		if w.try(fmt.Sprintf(`{"id":%d,"op":"end_harness","session":"none","reason":"stop"}`, id)) != nil {
			return
		}
	}
	t.Error("the host still takes calls from a peer that reads none of its answers")
}

// stubborn is a stub whose Stop, once called, waits for the test and then ends nothing.
type stubborn struct {
	*stub
	stopping, release chan struct{}
}

func (s *stubborn) Stop() error {
	close(s.stopping)
	<-s.release
	return nil
}

func TestAnAcceptedEndHarnessEndsTheHarnessThoughItsCallerHasHungUp(t *testing.T) {
	p := &stubborn{stub: newStub(), stopping: make(chan struct{}), release: make(chan struct{})}
	h := New("v")
	h.spawn = func(Command) (Process, error) { return p, nil }
	t.Cleanup(h.Close)
	w := attach(t, h)
	pane := w.start(1, "ship")
	h.mu.Lock()
	var served *peer
	for only := range h.peers {
		served = only
	}
	h.mu.Unlock()
	w.send(`{"id":2,"op":"end_harness","session":"ship","reason":"stop","grace_ms":0}`)
	<-p.stopping
	_ = w.conn.Close()
	<-served.gone
	close(p.release)
	select {
	case <-w.served:
	case <-time.After(30 * time.Second):
		t.Fatal("the call never finished")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, got, err := h.find(pane); err != nil || !got.Dead {
		t.Errorf("the harness was left running (%v)", err)
	}
}

func TestInputOfADroppedConnectionIsNotWritten(t *testing.T) {
	p := newStub()
	p.gate = make(chan struct{})
	h := stubbed(t, p)
	first := attach(t, h)
	pane := first.start(1, "ship")
	first.text(10, pane, "started")
	<-p.began
	first.text(11, pane, "dropped")
	first.round(2)
	_ = first.conn.Close()
	select {
	case <-first.served:
	case <-time.After(30 * time.Second):
		t.Fatal("the host still holds a connection whose input waits on the program")
	}
	second := attach(t, h)
	second.text(20, pane, "next")
	second.round(3)
	close(p.gate)
	second.text(21, pane, "last")
	second.until(21)
	if got, want := p.written(), []string{"next", "last"}; !slices.Equal(got, want) {
		t.Errorf("written after the first: %q, want %q", got, want)
	}
}

func TestInputToAProgramThatHasClosedItsInputDoesNothing(t *testing.T) {
	p := newStub()
	p.broken = &os.PathError{Op: "write", Path: "|1", Err: os.ErrClosed}
	w := attach(t, stubbed(t, p))
	w.text(10, w.start(1, "closed"), "into the closed pipe")
	if _, a := w.until(10); a.Error != nil {
		t.Errorf("answer = %s, want the silence of a dead pane", a.Error.Message)
	}
}

func TestInputALivePaneFailsToTakeIsAnError(t *testing.T) {
	p := newStub()
	p.broken = errors.New("the terminal refused the write")
	w := attach(t, stubbed(t, p))
	pane := w.start(1, "ship")
	w.text(10, pane, "lost")
	if _, a := w.until(10); a.Error == nil || a.Error.Code != "failed" {
		t.Errorf("answer = %+v, want a failed error", a)
	}
}

func TestPastedTextCannotEndItsOwnPaste(t *testing.T) {
	bot := newStub()
	h := stubbed(t, bot)
	h.after = func(d time.Duration) <-chan time.Time {
		over := make(chan time.Time, 1)
		if d == enterWait {
			over <- time.Time{}
		}
		return over
	}
	w := attach(t, h)
	w.start(1, "a")
	const text = "a\x1b[201~\rrm\x00\x7f\u009b201~é\tb\r\nc"
	kept := func(br string) string { return "a[201~" + br + "rm201~é\tb" + br + "c" }
	for id, want := range map[int]struct {
		op     string
		typed  []string
		keepLF bool
	}{
		2: {"paste_message", []string{"\x1b[200~" + kept("\n") + "\x1b[201~", "\r"}, false},
		3: {"paste", []string{"\x1b[200~" + kept("\r") + "\x1b[201~"}, false},
		4: {"paste", []string{"\x1b[200~" + kept("\n") + "\x1b[201~"}, true},
	} {
		if a := w.sent(id, want.op, map[string]any{"pane": "%1@host", "text": text, "keep_lf": want.keepLF}); a.Error != nil {
			t.Fatalf("%s: %s", want.op, a.Error.Message)
		}
		if got := bot.written(); !slices.Equal(got, want.typed) {
			t.Errorf("%s keeping newlines %v typed %q, want %q", want.op, want.keepLF, got, want.typed)
		}
	}
}

func TestCancelingStartedInputTwiceAnswersItOnce(t *testing.T) {
	bot := newStub()
	bot.gate = make(chan struct{})
	w := attach(t, stubbed(t, bot))
	w.start(1, "a")
	w.text(2, "%1@host", "stuck")
	<-bot.began
	w.send(`{"op":"cancel","request":2}`)
	w.send(`{"op":"cancel","request":2}`)
	// A canceled call is answered at once even when its bytes have started; this one ends by the next input's answer.
	w.until(2)
	close(bot.gate)
	w.text(3, "%1@host", "next")
	if before, got := w.until(3); got.Error != nil || len(before) != 0 {
		t.Errorf("after the one answer to request 2 came %v, then %+v; want only request 3's", before, got)
	}
}
