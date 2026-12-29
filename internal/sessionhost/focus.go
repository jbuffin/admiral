package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
)

// Admiral writes focus sequences itself because to tmux every control client is a focused terminal.
type focusDesk struct {
	tmux   string
	stalls *stalls // no focus report is sent to a stuck server
	mu     sync.Mutex
	panes  map[paneKey]*paneFocus // never pruned: a reused pane id is told apart by its pid
}

type paneKey struct{ socket, pane string }

type paneFocus struct {
	mu    sync.Mutex // held across the write, so two changes reach the pane in the order they were decided
	views int
	on    bool // the pane asked for focus reporting
	pid   string
	told  byte // 'I', 'O' or 0 for nothing yet
	stale bool // tmux may have written its own idea of focus since
}

const paneStateFormat = "#{pane_id}" + sep + "#{pane_dead}" + sep + "#{pane_pid}" + sep + "#{session_id}" + sep + "#{window_id}" + sep + "#{pane_private_modes}"

type paneState struct {
	pane, pid       string
	session, window string
	focus           bool
}

// pane_private_modes needs tmux 3.8; older ones expand it empty, so no pane there is sent anything.
func parsePaneState(line string) (paneState, bool) {
	f := strings.Split(line, sep)
	if len(f) != 6 || !ValidPaneID(f[0]) {
		return paneState{}, false
	}
	return paneState{pane: f[0], pid: f[2], session: f[3], window: f[4],
		focus: f[1] != "1" && slices.Contains(strings.Split(f[5], ","), "1004")}, true
}

// TmuxAtLeast says whether a tmux version string is major.minor or later; one it cannot read counts as new enough.
func TmuxAtLeast(version string, wantMajor, wantMinor int) bool {
	var major, minor int
	_, err := fmt.Sscanf(strings.TrimPrefix(version, "next-"), "%d.%d", &major, &minor)
	return err != nil || major > wantMajor || major == wantMajor && minor >= wantMinor
}

// FocusFormats says whether this tmux can name the panes that want focus reports.
func FocusFormats(version string) bool { return TmuxAtLeast(version, 3, 8) }

// focusMoves collects where tmux may have written focus itself, from the notifications every control client gets.
type focusMoves struct {
	mu  sync.Mutex
	ids map[string]bool // "$session" or "@window"
	// Until then the only pane an attach can write to is one tmux already takes as focused, from primeFocus.
	moved bool
}

// note says whether the line calls for a read.
func (m *focusMoves) note(line string) bool {
	f := strings.Fields(line)
	if len(f) < 2 {
		return false
	}
	// A terminal is named by its tty; Admiral's own clients, all control clients, are not.
	terminal := strings.HasPrefix(f[1], "/")
	m.mu.Lock()
	defer m.mu.Unlock()
	var id string
	switch {
	case (f[0] == "%session-window-changed" || f[0] == "%window-pane-changed") && len(f) > 2:
		id, m.moved = f[1], true
	case f[0] == "%client-detached":
		m.moved = m.moved || terminal // its last detach leaves tmux taking nothing as focused
		return false
	case f[0] == "%client-session-changed" && len(f) > 2:
		if m.moved = m.moved || terminal; !m.moved {
			return false
		}
		id = f[2]
	default:
		return false
	}
	if m.ids == nil {
		m.ids = map[string]bool{}
	}
	m.ids[id] = true
	return true
}

func (m *focusMoves) take() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := m.ids
	m.ids = nil
	return ids
}

func newFocusDesk(tmux string) *focusDesk {
	return &focusDesk{tmux: tmux, panes: map[paneKey]*paneFocus{}}
}

func (d *focusDesk) entry(k paneKey) *paneFocus {
	d.mu.Lock()
	defer d.mu.Unlock()
	f := d.panes[k]
	if f == nil {
		f = &paneFocus{}
		d.panes[k] = f
	}
	return f
}

// f.mu must be held.
func (f *paneFocus) observe(s paneState) {
	if f.pid != s.pid {
		f.pid, f.told, f.stale = s.pid, 0, false
	}
	if f.on = s.focus; !f.on {
		f.told, f.stale = 0, false
	}
}

// f.mu must be held.
func (d *focusDesk) settle(ctx context.Context, k paneKey, f *paneFocus) {
	want := byte('O')
	if f.views > 0 {
		want = 'I'
	}
	if !f.on || f.told == want && !f.stale {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	args := hexKeys(k.pane, fmt.Appendf(nil, "\x1b[%c", want))
	srv := NewServer(d.tmux, k.socket)
	srv.refuse = d.stalls.err(k.socket)
	if _, err := srv.run(call{ctx: ctx, args: args}); err != nil {
		// A View often outlives its pane, and then there is nothing to report.
		if !errors.Is(paneError(err), ErrPaneGone) {
			log.Printf("admiral: could not tell pane %s about focus: %v", k.pane, err)
		}
		return
	}
	f.told, f.stale = want, false
}

// read takes one server's pane states, so a pane no View was ever on still hears it is unfocused.
func (d *focusDesk) read(ctx context.Context, socket string, lines []string, moved map[string]bool) {
	for _, line := range lines {
		s, ok := parsePaneState(line)
		if !ok {
			continue
		}
		k := paneKey{socket, s.pane}
		f := d.entry(k)
		f.mu.Lock()
		f.observe(s)
		f.stale = f.stale || f.on && (moved[s.session] || moved[s.window])
		if f.on && f.told == 0 && f.views > 0 {
			f.told = 'I' // a program that turns reporting on while viewed takes itself as focused, as in a terminal
		}
		d.settle(ctx, k, f)
		f.mu.Unlock()
	}
}

func (d *focusDesk) join(ctx context.Context, k paneKey, s paneState) {
	f := d.entry(k)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.observe(s)
	f.views++
	d.settle(ctx, k, f)
}

func (d *focusDesk) leave(k paneKey) {
	f := d.entry(k)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.views--
	d.settle(context.Background(), k, f)
}
