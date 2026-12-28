// Package bridge is the terminal a browser opens on a ship or one of its crew boats: each visible
// browser holds a View of the pane. The messages are in docs/bridge-protocol.md.
package bridge

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

// hostTimeout bounds each thing a browser asks of the host.
const hostTimeout = 10 * time.Second

type Ships interface {
	Get(session string) (ships.Ship, bool)
	InputSeen(session string) (ships.Ship, error)
	Crew(session string) ([]sessionhost.Crew, bool)
	CrewInputSeen(session, windowID string) (sessionhost.Crew, error)
}

type Service struct {
	// Socket is the station's, whose rows are where the setup terminal shows.
	Socket string
	Ships  Ships

	// Sockets lists the servers a session is on, from the cache; nil reads Host, the station's alone.
	Sockets func(session string) []string

	// Host serves every pane; without it no bridge can be joined.
	Host sessionhost.SessionHost
	// Unavailable is why the session host cannot be readied; nil where it can.
	Unavailable error
	// Setup is optional and serves the setup terminal, watched like a ship but never listed as one.
	Setup   *SetupCommand
	setupMu sync.Mutex

	mu      sync.Mutex
	watches map[watchKey]*watch
	closing bool
}

func New(sock string, sh Ships) *Service {
	return &Service{Socket: sock, Ships: sh, watches: map[watchKey]*watch{}}
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /ws/bridge/{session}", s.serve)
	mux.HandleFunc("GET /ws/bridge/{session}/crew/{name}", s.serveCrew)
	mux.HandleFunc("GET /ws/chat/{fleet}/bridge", s.serveChat)
	mux.HandleFunc("GET /api/setup", s.serveSetupStatus)
	mux.HandleFunc("POST /api/setup", s.serveSetupStart)
}

func (s *Service) Connected(*server.Client) {}

func (s *Service) allWatches() []*watch {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]*watch, 0, len(s.watches))
	for _, w := range s.watches {
		all = append(all, w)
	}
	return all
}

// Run leaves every View before it returns, so each pane hears it is unfocused before the process ends.
func (s *Service) Run(ctx context.Context) {
	<-ctx.Done()
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	for _, w := range s.allWatches() {
		for _, b := range w.all() {
			b.end()
			b.leaveView()
		}
	}
}

// ShipsChanged never blocks.
func (s *Service) ShipsChanged() {
	for _, w := range s.allWatches() {
		w.shipChanged()
	}
}

type watchKey struct {
	session string
	win     string // "" for the ship, else the crew boat's window id
}

// watch is the browsers on one ship or crew boat.
type watch struct {
	s *Service
	watchKey
	boat sessionhost.PaneID // the crew boat's pane as listed; the ship's is read at each join

	// typing keeps one browser's input from landing inside another's: SendBytes sends it in pieces.
	typing sync.Mutex

	mu       sync.Mutex
	browsers map[*browser]struct{}
	size     [2]int
	lastShip shipMsg
}

var errGone = errors.New("the ship's bridge has closed")

// The ship's target is zero; a crew boat's ids come from the handshake.
type target struct {
	pane sessionhost.PaneID
	win  string
}

func (s *Service) enter(session string, t target, b *browser) (*watch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, errGone
	}
	k := watchKey{session, t.win}
	w := s.watches[k]
	if w == nil {
		w = &watch{s: s, watchKey: k, boat: t.pane, browsers: map[*browser]struct{}{}}
		s.watches[k] = w
	}
	w.mu.Lock()
	w.browsers[b] = struct{}{}
	w.mu.Unlock()
	return w, nil
}

func (w *watch) leave(b *browser) {
	b.leaveView()
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.browsers, b)
	if len(w.browsers) == 0 && w.s.watches[w.watchKey] == w {
		delete(w.s.watches, w.watchKey)
	}
}

func (w *watch) all() []*browser {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]*browser, 0, len(w.browsers))
	for b := range w.browsers {
		out = append(out, b)
	}
	return out
}

func (w *watch) end() {
	w.s.mu.Lock()
	if w.s.watches[w.watchKey] == w {
		delete(w.s.watches, w.watchKey)
	}
	w.s.mu.Unlock()
	for _, b := range w.all() {
		b.end()
	}
}

func live(sh ships.Ship) bool {
	return ships.IsLive(sh.Status)
}

type shipMsg struct {
	Type       string  `json:"type,omitempty"`
	Status     string  `json:"status"`
	ExitCode   *int    `json:"exit_code"`
	ExitSignal *string `json:"exit_signal"`
}

func shipState(sh ships.Ship) shipMsg {
	return shipMsg{Status: sh.Status, ExitCode: sh.ExitCode, ExitSignal: sh.ExitSignal}
}

func crewState(c sessionhost.Crew) shipMsg {
	m := shipMsg{Status: c.State}
	m.ExitCode, m.ExitSignal = ships.CrewExit(c)
	return m
}

func (s *Service) crewBoat(session, name string) (sessionhost.Crew, bool) {
	if _, own := ownSession(session); own {
		return sessionhost.Crew{}, false
	}
	l, _ := s.Ships.Crew(session)
	for _, c := range l {
		if c.Name == name {
			return c, true
		}
	}
	return sessionhost.Crew{}, false
}

// A crew boat follows its own status and never the ship's: an anchored ship keeps its live
// crew boats.
func (w *watch) state() (st shipMsg, takesInput, ok bool) {
	if w.win == "" {
		sh, ok := w.s.get(w.session)
		return shipState(sh), live(sh), ok
	}
	l, _ := w.s.Ships.Crew(w.session)
	for _, c := range l {
		if c.WindowID == w.win {
			return crewState(c), c.State != sessionhost.CrewAnchored, true
		}
	}
	return shipMsg{}, false, false
}

// gone ends a crew boat's bridge alone, and with the ship every bridge on it.
func (w *watch) gone() {
	if _, ok := w.s.get(w.session); w.win != "" && ok {
		w.end()
		return
	}
	for _, o := range w.s.allWatches() {
		if o.session == w.session {
			o.end()
		}
	}
}

func (w *watch) shipChanged() {
	st, _, ok := w.state()
	if !ok {
		w.gone()
		return
	}
	w.mu.Lock()
	same := w.lastShip.Status == st.Status && ptrEq(w.lastShip.ExitCode, st.ExitCode) && ptrEq(w.lastShip.ExitSignal, st.ExitSignal)
	w.lastShip = st
	bs := w.joined()
	w.mu.Unlock()
	if same {
		return
	}
	st.Type = "ship"
	for _, b := range bs {
		b.send(st)
	}
}

func ptrEq[T comparable](a, b *T) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// w.mu must be held.
func (w *watch) joined() []*browser {
	out := make([]*browser, 0, len(w.browsers))
	for b := range w.browsers {
		if b.isJoined() {
			out = append(out, b)
		}
	}
	return out
}

type sizeMsg struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (w *watch) setSize(cols, rows int) {
	w.mu.Lock()
	if w.size == [2]int{cols, rows} {
		w.mu.Unlock()
		return
	}
	w.size = [2]int{cols, rows}
	bs := w.joined()
	w.mu.Unlock()
	for _, b := range bs {
		b.send(sizeMsg{"size", cols, rows})
	}
}

func (w *watch) makeActive(b *browser) {
	cols, rows, hidden := b.dims()
	pane := b.paneID()
	_, lv, ok := w.state()
	if hidden || cols == 0 || pane == "" || !ok || !lv {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostTimeout)
	defer cancel()
	if size, err := w.s.Host.Resize(ctx, pane, cols, rows); err == nil {
		w.setSize(size.Cols, size.Rows)
	}
}

type joinMsg struct {
	Type       string `json:"type"`
	Screen     string `json:"screen"`
	Scrollback string `json:"scrollback"`
	Cursor     struct {
		X       int  `json:"x"`
		Y       int  `json:"y"`
		Visible bool `json:"visible"`
	} `json:"cursor"`
	Modes struct {
		Alternate         bool `json:"alternate"`
		ApplicationCursor bool `json:"application_cursor"`
		BracketedPaste    bool `json:"bracketed_paste"`
		Mouse             bool `json:"mouse"`
		Focus             bool `json:"focus"`
	} `json:"modes"`
	Size struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	} `json:"size"`
	Ship shipMsg `json:"ship"`
	// Tells the browser to drop its terminal's own replies.
	AnswersQueries bool `json:"answers_queries,omitempty"`
}

func joinPayload(s sessionhost.PaneSnapshot, ship shipMsg) joinMsg {
	j := joinMsg{Type: "join", Screen: s.Screen, Scrollback: s.Scrollback, Ship: ship, AnswersQueries: s.AnswersQueries}
	j.Cursor.X, j.Cursor.Y, j.Cursor.Visible = s.Cursor.X, s.Cursor.Y, s.Cursor.Visible
	m := s.Modes
	j.Modes.Alternate, j.Modes.ApplicationCursor, j.Modes.BracketedPaste, j.Modes.Mouse, j.Modes.Focus = m.Alternate, m.ApplicationCursor, m.BracketedPaste, m.Mouse, m.Focus
	j.Size.Cols, j.Size.Rows = s.Size.Cols, s.Size.Rows
	return j
}

// The ship's own pane is not its session's current one, which moves when anyone selects a crew window.
func (w *watch) pane(ctx context.Context) (sessionhost.PaneID, error) {
	if w.win != "" {
		return w.boat, nil
	}
	row, err := w.s.Host.ReadSession(ctx, w.session)
	return sessionhost.PaneID(row.PaneID), err
}

// join gives the browser a View of the pane, in place of any it holds; a hidden browser gets none.
func (w *watch) join(b *browser, resize bool) error {
	cols, rows, hidden := b.dims()
	_, lv, ok := w.state()
	if !ok {
		w.gone()
		return nil
	}
	if hidden {
		return nil
	}
	if w.s.Host == nil {
		return sessionhost.ErrHostUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostTimeout)
	defer cancel()
	pane, err := w.pane(ctx)
	if err != nil {
		return err
	}
	if resize && cols > 0 && lv {
		// A pane that cannot be sized is still shown.
		_, _ = w.s.Host.Resize(ctx, pane, cols, rows)
	}
	v, err := w.s.Host.Join(ctx, pane)
	if err != nil {
		return err
	}
	st, _, ok := w.state()
	if !ok {
		v.Leave()
		w.gone()
		return nil
	}
	w.mu.Lock()
	w.lastShip = st
	w.mu.Unlock()
	snap := v.Snapshot()
	old, taken := b.joinWith(v, pane, joinPayload(snap, st))
	if !taken {
		v.Leave()
		return nil
	}
	// Before follow, so a newer size it delivers is never overtaken by the snapshot's.
	w.setSize(snap.Size.Cols, snap.Size.Rows)
	go w.follow(b, v)
	// The new View is held first, so the pane is never told it lost focus in between.
	if old != nil {
		old.Leave()
	}
	w.shipChanged() // a change since st was read reached no payload
	return nil
}

// follow carries one View to its browser until the View is left or its pane is gone.
func (w *watch) follow(b *browser, v sessionhost.View) {
	for {
		select {
		case p, ok := <-v.Output():
			if ok {
				b.output(v, p)
				continue
			}
			select {
			case <-v.Done():
				if b.holds(v) {
					b.leaveView()
					b.end()
				}
			default:
			}
			return
		case size := <-v.Sized():
			if b.holds(v) {
				w.setSize(size.Cols, size.Rows)
			}
		}
	}
}

func (w *watch) inputSeen() (reason string, err error) {
	if w.win == "" {
		sh, err := w.s.inputSeen(w.session)
		return sh.Status, err
	}
	c, err := w.s.Ships.CrewInputSeen(w.session, w.win)
	return c.State, err
}

// reportSeen refuses what inputSeen would, and clears nothing: a report answers no stop.
func (w *watch) reportSeen() (reason string, err error) {
	st, takesInput, ok := w.state()
	switch {
	case !ok:
		return "", ships.ErrNotFound
	case !takesInput:
		return st.Status, ships.ErrExited
	}
	return st.Status, nil
}

// An answer clears needs you first so anyone who reads the ship after the keys arrived
// sees it cleared.
func (w *watch) input(b *browser, data string) {
	pane := b.paneID()
	if data == "" || pane == "" {
		return
	}
	seen := w.inputSeen
	if reportsOnly(data) {
		seen = w.reportSeen
	}
	reason, err := seen()
	switch {
	case errors.Is(err, ships.ErrExited):
		b.send(map[string]string{"type": "refused", "reason": reason})
		return
	case errors.Is(err, ships.ErrNotFound):
		w.gone()
		return
	case err != nil:
		return
	}
	w.typing.Lock()
	defer w.typing.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), hostTimeout)
	defer cancel()
	// A pane gone under the keys ends the View, which closes the browser.
	_ = w.s.Host.SendBytes(ctx, pane, []byte(data))
}
