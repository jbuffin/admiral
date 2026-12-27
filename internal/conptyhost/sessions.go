package conptyhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

type session struct {
	name string
	opts map[string]string
	env  map[string]string
	// anchored keeps the ship's pane after its program ends; a boat's always stays.
	anchored bool
	panes    []*pane // the ship's first, then each crew boat's
}

// pane is a window too: none is ever split.
type pane struct {
	screen
	pipeproto.Pane
	command []string
	started time.Time // when proc was made, where it can say
	proc    Process
	size    sessionhost.Size
	ownSize string // the window's window-size option
	keep    bool   // set once its harness is ended on purpose
	// stoppedHow is the step of endHarness that the program's end is put down to, guarded by host.mu.
	stoppedHow string
	// exited is closed when the program has ended; done waits for the rest of its output too.
	exited, done chan struct{}
	input        *inputQueue
}

var defaultSize = sessionhost.Size{Cols: 80, Rows: 24}

func (p *pane) kill() { _ = p.proc.Kill() }

func (p *pane) hasExited() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

func kill(panes []*pane) {
	for _, p := range panes {
		p.kill()
	}
}

// value is the option as the pane sees it.
func (s *session) value(p *pane, name string) string {
	return pipeproto.Session{Options: s.opts}.Value(p.Pane, name)
}

// wire is a copy, so it can be marshaled after the lock is gone.
func (s *session) wire() pipeproto.Session {
	out := pipeproto.Session{Name: s.name, Options: maps.Clone(s.opts)}
	for _, p := range s.panes {
		w := p.Pane
		w.Options, w.Window = maps.Clone(w.Options), maps.Clone(w.Window)
		out.Panes = append(out.Panes, w)
	}
	return out
}

func (h *Host) wireSessions() []pipeproto.Session {
	out := []pipeproto.Session{}
	for _, name := range slices.Sorted(maps.Keys(h.sessions)) {
		out = append(out, h.sessions[name].wire())
	}
	return out
}

func pushed(event string) []byte {
	body, _ := json.Marshal(pipeproto.Change{Event: event})
	return body
}

// snapshot is the messages that say everything anew; the caller holds mu.
func (h *Host) snapshot() [][]byte {
	out := [][]byte{pushed(pipeproto.EventSnapshot)}
	for _, s := range h.wireSessions() {
		body, _ := json.Marshal(pipeproto.Change{Event: pipeproto.EventChange, Sessions: []pipeproto.Session{s}})
		out = append(out, body)
	}
	return append(out, pushed(pipeproto.EventReady))
}

// publish tells every subscriber what one write did to the sessions named, in one message; the caller holds mu.
func (h *Host) publish(names ...string) {
	if len(h.peers) == 0 || len(names) == 0 {
		return
	}
	change := pipeproto.Change{Event: pipeproto.EventChange}
	for _, name := range names {
		if s := h.sessions[name]; s != nil {
			change.Sessions = append(change.Sessions, s.wire())
		} else {
			change.Removed = append(change.Removed, name)
		}
	}
	body, err := json.Marshal(change)
	if err != nil {
		return
	}
	for p := range h.peers {
		p.push(body)
	}
}

func (h *Host) named(name string) (*session, error) {
	if s := h.sessions[name]; s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("%w: %s", sessionhost.ErrNoSession, name)
}

func (h *Host) find(id string) (*session, *pane, error) {
	for _, s := range h.sessions {
		for _, p := range s.panes {
			if p.ID == id {
				return s, p, nil
			}
		}
	}
	return nil, nil, fmt.Errorf("%w: %q", sessionhost.ErrPaneGone, id)
}

// seen is a target's session and the pane it reads through: a session's is the ship's.
func (h *Host) seen(r *pipeproto.Request) (*session, *pane, error) {
	if r.Pane != "" {
		return h.find(r.Pane)
	}
	s, err := h.named(r.Session)
	if err != nil {
		return nil, nil, err
	}
	return s, s.panes[0], nil
}

// remove takes the pane out, and its session with the last one.
func (h *Host) remove(s *session, gone *pane) {
	gone.leaveAll()
	s.panes = slices.DeleteFunc(s.panes, func(p *pane) bool { return p == gone })
	if len(s.panes) == 0 {
		delete(h.sessions, s.name)
	}
}

var errClosing = errors.New("sessionhost: the host is closing")

// newPane starts a program in a pane no session holds yet. The caller holds mu, which is let go while the program starts.
func (h *Host) newPane(session, dir string, argv []string, env map[string]string) (*pane, error) {
	if h.closed || h.ending {
		return nil, errClosing
	}
	if h.spawn == nil {
		return nil, errors.New("sessionhost: this host has no way to start a pane")
	}
	// A spawn that fails spends the id, which nothing has seen.
	h.lastPane++
	num := h.lastPane
	id := fmt.Sprintf("%%%d@%s", num, pipeproto.Socket)
	// The caller adds the pane to its session before letting mu go again.
	h.starting[id] = session
	defer delete(h.starting, id)
	command := Command{Argv: argv, Dir: dir, Env: h.told(env, num), Size: defaultSize}
	// Close waits for a program still starting.
	h.wg.Add(1)
	defer h.wg.Done()
	var proc Process
	var err error
	h.unlocked(func() { proc, err = h.spawn(command) })
	if err != nil {
		return nil, err
	}
	if h.closed {
		h.discard(proc)
		return nil, errClosing
	}
	p := &pane{
		Pane:    pipeproto.Pane{ID: id, Num: num, Dir: dir, Options: map[string]string{}},
		started: startedOf(proc),
		command: slices.Clone(argv), proc: proc, size: defaultSize,
		exited: make(chan struct{}), done: make(chan struct{}), input: newInputQueue(),
	}
	p.newScreen()
	return p, nil
}

// startedOf is when a program was started, zero for a process that cannot say.
func startedOf(proc Process) time.Time {
	if p, ok := proc.(interface{ Started() time.Time }); ok {
		return p.Started()
	}
	return time.Time{}
}

// discard ends a program no pane will hold; the caller holds mu.
func (h *Host) discard(proc Process) {
	h.unlocked(func() {
		// Read to the end, or a pseudoconsole keeps its handles; not waited for, as in reap.
		go func() { _, _ = io.Copy(io.Discard, proc) }()
		_ = proc.Kill()
		proc.Wait()
	})
}

// told is env with the pane's own id and the host's locator and home, over any the request carried; Windows reads names in any case.
func (h *Host) told(env map[string]string, num int) map[string]string {
	out := map[string]string{sessionhost.PaneEnv: fmt.Sprintf("%%%d", num)}
	if h.locator != "" {
		out[sessionhost.SessionHostEnv] = h.locator
	}
	if h.home != "" {
		out["ADMIRAL_HOME"] = h.home
	}
	for k, v := range env {
		ours := strings.EqualFold(k, sessionhost.PaneEnv) || h.locator != "" && strings.EqualFold(k, sessionhost.SessionHostEnv)
		// A pane's commands find their config by it, so it names the home whose host they reach.
		ours = ours || h.home != "" && strings.EqualFold(k, "ADMIRAL_HOME")
		if !ours {
			out[k] = v
		}
	}
	return out
}

// reap waits for the pane's program and feeds it; it starts once the pane is in its session.
func (h *Host) reap(p *pane) {
	h.wg.Add(2)
	after := h.after
	go func() { defer h.wg.Done(); p.write(after) }()
	// Not waited for: something the program left behind can hold its output open for good.
	printed := make(chan struct{})
	go h.read(p, printed)
	go func() {
		defer h.wg.Done()
		defer close(p.done)
		status, signal := p.proc.Wait()
		h.mu.Lock()
		close(p.exited)
		h.mu.Unlock()
		// The pane reads dead only once the rest of its output is on the screen.
		select {
		case <-printed:
		case <-h.after(drainWait):
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		s, found, err := h.find(p.ID)
		if err != nil || found != p {
			return
		}
		p.Dead, p.Status, p.Signal, p.DeadAt = true, status, signal, time.Now().Unix()
		// Written with the death, so that no reader sees one without the other.
		if p.stoppedHow != "" {
			p.Options[sessionhost.OptStoppedHow] = p.stoppedHow
		}
		if !s.anchored && !p.keep && p.Window["crew-name"] == "" {
			h.remove(s, p)
		}
		h.publish(s.name)
	}()
}

func apply(scope map[string]string, opts []pipeproto.Option) {
	for _, o := range opts {
		_, set := scope[o.Name]
		switch {
		case o.Unset:
			delete(scope, o.Name)
		case !o.IfUnset || !set:
			scope[o.Name] = o.Value
		}
	}
}

func options(wire []pipeproto.Option) []sessionhost.Option {
	out := make([]sessionhost.Option, len(wire))
	for i, o := range wire {
		out[i] = sessionhost.Option(o)
	}
	return out
}

// bare is the pane id without its server, which is what the shared limits measure.
func bare(id string) sessionhost.PaneID {
	num, _, _ := strings.Cut(id, "@")
	return sessionhost.PaneID(num)
}

func checkNames(names ...string) error {
	for _, n := range names {
		if err := sessionhost.CheckOptionName(n); err != nil {
			return err
		}
	}
	return nil
}

// leaveAll ends the joins of a pane that is gone.
func (p *pane) leaveAll() {
	for j := range p.joins {
		j.finish(pipeproto.EventGone)
		delete(p.joins, j)
	}
}
