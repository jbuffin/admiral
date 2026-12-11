package fakehost

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// The tmux host's unexported limits and name rule, so a write it refuses is refused here.
const (
	maxCommand = 12000
	maxArgs    = 900
)

var optionName = regexp.MustCompile(`^[a-z0-9_-]+$`)

// unprefixed is an option's name as the store keys it.
func unprefixed(option string) string { return strings.TrimPrefix(option, sessionhost.Prefix) }

func checkNames(names ...string) error {
	for _, n := range names {
		if !optionName.MatchString(n) {
			return fmt.Errorf("sessionhost: %q is not an option name", n)
		}
	}
	return nil
}

func checkOptions(opts []sessionhost.Option) error {
	for _, o := range opts {
		if err := checkNames(o.Name); err != nil {
			return err
		}
	}
	return nil
}

// commands are the writes as the tmux host would send them, which is what its limits measure.
func commands(target string, pane bool, opts []sessionhost.Option) [][]string {
	var cmds [][]string
	if slices.ContainsFunc(opts, func(o sessionhost.Option) bool { return o.Unset || o.IfUnset }) {
		cmds = append(cmds, []string{"has-session", "-t", target})
	}
	for _, o := range opts {
		c := []string{"set-option"}
		if pane {
			c = append(c, "-p")
		}
		switch {
		case o.Unset:
			c = append(c, "-u", "-q")
		case o.IfUnset:
			c = append(c, "-o", "-q")
		}
		c = append(c, "-t", target, sessionhost.Prefix+o.Name)
		if !o.Unset {
			c = append(c, o.Value)
		}
		cmds = append(cmds, c)
	}
	return cmds
}

// fits is a *LimitError for writes that one call cannot carry whole.
func fits(cmds [][]string, count, limit int) error {
	size, args := 0, len(cmds)-1
	for _, c := range cmds {
		size, args = size+sessionhost.CommandSize(c), args+len(c)
	}
	if size > limit || args > maxArgs {
		return &sessionhost.LimitError{Msg: fmt.Sprintf("%d options are too many to write in one call: it carries at most %d bytes and %d arguments", count, limit, maxArgs)}
	}
	return nil
}

func apply(scope map[string]string, opts []sessionhost.Option) {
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

// onThisServer refuses a Target naming another server.
func onThisServer(t sessionhost.Target) error {
	if t.Socket == "" || t.Pane == "" && t.Socket == socket {
		return nil
	}
	return fmt.Errorf("%w: %s is not the server of this host", sessionhost.ErrHostUnavailable, t.Socket)
}

// seen is a target's session and the pane it reads through: a session's is the ship's.
func (h *Host) seen(t sessionhost.Target) (*session, *pane, error) {
	if t.Pane != "" {
		_, s, p, err := h.find(t.Pane)
		return s, p, err
	}
	s, err := h.named(t.Session)
	if err != nil {
		return nil, nil, err
	}
	return s, s.panes[0], nil
}

func (h *Host) SetOptions(ctx context.Context, t sessionhost.Target, opts []sessionhost.Option) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return err
	}
	if err := onThisServer(t); err != nil {
		return err
	}
	if len(opts) == 0 {
		return nil
	}
	if err := checkOptions(opts); err != nil {
		return err
	}
	target := "=" + t.Session + ":"
	if t.Pane != "" {
		target = string(t.Pane)
	}
	if err := fits(commands(target, t.Pane != "", opts), len(opts), maxCommand); err != nil {
		return err
	}
	s, p, err := h.seen(t)
	if err != nil {
		return err
	}
	if t.Pane != "" {
		apply(p.opts, opts)
	} else {
		apply(s.opts, opts)
	}
	h.publish()
	return nil
}

func (h *Host) SetPaneBatches(ctx context.Context, batches []sessionhost.PaneBatch) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return err
	}
	// Every batch is checked before any is written.
	var cmds [][]string
	count := 0
	for _, b := range batches {
		if len(b.Options) == 0 {
			continue
		}
		if b.Pane == "" {
			return fmt.Errorf("%w: no pane id", sessionhost.ErrPaneGone)
		}
		if err := checkOptions(b.Options); err != nil {
			return err
		}
		writes := commands(string(b.Pane), true, b.Options)
		if b.CrewOnly {
			for _, word := range slices.Concat(writes...) {
				if strings.ContainsRune(word, '\'') || strings.ContainsFunc(word, unicode.IsControl) {
					return fmt.Errorf("sessionhost: %q cannot be written to a crew boat's pane only", word)
				}
			}
		}
		count += len(b.Options)
		cmds = append(cmds, writes...)
	}
	if len(cmds) == 0 {
		return nil
	}
	if err := fits(cmds, count, sessionhost.MaxMessage); err != nil {
		return err
	}
	// A missing pane keeps the earlier batches' writes.
	defer h.publish()
	for _, b := range batches {
		if len(b.Options) == 0 {
			continue
		}
		_, s, p, err := h.find(b.Pane)
		if err != nil {
			return err
		}
		if !b.CrewOnly || value(s, p, "crew-name") != "" {
			apply(p.opts, b.Options)
		}
	}
	return nil
}

// read runs a read of a target, which a missing one or a lost host refuses.
func (h *Host) read(ctx context.Context, t sessionhost.Target, do func(*session, *pane)) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return err
	}
	s, p, err := h.seen(t)
	if err != nil {
		return err
	}
	do(s, p)
	return nil
}

// onPaneTarget is read for a pane id, where "" is no pane rather than no target.
func (h *Host) onPaneTarget(ctx context.Context, id sessionhost.PaneID, do func(*session, *pane)) error {
	if id == "" {
		return fmt.Errorf("%w: no pane id", sessionhost.ErrPaneGone)
	}
	return h.read(ctx, sessionhost.PaneTarget(id), do)
}

func (h *Host) ReadOption(ctx context.Context, t sessionhost.Target, name string) (found string, err error) {
	if err := checkNames(name); err != nil {
		return "", err
	}
	if err := onThisServer(t); err != nil {
		return "", err
	}
	err = h.read(ctx, t, func(s *session, p *pane) { found = value(s, p, name) })
	return found, err
}

func (h *Host) ReadOptions(ctx context.Context, t sessionhost.Target, names []string) (map[string]string, error) {
	if err := checkNames(names...); err != nil {
		return nil, err
	}
	found := make(map[string]string, len(names))
	err := h.read(ctx, t, func(s *session, p *pane) {
		for _, n := range names {
			found[n] = value(s, p, n)
		}
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

func (h *Host) ReadOwnOption(ctx context.Context, id sessionhost.PaneID, name string) (found string, err error) {
	if err := checkNames(name); err != nil {
		return "", err
	}
	err = h.onPaneTarget(ctx, id, func(_ *session, p *pane) { found = p.opts[name] })
	return found, err
}

func (h *Host) ReadSessionOption(ctx context.Context, name, option string) (string, error) {
	if err := checkNames(option); err != nil {
		return "", err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return "", err
	}
	s, err := h.named(name)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(s.opts[option]), nil
}

func (h *Host) ReadPaneSession(ctx context.Context, id sessionhost.PaneID) (found sessionhost.PaneSession, err error) {
	err = h.onPaneTarget(ctx, id, func(s *session, asked *pane) {
		found.Session, _, _, _ = h.find(id)
		found.Harness = value(s, asked, "harness")
		for _, p := range s.panes {
			found.Panes = append(found.Panes, sessionhost.SessionPane{ID: p.id, Dead: p.dead,
				CrewName: value(s, p, "crew-name"), Launched: value(s, p, "launched"),
				Activity: value(s, p, unprefixed(sessionhost.ActivityOption)), CrewHeld: value(s, p, unprefixed(sessionhost.CrewHeldOption))})
		}
	})
	return found, err
}

func (h *Host) ReadLivePanes(ctx context.Context) ([]sessionhost.LivePane, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return nil, err
	}
	// Control characters never leave the tmux host.
	clean := func(v string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, v)
	}
	var out []sessionhost.LivePane
	for _, name := range slices.Sorted(maps.Keys(h.sessions)) {
		s := h.sessions[name]
		for _, p := range s.panes {
			status := value(s, p, unprefixed(sessionhost.StatuslineOption))
			transcript := value(s, p, unprefixed(sessionhost.TranscriptOption))
			if status == "" && transcript == "" || value(s, p, "crew-name") != "" {
				continue
			}
			out = append(out, sessionhost.LivePane{Session: name, Harness: clean(value(s, p, "harness")), Transcript: clean(transcript),
				StartCmd: clean(strings.Join(p.command, " ")), Statusline: clean(status[:min(len(status), sessionhost.MaxStatuslineRead+1)])})
		}
	}
	return out, nil
}

func (h *Host) ReadPaneStartCommand(ctx context.Context, id sessionhost.PaneID) (command string, err error) {
	err = h.onPaneTarget(ctx, id, func(_ *session, p *pane) { command = strings.Join(p.command, " ") })
	return command, err
}

// ReadPanePID gives a number no process has to own: 1 is never a pane's.
func (h *Host) ReadPanePID(ctx context.Context, id sessionhost.PaneID) (pid int, err error) {
	err = h.onPaneTarget(ctx, id, func(_ *session, p *pane) { pid = p.num + 1 })
	return pid, err
}

func (h *Host) ReadSession(ctx context.Context, name string) (sessionhost.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return sessionhost.Session{}, err
	}
	if r, ok := h.rows()[name]; ok {
		return r, nil
	}
	return sessionhost.Session{}, fmt.Errorf("%w: %s", sessionhost.ErrNoSession, name)
}

func (h *Host) ReadSessions(ctx context.Context) ([]sessionhost.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return nil, err
	}
	return sorted(h.rows()), nil
}

// StartSession ignores spec.Fleet: the fake is one server.
func (h *Host) StartSession(ctx context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return "", err
	}
	if h.sessions[spec.Name] != nil {
		return "", fmt.Errorf("%w: %s", sessionhost.ErrSessionExists, spec.Name)
	}
	for _, k := range slices.Sorted(maps.Keys(spec.Env)) {
		c := []string{"set-environment", "-t", "=" + spec.Name + ":", k, spec.Env[k]}
		if n := sessionhost.CommandSize(c); n > sessionhost.MaxMessage {
			return "", &sessionhost.LimitError{Msg: fmt.Sprintf("environment variable %s is too long to launch: %d bytes and at most %d are carried", k, n, sessionhost.MaxMessage)}
		}
	}
	p := h.newPane(spec.Dir, slices.Clone(spec.Argv))
	s := &session{opts: map[string]string{}, anchored: spec.Anchor, panes: []*pane{p}}
	for _, o := range spec.Options {
		s.opts[o[0]] = o[1]
	}
	for _, o := range spec.PaneOptions {
		p.opts[o[0]] = o[1]
	}
	h.sessions[spec.Name] = s
	h.publish()
	return p.id, nil
}

func (h *Host) StartPane(ctx context.Context, name string, spec sessionhost.PaneSpec) (sessionhost.PaneID, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return "", err
	}
	if spec.Env["PATH"] == "" {
		return "", errors.New("sessionhost: StartPane needs Env[\"PATH\"], the spawning client's PATH")
	}
	s, err := h.named(name)
	if err != nil {
		return "", err
	}
	for k, v := range spec.Env {
		if k != "PATH" && len(k)+1+len(v) > sessionhost.MaxMessage {
			return "", &sessionhost.LimitError{Msg: fmt.Sprintf("environment variable %s is too long to launch", k)}
		}
	}
	p := h.newPane(spec.Dir, slices.Clone(spec.Command))
	p.window = map[string]string{"crew-name": spec.Name, "harness": spec.Harness, "dir": spec.Dir,
		"launched": time.Now().UTC().Format(time.RFC3339)}
	if spec.Role != "" {
		p.window["role"] = spec.Role
	}
	s.panes = append(s.panes, p)
	h.publish()
	return p.id, nil
}

func (h *Host) KillSession(ctx context.Context, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return err
	}
	if _, err := h.named(name); err != nil {
		return err
	}
	delete(h.sessions, name)
	h.publish()
	return nil
}

func (h *Host) KillTarget(ctx context.Context, t sessionhost.Target) error {
	if err := onThisServer(t); err != nil {
		return err
	}
	if t.Pane != "" {
		return h.KillPane(ctx, t.Pane)
	}
	return h.KillSession(ctx, t.Session)
}

func (h *Host) KillPane(ctx context.Context, id sessionhost.PaneID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return err
	}
	_, _, p, err := h.find(id)
	if err != nil {
		return err
	}
	h.remove(p)
	h.publish()
	return nil
}

func (h *Host) HasSession(ctx context.Context, name string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return false, err
	}
	return h.sessions[name] != nil, nil
}

// EndHarness ends the ship's program at once: there is no process to give the grace to.
func (h *Host) EndHarness(ctx context.Context, name, reason string, _ time.Duration) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usable(ctx); err != nil {
		return err
	}
	r, listed := h.rows()[name]
	if !listed {
		return fmt.Errorf("%w: %s", sessionhost.ErrNoSession, name)
	}
	if r.PaneDead {
		return sessionhost.ErrPaneDead
	}
	_, s, p, err := h.find(sessionhost.PaneID(r.PaneID))
	if err != nil {
		return err
	}
	// The note is published before the death it explains.
	s.opts[sessionhost.OptStoppedBy] = reason
	h.publish()
	h.die(s, p, 0, "term")
	h.publish()
	return nil
}

func (h *Host) EndHarnessOf(ctx context.Context, t sessionhost.Target, reason string, grace time.Duration) error {
	if t.Pane != "" {
		return fmt.Errorf("sessionhost: a harness is ended by its session, not by pane %q", t.Pane)
	}
	if err := onThisServer(t); err != nil {
		return err
	}
	return h.EndHarness(ctx, t.Session, reason, grace)
}

// resize pins window-size to manual, as resize-window does.
func resize(p *pane, size sessionhost.Size) {
	p.size, p.ownSize = size, "manual"
}

func (h *Host) Resize(ctx context.Context, id sessionhost.PaneID, cols, rows int) (took sessionhost.Size, err error) {
	err = h.onPaneTarget(ctx, id, func(_ *session, p *pane) {
		resize(p, sessionhost.Size{Cols: cols, Rows: rows})
		took = p.size
	})
	return took, err
}

// ResetSize keeps the size: no client is attached to take one from.
func (h *Host) ResetSize(ctx context.Context, id sessionhost.PaneID) (took sessionhost.Size, err error) {
	err = h.onPaneTarget(ctx, id, func(_ *session, p *pane) { p.ownSize, took = "", p.size })
	return took, err
}

func (h *Host) Grow(ctx context.Context, id sessionhost.PaneID, cols, rows int) (took sessionhost.Size, memo sessionhost.SizeMemo, err error) {
	err = h.onPaneTarget(ctx, id, func(_ *session, p *pane) {
		memo.Before = p.size
		if p.size.Cols < cols || p.size.Rows < rows {
			memo.Own, memo.Grown = p.ownSize, true
			resize(p, sessionhost.Size{Cols: max(p.size.Cols, cols), Rows: max(p.size.Rows, rows)})
		}
		took = p.size
	})
	return took, memo, err
}

func (h *Host) RestoreSize(ctx context.Context, id sessionhost.PaneID, memo sessionhost.SizeMemo) (took sessionhost.Size, err error) {
	err = h.onPaneTarget(ctx, id, func(_ *session, p *pane) {
		if memo.Grown {
			p.size, p.ownSize = memo.Before, memo.Own
		}
		took = p.size
	})
	return took, err
}

// input takes what is typed at a pane: no program reads it.
func (h *Host) input(ctx context.Context, id sessionhost.PaneID) error {
	return h.onPaneTarget(ctx, id, func(*session, *pane) {})
}

func (h *Host) Paste(ctx context.Context, id sessionhost.PaneID, _ string, _ bool) error {
	return h.input(ctx, id)
}

func (h *Host) PasteMessage(ctx context.Context, id sessionhost.PaneID, _ string) error {
	return h.input(ctx, id)
}

// SendBytes sends no call for no bytes, so a missing pane goes unnoticed.
func (h *Host) SendBytes(ctx context.Context, id sessionhost.PaneID, raw []byte) error {
	if id != "" && len(raw) == 0 {
		return nil
	}
	return h.input(ctx, id)
}

func (h *Host) SendText(ctx context.Context, id sessionhost.PaneID, _ string) error {
	return h.input(ctx, id)
}

func (h *Host) SendKey(ctx context.Context, id sessionhost.PaneID, _ sessionhost.Key) error {
	return h.input(ctx, id)
}

// Capture is always an empty screen.
func (h *Host) Capture(ctx context.Context, id sessionhost.PaneID) (string, error) {
	return "", h.input(ctx, id)
}
