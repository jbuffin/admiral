package conptyhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

type operation struct {
	do func(*Host, *pipeproto.Request) (pipeproto.Reply, error)
	// waits marks an operation that lasts as long as a program takes to end: it runs off the connection's read loop and takes the lock itself. The others run with the lock held.
	waits bool
	// types gives the bytes an input operation puts in its pane's queue.
	types func(*pipeproto.Request) []byte
}

var none pipeproto.Reply

var operations = map[string]operation{
	pipeproto.OpSetOptions:        {do: (*Host).setOptions},
	pipeproto.OpSetPaneBatches:    {do: (*Host).setPaneBatches},
	pipeproto.OpReadOption:        {do: (*Host).readOption},
	pipeproto.OpReadOptions:       {do: (*Host).readOptions},
	pipeproto.OpReadOwnOption:     {do: (*Host).readOwnOption},
	pipeproto.OpReadSessionOption: {do: (*Host).readSessionOption},
	pipeproto.OpReadSessionEnv:    {do: (*Host).readSessionEnv},
	pipeproto.OpReadPaneSession:   {do: (*Host).readPaneSession},
	pipeproto.OpReadLivePanes:     {do: (*Host).readLivePanes},
	pipeproto.OpReadPaneStartCommand: onPane(func(p *pane, _ *pipeproto.Request) pipeproto.Reply {
		return pipeproto.Reply{Value: sessionhost.CommandLine(p.command)}
	}),
	pipeproto.OpReadPanePID: onPane(func(p *pane, _ *pipeproto.Request) pipeproto.Reply {
		return pipeproto.Reply{PID: p.proc.PID()}
	}),
	pipeproto.OpReadSession:  {do: (*Host).readSession},
	pipeproto.OpReadSessions: {do: (*Host).readSessions},
	pipeproto.OpStartSession: {do: (*Host).startSession},
	pipeproto.OpStartPane:    {do: (*Host).startPane},
	pipeproto.OpKillSession:  {do: (*Host).killSession},
	pipeproto.OpKillPane:     {do: (*Host).killPane},
	pipeproto.OpHasSession:   {do: (*Host).hasSession},
	pipeproto.OpEndHarness:   {do: (*Host).endHarness, waits: true},
	pipeproto.OpResize: onPane(func(p *pane, r *pipeproto.Request) pipeproto.Reply {
		p.resize(sessionhost.Size{Cols: r.Cols, Rows: r.Rows})
		return sized(p)
	}),
	pipeproto.OpResetSize: onPane(func(p *pane, _ *pipeproto.Request) pipeproto.Reply {
		p.ownSize = ""
		return sized(p)
	}),
	pipeproto.OpGrow: onPane(func(p *pane, r *pipeproto.Request) pipeproto.Reply {
		memo := pipeproto.SizeMemo{BeforeCols: p.size.Cols, BeforeRows: p.size.Rows}
		if p.size.Cols < r.Cols || p.size.Rows < r.Rows {
			memo.Own, memo.Grown = p.ownSize, true
			p.resize(sessionhost.Size{Cols: max(p.size.Cols, r.Cols), Rows: max(p.size.Rows, r.Rows)})
		}
		out := sized(p)
		out.Memo = &memo
		return out
	}),
	pipeproto.OpRestoreSize: onPane(func(p *pane, r *pipeproto.Request) pipeproto.Reply {
		if m := r.Memo; m != nil && m.Grown {
			p.resize(sessionhost.Size{Cols: m.BeforeCols, Rows: m.BeforeRows})
			p.ownSize = m.Own
		}
		return sized(p)
	}),
	pipeproto.OpPaste: input(func(r *pipeproto.Request) []byte { return pasted(r.Text, r.KeepLF) }),
	pipeproto.OpPasteMessage: input(func(r *pipeproto.Request) []byte {
		return append(pasted(r.Text, true), '\r')
	}),
	pipeproto.OpSendBytes: input(func(r *pipeproto.Request) []byte { return r.Bytes }),
	pipeproto.OpSendText:  input(func(r *pipeproto.Request) []byte { return []byte(r.Text) }),
	pipeproto.OpSendKey:   input(func(r *pipeproto.Request) []byte { return keys[sessionhost.Key(r.Key)] }),
	// Plain pipes keep no screen.
	pipeproto.OpCapture: onPane(func(p *pane, _ *pipeproto.Request) pipeproto.Reply {
		return pipeproto.Reply{Value: strings.Join(p.rows((*uv.Line).String), "\n")}
	}),
}

var keys = map[sessionhost.Key][]byte{sessionhost.KeyEnter: {'\r'}, sessionhost.KeyEscape: {0x1b}, sessionhost.KeyCtrlV: {0x16}}

func onPane(do func(*pane, *pipeproto.Request) pipeproto.Reply) operation {
	return operation{do: func(h *Host, r *pipeproto.Request) (pipeproto.Reply, error) {
		_, p, err := h.find(r.Pane)
		if err != nil {
			return none, err
		}
		return do(p, r), nil
	}}
}

func (p *pane) resize(size sessionhost.Size) {
	// ownSize "manual" is what tmux's resize-window leaves on a window.
	changed := size != p.size
	p.size, p.ownSize = size, "manual"
	_ = p.proc.Resize(size)
	if !changed {
		return
	}
	p.term.Resize(size.Cols, size.Rows)
	p.answerProgram(p.term.TakeResponses())
	body, _ := json.Marshal(pipeproto.SizeChange{Event: pipeproto.EventSize, Cols: size.Cols, Rows: size.Rows})
	for j := range p.joins {
		if !j.add(pipeproto.KindJSON, body) {
			delete(p.joins, j)
			p.watched()
		}
	}
}

func sized(p *pane) pipeproto.Reply { return pipeproto.Reply{Cols: p.size.Cols, Rows: p.size.Rows} }

func pasted(text string, keepLF bool) []byte {
	return []byte("\x1b[200~" + sessionhost.PastedText(text, keepLF) + "\x1b[201~")
}

func input(data func(*pipeproto.Request) []byte) operation { return operation{types: data} }

func (h *Host) setOptions(r *pipeproto.Request) (pipeproto.Reply, error) {
	if len(r.Options) == 0 {
		return none, nil
	}
	// A missing session is named before its writes are checked, as tmux does.
	if r.Pane == "" {
		if _, err := h.named(r.Session); err != nil {
			return none, err
		}
	}
	if err := sessionhost.CheckOptions(sessionhost.Target{Session: r.Session, Pane: bare(r.Pane)}, options(r.Options)); err != nil {
		return none, err
	}
	s, p, err := h.seen(r)
	if err != nil {
		return none, err
	}
	if r.Pane != "" {
		apply(p.Options, r.Options)
	} else {
		apply(s.opts, r.Options)
	}
	h.publish(s.name)
	return none, nil
}

func (h *Host) setPaneBatches(r *pipeproto.Request) (pipeproto.Reply, error) {
	// Every batch is checked before any is written.
	measured := make([]sessionhost.PaneBatch, len(r.Batches))
	for i, b := range r.Batches {
		if len(b.Options) > 0 && b.Pane == "" {
			return none, fmt.Errorf("%w: no pane id", sessionhost.ErrPaneGone)
		}
		measured[i] = sessionhost.PaneBatch{Pane: bare(b.Pane), Options: options(b.Options), CrewOnly: b.CrewOnly}
	}
	if err := sessionhost.CheckPaneBatches(measured); err != nil {
		return none, err
	}
	var changed []string
	// A missing pane keeps the earlier batches' writes.
	defer func() { h.publish(changed...) }()
	for _, b := range r.Batches {
		if len(b.Options) == 0 {
			continue
		}
		s, p, err := h.find(b.Pane)
		if err != nil {
			return none, err
		}
		if !b.CrewOnly || s.value(p, "crew-name") != "" {
			apply(p.Options, b.Options)
			if !slices.Contains(changed, s.name) {
				changed = append(changed, s.name)
			}
		}
	}
	return none, nil
}

func (h *Host) readOption(r *pipeproto.Request) (pipeproto.Reply, error) {
	if err := checkNames(r.Name); err != nil {
		return none, err
	}
	s, p, err := h.seen(r)
	if err != nil {
		return none, err
	}
	return pipeproto.Reply{Value: s.value(p, r.Name)}, nil
}

func (h *Host) readOptions(r *pipeproto.Request) (pipeproto.Reply, error) {
	if err := checkNames(r.Names...); err != nil {
		return none, err
	}
	s, p, err := h.seen(r)
	if err != nil {
		return none, err
	}
	found := map[string]string{}
	for _, n := range r.Names {
		found[n] = s.value(p, n)
	}
	return pipeproto.Reply{Values: found}, nil
}

func (h *Host) readOwnOption(r *pipeproto.Request) (pipeproto.Reply, error) {
	if err := checkNames(r.Name); err != nil {
		return none, err
	}
	_, p, err := h.find(r.Pane)
	if err != nil {
		return none, err
	}
	return pipeproto.Reply{Value: p.Options[r.Name]}, nil
}

func (h *Host) readSessionOption(r *pipeproto.Request) (pipeproto.Reply, error) {
	if err := checkNames(r.Name); err != nil {
		return none, err
	}
	s, err := h.named(r.Session)
	if err != nil {
		return none, err
	}
	return pipeproto.Reply{Value: strings.TrimSpace(s.opts[r.Name])}, nil
}

func (h *Host) readSessionEnv(r *pipeproto.Request) (pipeproto.Reply, error) {
	s, err := h.named(r.Session)
	if err != nil {
		return none, err
	}
	return pipeproto.Reply{Value: s.env[r.Name]}, nil
}

func unprefixed(option string) string { return strings.TrimPrefix(option, sessionhost.Prefix) }

func (h *Host) readPaneSession(r *pipeproto.Request) (pipeproto.Reply, error) {
	s, asked, err := h.find(r.Pane)
	if err != nil {
		return none, err
	}
	found := pipeproto.PaneSession{Session: s.name, Harness: s.value(asked, "harness")}
	for _, p := range s.panes {
		found.Panes = append(found.Panes, pipeproto.SessionPane{ID: p.ID, Dead: p.Dead,
			CrewName: s.value(p, "crew-name"), Launched: s.value(p, "launched"),
			Activity: s.value(p, unprefixed(sessionhost.ActivityOption)), CrewHeld: s.value(p, unprefixed(sessionhost.CrewHeldOption))})
	}
	return pipeproto.Reply{PaneSession: &found}, nil
}

func (h *Host) readLivePanes(*pipeproto.Request) (pipeproto.Reply, error) {
	// Control characters never leave a session host.
	clean := func(v string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, v)
	}
	var out []pipeproto.LivePane
	for _, name := range slices.Sorted(maps.Keys(h.sessions)) {
		s := h.sessions[name]
		for _, p := range s.panes {
			status := s.value(p, unprefixed(sessionhost.StatuslineOption))
			transcript := s.value(p, unprefixed(sessionhost.TranscriptOption))
			if status == "" && transcript == "" || s.value(p, "crew-name") != "" {
				continue
			}
			out = append(out, pipeproto.LivePane{Session: name, Harness: clean(s.value(p, "harness")), Transcript: clean(transcript),
				StartCmd: clean(sessionhost.CommandLine(p.command)), Statusline: clean(status[:min(len(status), sessionhost.MaxStatuslineRead+1)])})
		}
	}
	return pipeproto.Reply{LivePanes: out}, nil
}

func (h *Host) readSession(r *pipeproto.Request) (pipeproto.Reply, error) {
	s, err := h.named(r.Session)
	if err != nil {
		return none, err
	}
	return pipeproto.Reply{Sessions: []pipeproto.Session{s.wire()}}, nil
}

func (h *Host) readSessions(*pipeproto.Request) (pipeproto.Reply, error) {
	return pipeproto.Reply{Sessions: h.wireSessions()}, nil
}

func tooLong(variable string, size int) error {
	return &sessionhost.LimitError{Msg: fmt.Sprintf("environment variable %s is too long to launch: %d bytes and at most %d are carried", variable, size, sessionhost.MaxMessage)}
}

// startSession takes a fleet and starts on this host all the same: it is every fleet's one server.
func (h *Host) startSession(r *pipeproto.Request) (pipeproto.Reply, error) {
	spec := r.Spec
	if spec == nil || spec.Name == "" {
		return none, errors.New("sessionhost: a session needs a name")
	}
	if h.sessions[spec.Name] != nil {
		return none, fmt.Errorf("%w: %s", sessionhost.ErrSessionExists, spec.Name)
	}
	for _, k := range slices.Sorted(maps.Keys(spec.Env)) {
		if n := len(k) + 1 + len(spec.Env[k]); n > sessionhost.MaxMessage {
			return none, tooLong(k, n)
		}
	}
	if err := checkStartOptions(sessionhost.SessionTarget(spec.Name), spec.Options); err != nil {
		return none, err
	}
	if err := checkStartOptions(unborn, spec.PaneOptions); err != nil {
		return none, err
	}
	env := maps.Clone(spec.Env)
	for _, k := range spec.Unset {
		delete(env, k)
	}
	p, err := h.newPane(spec.Dir, spec.Argv, env)
	if err != nil {
		return none, err
	}
	s := &session{name: spec.Name, opts: map[string]string{}, env: env, anchored: spec.Anchor, panes: []*pane{p}}
	for _, o := range spec.Options {
		s.opts[o[0]] = o[1]
	}
	for _, o := range spec.PaneOptions {
		p.Options[o[0]] = o[1]
	}
	h.sessions[s.name] = s
	h.reap(p)
	h.publish(s.name)
	return pipeproto.Reply{Pane: p.ID}, nil
}

// unborn stands for a pane not yet started, so its options are checked before it is.
var unborn = sessionhost.PaneTarget("%0")

// checkStartOptions refuses at a start what SetOptions would refuse later.
func checkStartOptions(t sessionhost.Target, opts [][2]string) error {
	if len(opts) == 0 {
		return nil
	}
	list := make([]sessionhost.Option, len(opts))
	for i, o := range opts {
		list[i] = sessionhost.Option{Name: o[0], Value: o[1]}
	}
	return sessionhost.CheckOptions(t, list)
}

func (h *Host) startPane(r *pipeproto.Request) (pipeproto.Reply, error) {
	s, err := h.named(r.Session)
	if err != nil {
		return none, err
	}
	spec := r.PaneSpec
	if spec == nil || spec.Env["PATH"] == "" {
		return none, errors.New("sessionhost: StartPane needs Env[\"PATH\"], the spawning client's PATH")
	}
	env := map[string]string{}
	maps.Copy(env, s.env)
	for k, v := range spec.Env {
		if n := len(k) + 1 + len(v); k != "PATH" && n > sessionhost.MaxMessage {
			return none, tooLong(k, n)
		}
		env[k] = v
	}
	if err := checkStartOptions(unborn, spec.PaneOptions); err != nil {
		return none, err
	}
	p, err := h.newPane(spec.Dir, spec.Command, env)
	if err != nil {
		return none, err
	}
	p.Window = map[string]string{"crew-name": spec.Name, "harness": spec.Harness, "dir": spec.Dir,
		"launched": time.Now().UTC().Format(time.RFC3339), "access": spec.Access, "launch-args": sessionhost.EncodeLaunchArgs(spec.LaunchArgs)}
	if spec.Role != "" {
		p.Window["role"] = spec.Role
	}
	for _, o := range spec.PaneOptions {
		p.Options[o[0]] = o[1]
	}
	s.panes = append(s.panes, p)
	h.reap(p)
	h.publish(s.name)
	return pipeproto.Reply{Pane: p.ID}, nil
}

func (h *Host) killSession(r *pipeproto.Request) (pipeproto.Reply, error) {
	s, err := h.named(r.Session)
	if err != nil {
		return none, err
	}
	for _, p := range s.panes {
		p.kill()
		p.leaveAll()
	}
	delete(h.sessions, s.name)
	h.publish(s.name)
	return none, nil
}

func (h *Host) killPane(r *pipeproto.Request) (pipeproto.Reply, error) {
	s, p, err := h.find(r.Pane)
	if err != nil {
		return none, err
	}
	p.kill()
	h.remove(s, p)
	h.publish(s.name)
	return none, nil
}

func (h *Host) hasSession(r *pipeproto.Request) (pipeproto.Reply, error) {
	return pipeproto.Reply{Found: h.sessions[r.Session] != nil}, nil
}

// endHarness asks the ship's program to end, ends it after the grace, and keeps the pane.
func (h *Host) endHarness(r *pipeproto.Request) (pipeproto.Reply, error) {
	p, err := h.stopping(r)
	if err != nil {
		return none, err
	}
	if p.proc.Stop() == nil {
		grace := time.NewTimer(time.Duration(r.GraceMS) * time.Millisecond)
		defer grace.Stop()
		select {
		case <-p.done:
		case <-grace.C:
		}
	}
	p.kill()
	<-p.done
	return none, nil
}

// stopping notes why the ship's program is about to end, so the note is published before the death it explains.
func (h *Host) stopping(r *pipeproto.Request) (*pane, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.named(r.Session)
	if err != nil {
		return nil, err
	}
	for _, p := range s.panes {
		if s.value(p, "crew-name") != "" {
			continue
		}
		if p.Dead {
			return nil, sessionhost.ErrPaneDead
		}
		p.keep = true
		s.opts[sessionhost.OptStoppedBy] = r.Reason
		h.publish(s.name)
		return p, nil
	}
	return nil, fmt.Errorf("%w: %s", sessionhost.ErrNoSession, r.Session)
}
