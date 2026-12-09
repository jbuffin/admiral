package uselive

import (
	"context"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// Interval is the loop's tick: one tmux read and one poll of each feed.
const Interval = 2 * time.Second

// readLimit bounds each server's tmux read so a hung tmux cannot stall the loop.
const readLimit = 5 * time.Second

// Tmux reads the panes once per tick and hands the same snapshot to the Claude and Copilot feeds.
type Tmux struct {
	Server sessionhost.Server
	// Servers is every member to read each tick, the station and the Fleet tmux servers; nil reads Server alone.
	Servers func() []sessionhost.Server
	// Dir is the identity dir of a ship's harness login, "" when unknown.
	Dir func(ship string) string
	// Harness is the harness of a ship's record; a pane's own @admiral-harness is writable by whatever runs in it.
	Harness func(ship string) string

	// limit and read stand in for readLimit and ReadLivePanes in a test; unset in use.
	limit time.Duration
	read  func(context.Context, sessionhost.Server) ([]sessionhost.LivePane, error)

	mu    sync.Mutex
	panes []sessionhost.LivePane
	err   error
}

func (t *Tmux) refresh(ctx context.Context) {
	servers := []sessionhost.Server{t.Server}
	if t.Servers != nil {
		servers = t.Servers()
	}
	limit, read := t.limit, t.read
	if limit == 0 {
		limit = readLimit
	}
	if read == nil {
		read = func(ctx context.Context, srv sessionhost.Server) ([]sessionhost.LivePane, error) {
			return srv.ReadLivePanes(ctx)
		}
	}
	// All at once, each to its own deadline: a hung member holds back no other's panes.
	got := make([][]sessionhost.LivePane, len(servers))
	errs := make([]error, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			got[i], errs[i] = read(rctx, srv)
		}()
	}
	wg.Wait()
	var panes []sessionhost.LivePane
	var err error
	failed := 0
	for i, e := range errs {
		if e != nil {
			// One member's failure drops only its own panes.
			failed++
			err = e
			continue
		}
		panes = append(panes, got[i]...)
	}
	if failed < len(servers) {
		err = nil
	}
	t.mu.Lock()
	t.panes, t.err = panes, err
	t.mu.Unlock()
}

// ClaudePanes is the Claude feed's Panes.
func (t *Tmux) ClaudePanes(context.Context) ([]Pane, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return nil, t.err
	}
	var out []Pane
	for _, p := range t.panes {
		if p.Statusline == "" || len(p.Statusline) > sessionhost.MaxStatuslineRead {
			continue
		}
		if sessionhost.IsChatSession(p.Session) || t.Harness(p.Session) == "claude" {
			out = append(out, Pane{Ship: p.Session, Option: p.Statusline})
		}
	}
	return out, nil
}

// CopilotFiles is the Copilot feed's Files: each Copilot ship's events file, as its launch named it.
func (t *Tmux) CopilotFiles() []File {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []File
	for _, p := range t.panes {
		if p.Harness != "copilot" {
			continue
		}
		path, _, ok := transcriptfs.BindFor("copilot", p.Transcript, p.StartCmd)
		if dir := t.Dir(p.Session); ok && dir != "" {
			out = append(out, File{Ship: p.Session, Dir: dir, Path: path})
		}
	}
	return out
}

// Run ticks until ctx ends: one tmux read, then each poll in turn on that snapshot.
func (t *Tmux) Run(ctx context.Context, polls ...func(context.Context)) {
	tick := time.NewTicker(Interval)
	defer tick.Stop()
	for {
		t.refresh(ctx)
		for _, poll := range polls {
			poll(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
