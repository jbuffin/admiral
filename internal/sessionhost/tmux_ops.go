package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// tmuxOps is Ops over one-shot tmux commands on the host's socket; it needs no control connection.
type tmuxOps struct {
	srv     Server
	missing bool // no tmux binary
}

func newTmuxOps(home string) tmuxOps {
	tmux, err := FindTmux()
	return tmuxOps{srv: NewServer(tmux, socketIn(home)), missing: err != nil}
}

func (o tmuxOps) ready(ctx context.Context) error {
	if o.missing {
		return ErrHostUnavailable
	}
	return ctx.Err()
}

// Across the tmux versions the repo supports a missing target is "can't find ..." or "no such ...", and a socket nothing listens on means no session.
func missingSession(text string) bool {
	return strings.Contains(text, "can't find session") || strings.Contains(text, "no such session") ||
		strings.Contains(text, "no server running") || noSocketAnswers(errors.New(text))
}

func missingPane(text string) bool {
	return strings.Contains(text, "can't find pane") || strings.Contains(text, "no such pane") ||
		strings.Contains(text, "no server running") || noSocketAnswers(errors.New(text))
}

// classify names a missing session or pane in err with the package's errors; any other failure is err itself.
func classify(err error, pane bool) error {
	if err == nil {
		return nil
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		return fmt.Errorf("%w: %v", ErrHostUnavailable, err)
	}
	text := err.Error()
	switch {
	case pane && missingPane(text):
		return fmt.Errorf("%w: %s", ErrPaneGone, strings.TrimSpace(text))
	case !pane && missingSession(text):
		return fmt.Errorf("%w: %s", ErrNoSession, strings.TrimSpace(text))
	}
	return err
}

// paneCall runs a tmux call on a pane.
func (o tmuxOps) paneCall(ctx context.Context, c call) (string, error) {
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	c.ctx = ctx
	out, err := o.srv.run(c)
	return out, classify(err, true)
}

func sessionTarget(name string) string { return "=" + name + ":" }

func (o tmuxOps) StartSession(ctx context.Context, spec SessionSpec) (PaneID, error) {
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	if err := o.srv.StartSession(spec); err != nil {
		return "", err
	}
	out, err := o.srv.run(call{ctx: ctx, args: []string{"display-message", "-p", "-t", ShipTarget(spec.Name), "#{pane_id}"}})
	if err != nil {
		return "", classify(err, false)
	}
	return PaneID(strings.TrimSpace(out)), nil
}

func (o tmuxOps) StartPane(ctx context.Context, session string, spec PaneSpec) (PaneID, error) {
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	pane, err := o.srv.startCrew(CrewSpec{Session: session, Name: spec.Name, Harness: spec.Harness, Dir: spec.Dir,
		Role: spec.Role, Env: spec.Env, Command: spec.Command, ClientPath: spec.Env["PATH"]})
	return PaneID(pane), classify(err, false)
}

func (o tmuxOps) KillSession(ctx context.Context, name string) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	_, err := o.srv.run(call{ctx: ctx, args: []string{"kill-session", "-t", sessionTarget(name)}})
	return classify(err, false)
}

func (o tmuxOps) KillPane(ctx context.Context, pane PaneID) error {
	_, err := o.paneCall(ctx, call{args: []string{"kill-pane", "-t", string(pane)}})
	return err
}

func (o tmuxOps) HasSession(ctx context.Context, name string) bool {
	return o.ready(ctx) == nil && o.srv.HasSession(ctx, name)
}

// target gives the tmux target of t and whether it names a pane.
func (t Target) tmux() (target string, pane bool) {
	if t.Pane != "" {
		return string(t.Pane), true
	}
	return sessionTarget(t.Session), false
}

func (o tmuxOps) SetOptions(ctx context.Context, t Target, opts []Option) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	if len(opts) == 0 {
		return nil
	}
	target, pane := t.tmux()
	cmds := make([][]string, len(opts))
	for i, opt := range opts {
		cmds[i] = setOptionArgs("set-option", pane, target, opt)
	}
	// A list split across invocations could show half of it, so too big is an error and nothing is sent.
	list := batches(cmds)
	if len(list) > 1 {
		return &LimitError{fmt.Sprintf("%d options are too many to write in one tmux call: it carries at most %d bytes and %d arguments", len(opts), maxCommand, maxArgs)}
	}
	_, err := o.srv.run(call{ctx: ctx, args: list[0]})
	return classify(err, pane)
}

func (o tmuxOps) ReadOption(ctx context.Context, t Target, name string) (string, error) {
	target, pane := t.tmux()
	out, err := o.paneCall(ctx, call{utf8After: true, args: []string{"display-message", "-p", "-t", target, "#{" + Prefix + name + "}"}})
	if err != nil && !pane {
		err = classify(err, false)
	}
	return strings.TrimSuffix(out, "\n"), err
}

func (o tmuxOps) ReadSession(ctx context.Context, name string) (Session, error) {
	if err := o.ready(ctx); err != nil {
		return Session{}, err
	}
	if !o.srv.HasSession(ctx, name) {
		return Session{}, fmt.Errorf("%w: %s", ErrNoSession, name)
	}
	sessions, err := readSessions(func(args ...string) ([]string, error) {
		out, err := o.srv.run(call{ctx: ctx, args: args})
		if err != nil {
			return nil, err
		}
		return strings.Split(strings.TrimRight(out, "\n"), "\n"), nil
	})
	if err != nil {
		return Session{}, classify(err, false)
	}
	for _, s := range sessions {
		if s.Name == name {
			return s, nil
		}
	}
	return Session{}, fmt.Errorf("%w: %s, or its options could not be read", ErrNoSession, name)
}

func (o tmuxOps) EndHarness(ctx context.Context, session, reason string, grace time.Duration) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	pane := ShipTarget(session)
	lookup := func() (int, bool, error) {
		out, err := o.srv.run(call{ctx: ctx, utf8After: true, args: []string{"display-message", "-p", "-t", pane, "#{pane_dead}|#{pane_pid}"}})
		if err != nil {
			return 0, false, classify(err, false)
		}
		dead, pid, _ := strings.Cut(strings.TrimSpace(out), "|")
		if dead == "1" { // a dead pane has no pid
			return 0, true, nil
		}
		n, err := strconv.Atoi(pid)
		return n, false, err
	}
	note := func() error {
		return o.SetOptions(ctx, SessionTarget(session), []Option{{Name: OptStoppedBy, Value: reason}})
	}
	return endHarness(ctx, grace, lookup, note, pane)
}

func (o tmuxOps) Resize(ctx context.Context, pane PaneID, cols, rows int) (Size, error) {
	id := string(pane)
	if cols == 0 && rows == 0 {
		if _, err := o.paneCall(ctx, call{args: []string{"set-option", "-wu", "-t", id, "window-size"}}); err != nil {
			return Size{}, err
		}
	} else if _, err := o.paneCall(ctx, call{args: []string{"resize-window", "-t", id, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)}}); err != nil {
		return Size{}, err
	}
	out, err := o.paneCall(ctx, call{utf8After: true, args: []string{"display-message", "-p", "-t", id, "#{window_width}x#{window_height}"}})
	if err != nil {
		return Size{}, err
	}
	w, h, ok := ParseSize(strings.TrimSpace(out))
	if !ok {
		return Size{}, fmt.Errorf("tmux gave the window size %q", strings.TrimSpace(out))
	}
	return Size{w, h}, nil
}

func (o tmuxOps) PasteMessage(ctx context.Context, pane PaneID, text string) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	return classify(o.srv.PasteMessage(ctx, string(pane), text), true)
}

func (o tmuxOps) SendText(ctx context.Context, pane PaneID, text string) error {
	_, err := o.paneCall(ctx, call{args: []string{"send-keys", "-t", string(pane), "-l", "--", text}})
	return err
}

func (o tmuxOps) SendKey(ctx context.Context, pane PaneID, key Key) error {
	_, err := o.paneCall(ctx, call{args: []string{"send-keys", "-t", string(pane), string(key)}})
	return err
}

func (o tmuxOps) Capture(ctx context.Context, pane PaneID) (string, error) {
	return o.paneCall(ctx, call{utf8After: true, args: []string{"capture-pane", "-p", "-J", "-t", string(pane)}})
}

func (o tmuxOps) ReadPaneStartCommand(ctx context.Context, pane PaneID) (string, error) {
	out, err := o.paneCall(ctx, call{utf8After: true, args: []string{"display-message", "-p", "-t", string(pane), "#{pane_start_command}"}})
	return strings.TrimSuffix(out, "\n"), err
}

func (o tmuxOps) ReadPanePID(ctx context.Context, pane PaneID) (int, error) {
	out, err := o.paneCall(ctx, call{utf8After: true, args: []string{"display-message", "-p", "-t", string(pane), "#{pane_pid}"}})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}
