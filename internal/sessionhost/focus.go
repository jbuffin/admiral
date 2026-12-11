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

// focusDesk tells panes that asked for focus reporting whether a View is open on them. Admiral writes the sequences
// itself because to tmux every control client, the host's and a View's, is a focused terminal.
type focusDesk struct {
	tmux  string
	mu    sync.Mutex
	panes map[paneKey]*paneFocus // never pruned: a reused pane id is told apart by its pid
}

type paneKey struct{ socket, pane string }

type paneFocus struct {
	mu    sync.Mutex // held across the write, so two changes reach the pane in the order they were decided
	views int
	on    bool // the pane asked for focus reporting
	pid   string
	told  byte // 'I', 'O' or 0 for nothing yet
}

const paneStateFormat = "#{pane_id}|#{pane_dead}|#{pane_pid}|#{pane_private_modes}"

type paneState struct {
	pane, pid string
	focus     bool
}

// pane_private_modes needs tmux 3.8; older ones expand it empty, so no pane there is sent anything.
func parsePaneState(line string) (paneState, bool) {
	f := strings.Split(line, "|")
	if len(f) != 4 || !ValidPaneID(f[0]) {
		return paneState{}, false
	}
	return paneState{pane: f[0], pid: f[2], focus: f[1] != "1" && slices.Contains(strings.Split(f[3], ","), "1004")}, true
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
		f.pid, f.told = s.pid, 0
	}
	if f.on = s.focus; !f.on {
		f.told = 0
	}
}

// f.mu must be held.
func (d *focusDesk) settle(ctx context.Context, k paneKey, f *paneFocus) {
	want := byte('O')
	if f.views > 0 {
		want = 'I'
	}
	if !f.on || f.told == want {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	args := hexKeys(k.pane, fmt.Appendf(nil, "\x1b[%c", want))
	if _, err := NewServer(d.tmux, k.socket).run(call{ctx: ctx, args: args}); err != nil {
		// A View often outlives its pane, and then there is nothing to report.
		if !errors.Is(paneError(err), ErrPaneGone) {
			log.Printf("admiral: could not tell pane %s about focus: %v", k.pane, err)
		}
		return
	}
	f.told = want
}

// read takes one server's pane states, so a pane no View was ever on still hears it is unfocused.
func (d *focusDesk) read(ctx context.Context, socket string, lines []string) {
	for _, line := range lines {
		s, ok := parsePaneState(line)
		if !ok {
			continue
		}
		k := paneKey{socket, s.pane}
		f := d.entry(k)
		f.mu.Lock()
		f.observe(s)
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
