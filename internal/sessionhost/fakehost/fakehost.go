// Package fakehost is a SessionHost held in memory, with no tmux and no process, for testing what sits above the seam.
package fakehost

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// socket stands for the one server the fake is, in pane ids, rows and events.
const socket = "fakehost"

// Host is one in-memory session host.
type Host struct {
	mu       sync.Mutex
	sessions map[string]*session
	lastPane int // never reused, so a killed pane's id stays missing
	bells    int
	running  bool
	lost     bool
	listed   map[string]sessionhost.Session // the rows last published
	subs     map[chan sessionhost.Event]*subscriber
	ready    chan struct{}
	once     sync.Once
}

type session struct {
	opts     map[string]string
	env      map[string]string // what StartSession set; the fake has no server environment behind it
	anchored bool
	panes    []*pane // the ship's first, then each crew boat's
}

// pane is a window too: the fake never splits one.
type pane struct {
	id        sessionhost.PaneID
	num       int
	dir       string
	command   []string
	opts      map[string]string
	window    map[string]string // set on a crew boat's window only
	size      sessionhost.Size
	ownSize   string // the window's window-size option
	dead      bool
	status    int
	signal    string
	deathTime time.Time
	typed     strings.Builder // what was typed at it, which no program reads
}

var _ sessionhost.SessionHost = (*Host)(nil)

// New gives a host that Run has not connected yet.
func New() *Host {
	return &Host{sessions: map[string]*session{}, subs: map[chan sessionhost.Event]*subscriber{}, ready: make(chan struct{})}
}

// Hook writes the pane's options, as a harness hook does from inside it.
func (h *Host) Hook(id sessionhost.PaneID, opts ...sessionhost.Option) error {
	return h.SetOptions(context.Background(), sessionhost.PaneTarget(id), opts)
}

// Bell rings the pane's bell.
func (h *Host) Bell(id sessionhost.PaneID) error {
	return h.onPane(id, func(_ *session, p *pane) {
		h.bells++
		p.opts["bell"] = strconv.Itoa(h.bells)
		// The tmux host's rule: a Codex boat's bell marks it unless it already asks or rests.
		if p.window["crew-name"] != "" && p.window["harness"] == "codex" && p.opts["state"] != "needs_you" && p.opts["state"] != sessionhost.CrewIdle {
			p.opts["reason"], p.opts["state"] = "bell", "needs_you"
		}
	})
}

// Exit ends the pane's program with that status.
func (h *Host) Exit(id sessionhost.PaneID, status int) error {
	return h.onPane(id, func(s *session, p *pane) { h.die(s, p, status, "") })
}

// Signal ends the pane's program by the signal of that name, "kill" say.
func (h *Host) Signal(id sessionhost.PaneID, signal string) error {
	return h.onPane(id, func(s *session, p *pane) { h.die(s, p, 0, signal) })
}

// Lose drops the host with everything it ran, until Restore.
func (h *Host) Lose() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lost = true
	h.sessions = map[string]*session{}
	h.publish()
}

// Restore brings a lost host back, empty.
func (h *Host) Restore() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.lost {
		return
	}
	h.lost = false
	h.publish(sessionhost.Event{Kind: sessionhost.Resumed})
}

// MissingPane is a pane id that names no pane.
func (h *Host) MissingPane() sessionhost.PaneID { return paneID(0) }

// OwnWindowSize is the window-size set on the pane's window itself, "" for none.
func (h *Host) OwnWindowSize(id sessionhost.PaneID) (value string, err error) {
	err = h.onPane(id, func(_ *session, p *pane) { value = p.ownSize })
	return value, err
}

// SetOwnWindowSize sets it, "" for none.
func (h *Host) SetOwnWindowSize(id sessionhost.PaneID, value string) error {
	return h.onPane(id, func(_ *session, p *pane) { p.ownSize = value })
}

func paneID(num int) sessionhost.PaneID {
	return sessionhost.PaneID(fmt.Sprintf("%%%d@%s", num, socket))
}

func (h *Host) newPane(dir string, command []string) *pane {
	h.lastPane++
	return &pane{id: paneID(h.lastPane), num: h.lastPane, dir: dir, command: command,
		opts: map[string]string{}, window: map[string]string{}, size: sessionhost.Size{Cols: 80, Rows: 24}}
}

// usable is every call's first check; the caller holds mu.
func (h *Host) usable(ctx context.Context) error {
	if h.lost {
		return sessionhost.ErrHostUnavailable
	}
	return ctx.Err()
}

func (h *Host) find(id sessionhost.PaneID) (string, *session, *pane, error) {
	for name, s := range h.sessions {
		for _, p := range s.panes {
			if p.id == id {
				return name, s, p, nil
			}
		}
	}
	return "", nil, nil, fmt.Errorf("%w: %q", sessionhost.ErrPaneGone, id)
}

func (h *Host) named(name string) (*session, error) {
	if s := h.sessions[name]; s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("%w: %s", sessionhost.ErrNoSession, name)
}

// onPane runs do on a live host's pane and publishes what it changed.
func (h *Host) onPane(id sessionhost.PaneID, do func(*session, *pane)) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(context.Background()); err != nil {
		return err
	}
	_, s, p, err := h.find(id)
	if err != nil {
		return err
	}
	do(s, p)
	h.publish()
	return nil
}

// die keeps the dead pane unless it is the harness of a session that is not anchored.
func (h *Host) die(s *session, p *pane, status int, signal string) {
	if p.dead {
		return
	}
	p.dead, p.status, p.signal, p.deathTime = true, status, signal, time.Now().Truncate(time.Second)
	if !s.anchored && p.window["crew-name"] == "" {
		h.remove(p)
	}
}

// remove takes the pane out, and its session with the last one.
func (h *Host) remove(gone *pane) {
	for name, s := range h.sessions {
		for i, p := range s.panes {
			if p != gone {
				continue
			}
			s.panes = append(s.panes[:i], s.panes[i+1:]...)
			if len(s.panes) == 0 {
				delete(h.sessions, name)
			}
			return
		}
	}
}

// Join always fails: no program runs in a fake pane.
func (h *Host) Join(context.Context, sessionhost.PaneID) (sessionhost.View, error) {
	return nil, errors.New("fakehost: a fake pane has no terminal to join")
}

// Run publishes the host's sessions and then every change to them, until ctx is done.
func (h *Host) Run(ctx context.Context) {
	h.mu.Lock()
	h.running = true
	h.publish()
	h.once.Do(func() { close(h.ready) })
	h.mu.Unlock()
	<-ctx.Done()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running = false
}

func (h *Host) Ready() <-chan struct{} { return h.ready }

func (h *Host) Known() bool {
	select {
	case <-h.ready:
	default:
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.lost
}

func (h *Host) StationKnown() bool { return h.Known() }

// A fleet has no server of its own here, so the fleet reads are the station's.
func (h *Host) ReadFor(string) bool { return h.Known() }

func (h *Host) ReadAll() bool { return h.Known() }

func (h *Host) TakeLate(string) bool { return false }

func (h *Host) AwaitRead(ctx context.Context, _ string) error {
	select {
	case <-h.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Host) EnsureFleet(ctx context.Context, _ string) error { return h.Sync(ctx) }

// Sync has nothing to wait for: a write is published before its call returns.
func (h *Host) Sync(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.running {
		return sessionhost.ErrHostUnavailable
	}
	return h.usable(ctx)
}

// SyncSocket is Sync: the fake is one server, whatever socket the caller names.
func (h *Host) SyncSocket(ctx context.Context, _ string) error {
	return h.Sync(ctx)
}

func (h *Host) SyncSession(ctx context.Context, name string) error {
	if err := h.Sync(ctx); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.named(name)
	return err
}

func (h *Host) Unreadable() []string { return []string{} }
