package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"
)

func (o serverOps) SetPaneBatches(ctx context.Context, list []PaneBatch) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	cmds, count, err := paneBatchWrites(list)
	if err != nil || len(cmds) == 0 {
		return err
	}
	return o.writeUnit(ctx, cmds, count, true, MaxMessage)
}

// paneBatchWrites are the commands SetPaneBatches runs, and how many options they write.
func paneBatchWrites(list []PaneBatch) (cmds [][]string, count int, err error) {
	for _, b := range list {
		if len(b.Options) == 0 {
			continue
		}
		if err := needPane(b.Pane); err != nil {
			return nil, 0, err
		}
		quiet, err := checkOptions(b.Options)
		if err != nil {
			return nil, 0, err
		}
		count += len(b.Options)
		pane := string(b.Pane)
		// The check sits just before its batch, so a missing pane keeps the earlier batches' writes.
		if quiet || b.CrewOnly {
			cmds = append(cmds, []string{"has-session", "-t", pane})
		}
		var writes [][]string
		for _, opt := range b.Options {
			writes = append(writes, setOptionArgs("set-option", true, pane, opt))
		}
		if b.CrewOnly {
			line, err := commandLine(writes)
			if err != nil {
				return nil, 0, err
			}
			writes = [][]string{{"if", "-F", "-t", pane, CrewGateFormat, line}}
		}
		cmds = append(cmds, writes...)
	}
	return cmds, count, nil
}

// commandLine is cmds as one string for tmux to parse, where single quotes take everything but a quote as it is.
// It relies on `if -F` not expanding formats in its command; the one caller's path passed ValidCrewTranscriptPath.
func commandLine(cmds [][]string) (string, error) {
	var lines []string
	for _, c := range cmds {
		words := make([]string, len(c))
		for i, a := range c {
			if strings.ContainsRune(a, '\'') || strings.ContainsFunc(a, unicode.IsControl) {
				return "", fmt.Errorf("sessionhost: %q cannot be written to a crew boat's pane only", a)
			}
			words[i] = "'" + a + "'"
		}
		lines = append(lines, strings.Join(words, " "))
	}
	return strings.Join(lines, " ; "), nil
}

func (o serverOps) ReadOwnOption(ctx context.Context, pane PaneID, name string) (string, error) {
	if !optionName.MatchString(name) {
		return "", fmt.Errorf("sessionhost: %q is not an option name", name)
	}
	if err := needPane(pane); err != nil {
		return "", err
	}
	// -q also hides a missing pane, so the pane is checked first.
	out, err := o.paneCallOn(ctx, o.reading(), call{utf8After: true, args: []string{"has-session", "-t", string(pane), ";", "show-options", "-pqv", "-t", string(pane), Prefix + name}})
	if err != nil {
		return "", err
	}
	return strings.TrimRight(readBack(o.srv.tmux, out), "\n"), nil
}

func (o serverOps) ReadOptions(ctx context.Context, t Target, names []string) (map[string]string, error) {
	formats := make([]string, len(names))
	for i, n := range names {
		if !optionName.MatchString(n) {
			return nil, fmt.Errorf("sessionhost: %q is not an option name", n)
		}
		formats[i] = "#{" + Prefix + n + "}"
		if i < len(names)-1 {
			formats[i] = unprintable(formats[i])
		}
	}
	out, err := o.display(ctx, t, strings.Join(formats, sep))
	if err != nil {
		return nil, err
	}
	// The last value is the one that may hold the separator.
	values := strings.SplitN(out, sep, len(names))
	if len(values) < len(names) {
		return nil, fmt.Errorf("unexpected options %q", out)
	}
	found := make(map[string]string, len(names))
	for i, n := range names {
		found[n] = values[i]
	}
	return found, nil
}

func (o serverOps) ReadPaneSession(ctx context.Context, pane PaneID) (PaneSession, error) {
	if err := needPane(pane); err != nil {
		return PaneSession{}, err
	}
	asked, err := o.display(ctx, PaneTarget(pane), unprintable("#{"+HarnessOption+"}")+sep+"#{session_name}")
	if err != nil {
		return PaneSession{}, err
	}
	harness, session, ok := strings.Cut(asked, sep)
	if !ok {
		return PaneSession{}, fmt.Errorf("unexpected options %q", asked)
	}
	out, err := o.paneCallOn(ctx, o.reading(), call{utf8After: true, args: sessionPanesCall(string(pane))})
	if err != nil {
		return PaneSession{}, err
	}
	found := PaneSession{Session: session, Harness: harness}
	for _, row := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		f := strings.Split(row, sep)
		if len(f) != 6 {
			continue
		}
		found.Panes = append(found.Panes, SessionPane{ID: PaneID(f[0]), Dead: f[1] == "1", CrewName: f[2], Launched: f[3], Activity: f[4], CrewHeld: f[5]})
	}
	return found, nil
}

// writePipeWait is how long a write waits for its output once its client is gone.
const writePipeWait = 100 * time.Millisecond

// writeUnit runs the writes as one tmux invocation.
func (o serverOps) writeUnit(ctx context.Context, cmds [][]string, count int, pane bool, limit int) error {
	if err := checkUnit(cmds, count, limit); err != nil {
		return err
	}
	list := batchesWithin(cmds, limit)
	srv := o.srv
	if end, ok := ctx.Deadline(); ok {
		// A hung server holds a killed client's pipes, so the wait for them comes out of the caller's deadline.
		early, cancel := context.WithDeadline(ctx, end.Add(-writePipeWait))
		defer cancel()
		ctx, srv = early, srv.withWaitDelay(writePipeWait)
	}
	_, err := srv.run(call{ctx: ctx, args: list[0]})
	// ErrWaitDelay means the client succeeded and only its output was left unread; a write needs none.
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return classify(err, pane)
}

// checkUnit refuses writes one invocation cannot carry: split across two, half of them could show.
func checkUnit(cmds [][]string, count, limit int) error {
	if len(batchesWithin(cmds, limit)) > 1 || tooBig(cmds, limit) {
		return &LimitError{fmt.Sprintf("%d options are too many to write in one tmux call: it carries at most %d bytes and %d arguments a command", count, limit, maxArgs)}
	}
	return nil
}

// checkOptions refuses a bad name and says whether any write is quiet, which hides a missing target.
func checkOptions(opts []Option) (quiet bool, err error) {
	for _, opt := range opts {
		if !optionName.MatchString(opt.Name) {
			return false, fmt.Errorf("sessionhost: %q is not an option name", opt.Name)
		}
		quiet = quiet || opt.Unset || opt.IfUnset
	}
	return quiet, nil
}

// lines runs a read on srv and gives the lines it printed.
func (o serverOps) lines(ctx context.Context, srv Server, utf8After bool) func(args ...string) ([]string, error) {
	return func(args ...string) ([]string, error) {
		out, err := srv.run(call{ctx: ctx, utf8After: utf8After, args: args})
		if err != nil {
			return nil, err
		}
		return strings.Split(strings.TrimRight(readBack(srv.tmux, out), "\n"), "\n"), nil
	}
}

// One call reaches one server, so every batch has to name a pane of the same one.
func (o tmuxOps) SetPaneBatches(ctx context.Context, list []PaneBatch) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	var server serverOps
	var socket string
	var raw []PaneBatch
	for _, b := range list {
		if len(b.Options) == 0 {
			continue
		}
		on, at, pane, err := o.at(ctx, b.Pane)
		if err != nil {
			return err
		}
		if socket != "" && at != socket {
			return fmt.Errorf("sessionhost: one write takes the panes of one server, not of %s and %s", socket, at)
		}
		server, socket, b.Pane = on, at, pane
		raw = append(raw, b)
	}
	if len(raw) == 0 {
		return nil
	}
	return o.whileLost(socket, server.SetPaneBatches(ctx, raw))
}

func (o tmuxOps) ReadOwnOption(ctx context.Context, id PaneID, name string) (string, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return "", err
	}
	value, err := server.ReadOwnOption(ctx, pane, name)
	return value, o.whileLost(socket, err)
}

func (o tmuxOps) ReadOptions(ctx context.Context, t Target, names []string) (map[string]string, error) {
	server, socket, target, err := o.where(ctx, t)
	if err != nil {
		return nil, err
	}
	found, err := server.ReadOptions(ctx, target, names)
	return found, o.failed(socket, t, err)
}

func (o tmuxOps) ReadPaneSession(ctx context.Context, id PaneID) (PaneSession, error) {
	server, socket, pane, err := o.at(ctx, id)
	if err != nil {
		return PaneSession{}, err
	}
	found, err := server.ReadPaneSession(ctx, pane)
	if err != nil {
		return PaneSession{}, o.whileLost(socket, err)
	}
	for i := range found.Panes {
		found.Panes[i].ID = encodePane(string(found.Panes[i].ID), socket)
	}
	return found, nil
}

// ReadLivePanes asks every server at once; one that does not answer drops only its own panes.
func (o tmuxOps) ReadLivePanes(ctx context.Context) ([]LivePane, error) {
	if err := o.ready(ctx); err != nil {
		return nil, err
	}
	sockets := o.sockets()
	got := make([][]LivePane, len(sockets))
	errs := make([]error, len(sockets))
	var wg sync.WaitGroup
	for i, socket := range sockets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			read := o.readPanes
			if read == nil {
				read = func(ctx context.Context, srv serverOps) ([]LivePane, error) { return srv.ReadLivePanes(ctx) }
			}
			got[i], errs[i] = read(ctx, o.server(socket))
		}()
	}
	wg.Wait()
	var panes []LivePane
	var err error
	failed := 0
	for i, e := range errs {
		if e != nil {
			failed++
			err = e
			continue
		}
		panes = append(panes, got[i]...)
	}
	if failed < len(sockets) {
		err = nil
	}
	return panes, err
}

func (o serverOps) ReadLivePanes(ctx context.Context) ([]LivePane, error) {
	if err := o.ready(ctx); err != nil {
		return nil, err
	}
	return o.srv.ReadLivePanes(ctx)
}
