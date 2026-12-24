// What the host core and the pipe client do together beyond the conformance suite: sync, drops, frame limits and one server's fleets.
package conptyhost_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

func within(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), deadline)
	t.Cleanup(cancel)
	return ctx
}

// running runs the watcher until the test ends and waits for its first read.
func running(t *testing.T, ctx context.Context, h sessionhost.SessionHost) sessionhost.SessionHost {
	t.Helper()
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); h.Run(runCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-h.Ready():
	case <-ctx.Done():
		t.Fatal("the host was not ready by the deadline")
	}
	return h
}

// start starts an anchored session whose program runs until the host ends it.
func start(t *testing.T, ctx context.Context, h sessionhost.SessionHost, bot, name string) {
	t.Helper()
	_, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: name, Dir: t.TempDir(), Argv: []string{bot, filepath.Join(t.TempDir(), "gate")}, Anchor: true})
	if err != nil {
		t.Fatalf("StartSession(%q): %v", name, err)
	}
}

func setOption(t *testing.T, ctx context.Context, h sessionhost.SessionHost, session, name, value string) {
	t.Helper()
	if err := h.SetOptions(ctx, sessionhost.SessionTarget(session), []sessionhost.Option{{Name: name, Value: value}}); err != nil {
		t.Fatalf("SetOptions(%s, %s): %v", session, name, err)
	}
}

func row(h sessionhost.SessionHost, name string) (sessionhost.Session, bool) {
	all, _ := h.Snapshot()
	for _, s := range all {
		if s.Name == name {
			return s, true
		}
	}
	return sessionhost.Session{}, false
}

func await(t *testing.T, ctx context.Context, events <-chan sessionhost.Event, what string, match func(sessionhost.Event) bool) {
	t.Helper()
	for {
		select {
		case e := <-events:
			if match(e) {
				return
			}
		case <-ctx.Done():
			t.Fatalf("no %s by the deadline", what)
		}
	}
}

func titled(value string) func(sessionhost.Event) bool {
	return func(e sessionhost.Event) bool {
		return e.Kind == sessionhost.OptionChanged && e.Option == "title" && e.Value == value
	}
}

func rawFrame(c io.Reader) ([]byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		return nil, err
	}
	frame := append(head[:], make([]byte, binary.BigEndian.Uint32(head[:4]))...)
	_, err := io.ReadFull(c, frame[5:])
	return frame, err
}

// gather is a relay that, once held, keeps the host's frames back until the one that says synced, then sends them in one burst.
type gather struct {
	mu   sync.Mutex
	held bool
}

func (g *gather) hold() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.held = true
}

func (g *gather) holding(synced bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if synced {
		g.held = false
	}
	return g.held
}

func (g *gather) dial(t *testing.T, s *serving) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		host, err := s.dial(ctx)
		if err != nil {
			return nil, err
		}
		client, relay := net.Pipe()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); defer host.Close(); _, _ = io.Copy(host, relay) }()
		go func() {
			defer wg.Done()
			defer relay.Close()
			// The host is read on while frames are held, so it is never left blocked.
			var burst []byte
			for {
				frame, err := rawFrame(host)
				if err != nil {
					return
				}
				burst = append(burst, frame...)
				if g.holding(bytes.Contains(frame[5:], []byte("synced"))) {
					continue
				}
				if _, err := relay.Write(burst); err != nil {
					return
				}
				burst = nil
			}
		}()
		t.Cleanup(func() { _ = client.Close(); _ = host.Close(); wg.Wait() })
		return client, nil
	}
}

func TestSyncReturnsOnlyAfterTheEventsOfAnotherConnectionsWrites(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	s, g := newServing(t), &gather{}
	watcher := running(t, ctx, client(t, g.dial(t, s)))
	writer := client(t, s.dial)
	start(t, ctx, writer, bot, "ship")
	if err := watcher.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	events, cancel := watcher.Subscribe()
	defer cancel()

	g.hold()
	for i := range 20 {
		setOption(t, ctx, writer, "ship", "title", strconv.Itoa(i))
	}
	if err := watcher.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got, ok := row(watcher, "ship"); !ok || got.Options["title"] != "19" {
		t.Errorf("the snapshot after Sync has title %q (session there: %v), want 19", got.Options["title"], ok)
	}
	for {
		select {
		case e := <-events:
			if titled("19")(e) {
				return
			}
		default:
			t.Fatal("Sync returned before the last write's event reached the subscriber")
		}
	}
}

func TestTheHostPutsSyncedAfterEveryEventCausedSoFar(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	s := newServing(t)
	writer := client(t, s.dial)
	start(t, ctx, writer, bot, "ship")

	conn, err := s.dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	end, _ := ctx.Deadline()
	if err := conn.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	send := func(body string) {
		t.Helper()
		frame := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
		if _, err := conn.Write(append(append(frame, 'J'), body...)); err != nil {
			t.Fatalf("sending %s: %v", body, err)
		}
	}
	next := func() []byte {
		t.Helper()
		frame, err := rawFrame(conn)
		if err != nil {
			t.Fatalf("no frame: %v", err)
		}
		return frame[5:]
	}
	send(`{"op":"hello","protocol":1,"version":"server-version"}`)
	next()
	send(`{"id":1,"op":"subscribe"}`)
	next() // the subscription is in place before the writes

	for i := range 20 {
		setOption(t, ctx, writer, "ship", "title", fmt.Sprintf("fake-mark-%d", i))
	}
	// Nothing is read until the host has taken sync, so every event is still waiting when it answers.
	send(`{"id":2,"op":"sync"}`)
	send(`{"id":3,"op":"no_such_op"}`)
	seen := false
	for {
		body := next()
		var m struct {
			ID    *uint64 `json:"id"`
			Error any     `json:"error"`
		}
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("a frame is not JSON: %v: %s", err, body)
		}
		if m.Error != nil && (m.ID == nil || *m.ID != 3) {
			t.Fatalf("the host refused: %s", body)
		}
		seen = seen || bytes.Contains(body, []byte("fake-mark-19"))
		if m.ID != nil && *m.ID == 2 {
			break
		}
	}
	if !seen {
		t.Error("synced came before the last write's event")
	}
}

func TestADroppedConnectionIsResetThenResumedWithTheSessionsStillThere(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	s := newServing(t)
	h := running(t, ctx, client(t, s.dial))
	start(t, ctx, h, bot, "ship")
	if err := h.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	events, cancel := h.Subscribe()
	defer cancel()

	s.drop()
	await(t, ctx, events, "Reset", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Reset })
	await(t, ctx, events, "Resumed", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Resumed })
	if _, ok := row(h, "ship"); !ok {
		t.Error("the session of a host that lived on is gone from the snapshot")
	}
}

// stall holds every read of its connections while shut, as a server that stops reading does.
type stall struct {
	mu   sync.Mutex
	shut chan struct{}
}

func (s *stall) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shut = make(chan struct{})
}

func (s *stall) open() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shut != nil {
		close(s.shut)
		s.shut = nil
	}
}

type stalledConn struct {
	net.Conn
	s *stall
}

func (c stalledConn) Read(p []byte) (int, error) {
	c.s.mu.Lock()
	shut := c.s.shut
	c.s.mu.Unlock()
	if shut != nil {
		<-shut
	}
	return c.Conn.Read(p)
}

func TestASubscriberThatStopsReadingBlocksNoWriterAndCatchesUp(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	s, gate := newServing(t), &stall{}
	watcher := client(t, func(ctx context.Context) (net.Conn, error) {
		c, err := s.dial(ctx)
		return stalledConn{c, gate}, err
	})
	t.Cleanup(gate.open)
	running(t, ctx, watcher)
	writer := client(t, s.dial)
	start(t, ctx, writer, bot, "ship")
	start(t, ctx, writer, bot, "doomed")
	if err := watcher.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	events, cancel := watcher.Subscribe()
	defer cancel()

	gate.close()
	for i := range 5000 {
		setOption(t, ctx, writer, "ship", "title", strconv.Itoa(i))
	}
	start(t, ctx, writer, bot, "late")
	if err := writer.KillSession(ctx, "doomed"); err != nil {
		t.Fatalf("KillSession: %v", err)
	}
	gate.open()

	if err := watcher.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	got, _ := row(watcher, "ship")
	_, late := row(watcher, "late")
	_, doomed := row(watcher, "doomed")
	if got.Options["title"] != "4999" || !late || doomed {
		t.Errorf("after reading again: title %q, late there %v, doomed there %v; want 4999, true, false", got.Options["title"], late, doomed)
	}
	await(t, ctx, events, "Lagged", func(e sessionhost.Event) bool { return e.Kind == sessionhost.Lagged })
}

func TestStartingATakenNameIsErrSessionExists(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	h := client(t, newServing(t).dial)
	start(t, ctx, h, bot, "ship")
	_, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{bot, filepath.Join(t.TempDir(), "gate")}})
	if !errors.Is(err, sessionhost.ErrSessionExists) {
		t.Errorf("StartSession of a taken name = %v, want ErrSessionExists", err)
	}
}

func TestARequestOverAFrameIsALimitErrorAndStartsNothing(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	h := running(t, ctx, client(t, newServing(t).dial))
	spec := sessionhost.SessionSpec{Name: "huge", Dir: t.TempDir(), Argv: []string{bot, filepath.Join(t.TempDir(), "gate")}}
	for i := range 100 {
		spec.Options = append(spec.Options, [2]string{"big" + strconv.Itoa(i), strings.Repeat("x", 14000)})
	}
	_, err := h.StartSession(ctx, spec)
	var limit *sessionhost.LimitError
	if !errors.As(err, &limit) {
		t.Errorf("StartSession with a request over 1 MiB = %v, want a *LimitError", err)
	}
	if err := h.SyncSession(ctx, "huge"); !errors.Is(err, sessionhost.ErrNoSession) {
		t.Errorf("SyncSession after it = %v, want ErrNoSession", err)
	}
}

// wideValue is near the most one write of an option carries, so about a hundred of them pass 1 MiB.
const wideValue = 11500

func TestAReplyOverAFrameFailsOnlyItsOwnCall(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	h := client(t, newServing(t).dial)
	start(t, ctx, h, bot, "ship")
	var names []string
	for i := range 100 {
		names = append(names, "big"+strconv.Itoa(i))
		setOption(t, ctx, h, "ship", names[i], strings.Repeat("x", wideValue))
	}
	_, err := h.ReadOptions(ctx, sessionhost.SessionTarget("ship"), names)
	if err == nil || errors.Is(err, sessionhost.ErrHostUnavailable) || ctx.Err() != nil {
		t.Errorf("a reply over 1 MiB = %v, want an error that is not a lost host", err)
	}
	if got, err := h.ReadOptions(ctx, sessionhost.SessionTarget("ship"), names[:1]); err != nil || len(got[names[0]]) != wideValue {
		t.Errorf("the next call read %d bytes, %v; want %d", len(got[names[0]]), err, wideValue)
	}
}

func TestASnapshotOverAFrameStillReachesANewServer(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	s := newServing(t)
	writer := client(t, s.dial)
	// Options the snapshot carries, over 1 MiB of them in all.
	options := []string{"title", "url", "link", "issues", "panel", "resources", "prs", "reviewing", "skill", "source",
		"order", "branch", "model", "round", "via", "scout", "commitment", "routine", "drafting", "dir"}
	names := []string{"a", "b", "c", "d", "e", "f"}
	for _, name := range names {
		start(t, ctx, writer, bot, name)
		for _, o := range options {
			setOption(t, ctx, writer, name, o, strings.Repeat(name, wideValue))
		}
	}
	server := running(t, ctx, client(t, s.dial))
	for _, name := range names {
		if got, ok := row(server, name); !ok || got.Options["dir"] != strings.Repeat(name, wideValue) {
			t.Errorf("session %q: there %v, with %d bytes of dir; want %d", name, ok, len(got.Options["dir"]), wideValue)
		}
	}
}

func TestSessionsOverAFrameAreReadWhole(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	h := client(t, newServing(t).dial)
	// Over 1 MiB of options in all.
	options := []string{"title", "url", "link", "issues", "panel", "resources", "prs", "reviewing", "skill", "source",
		"order", "branch", "model", "round", "via", "scout", "commitment", "routine", "drafting", "dir"}
	names := []string{"a", "b", "c", "d", "e", "f"}
	for _, name := range names {
		start(t, ctx, h, bot, name)
		for _, o := range options {
			setOption(t, ctx, h, name, o, strings.Repeat(name, wideValue))
		}
	}
	all, err := h.ReadSessions(ctx)
	if err != nil {
		t.Fatalf("ReadSessions: %v", err)
	}
	got := map[string]string{}
	for _, s := range all {
		got[s.Name] = s.Options["dir"]
	}
	for _, name := range names {
		if got[name] != strings.Repeat(name, wideValue) {
			t.Errorf("session %q read with %d bytes of dir, want %d", name, len(got[name]), wideValue)
		}
	}
}

func TestAOneServerHostAnswersForEveryFleet(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	h := client(t, newServing(t).dial)
	if h.Known() || h.StationKnown() || h.ReadAll() || h.ReadFor("alpha") {
		t.Error("a host that has not read claims to know its sessions")
	}
	running(t, ctx, h)
	if err := h.EnsureFleet(ctx, "alpha"); err != nil {
		t.Errorf("EnsureFleet: %v", err)
	}
	if !h.Known() || !h.StationKnown() || !h.ReadAll() || !h.ReadFor("alpha") || !h.ReadFor("") {
		t.Errorf("Known %v, StationKnown %v, ReadAll %v, ReadFor(alpha) %v; want all true", h.Known(), h.StationKnown(), h.ReadAll(), h.ReadFor("alpha"))
	}
	if err := h.AwaitRead(ctx, "alpha"); err != nil {
		t.Errorf("AwaitRead: %v", err)
	}
	start(t, ctx, h, bot, "ship")
	if err := h.SyncSession(ctx, "ship"); err != nil {
		t.Errorf("SyncSession: %v", err)
	}
	got, ok := row(h, "ship")
	if !ok {
		t.Fatal("the snapshot lacks the session after SyncSession")
	}
	if err := h.SyncSocket(ctx, got.Socket); err != nil {
		t.Errorf("SyncSocket: %v", err)
	}
	if err := h.SyncSession(ctx, "nobody"); !errors.Is(err, sessionhost.ErrNoSession) {
		t.Errorf("SyncSession of no session = %v, want ErrNoSession", err)
	}
	if h.TakeLate("ship") {
		t.Error("TakeLate = true with one server")
	}
	if u := h.Unreadable(); len(u) != 0 {
		t.Errorf("Unreadable = %v, want none", u)
	}
}
