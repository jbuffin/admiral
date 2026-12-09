package sessionhost

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

func (o tmuxOps) SetPaneBatches(ctx context.Context, list []PaneBatch) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	var cmds [][]string
	count := 0
	for _, b := range list {
		if len(b.Options) == 0 {
			continue
		}
		if err := needPane(b.Pane); err != nil {
			return err
		}
		quiet, err := checkOptions(b.Options)
		if err != nil {
			return err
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
				return err
			}
			writes = [][]string{{"if", "-F", "-t", pane, CrewGateFormat, line}}
		}
		cmds = append(cmds, writes...)
	}
	if len(cmds) == 0 {
		return nil
	}
	return o.writeUnit(ctx, cmds, count, true)
}

// commandLine is cmds as one string for tmux to parse, where single quotes take everything but a quote as it is.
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

func (o tmuxOps) ReadOwnOption(ctx context.Context, pane PaneID, name string) (string, error) {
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
	return strings.TrimRight(out, "\n"), nil
}

func (o tmuxOps) ReadOptions(ctx context.Context, t Target, names []string) (map[string]string, error) {
	formats := make([]string, len(names))
	for i, n := range names {
		if !optionName.MatchString(n) {
			return nil, fmt.Errorf("sessionhost: %q is not an option name", n)
		}
		formats[i] = "#{" + Prefix + n + "}"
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

func (o tmuxOps) ListSessions(ctx context.Context) ([]Session, error) {
	if err := o.ready(ctx); err != nil {
		return nil, err
	}
	return readSessions(o.lines(ctx, o.reading(), true))
}

func (o tmuxOps) ReadPaneSession(ctx context.Context, pane PaneID) (PaneSession, error) {
	if err := needPane(pane); err != nil {
		return PaneSession{}, err
	}
	asked, err := o.display(ctx, PaneTarget(pane), "#{"+HarnessOption+"}"+sep+"#{session_name}")
	if err != nil {
		return PaneSession{}, err
	}
	harness, session, ok := strings.Cut(asked, sep)
	if !ok {
		return PaneSession{}, fmt.Errorf("unexpected options %q", asked)
	}
	out, err := o.paneCallOn(ctx, o.reading(), call{utf8After: true, args: SessionPanesCall(string(pane))})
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

func (o tmuxOps) ReadLivePanes(ctx context.Context) ([]LivePane, error) {
	if err := o.ready(ctx); err != nil {
		return nil, err
	}
	return o.srv.ReadLivePanes(ctx)
}

// writeUnit runs the writes as one tmux invocation.
func (o tmuxOps) writeUnit(ctx context.Context, cmds [][]string, count int, pane bool) error {
	// A list split across invocations could show half of it, so too big is an error and nothing is sent.
	list := batches(cmds)
	if len(list) > 1 || tooBig(cmds) {
		return &LimitError{fmt.Sprintf("%d options are too many to write in one tmux call: it carries at most %d bytes and %d arguments a command", count, maxCommand, maxArgs)}
	}
	_, err := o.srv.run(call{ctx: ctx, args: list[0]})
	return classify(err, pane)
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
func (o tmuxOps) lines(ctx context.Context, srv Server, utf8After bool) func(args ...string) ([]string, error) {
	return func(args ...string) ([]string, error) {
		out, err := srv.run(call{ctx: ctx, utf8After: utf8After, args: args})
		if err != nil {
			return nil, err
		}
		return strings.Split(strings.TrimRight(out, "\n"), "\n"), nil
	}
}
