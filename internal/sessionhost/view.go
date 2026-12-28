package sessionhost

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// View is one viewer's hold on a pane: the pane counts as focused while at least one is open.
type View interface {
	Snapshot() PaneSnapshot
	Output() <-chan []byte // from exactly where the snapshot ends; closes after Done or Leave
	Sized() <-chan Size    // holds the latest size not yet taken
	Done() <-chan struct{} // closes when the pane's window is gone; a dead pane kept on screen is not gone
	Leave()                // calling again does nothing
}

// Screen and Scrollback are styled rows joined by "\n"; Scrollback is bounded, and empty in the alternate screen.
type PaneSnapshot struct {
	Screen, Scrollback string
	Cursor             Cursor
	Size               Size
	Modes              Modes
	// Set when the host answers the programs' terminal queries, so a browser's terminal must not.
	AnswersQueries bool
}

type Cursor struct {
	X, Y    int
	Visible bool
}

type Modes struct {
	Alternate, ApplicationCursor, BracketedPaste, Mouse, Focus bool
}

const scrollbackLines = 2000

// joins holds the control client each joined session shares.
type joins struct {
	tmux    string
	mu      sync.Mutex
	clients map[sessionKey]*sessionClient
}

type sessionKey struct{ socket, session string }

func newJoins(tmux string) *joins {
	return &joins{tmux: tmux, clients: map[sessionKey]*sessionClient{}}
}

type sessionClient struct {
	key  sessionKey
	refs int // under joins.mu

	mu     sync.Mutex
	client *tmuxClient
	views  map[*tmuxView]bool
}

// take gives the client attached to the session, attaching one when no View holds it.
func (j *joins) take(key sessionKey, name string) (*sessionClient, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if sc := j.live(key); sc != nil {
		return sc, nil
	}
	sc := &sessionClient{key: key, refs: 1, views: map[*tmuxView]bool{}}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	// ignore-size keeps this client from ever voting on a window's size, so joining resizes nothing and caps no Resize.
	client, err := attachControl(j.tmux, key.socket, sessionTarget(name), sc.notify, "-f", "ignore-size")
	if err != nil {
		return nil, err
	}
	sc.client = client
	j.clients[key] = sc
	go func() {
		<-client.Done()
		for _, v := range sc.open() {
			v.end()
		}
	}()
	return sc, nil
}

// j.mu must be held. A client that has ended is not shared: its session, or its server, went away.
func (j *joins) live(key sessionKey) *sessionClient {
	sc := j.clients[key]
	if sc == nil {
		return nil
	}
	select {
	case <-sc.client.Done():
		return nil
	default:
	}
	sc.refs++
	return sc
}

func (j *joins) release(sc *sessionClient) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if sc.refs--; sc.refs > 0 {
		return
	}
	if j.clients[sc.key] == sc {
		delete(j.clients, sc.key)
	}
	sc.client.Close()
}

func (sc *sessionClient) open() []*tmuxView {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	out := make([]*tmuxView, 0, len(sc.views))
	for v := range sc.views {
		out = append(out, v)
	}
	return out
}

// notify runs on the client's reader, so it never blocks.
func (sc *sessionClient) notify(line string) {
	kind, rest, _ := strings.Cut(line, " ")
	first, data, _ := strings.Cut(rest, " ")
	switch kind {
	case "%output":
		var payload []byte
		for _, v := range sc.open() {
			if v.key.pane != first {
				continue
			}
			if payload == nil {
				payload = decodeOutput(data)
			}
			v.push(payload)
		}
	case "%window-close", "%unlinked-window-close":
		for _, v := range sc.open() {
			if v.window == first {
				v.end()
			}
		}
	case "%layout-change":
		for _, v := range sc.open() {
			if v.window == first {
				sc.resized(v)
			}
		}
	}
}

func (sc *sessionClient) resized(v *tmuxView) {
	sc.mu.Lock()
	client := sc.client
	sc.mu.Unlock()
	var b tmuxBatch
	at := b.PaneSize(v.key.pane)
	client.Do(b, func(out [][]string, errs []error) {
		if errs[at] == nil && len(out[at]) == 1 {
			if cols, rows, ok := parseSize(out[at][0]); ok {
				v.resize(Size{cols, rows})
				return
			}
		}
		v.end() // the pane left a window that stayed
	})
}

// decodeOutput undoes the octal escapes of a %output line.
func decodeOutput(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOctal(s[i+1]) && isOctal(s[i+2]) && isOctal(s[i+3]) {
			out = append(out, (s[i+1]-'0')<<6|(s[i+2]-'0')<<3|(s[i+3]-'0'))
			i += 3
			continue
		}
		out = append(out, s[i])
	}
	return out
}

func isOctal(c byte) bool { return c >= '0' && c <= '7' }

type tmuxView struct {
	key    paneKey
	window string
	snap   PaneSnapshot
	state  paneState

	output chan []byte
	sized  chan Size
	done   chan struct{}
	left   chan struct{}
	more   chan struct{}

	mu    sync.Mutex
	queue [][]byte // unbounded, so a slow viewer never stalls the reader the other Views share
	ended bool
	size  Size

	once  sync.Once
	leave func()
}

func newView(key paneKey, window string) *tmuxView {
	return &tmuxView{key: key, window: window, output: make(chan []byte), sized: make(chan Size, 1),
		done: make(chan struct{}), left: make(chan struct{}), more: make(chan struct{}, 1)}
}

func (v *tmuxView) Snapshot() PaneSnapshot { return v.snap }
func (v *tmuxView) Output() <-chan []byte  { return v.output }
func (v *tmuxView) Sized() <-chan Size     { return v.sized }
func (v *tmuxView) Done() <-chan struct{}  { return v.done }
func (v *tmuxView) Leave()                 { v.once.Do(v.leave) }

func (v *tmuxView) wake() {
	select {
	case v.more <- struct{}{}:
	default:
	}
}

func (v *tmuxView) push(b []byte) {
	v.mu.Lock()
	if !v.ended {
		v.queue = append(v.queue, b)
	}
	v.mu.Unlock()
	v.wake()
}

func (v *tmuxView) end() {
	v.mu.Lock()
	if !v.ended {
		v.ended = true
		close(v.done)
	}
	v.mu.Unlock()
	v.wake()
}

func (v *tmuxView) resize(size Size) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if size == v.size {
		return
	}
	v.size = size
	select {
	case <-v.sized:
	default:
	}
	v.sized <- size
}

func (v *tmuxView) pump() {
	defer close(v.output)
	for {
		v.mu.Lock()
		queue, ended := v.queue, v.ended
		v.queue = nil
		v.mu.Unlock()
		for _, b := range queue {
			select {
			case v.output <- b:
			case <-v.left:
				return
			}
		}
		if len(queue) > 0 {
			continue
		}
		if ended {
			return
		}
		select {
		case <-v.more:
		case <-v.left:
			return
		}
	}
}

// The View registers in the snapshot reply's callback, so no output is missed or repeated between them.
func (sc *sessionClient) start(ctx context.Context, v *tmuxView) error {
	pane := v.key.pane
	var b tmuxBatch
	mode := b.Mode(pane)
	state := b.PaneState(pane)
	screen := b.Screen(pane)
	scrollback := b.Scrollback(pane, scrollbackLines)
	got := make(chan error, 1)
	sc.mu.Lock()
	client := sc.client
	sc.mu.Unlock()
	client.Do(b, func(out [][]string, errs []error) {
		for _, i := range []int{mode, state, screen} {
			if errs[i] != nil {
				got <- fmt.Errorf("%w: %v", ErrPaneGone, errs[i])
				return
			}
		}
		s, ok := parsePaneState(strings.Join(out[state], ""))
		f := strings.Split(strings.Join(out[mode], ""), "|")
		if !ok || s.pane != pane || len(f) != 10 {
			got <- fmt.Errorf("%w: %s", ErrPaneGone, pane)
			return
		}
		n := func(i int) int { x, _ := strconv.Atoi(f[i]); return x }
		v.state = s
		v.snap = PaneSnapshot{
			Screen: strings.Join(out[screen], "\n"),
			Cursor: Cursor{X: n(0), Y: n(1), Visible: f[2] == "1"},
			Size:   Size{n(7), n(8)},
			Modes: Modes{ApplicationCursor: f[3] == "1", Alternate: f[4] == "1", BracketedPaste: f[5] == "1",
				Mouse: f[6] == "1", Focus: s.focus},
		}
		// In the alternate screen tmux would give the normal screen's history, and with none it gives the first row.
		if !v.snap.Modes.Alternate && n(9) > 0 && errs[scrollback] == nil {
			v.snap.Scrollback = strings.Join(out[scrollback], "\n")
		}
		v.size = v.snap.Size
		sc.mu.Lock()
		select {
		case <-v.left:
		default:
			sc.views[v] = true
		}
		sc.mu.Unlock()
		got <- nil
	})
	select {
	case err := <-got:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (sc *sessionClient) drop(v *tmuxView) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	close(v.left)
	delete(sc.views, v)
}

func (h *tmuxHost) Join(ctx context.Context, id PaneID) (View, error) {
	server, socket, pane, err := h.at(ctx, id)
	if err != nil {
		return nil, err
	}
	found, err := server.display(ctx, PaneTarget(pane), "#{window_id}"+sep+"#{session_id}"+sep+"#{session_name}")
	if err != nil {
		return nil, h.whileLost(socket, err)
	}
	f := strings.SplitN(found, sep, 3)
	if len(f) != 3 {
		return nil, fmt.Errorf("sessionhost: tmux said %q of pane %s", found, pane)
	}
	sc, err := h.joins.take(sessionKey{socket, f[1]}, f[2])
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHostUnavailable, err)
	}
	v := newView(paneKey{socket, string(pane)}, f[0])
	if err := sc.start(ctx, v); err != nil {
		sc.drop(v)
		h.joins.release(sc)
		return nil, err
	}
	h.focus.join(ctx, v.key, v.state)
	unfocus := sync.OnceFunc(func() { h.focus.leave(v.key) })
	v.leave = func() {
		sc.drop(v)
		unfocus()
		h.joins.release(sc)
	}
	// A View that has ended no longer counts, left or not; not on the client's reader, which unfocus would block.
	go func() {
		select {
		case <-v.done:
			unfocus()
		case <-v.left:
		}
	}()
	go v.pump()
	return v, nil
}
