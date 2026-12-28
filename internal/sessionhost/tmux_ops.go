package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// serverOps is Ops' work on one tmux server, by one-shot commands, with tmux's own pane ids; it needs no control connection.
type serverOps struct {
	srv     Server
	missing bool // no tmux binary, or no server named
}

// typing is the server that input calls go through: no forced UTF-8, so the locale stays the caller's, and stderr in errors, so a failed keystroke says why.
func (o serverOps) typing() Server { return o.srv.withoutUTF8().stderrErrors() }

// A warning tmux prints on stderr must not become part of what a pane read answers.
func (o serverOps) reading() Server { return o.srv.stderrErrors() }

func (o serverOps) ready(ctx context.Context) error {
	if o.missing {
		return ErrHostUnavailable
	}
	return ctx.Err()
}

// needPane refuses an empty pane id, which tmux would take to mean its current pane.
func needPane(pane PaneID) error {
	if pane == "" {
		return fmt.Errorf("%w: no pane id", ErrPaneGone)
	}
	return nil
}

// Across the tmux versions the repo supports a missing target is "can't find ..." or "no such ...".
// deadServer is a socket nothing listens on, which holds no session but cannot say a pane is gone.
func deadServer(text string) bool {
	return strings.Contains(text, "no server running") || noSocketAnswers(errors.New(text))
}

// serverWentWhileWaiting is what a client prints when the server died after it connected: a pane call cannot say its pane is
// gone, but whether a session exists is then unknown, so a session lookup does not treat it as missing.
func serverWentWhileWaiting(text string) bool {
	return strings.Contains(text, "server exited")
}

func missingSession(text string) bool {
	return strings.Contains(text, "can't find session") || strings.Contains(text, "no such session") || deadServer(text)
}

func missingPane(text string) bool {
	return strings.Contains(text, "can't find pane") || strings.Contains(text, "no such pane") || strings.Contains(text, "no such window")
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
	case pane && (deadServer(text) || serverWentWhileWaiting(text)):
		return fmt.Errorf("%w: %s", ErrHostUnavailable, strings.TrimSpace(text))
	case pane && missingPane(text):
		return fmt.Errorf("%w: %s", ErrPaneGone, strings.TrimSpace(text))
	case !pane && missingSession(text):
		return fmt.Errorf("%w: %s", ErrNoSession, strings.TrimSpace(text))
	}
	return err
}

// paneError is classify for input and reads on a pane, saying only what tmux said: HTTP replies quote it.
func paneError(err error) error {
	if err == nil {
		return nil
	}
	return saidError{kind: classify(err, true), said: err}
}

type saidError struct{ kind, said error }

func (e saidError) Error() string   { return e.said.Error() }
func (e saidError) Unwrap() []error { return []error{e.kind, e.said} }

// paneCall runs a tmux call on a pane.
func (o serverOps) paneCall(ctx context.Context, c call) (string, error) {
	return o.paneCallOn(ctx, o.srv, c)
}

func (o serverOps) paneCallOn(ctx context.Context, srv Server, c call) (string, error) {
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	c.ctx = ctx
	out, err := srv.run(c)
	return out, paneError(err)
}

func sessionTarget(name string) string { return "=" + name + ":" }

func (o serverOps) StartSession(ctx context.Context, spec SessionSpec) (PaneID, error) {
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

func (o serverOps) StartPane(ctx context.Context, session string, spec PaneSpec) (PaneID, error) {
	if len(spec.Unset) != 0 {
		return "", errors.New("sessionhost: tmux cannot unset a pane's variables; run its command through env -u")
	}
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	if spec.Env["PATH"] == "" {
		return "", errors.New("sessionhost: StartPane needs Env[\"PATH\"], the spawning client's PATH")
	}
	pane, err := o.srv.startCrew(CrewSpec{Session: session, Name: spec.Name, Harness: spec.Harness, Dir: spec.Dir,
		Role: spec.Role, Access: spec.Access, LaunchArgs: spec.LaunchArgs, Env: spec.Env, Command: spec.Command, ClientPath: spec.Env["PATH"], PaneOptions: spec.PaneOptions})
	return PaneID(pane), classify(err, false)
}

func (o serverOps) KillSession(ctx context.Context, name string) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	_, err := o.srv.run(call{ctx: ctx, args: []string{"kill-session", "-t", sessionTarget(name)}})
	return classify(err, false)
}

func (o serverOps) KillTarget(ctx context.Context, t Target) error {
	if err := o.onThisServer(t); err != nil {
		return err
	}
	if t.Pane != "" {
		return o.KillPane(ctx, t.Pane)
	}
	return o.KillSession(ctx, t.Session)
}

// onThisServer refuses a Target naming another server: its name here is another session's.
func (o serverOps) onThisServer(t Target) error {
	if t.Socket == "" || t.Pane == "" && sameFile(t.Socket, o.srv.socket) {
		return nil
	}
	return fmt.Errorf("%w: %s is not the server of this Ops", ErrHostUnavailable, t.Socket)
}

func (o serverOps) KillPane(ctx context.Context, pane PaneID) error {
	_, err := o.paneCall(ctx, call{args: []string{"kill-pane", "-t", string(pane)}})
	return err
}

func (o serverOps) HasSession(ctx context.Context, name string) (bool, error) {
	if err := o.ready(ctx); err != nil {
		return false, err
	}
	_, err := o.srv.run(call{ctx: ctx, args: []string{"has-session", "-t", "=" + name}})
	if err == nil {
		return true, nil
	}
	if err = classify(err, false); errors.Is(err, ErrNoSession) {
		return false, nil
	}
	return false, err
}

// target gives the tmux target of t and whether it names a pane.
func (t Target) tmux() (target string, pane bool) {
	if t.Pane != "" {
		return string(t.Pane), true
	}
	return sessionTarget(t.Session), false
}

// A name outside this set could change the format ReadOption builds.
var optionName = regexp.MustCompile(`^[a-z0-9_-]+$`)

func (o serverOps) SetOptions(ctx context.Context, t Target, opts []Option) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	if err := o.onThisServer(t); err != nil {
		return err
	}
	if len(opts) == 0 {
		return nil
	}
	cmds, err := optionWrites(t, opts)
	if err != nil {
		return err
	}
	_, pane := t.tmux()
	return o.writeUnit(ctx, cmds, len(opts), pane, maxCommand)
}

// optionWrites are the commands SetOptions runs.
func optionWrites(t Target, opts []Option) (cmds [][]string, err error) {
	target, pane := t.tmux()
	quiet, err := checkOptions(opts)
	if err != nil {
		return nil, err
	}
	if quiet {
		// -q also hides a missing target, so a list of quiet writes checks it first.
		cmds = append(cmds, []string{"has-session", "-t", strings.TrimSuffix(target, ":")})
	}
	for _, opt := range opts {
		cmds = append(cmds, setOptionArgs("set-option", pane, target, opt))
	}
	return cmds, nil
}

// tooBig is true when one command alone passes what tmux takes, which batches cannot split.
func tooBig(cmds [][]string, limit int) bool {
	for _, c := range cmds {
		if CommandSize(c) > limit || len(c) > maxArgs {
			return true
		}
	}
	return false
}

// display reads format on the target; tmux answers an empty line for a missing target, so the pane id leads the answer to prove it exists.
func (o serverOps) display(ctx context.Context, t Target, format string) (string, error) {
	target, pane := t.tmux()
	out, err := o.paneCallOn(ctx, o.reading(), call{utf8After: true, args: []string{"display-message", "-p", "-t", target, "#{pane_id}|" + format}})
	if err != nil {
		if !pane {
			err = classify(err, false)
		}
		return "", err
	}
	id, value, _ := strings.Cut(strings.TrimSuffix(out, "\n"), "|")
	switch {
	case id != "":
		return readBack(o.srv.tmux, value), nil
	case pane:
		return "", fmt.Errorf("%w: %s", ErrPaneGone, target)
	}
	return "", fmt.Errorf("%w: %s", ErrNoSession, t.Session)
}

func (o serverOps) ReadOption(ctx context.Context, t Target, name string) (string, error) {
	if !optionName.MatchString(name) {
		return "", fmt.Errorf("sessionhost: %q is not an option name", name)
	}
	if err := o.onThisServer(t); err != nil {
		return "", err
	}
	return o.display(ctx, t, "#{"+Prefix+name+"}")
}

func (o serverOps) ReadSession(ctx context.Context, name string) (Session, error) {
	if err := o.ready(ctx); err != nil {
		return Session{}, err
	}
	if !o.srv.HasSession(ctx, name) {
		return Session{}, fmt.Errorf("%w: %s", ErrNoSession, name)
	}
	sessions, err := readSessions(o.lines(ctx, o.srv, false), reapServer)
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

func (o serverOps) EndHarnessOf(ctx context.Context, t Target, reason string, grace time.Duration) error {
	if t.Pane != "" {
		return fmt.Errorf("sessionhost: a harness is ended by its session, not by pane %q", t.Pane)
	}
	if err := o.onThisServer(t); err != nil {
		return err
	}
	return o.EndHarness(ctx, t.Session, reason, grace)
}

func (o serverOps) EndHarness(ctx context.Context, session, reason string, grace time.Duration) error {
	if err := o.ready(ctx); err != nil {
		return err
	}
	// The ship's own pane, which is not the active one while a viewer is on a crew boat's.
	ship, err := o.ReadSession(ctx, session)
	if err != nil {
		return err
	}
	id := ship.PaneID
	pane := PaneTarget(PaneID(id))
	lookup := func() (int, bool, error) {
		out, err := o.display(ctx, pane, "#{pane_dead}|#{pane_pid}")
		if err != nil {
			return 0, false, err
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
	return endHarness(ctx, grace, lookup, note, id)
}

func (o serverOps) Resize(ctx context.Context, pane PaneID, cols, rows int) (Size, error) {
	if err := o.resizeWindow(ctx, pane, cols, rows); err != nil {
		return Size{}, err
	}
	return o.windowSize(ctx, pane)
}

func (o serverOps) resizeWindow(ctx context.Context, pane PaneID, cols, rows int) error {
	_, err := o.paneCall(ctx, call{args: []string{"resize-window", "-t", string(pane), "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)}})
	return err
}

func (o serverOps) ResetSize(ctx context.Context, pane PaneID) (Size, error) {
	if _, err := o.paneCall(ctx, call{args: []string{"set-option", "-wu", "-t", string(pane), "window-size"}}); err != nil {
		return Size{}, err
	}
	return o.windowSize(ctx, pane)
}

// Grow resizes only a window smaller than asked, to the larger of each side, and keeps in the memo what RestoreSize puts back; the memo says Grown even when a later step fails.
func (o serverOps) Grow(ctx context.Context, pane PaneID, cols, rows int) (Size, SizeMemo, error) {
	if err := needPane(pane); err != nil {
		return Size{}, SizeMemo{}, err
	}
	cur, err := o.windowSize(ctx, pane)
	if err != nil {
		return Size{}, SizeMemo{}, err
	}
	memo := SizeMemo{Before: cur}
	if cur.Cols >= cols && cur.Rows >= rows {
		return cur, memo, nil
	}
	own, err := o.paneCallOn(ctx, o.reading(), call{utf8After: true, args: []string{"show-options", "-wqv", "-t", string(pane), "window-size"}})
	if err != nil {
		return Size{}, SizeMemo{}, err
	}
	memo.Own = strings.TrimSpace(own)
	if err := o.resizeWindow(ctx, pane, max(cur.Cols, cols), max(cur.Rows, rows)); err != nil {
		return Size{}, SizeMemo{}, err
	}
	memo.Grown = true
	took, err := o.windowSize(ctx, pane)
	return took, memo, err
}

// RestoreSize undoes a Grow that grew; resize-window pins window-size to manual, so the window's own value goes back too.
func (o serverOps) RestoreSize(ctx context.Context, pane PaneID, memo SizeMemo) (Size, error) {
	if err := needPane(pane); err != nil {
		return Size{}, err
	}
	if !memo.Grown {
		return o.windowSize(ctx, pane)
	}
	// No size is read until window-size is back, so a failed read cannot leave it manual.
	if err := o.resizeWindow(ctx, pane, memo.Before.Cols, memo.Before.Rows); err != nil {
		return Size{}, err
	}
	args := []string{"set-option", "-wu", "-t", string(pane), "window-size"}
	if memo.Own != "" {
		args = []string{"set-option", "-w", "-t", string(pane), "window-size", memo.Own}
	}
	if _, err := o.paneCall(ctx, call{args: args}); err != nil {
		return Size{}, err
	}
	return o.windowSize(ctx, pane)
}

func (o serverOps) windowSize(ctx context.Context, pane PaneID) (Size, error) {
	out, err := o.display(ctx, PaneTarget(pane), "#{window_width}x#{window_height}")
	if err != nil {
		return Size{}, err
	}
	w, h, ok := parseSize(strings.TrimSpace(out))
	if !ok {
		return Size{}, fmt.Errorf("tmux gave the window size %q", strings.TrimSpace(out))
	}
	return Size{w, h}, nil
}

func (o serverOps) PasteMessage(ctx context.Context, pane PaneID, text string) error {
	if err := needPane(pane); err != nil {
		return err
	}
	if err := o.ready(ctx); err != nil {
		return err
	}
	return paneError(o.typing().PasteMessage(ctx, string(pane), text))
}

func (o serverOps) Paste(ctx context.Context, pane PaneID, text string, keepLF bool) error {
	if err := needPane(pane); err != nil {
		return err
	}
	if err := o.ready(ctx); err != nil {
		return err
	}
	// What pastes without Enter is a resumed conversation's prompt or a crew send; both use the buffer named for the first.
	return paneError(o.srv.pasteText(ctx, "admiral-resume-", string(pane), text, keepLF))
}

func (o serverOps) SendBytes(ctx context.Context, pane PaneID, raw []byte) error {
	if err := needPane(pane); err != nil {
		return err
	}
	var cmds [][]string
	for len(raw) > 0 {
		n := min(256, len(raw))
		cmds = append(cmds, hexKeys(string(pane), raw[:n]))
		raw = raw[n:]
	}
	if len(cmds) == 0 {
		return nil
	}
	for _, args := range batches(cmds) {
		if _, err := o.paneCallOn(ctx, o.typing(), call{args: args}); err != nil {
			return err
		}
	}
	return nil
}

func (o serverOps) SendText(ctx context.Context, pane PaneID, text string) error {
	if err := needPane(pane); err != nil {
		return err
	}
	_, err := o.paneCallOn(ctx, o.typing(), call{args: []string{"send-keys", "-t", string(pane), "-l", "--", text}})
	return err
}

func (o serverOps) SendKey(ctx context.Context, pane PaneID, key Key) error {
	if err := needPane(pane); err != nil {
		return err
	}
	_, err := o.paneCallOn(ctx, o.typing(), call{args: []string{"send-keys", "-t", string(pane), string(key)}})
	return err
}

func (o serverOps) ReadSessionOption(ctx context.Context, session, name string) (string, error) {
	if !optionName.MatchString(name) {
		return "", fmt.Errorf("sessionhost: %q is not an option name", name)
	}
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	// -q also hides a missing session, so the session is checked first.
	if _, err := o.reading().run(call{ctx: ctx, args: []string{"has-session", "-t", "=" + session}}); err != nil {
		return "", classify(err, false)
	}
	out, err := o.reading().run(call{ctx: ctx, args: []string{"show-options", "-qv", "-t", sessionTarget(session), Prefix + name}})
	if err != nil {
		return "", classify(err, false)
	}
	return strings.TrimSpace(readBack(o.srv.tmux, out)), nil
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (o serverOps) ReadSessionEnv(ctx context.Context, session, name string) (string, error) {
	if !envName.MatchString(name) {
		return "", fmt.Errorf("sessionhost: %q is not a variable name", name)
	}
	if err := o.ready(ctx); err != nil {
		return "", err
	}
	if _, err := o.reading().run(call{ctx: ctx, args: []string{"has-session", "-t", "=" + session}}); err != nil {
		return "", classify(err, false)
	}
	// The session's own entry wins, a removal ("-NAME") included; the server's holds for the rest.
	for _, scope := range [][]string{{"-t", "=" + session}, {"-g"}} {
		out, err := o.reading().run(call{ctx: ctx, args: append(append([]string{"show-environment"}, scope...), name)})
		if err != nil {
			if strings.Contains(err.Error(), "unknown variable") {
				continue
			}
			return "", classify(err, false)
		}
		value, _ := strings.CutPrefix(strings.TrimSuffix(out, "\n"), name+"=")
		if value == "-"+name {
			return "", nil
		}
		return value, nil
	}
	return "", nil
}

func (o serverOps) Capture(ctx context.Context, pane PaneID) (string, error) {
	if err := needPane(pane); err != nil {
		return "", err
	}
	return o.paneCallOn(ctx, o.reading(), call{utf8After: true, args: []string{"capture-pane", "-p", "-J", "-t", string(pane)}})
}

func (o serverOps) ReadPaneStartCommand(ctx context.Context, pane PaneID) (string, error) {
	return o.display(ctx, PaneTarget(pane), "#{pane_start_command}")
}

func (o serverOps) ReadPanePID(ctx context.Context, pane PaneID) (int, error) {
	out, err := o.display(ctx, PaneTarget(pane), "#{pane_pid}")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}
