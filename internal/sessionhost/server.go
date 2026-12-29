package sessionhost

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Server runs one-shot tmux commands and needs no Host, which `admiral crew` and the hooks rely on.
// Launches never go through the control connection: it is line-based and can't carry a multi-line prompt.
type Server struct {
	tmux, socket string
	noUTF8       bool // no leading -u
	keepEnv      bool // TMUX and TMUX_PANE stay in the environment
	split        bool // a failure carries stderr alone
	waitDelay    time.Duration
	noStart      bool // tmux -N: the call fails rather than start a server
	answerWithin time.Duration
	refuse       error // the server has stopped answering, so no call is made
	bound        func(parent context.Context) (context.Context, context.CancelFunc)
}

// withWaitDelay bounds how long a canceled call waits for a child holding tmux's pipes; zero keeps one second.
func (s Server) withWaitDelay(d time.Duration) Server { s.waitDelay = d; return s }

func NewServer(tmux, socket string) Server {
	return Server{tmux: tmux, socket: socket, answerWithin: answerWithin}
}

func (s Server) withoutUTF8() Server { s.noUTF8 = true; return s }

func (s Server) keepingTMUXEnv() Server { s.keepEnv = true; return s }

// stderrErrors reads a failure's text from stderr only, and the answer of a
// success from stdout only.
func (s Server) stderrErrors() Server { s.split = true; return s }

func FindTmux() (string, error) { return exec.LookPath("tmux") }

// maxCommand keeps one invocation under the 16 KiB a tmux client message carries.
const maxCommand = 12000

// maxArgs keeps one invocation under the 1000 arguments tmux's server unpacks from a client.
const maxArgs = 900

// MaxMessage is what one tmux client message holds; the harness's command line
// goes in a single one (respawn-pane), so a longer one cannot be launched.
const MaxMessage = 15000

// CommandSize is the bytes argv takes in a tmux message.
func CommandSize(argv []string) int {
	n := 0
	for _, a := range argv {
		n += len(a) + 1
	}
	return n
}

type CallError struct {
	Command string
	Output  string
	Err     error
}

func (e *CallError) Error() string {
	return "tmux " + e.Command + ": " + e.Err.Error() + ": " + strings.TrimSpace(e.Output)
}

func (e *CallError) Unwrap() error { return e.Err }

func tmuxOutput(err error) string {
	var ce *CallError
	if errors.As(err, &ce) {
		return strings.TrimSpace(ce.Output)
	}
	return ""
}

type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return e.Msg }

type call struct {
	ctx       context.Context
	args      []string
	path      string // replaces PATH in the environment when set
	stdin     string
	utf8After bool // -u after the socket instead of first
	retried   bool // made again after meeting a server that was starting
}

func (s Server) run(c call) (string, error) {
	if s.refuse != nil {
		return "", s.refuse
	}
	if s.noStart || commandName(c.args) != "new-session" {
		return s.client(c)
	}
	served, err := guardStart(cmp.Or(c.ctx, context.Background()), s.socket)
	if err != nil {
		return "", err
	}
	if !served {
		return s.client(c)
	}
	joining := s
	joining.noStart = true
	out, err := joining.client(c)
	if err == nil || !serverLeft(err) {
		return out, err
	}
	// A server left with no session takes a dial while it exits, and nothing the call made outlives it: ask again.
	if s.noStart, err = guardStart(cmp.Or(c.ctx, context.Background()), s.socket); err != nil {
		return "", err
	}
	return s.client(c)
}

// serverLeft is true of a call whose server went away before it could answer; older tmux says "lost server".
func serverLeft(err error) bool {
	text := tmuxOutput(err)
	return refusedText(text) || noSocketAnswers(err) ||
		strings.Contains(text, "server exited unexpectedly") || strings.Contains(text, "lost server")
}

// client is one tmux client call, which starts a server only as s.noStart allows.
func (s Server) client(c call) (string, error) {
	if c.ctx == nil {
		c.ctx = context.Background()
	}
	ctx, cancel := s.boundCall(c.ctx)
	defer cancel()
	argv := []string{"-f", "/dev/null", "-S", s.socket}
	switch {
	case c.utf8After:
		argv = append(argv, "-u")
	case !s.noUTF8:
		argv = append([]string{"-u"}, argv...)
	}
	if s.noStart {
		argv = append([]string{"-N"}, argv...)
	}
	cmd := exec.CommandContext(ctx, s.tmux, append(argv, c.args...)...)
	// A client hands its output to the server, so a hung server holds the pipe open after the client is killed.
	cmd.WaitDelay = cmp.Or(s.waitDelay, time.Second)
	var drop []string
	if !s.keepEnv {
		drop = []string{"TMUX", "TMUX_PANE"}
	}
	if c.path != "" {
		drop = append(drop, "PATH")
	}
	cmd.Env = clientEnv(drop...)
	if c.path != "" {
		cmd.Env = append(cmd.Env, "PATH="+c.path)
	}
	if c.stdin != "" {
		cmd.Stdin = strings.NewReader(c.stdin)
	}
	var out, errOut bytes.Buffer
	if s.split {
		cmd.Stdout, cmd.Stderr = &out, &errOut
	} else {
		cmd.Stdout, cmd.Stderr = &out, &out
	}
	if err := cmd.Run(); err != nil {
		text := out.String()
		if s.split {
			text = errOut.String()
		}
		if refusedText(text) {
			again, err := afterRefusal(c.ctx, s.socket, c.retried)
			if err != nil {
				return "", err
			}
			if again {
				c.retried = true
				return s.run(c)
			}
		}
		return out.String(), &CallError{Command: commandName(c.args), Output: text, Err: s.callErr(c.ctx, ctx, err)}
	}
	return out.String(), nil
}

// noPty is tmux's error when macOS fails to open a pty for a pane (ENXIO), which happens now and then on a loaded Mac
// and passes.
const noPty = "fork failed: Device not configured"

// spawnTries is how often runSpawn runs a batch that spawns a pane before it gives up on a pty.
const spawnTries = 4

// runSpawn runs a batch that ends in a pane spawn, again when tmux could not open a pty for it. Every command in such a
// batch can be run twice.
func (s Server) runSpawn(c call) (string, error) {
	for try := 1; ; try++ {
		out, err := s.run(c)
		if err == nil || !strings.Contains(out+tmuxOutput(err), noPty) || try == spawnTries {
			return out, err
		}
		log.Printf("admiral: tmux could not open a terminal for a pane (try %d of %d): %s", try, spawnTries, strings.TrimSpace(out))
		time.Sleep(time.Duration(try) * 100 * time.Millisecond)
	}
}

func batches(cmds [][]string) [][]string { return batchesWithin(cmds, maxCommand) }

func batchesWithin(cmds [][]string, limit int) [][]string {
	var out [][]string
	var cur []string
	size := 0
	for _, c := range cmds {
		n := CommandSize(c)
		if len(cur) > 0 && (size+n > limit || len(cur)+1+len(c) > maxArgs) {
			out = append(out, cur)
			cur, size = nil, 0
		}
		cur = chain(cur, c)
		size += n
	}
	return append(out, cur)
}

// chain adds c to the commands of one call.
func chain(cur, c []string) []string {
	if len(cur) > 0 {
		cur = append(cur, ";")
	}
	for _, a := range c {
		// An argument ending in ; would be read as a command separator.
		if strings.HasSuffix(a, ";") {
			a = strings.TrimSuffix(a, ";") + `\;`
		}
		cur = append(cur, a)
	}
	return cur
}

// batchesEndingIn is batches(cmds) then tail, which is never split: its parts must reach tmux in one call.
func batchesEndingIn(cmds, tail [][]string) [][]string {
	out := batches(cmds)
	var end []string
	for _, c := range tail {
		end = chain(end, c)
	}
	last := out[len(out)-1]
	if CommandSize(last)+CommandSize(end) <= maxCommand && len(last)+1+len(end) <= maxArgs {
		out[len(out)-1] = append(append(last, ";"), end...)
		return out
	}
	return append(out, end)
}

// killByPane ends what a failed create made, only while pane is still name's: a new server reuses ids.
func (s Server) killByPane(pane, name string) {
	_, _ = s.run(call{args: []string{"if-shell", "-F", "-t", pane, "#{==:#{session_name}," + formatText.Replace(name) + "}", "kill-session -t " + pane}})
}

// nameless is true of a pane whose session has an empty name; a conditional, as == alone reads true past tmux's format time limit.
const nameless = "#{?#{pane_id},#{?#{==:#{session_name},},1,0},0}"

func endNameless(pane string) []string {
	return []string{"if-shell", "-F", "-t", pane, nameless, "kill-session -t " + pane}
}

// newSession runs a new-session that prints its pane id, again if tmux lost the session's name, and leaves nothing of a failed one.
func (s Server) newSession(name string, create []string, explain func(pane string, err error) error) (string, error) {
	created, err := s.runSpawn(call{args: create})
	own := paneIDLine.FindString(created)
	first, again := "", false
	switch {
	case err == nil || errors.Is(err, ErrNoAnswer):
	case own == "":
		// tmux 3.4 refuses an empty name and makes nothing; later versions make the session without it.
		again = tmuxOutput(err) == "invalid session:"
	default:
		out, _ := s.run(call{args: []string{"display-message", "-p", "-t", own, nameless}})
		if strings.TrimSpace(out) == "1" {
			first, again = own, true
		}
	}
	if again {
		log.Printf("admiral: tmux lost the name of the session %s, making it again: %s", name, err)
		retry := create
		if first != "" {
			// In one call: a server left with no session exits, and a create sent after the kill can meet it on its way out.
			retry = append(append(endNameless(first), ";"), create...)
		}
		created, err = s.runSpawn(call{args: retry})
		if first != "" {
			// Again on its own: a check that ran out of time in that call skipped the kill.
			_, _ = s.run(call{args: endNameless(first)})
		}
		own = paneIDLine.FindString(created)
	}
	if err == nil || own == "" {
		return created, err
	}
	if !errors.Is(err, ErrNoAnswer) {
		err = explain(own, err)
	}
	s.killByPane(own, name)
	_, _ = s.run(call{args: endNameless(own)})
	return created, err
}

// respawnWith sends the name after the respawn in one call: a failed respawn drops it, so no retry finds a named dead pane.
func (s Server) respawnWith(path string, cmds, tail [][]string) error {
	run := func(list [][]string) error {
		for _, batch := range list {
			if _, err := s.runSpawn(call{args: batch, path: path}); err != nil {
				return err
			}
		}
		return nil
	}
	list := batchesEndingIn(cmds, tail)
	last := len(list) - 1
	if err := run(list[:last]); err != nil {
		return err
	}
	err := run(list[last:])
	// tmux sends none of a call it finds too long, so the tail goes in as many as it takes.
	if err != nil && strings.Contains(err.Error(), "command too long") {
		return run(batches(tail))
	}
	return err
}

// literalDir is dir as -c takes it: tmux format-expands -c, and ## is a literal #.
func literalDir(dir string) string { return strings.ReplaceAll(dir, "#", "##") }

// new-session starts its command at once, and the harness's first hook must find the options
// already set, so a session starts on placeholder and the harness replaces it.
var placeholder = []string{"tail", "-f", "/dev/null"}

// SessionRows are (name, @admiral-name) pairs. A server that is not running has none.
func (s Server) SessionRows() ([][2]string, error) {
	out, err := s.run(call{args: []string{"list-sessions", "-F", "#{session_name}" + sep + "#{" + Prefix + "name}"}})
	if err != nil && !strings.Contains(out, "no server running") && !strings.Contains(out, "error connecting") {
		return nil, err
	}
	var rows [][2]string
	for _, row := range strings.Split(out, "\n") {
		if a, b, ok := strings.Cut(row, sep); ok {
			rows = append(rows, [2]string{a, b})
		}
	}
	return rows, nil
}

// A session that is not Anchored ends with its harness; a ship's keeps its pane after the
// harness exits.
type SessionSpec struct {
	Name    string
	Dir     string
	Options [][2]string
	// PaneOptions are set before the harness replaces the placeholder, so its first hook finds them.
	PaneOptions [][2]string
	Env         map[string]string
	Unset       []string
	Argv        []string
	Anchor      bool
	// Fleet picks the tmux server a host starts the session on; "" is the station. Server ignores it.
	Fleet string
}

// paneIDLine is the pane id new-session -P prints, wherever it falls among tmux's errors.
var paneIDLine = regexp.MustCompile(`(?m)^%\d+$`)

// formatText keeps tmux from reading a string's # , } as format syntax.
var formatText = strings.NewReplacer("#", "##", ",", "#,", "}", "#}")

// An environment variable too long for tmux is a *LimitError, and nothing is created.
func (s Server) StartSession(spec SessionSpec) error {
	target := "=" + spec.Name + ":" // "=" matches the name exactly; tmux wants the colon
	pane := target
	cdir := literalDir(spec.Dir)
	cmds := [][]string{{"set-option", "-t", target, "history-limit", "10000"}}
	if spec.Anchor {
		cmds = append(cmds, []string{"set-option", "-p", "-t", pane, "remain-on-exit", "on"},
			[]string{"set-option", "-w", "-t", pane, "monitor-bell", "on"})
	}
	var after [][]string
	for _, o := range spec.Options {
		set := []string{"set-option", "-t", target, Prefix + o[0], o[1]}
		if o[0] == "name" { // a named session with a dead pane reads as anchored, so the name follows the respawn
			after = append(after, set)
		} else {
			cmds = append(cmds, set)
		}
	}
	for _, o := range spec.PaneOptions {
		cmds = append(cmds, []string{"set-option", "-p", "-t", pane, Prefix + o[0], o[1]})
	}
	for _, k := range spec.Unset {
		// -r, not -u: -u would fall back to the server's own environment.
		cmds = append(cmds, []string{"set-environment", "-r", "-t", target, k})
	}
	keys := make([]string, 0, len(spec.Env))
	for k := range spec.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := []string{"set-environment", "-t", target, k, spec.Env[k]}
		if n := CommandSize(c); n > MaxMessage {
			return &LimitError{fmt.Sprintf("environment variable %s is too long to launch: %d bytes and tmux carries at most %d", k, n, MaxMessage)}
		}
		cmds = append(cmds, c)
	}
	if !spec.Anchor {
		// In the respawn's call, so the pane keeps remain-on-exit until the harness replaces the placeholder.
		after = append(after, []string{"set-option", "-p", "-u", "-t", pane, "remain-on-exit"})
	}

	// The session is made on its own, so a failure that printed no pane id (the name taken, say)
	// never kills a session that was not ours. remain-on-exit rides in the same invocation, so a placeholder
	// that dies at once leaves a dead pane and not a closed session.
	create := append([]string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", spec.Name, "-c", cdir, "--"}, placeholder...)
	create = append(create, ";", "set-option", "-p", "-t", pane, "remain-on-exit", "on", ";", "set-option", "-g", "focus-events", "on")
	created, err := s.newSession(spec.Name, create, func(own string, err error) error {
		return fmt.Errorf("%w (%s)", err, s.diagnose(spec.Name, own))
	})
	if err != nil {
		return fmt.Errorf("tmux could not create the ship's session: %w", err)
	}
	s.primeFocus(spec.Name) // before the harness can ask for focus reporting
	paneEnv, err := s.paneEnvArgs(spec.Name, strings.TrimSpace(created))
	if err != nil {
		_, _ = s.run(call{args: []string{"kill-session", "-t", target}})
		return fmt.Errorf("could not make the ship's private tmux directory: %w", err)
	}
	fail := func(err error) error {
		if errors.Is(err, ErrNoAnswer) {
			// A server that did not answer would not answer a diagnosis either.
			_, _ = s.run(call{args: []string{"kill-session", "-t", target}})
			return fmt.Errorf("tmux could not start the ship: %w", err)
		}
		seen := s.diagnose(spec.Name, strings.TrimSpace(created))
		_, _ = s.run(call{args: []string{"kill-session", "-t", target}})
		return fmt.Errorf("tmux could not start the ship: %w (%s)", err, seen)
	}
	ended, err := s.endPane(pane)
	if err != nil {
		return fail(err)
	}
	// The pane-died line of the placeholder must not be the harness's history.
	tail := append([][]string{{"clear-history", "-t", pane}, respawnIsolated(ended, cdir, spec.Dir, nil, paneEnv, spec.Argv)}, after...)
	// A pane's PATH is the one of the tmux client that spawns it, whatever the
	// session environment says, so that client runs with the ship's PATH.
	if err := s.respawnWith(spec.Env["PATH"], cmds, tail); err != nil {
		return fail(err)
	}
	return nil
}

// primeFocus attaches once so tmux takes the pane as focused and later clients make it write nothing.
func (s Server) primeFocus(session string) {
	s.keepEnv = false // tmux refuses to attach from inside tmux
	s.noStart = true  // attaching to a dead socket would start a server
	if out, err := s.run(call{args: []string{"-C", "attach-session", "-f", "ignore-size", "-t", "=" + session + ":"}}); err != nil {
		log.Printf("admiral: could not prime focus reporting for %s: %s", session, cmp.Or(strings.TrimSpace(out), err.Error()))
	}
}

// diagnose says what tmux sees of a session whose start just failed, so the error names why it went.
func (s Server) diagnose(name, own string) string {
	listed, err := s.run(call{args: []string{"list-sessions", "-F", "#{session_name}"}})
	seen := "sessions: " + strings.Join(strings.Fields(listed), " ")
	if err != nil {
		seen = "list-sessions failed: " + strings.TrimSpace(listed)
	}
	pane, err := s.run(call{args: []string{"display-message", "-p", "-t", "=" + name + ":", "pane_dead=#{pane_dead} pane_dead_status=#{pane_dead_status}"}})
	switch {
	case err != nil:
		seen += "; pane unknown: " + strings.TrimSpace(pane)
	case strings.HasPrefix(pane, "pane_dead= "): // display-message succeeds on a target it cannot find
		seen += "; not found by name"
	default:
		seen += "; " + strings.TrimSpace(pane)
	}
	all, err := s.run(call{args: []string{"list-panes", "-a", "-F",
		"#{session_name} #{session_id} #{window_id} #{pane_id} active=#{pane_active} dead=#{pane_dead} pid=#{pane_pid}"}})
	if err != nil {
		return seen + "; list-panes failed: " + strings.TrimSpace(all)
	}
	// Only the rows of this name or pane, so a busy server still gives a short line.
	var rows []string
	for _, row := range strings.Split(all, "\n") {
		if strings.HasPrefix(row, name+" ") || strings.Contains(row, " "+own+" ") {
			rows = append(rows, row)
		}
	}
	return seen + "; panes: " + cmp.Or(strings.Join(rows, ", "), "none")
}

func (s Server) ShipOption(session, name string) (string, error) {
	out, err := s.run(call{args: []string{"show-options", "-qv", "-t", "=" + session + ":", Prefix + name}})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(readBack(s.tmux, out)), nil
}

// CrewNames gives "" for a window with no crew boat.
func (s Server) CrewNames(session string) ([]string, error) {
	out, err := s.run(call{args: []string{"list-windows", "-t", "=" + session + ":", "-F", CrewNameFormat}})
	if err != nil {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// ClientPath is the PATH of the tmux client that spawns the pane: the pane takes
// the client's PATH, whatever the environment says.
type CrewSpec struct {
	Session    string
	Name       string
	Harness    string
	Dir        string // absolute
	Role       string // "" when none
	Access     string // "" when not known
	LaunchArgs []string
	Env        map[string]string
	Command    []string
	ClientPath string
	// PaneOptions are set before the harness replaces the placeholder.
	PaneOptions [][2]string
}

// StartCrew kills the window when it cannot be started.
func (s Server) StartCrew(spec CrewSpec) error {
	_, err := s.startCrew(spec)
	return err
}

// startCrew is StartCrew and gives the new boat's pane id.
func (s Server) startCrew(spec CrewSpec) (pane string, err error) {
	target := "=" + spec.Session + ":"
	cdir := literalDir(spec.Dir)
	win, err := s.runSpawn(call{args: append([]string{"new-window", "-d", "-P", "-F", "#{window_id} #{pane_id}", "-t", target, "-n", spec.Name, "-c", cdir, "--"}, placeholder...)})
	if err != nil {
		return "", fmt.Errorf("tmux could not create the crew window: %w", err)
	}
	w, pane, _ := strings.Cut(strings.TrimSpace(win), " ")
	kill := func() { _, _ = s.run(call{args: []string{"kill-window", "-t", w}}) }
	// Its own call, as new-window names no window a chained command can target before the id is back.
	// The marker is no boat's name: it keeps the window from reading as the ship's until the real one comes.
	hold := append([]string{"set-option", "-w", "-t", w, "remain-on-exit", "on", ";"}, windowOption(w, Prefix+"crew-name", crewLaunching)...)
	if _, err := s.run(call{args: hold}); err != nil {
		kill()
		return "", fmt.Errorf("tmux could not start the crew boat: %w", err)
	}
	ended, err := s.endPane(w)
	if err != nil {
		kill()
		return "", fmt.Errorf("tmux could not start the crew boat: %w", err)
	}
	cmds := [][]string{
		{"set-option", "-w", "-t", w, "monitor-bell", "on"},
		{"set-option", "-w", "-t", w, "automatic-rename", "off"},
	}
	opts := [][2]string{{"harness", spec.Harness}, {"dir", spec.Dir},
		{"launched", time.Now().UTC().Format(time.RFC3339)}}
	if spec.Role != "" {
		opts = append(opts, [2]string{"role", spec.Role})
	}
	if spec.Access != "" {
		opts = append(opts, [2]string{"access", spec.Access})
	}
	if len(spec.LaunchArgs) > 0 {
		opts = append(opts, [2]string{"launch-args", EncodeLaunchArgs(spec.LaunchArgs)})
	}
	for _, o := range opts {
		cmds = append(cmds, windowOption(w, Prefix+o[0], o[1]))
	}
	for _, o := range spec.PaneOptions {
		cmds = append(cmds, []string{"set-option", "-p", "-t", pane, Prefix + o[0], o[1]})
	}
	paneEnv, err := s.paneEnvArgs(spec.Session, pane)
	if err != nil {
		kill()
		return "", fmt.Errorf("could not make the ship's private tmux directory: %w", err)
	}
	var envKVs []string
	keys := make([]string, 0, len(spec.Env))
	for k := range spec.Env {
		if k != "PATH" { // the window's PATH is the spawning client's
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		kv := k + "=" + spec.Env[k]
		if len(kv) > MaxMessage {
			kill()
			return "", &LimitError{fmt.Sprintf("environment variable %s is too long to launch", k)}
		}
		envKVs = append(envKVs, kv)
	}
	// The name follows the respawn: a named boat with a dead pane reads as anchored.
	tail := [][]string{{"clear-history", "-t", w}, respawnIsolated(ended, cdir, spec.Dir, envKVs, paneEnv, spec.Command),
		windowOption(w, Prefix+"crew-name", spec.Name)}
	if err := s.respawnWith(spec.ClientPath, cmds, tail); err != nil {
		kill()
		return "", fmt.Errorf("tmux could not start the crew boat: %w", err)
	}
	return pane, nil
}

var errWindowGone = errors.New("crew window is gone")

type windowGone struct{ msg string }

func (e windowGone) Error() string        { return e.msg }
func (e windowGone) Is(target error) bool { return target == errWindowGone }

// tmux never reuses a window id within one server, so an id from a stale read can't
// close another boat's window.
func (s Server) KillWindow(ctx context.Context, windowID string) error {
	out, err := s.run(call{ctx: ctx, args: []string{"kill-window", "-t", windowID}})
	if err == nil {
		return nil
	}
	out = strings.TrimSpace(out)
	if out == "" {
		out = err.Error()
	}
	if strings.Contains(out, "can't find window") {
		return windowGone{out}
	}
	return errors.New(out)
}

// A server that is not up yet has none.
func (s Server) GlobalEnvNames(ctx context.Context) ([]string, error) {
	out, err := s.run(call{ctx: ctx, args: []string{"show-environment", "-g"}})
	if err != nil {
		if strings.Contains(err.Error(), "no server running") || noSocketAnswers(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		names = append(names, strings.TrimPrefix(strings.SplitN(line, "=", 2)[0], "-"))
	}
	return names, nil
}

func (s Server) HasSession(ctx context.Context, name string) bool {
	_, err := s.run(call{ctx: ctx, args: []string{"has-session", "-t", "=" + name}})
	return err == nil
}

// KillSession ends the session. One that is already gone, or whose server went with its last
// session, counts as done: the harness may exit on its own before the kill arrives.
func (s Server) KillSession(ctx context.Context, name string) error {
	_, err := s.run(call{ctx: ctx, args: []string{"kill-session", "-t", "=" + name}})
	if sessionGone(err) {
		return nil
	}
	return err
}

// SessionGone says the server answered that it holds no such session; no answer in time is not gone.
func (s Server) SessionGone(ctx context.Context, name string) bool {
	_, err := s.run(call{ctx: ctx, args: []string{"has-session", "-t", "=" + name}})
	return sessionGone(err)
}

func sessionGone(err error) bool {
	return err != nil && (isNoSession(err) || strings.Contains(err.Error(), "no server running") || noSocketAnswers(err))
}

// noSocketAnswers reports a socket nothing listens on; a permission or path-length error may hide a live session.
func noSocketAnswers(err error) bool {
	m := err.Error()
	return strings.Contains(m, "error connecting") && (strings.Contains(m, "(No such file or directory)") || strings.Contains(m, "(Connection refused)"))
}

// StartDetached starts a session no ship owns (the setup terminal's), on placeholder first to learn the pane id.
func (s Server) StartDetached(name string, cols, rows int, env, argv []string) error {
	target := "=" + name + ":"
	size := []string{"-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)}
	create := append(append([]string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name}, size...), append(append([]string{"--"}, placeholder...), ";", "set-option", "-p", "-t", target, "remain-on-exit", "on", ";", "set-option", "-g", "focus-events", "on")...)
	created, err := s.newSession(name, create, func(_ string, err error) error { return err })
	if err != nil {
		return fmt.Errorf("tmux could not start the setup terminal: %w", err)
	}
	kill := func() { _, _ = s.run(call{args: []string{"kill-session", "-t", target}}) }
	s.primeFocus(name)
	paneEnv, err := s.paneEnvArgs(name, strings.TrimSpace(created))
	if err != nil {
		kill()
		return fmt.Errorf("could not make the setup terminal's private tmux directory: %w", err)
	}
	// A server already running may hold another Claude Code session's variables.
	var hide [][]string
	names := ClaudeSessionVars
	// Setup writes the folder into a new fleet, so only one the caller names reaches it.
	if !slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") }) {
		names = append(slices.Clip(names), "CLAUDE_CONFIG_DIR")
	}
	for _, k := range names {
		hide = append(hide, []string{"set-environment", "-r", "-t", target, k})
	}
	ended, err := s.endPane(target)
	if err != nil {
		kill()
		return fmt.Errorf("tmux could not start the setup terminal: %w", err)
	}
	tail := [][]string{{"clear-history", "-t", target}, respawnIsolated(ended, "", "", env, paneEnv, argv),
		{"set-option", "-p", "-u", "-t", target, "remain-on-exit"}}
	if err := s.respawnWith("", hide, tail); err != nil {
		kill()
		return fmt.Errorf("tmux could not start the setup terminal: %w", err)
	}
	return nil
}

type ChatOptions struct {
	Model, Effort, Fleet string
	Harness              string // "" for a session started before the harness was recorded
	Build                string // "" for a session started before the build was recorded
	Transcript           string // "<unix ns> <source> <path>", "" before the first SessionStart
}

// The chat can write any of these options. The transcript is read last, so a separator
// in it can't shift the others.
func (s Server) ReadChatOptions(ctx context.Context, pane string) (ChatOptions, error) {
	if err := refuseEncoded(pane); err != nil {
		return ChatOptions{}, err
	}
	format := strings.Join([]string{unprintable("#{" + ChatModelOption + "}"), unprintable("#{" + ChatEffortOption + "}"),
		unprintable("#{" + ChatFleetOption + "}"), unprintable("#{" + ChatHarnessOption + "}"),
		unprintable("#{" + ChatBuildOption + "}"), "#{" + TranscriptOption + "}"}, sep)
	out, err := s.run(call{ctx: ctx, utf8After: true, args: []string{"display-message", "-p", "-t", pane, format}})
	if err != nil {
		return ChatOptions{}, err
	}
	f := strings.SplitN(strings.TrimSuffix(out, "\n"), sep, 6)
	if len(f) != 6 {
		return ChatOptions{}, fmt.Errorf("unexpected options %q", out)
	}
	return ChatOptions{Model: f[0], Effort: f[1], Fleet: f[2], Harness: f[3], Build: f[4], Transcript: f[5]}, nil
}

// The value is untrusted: anything running in the pane can write it.
func (s Server) ReadPaneOption(ctx context.Context, pane, name string) (string, error) {
	if err := refuseEncoded(pane); err != nil {
		return "", err
	}
	out, err := s.run(call{ctx: ctx, utf8After: true, args: []string{"display-message", "-p", "-t", pane, "#{" + Prefix + name + "}"}})
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(out, "\n"), nil
}

// ReadPaneStartCommand is the command the pane was started with; unlike a pane option, `set-option` cannot change it.
func (s Server) ReadPaneStartCommand(ctx context.Context, pane string) (string, error) {
	if err := refuseEncoded(pane); err != nil {
		return "", err
	}
	out, err := s.run(call{ctx: ctx, utf8After: true, args: []string{"display-message", "-p", "-t", pane, "#{pane_start_command}"}})
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(out, "\n"), nil
}

// ReadPanePID is the process id of the pane's first process.
func (s Server) ReadPanePID(ctx context.Context, pane string) (int, error) {
	if err := refuseEncoded(pane); err != nil {
		return 0, err
	}
	out, err := s.run(call{ctx: ctx, utf8After: true, args: []string{"display-message", "-p", "-t", pane, "#{pane_pid}"}})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// parseSize reads "COLSxROWS".
func parseSize(s string) (cols, rows int, ok bool) {
	a, b, found := strings.Cut(s, "x")
	cols, e1 := strconv.Atoi(a)
	rows, e2 := strconv.Atoi(b)
	return cols, rows, found && e1 == nil && e2 == nil && cols > 0 && rows > 0
}

// LoadBuffer passes text on stdin, so it never goes on a command line.
func (s Server) LoadBuffer(ctx context.Context, buf, text string) error {
	_, err := s.run(call{ctx: ctx, stdin: text, args: []string{"load-buffer", "-b", buf, "-"}})
	return err
}

// PasteBuffer pastes the buffer into the pane as one bracketed paste and deletes
// it. keepLF keeps LF as LF.
func (s Server) PasteBuffer(ctx context.Context, pane, buf string, keepLF bool) error {
	if err := refuseEncoded(pane); err != nil {
		return err
	}
	args := []string{"paste-buffer", "-p"}
	if keepLF {
		args = append(args, "-r")
	}
	_, err := s.run(call{ctx: ctx, args: append(args, "-d", "-b", buf, "-t", pane)})
	return err
}

func (s Server) DeleteBuffer(ctx context.Context, buf string) error {
	_, err := s.run(call{ctx: ctx, args: []string{"delete-buffer", "-b", buf}})
	return err
}

// CapturePane is the text the pane shows now, with wrapped lines joined.
func (s Server) CapturePane(ctx context.Context, pane string) (string, error) {
	if err := refuseEncoded(pane); err != nil {
		return "", err
	}
	return s.run(call{ctx: ctx, utf8After: true, args: []string{"capture-pane", "-p", "-J", "-t", pane}})
}

// SendLiteral types text into the pane as it is, so a slash command runs.
// SendLiteral types text as is; the -- keeps text that starts with a dash from reading as a flag.
func (s Server) SendLiteral(ctx context.Context, pane, text string) error {
	if err := refuseEncoded(pane); err != nil {
		return err
	}
	_, err := s.run(call{ctx: ctx, args: []string{"send-keys", "-t", pane, "-l", "--", text}})
	return err
}

func (s Server) SendEnter(ctx context.Context, pane string) error {
	if err := refuseEncoded(pane); err != nil {
		return err
	}
	_, err := s.run(call{ctx: ctx, args: []string{"send-keys", "-t", pane, "Enter"}})
	return err
}

// ShipTarget is the ship's own window, never "=session": that is whichever
// window is current.
func ShipTarget(session string) string { return "=" + session + ":^" }

func CrewTarget(session, windowID string) string { return "=" + session + ":" + windowID }

// ExecAttach replaces this process with tmux. ignore-size keeps the size the bridge gave
// the pane, and the user's own tmux config runs, as with `tmux attach`.
func ExecAttach(tmux, socket, target string, readOnly bool) error {
	argv := []string{tmux, "-u", "-S", socket, "attach", "-f", "ignore-size"}
	if readOnly {
		argv = append(argv, "-r")
	}
	return syscall.Exec(tmux, append(argv, "-t", target), os.Environ())
}

// MaxPaste is the longest message, after CleanMessage, that a send route takes.
const MaxPaste = 16 << 10

// CleanMessage makes text safe to paste: an escape could end the bracketed paste early.
func CleanMessage(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, text)
	return strings.TrimSpace(text)
}

// PasteMessage pastes text into the pane as one bracketed paste, then presses Enter.
// The text goes to tmux on stdin, never on a command line or through a shell.
func (s Server) PasteMessage(ctx context.Context, pane, text string) error {
	if err := s.pasteText(ctx, "admiral-msg-", pane, text, true); err != nil {
		return err
	}
	return s.SendEnter(ctx, pane)
}

// pasteText pastes text as one bracketed paste and presses no key.
func (s Server) pasteText(ctx context.Context, prefix, pane, text string, keepLF bool) error {
	if err := refuseEncoded(pane); err != nil { // before the buffer is loaded
		return err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	buf := prefix + hex.EncodeToString(b[:])
	if err := s.LoadBuffer(ctx, buf, text); err != nil {
		return saidError{kind: ErrTextNotLoaded, said: err}
	}
	if err := s.PasteBuffer(ctx, pane, buf, keepLF); err != nil {
		_ = s.DeleteBuffer(ctx, buf)
		return err
	}
	return nil
}

func (s Server) SendEscape(ctx context.Context, pane string) error {
	if err := refuseEncoded(pane); err != nil {
		return err
	}
	_, err := s.run(call{ctx: ctx, args: []string{"send-keys", "-t", pane, "Escape"}})
	return err
}
