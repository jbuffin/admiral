// Package sessionhost is Admiral's one control-mode connection to its own tmux server.
// tmux sends no notification when an option changes or a pane dies, so the host polls
// list-panes; window_bell_flag is unreliable, so an alert-bell hook stamps @admiral-bell.
package sessionhost

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
)

// Internal is the hidden session control mode is attached to. No ship name
// slugs to it, and it is never reported.
const Internal = "_admiral"

// SetupName is the session that runs `admiral setup` for the browser; not a ship.
const SetupName = "_setup"

// ChatName is the one session older Admirals ran the AdmiralBot chat in; not a ship.
const ChatName = "_chat"

// ChatPrefix starts the name of each fleet's chat session; none is a ship.
const ChatPrefix = "_chat-"

// ChatSession is the tmux session of a fleet's chat.
func ChatSession(fleet string) string { return ChatPrefix + fleet }

// ChatFleetOfSession is the fleet key a chat session's name carries.
func ChatFleetOfSession(name string) (string, bool) { return strings.CutPrefix(name, ChatPrefix) }

// IsChatSession is true for every session the chat runs in, now or in an older Admiral.
func IsChatSession(name string) bool {
	return name == ChatName || strings.HasPrefix(name, ChatPrefix)
}

// SetupTerminalEnv is set in the setup session, so `admiral setup` holds an error on screen.
const SetupTerminalEnv = "ADMIRAL_SETUP_TERMINAL"

const Prefix = "@admiral-"

const PollInterval = 500 * time.Millisecond

// With -u every tmux prints a tab as it is; before 3.6 it prints \x1f in a command's output as the text \037.
const sep = "\t"

// tmux prints option values raw, so an agent's newline could forge a row; unprintable is a
// second layer, since tmux copies invalid UTF-8 through raw and only the nonce holds then.
var format = unprintable(rawFormat)

func newNonce() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // the system has no randomness; a fixed nonce would be none
	}
	return hex.EncodeToString(b[:])
}

// Option text can't know the read's nonce, so it forges neither a row nor the end marker, a format tmux skips once out of time.
func rowFormat(nonce string) string { return nonce + sep + format + sep + "#{l:" + nonce + "}" }

// ownRows splits the rows carrying the nonce into whole ones and those tmux cut short.
func ownRows(rows []string, nonce string) (whole, cut []string) {
	for _, r := range rows {
		rest, ok := strings.CutPrefix(r, nonce+sep)
		if !ok {
			continue
		}
		if body, ended := strings.CutSuffix(rest, sep+nonce); ended {
			whole = append(whole, body)
		} else {
			cut = append(cut, rest)
		}
	}
	return whole, cut
}

// tmux 3.8 stops a format after 100ms, so a stalled server returns rows cut short; read again.
const rowReads = 3

// paneEnded says tmux knows how a row's process ended; pane_dead alone only says the pty closed.
func paneEnded(f []string) bool { return f[1] == "1" && (f[2] != "" || f[3] != "") }

// unreapedServer is the tmux server's pid in a row for a closed pty with no exit, which tmux before 3.6
// stays in when utempter drops the SIGCHLD; 0 for any other row. kill reads 1 and below as many processes.
func unreapedServer(row string) int {
	f := strings.Split(row, sep)
	if len(f) != fixedFields+len(optionNames)+tailFields || f[1] != "1" || paneEnded(f) {
		return 0
	}
	if pid, err := strconv.Atoi(f[len(f)-1]); err == nil && pid > 1 {
		return pid
	}
	return 0
}

// markLateReaps sets ReapedLate on a dead pane this Host first met unreaped and never saw run: tmux collected it only
// at a signal, so its death time is that signal. A pane seen running died while Admiral watched, within a poll of its time.
// It runs under pollMu, which guards lifeSeen.
func (h *Host) markLateReaps(sessions map[string]Session, unreaped []string) {
	if h.lifeSeen == nil {
		h.lifeSeen = map[string]*life{}
	}
	for name := range h.lifeSeen {
		if _, ok := sessions[name]; !ok {
			delete(h.lifeSeen, name)
		}
	}
	for name, s := range sessions {
		l := h.lifeSeen[name]
		if l == nil {
			l = &life{}
			h.lifeSeen[name] = l
		}
		switch {
		case slices.Contains(unreaped, name):
			l.unreaped = true
		case !s.PaneDead:
			l.alive = true
		}
		if s.PaneDead && l.unreaped && !l.alive {
			s.ReapedLate = true
			sessions[name] = s
		}
		if !s.PaneDead && slices.Contains(unreaped, name) {
			s.Unreaped = true
			sessions[name] = s
		}
	}
}

type life struct{ alive, unreaped bool }

// readRows is readUncut, read once more if a pane's exit was not yet collected and reap signaled tmux to
// collect it. The signal waits on nothing, so tmux may not have acted yet: that pane then reads as running.
//
// reaped names the sessions whose exit that signal collected: tmux dates their death at the signal.
func readRows(read func(nonce string) ([]string, error), reap func(pid int) error) (whole, cut, reaped []string, err error) {
	whole, cut, err = readUncut(read)
	if err != nil {
		return whole, cut, nil, err
	}
	for _, row := range whole {
		if pid := unreapedServer(row); pid != 0 {
			if reap(pid) != nil {
				break
			}
			for _, r := range whole {
				if unreapedServer(r) != 0 {
					name, _, _ := strings.Cut(r, sep)
					reaped = append(reaped, name)
				}
			}
			whole, cut, err = readUncut(read)
			return whole, cut, reaped, err
		}
	}
	return whole, cut, nil, nil
}

// readUncut calls read with a fresh nonce until no row is cut, rowReads times at most.
func readUncut(read func(nonce string) ([]string, error)) (whole, cut []string, err error) {
	for range rowReads {
		nonce := newNonce()
		rows, err := read(nonce)
		if err != nil {
			return nil, nil, err
		}
		if whole, cut = ownRows(rows, nonce); len(cut) == 0 {
			break
		}
	}
	return whole, cut, nil
}

// partial: a cut row named no known session, so one missing from this read may still be there.
// cutKnown: a cut row of a known session, which a later read may give whole; a malformed row stays malformed.
func parseRead(whole, cut []string, known map[string]bool) (sessions map[string]Session, unreadable []string, partial, cutKnown bool) {
	sessions, unreadable = parseRows(whole, known)
	for _, row := range cut {
		name, _, named := strings.Cut(row, sep) // without a separator the name itself may be cut
		if !named || !known[name] {
			partial = true
			continue
		}
		if name == Internal {
			continue
		}
		cutKnown = true
		if !slices.Contains(unreadable, name) {
			delete(sessions, name)
			unreadable = append(unreadable, name)
		}
	}
	if partial {
		for name := range known {
			if _, read := sessions[name]; !read && name != Internal && !slices.Contains(unreadable, name) {
				unreadable = append(unreadable, name)
			}
		}
	}
	sort.Strings(unreadable)
	return sessions, unreadable, partial, cutKnown
}

// A range of literal bytes: the colon in [[:cntrl:]] would end a tmux format modifier.
const ctrl = "[\x01-\x1f\x7f]"

var freeText = regexp.MustCompile(`#\{(session_name|pane_current_path|@[a-z_-]+)\}`)

func unprintable(f string) string {
	return freeText.ReplaceAllString(f, "#{s/"+ctrl+"/ /:$1}")
}

const rawFormat = "#{session_name}" + sep + "#{pane_dead}" + sep + "#{pane_dead_status}" + sep +
	"#{pane_dead_signal}" + sep + "#{pane_dead_time}" + sep + "#{@admiral-bell}" + sep + "#{@admiral-state}" + sep +
	"#{@admiral-reason}" + sep + "#{@admiral-name}" + sep + "#{@admiral-fleet}" + sep + "#{@admiral-fleet-name}" + sep +
	"#{@admiral-fleet-color}" + sep + "#{@admiral-harness}" + sep + "#{@admiral-dir}" + sep +
	"#{@admiral-skill}" + sep + "#{@admiral-source}" + sep + "#{@admiral-order}" + sep + "#{@admiral-order_station}" + sep + "#{@admiral-launching-station}" + sep + "#{@admiral-launching-fleet}" + sep + "#{@admiral-sent-by-station}" + sep +
	"#{@admiral-launched}" + sep + "#{@admiral-first-launched}" + sep + "#{@admiral-title}" + sep + "#{@admiral-url}" + sep + "#{@admiral-link}" + sep + "#{@admiral-titled}" + sep + "#{@admiral-issues}" + sep + "#{@admiral-panel}" + sep + "#{@admiral-resources}" + sep + "#{@admiral-prs}" + sep + "#{@admiral-reviewing}" + sep + "#{@admiral-launch-prs}" + sep +
	"#{@admiral-origin-source}" + sep + "#{@admiral-origin-panel}" + sep + "#{@admiral-model}" + sep + "#{@admiral-skill-kind}" + sep + "#{@admiral-round}" + sep + "#{@admiral-via}" + sep + "#{@admiral-chat}" + sep + "#{@admiral-routine}" + sep + "#{@admiral-commitment}" + sep + "#{@admiral-scout}" + sep + "#{@admiral-drafting}" + sep + "#{@admiral-local-only}" + sep + "#{@admiral-branch}" + sep + "#{@admiral-prompt-key}" + sep +
	"#{@admiral-" + OptEnded + "}" + sep + "#{@admiral-" + OptNeedsCount + "}" + sep +
	"#{@admiral-" + OptNeedsSecs + "}" + sep + "#{@admiral-" + OptStopSince + "}" + sep + "#{@admiral-" + OptClosedCrew + "}" + sep + "#{@admiral-" + OptReturning + "}" + sep + "#{@admiral-" + OptStoppedBy + "}" + sep + "#{@admiral-" + OptHanding + "}" + sep + "#{@admiral-" + OptHandFailed + "}" + sep + "#{@admiral-" + OptUnsent + "}" + sep + "#{@admiral-" + OptStopID + "}" + sep + "#{@admiral-" + OptStopAnswered + "}" + sep + "#{@admiral-" + OptAutopilot + "}" + sep + "#{" + CrewDoneOption + "}" + sep + "#{" + CopilotVersionOption + "}" + sep + "#{@admiral-" + OptSeenAlive + "}" + sep + "#{" + ConversationOption + "}" + sep +
	CrewNameFormat + sep + "#{pane_id}" + sep + "#{window_id}" + sep + "#{" + ActivityOption + "}" + sep +
	"#{@admiral-role}" + sep + "#{" + CrewTranscriptOption + "}" + sep + "#{" + SubagentsOption + "}" + sep + "#{pane_current_path}" + sep + "#{" + accessOption + "}" + sep + "#{" + launchArgsOption + "}" + sep + "#{pid}"

// Outcome-log bookkeeping: the marker of a ship whose `ended` was written, and the needs-you tally.
const (
	OptEnded      = "ended"
	OptNeedsCount = "needs-count"
	OptNeedsSecs  = "needs-s"
	OptStopSince  = "stop-since"
	// OptStopID is the id of the prompt the pane waits on; OptStopAnswered is "<stop id> <via>" once a ships route answered it.
	OptStopID = "stop-id"
	// OptRaised is when a Copilot pane's prompt was raised, in Unix milliseconds, until Admiral has seen it end.
	OptRaised = "raised-at"
	// OptAnswered is when a Copilot pane's question was last answered, in Unix milliseconds.
	OptAnswered = "answered-at"
	// OptWaiting is what a Copilot pane without a server waits on in its terminal.
	OptWaiting = "waiting"
	// OptTold is the stop id of the terminal prompt last announced.
	OptTold         = "announced"
	OptStopAnswered = "stop-answered"
	// OptReturning is "queued" until the clean-up prompt is typed, then "sent" until the ship is stopped.
	OptReturning = "returning"
	// OptStoppedBy is why Admiral ended the harness while keeping the pane: wall_clock:<minutes>.
	OptStoppedBy = "stopped-by"
	// OptStoppedHow is the pane's: which step of EndHarness ended its program.
	OptStoppedHow        = "stopped-how"
	StoppedHowClosed     = "closed"
	StoppedHowTerminated = "terminated"
	// OptHanding is "queued" until the hand-to-Commodore prompt is typed, then "sent" until the ship is relaunched or the hand fails.
	OptHanding = "handing"
	// OptHandFailed is why the last hand to Commodore failed on a ship that stayed live; the next hand clears it.
	OptHandFailed = "hand-failed"
	// OptUnsent is why a prompt Admiral typed by itself may not have arrived; the next turn unsets it.
	OptUnsent = "unsent"
	// OptAutopilot is "1" on a ship launched with autopilot.
	OptAutopilot = "autopilot"
	// OptCrewDone is CrewDoneOption as a session's Options name it.
	OptCrewDone = "crew-done"
	// OptCopilotVersion is CopilotVersionOption as a session's Options name it.
	OptCopilotVersion = "copilot-cli-version"
	// OptSeenAlive is the last time Admiral saw the ship's pane running (RFC 3339), written at most once a second.
	OptSeenAlive = "seen-alive"
	// OptConversation is ConversationOption as a session's Options name it.
	OptConversation = "conversation"
)

const fixedFields = 8

// The pid stays last: unreapedServer reads it from the end.
const tailFields = 11

// optionNames are in the order format lists them.
var optionNames = []string{"name", "fleet", "fleet-name", "fleet-color", "harness", "dir",
	"skill", "source", "order", "order_station", "launching-station", "launching-fleet", "sent-by-station", "launched", "first-launched", "title", "url", "link", "titled", "issues", "panel", "resources", "prs", "reviewing", "launch-prs", "origin-source", "origin-panel", "model", "skill-kind", "round", "via", "chat", "routine", "commitment", "scout", "drafting", "local-only", "branch", "prompt-key", OptEnded, OptNeedsCount, OptNeedsSecs, OptStopSince, OptClosedCrew, OptReturning, OptStoppedBy, OptHanding, OptHandFailed, OptUnsent, OptStopID, OptStopAnswered, OptAutopilot, OptCrewDone, OptCopilotVersion, OptSeenAlive, OptConversation}

type Session struct {
	Name       string
	Options    map[string]string // without the @admiral- prefix; every name in optionNames is present
	State      string            // the pane option @admiral-state, "" until a hook sets it
	Reason     string            // the pane option @admiral-reason: why the ship needs you, "" when it does not
	PaneDead   bool
	ExitStatus int       // valid when PaneDead and Signal is empty
	Signal     string    // the signal that killed the pane, e.g. "kill"; then there is no exit status
	DeadTime   time.Time // when the pane died, at tmux's one-second resolution; zero while it lives
	// ReapedLate says tmux collected the exit only when Admiral signaled it, so DeadTime is that moment and not the death.
	ReapedLate bool
	// Unreaped says the pane reads as running only because tmux has not collected its exit yet; the next poll reads it dead.
	Unreaped  bool
	BellStamp string    // changes on every bell
	Activity  time.Time // the @admiral-activity stamp: SessionStart or any hook; zero before the first
	PaneID    string    // the ship's own pane, so writes never land on a crew boat's
	// Crew, Subagents and ClashedCrew are no part of set()'s event diff. Subagents is empty once the ship's pane is dead.
	Crew      []Crew
	Subagents []Subagent
	// ClashedCrew names are claimed by two windows: neither is in Crew, and the name is still taken.
	ClashedCrew []string
	// PanePaths is every pane's current directory, by window then pane; a path is whatever the pane's process chose.
	PanePaths []string
	// Socket is the tmux server the session lives on; a Set fills it in.
	Socket string
}

// The chat's Claude can set options on its own session and must not make itself a
// ship by setting @admiral-name.
func (s Session) IsShip() bool {
	return s.Name != Internal && s.Name != SetupName && !IsChatSession(s.Name) && s.Options["name"] != ""
}

type EventKind int

const (
	SessionAdded EventKind = iota
	SessionRemoved
	OptionChanged // Option holds the name without the prefix, Value the new value
	PaneDied      // Status is the exit status, or Signal names the signal
	Bell
	Resumed // the first read after a Reset
	Reset   // the connection to tmux was lost: no sessions are known until it is back
	Gone    // a Fleet tmux server is dead and stays dead until Ensure: Sessions holds the names it last held
	Lagged  // events were dropped for a subscriber that did not keep up; read Snapshot to catch up
)

type Event struct {
	Kind    EventKind
	Session string
	Option  string
	Value   string
	Status  int
	Signal  string // PaneDied: set when a signal killed the pane (Status is then 0)
	// Socket is the tmux server the event came from.
	Socket string
	// Sessions is the names a Gone server last held, without _admiral.
	Sessions []string
}

type Host struct {
	sock      string
	tmux      string // the tmux binary
	env       []string
	pollEvery time.Duration // how often a quiet host reads again; tests shorten it
	// retryEvery is the wait before Run reconnects; tests shorten it.
	retryEvery time.Duration
	// HoldReconnect, when set before Run, is called after a lost connection; Run reconnects only once it returns.
	// Only the test build sets it.
	HoldReconnect func(ctx context.Context)
	// home holds harness/bell.sh, one script for every server; empty means the socket's directory.
	home string
	// noStart makes connect refuse to start a server (tmux -N), so a server that died is never revived by a reconnect.
	noStart bool
	// alwaysReset sends Reset for every loss, even with no ships held; a Set's fleet members do.
	alwaysReset bool
	// forward gets every event too; a Set merges them.
	forward func(Event)
	// focus, when set, hears every pane's state at each read.
	focus      *focusDesk
	moves      focusMoves
	noFocusLog sync.Once
	// reap signals the tmux server to collect its children; tests record it.
	reap func(pid int) error
	// lifeSeen is what markLateReaps has seen of each session; pollMu guards it.
	lifeSeen map[string]*life
	// stalls is shared by every server of a Set; onStall runs before a server is marked there.
	stalls  *stalls
	onStall func()
	// onRead runs after each successful read.
	onRead func()
	// onFirst gets the first read's session names before anything can list them.
	onFirst func(names []string)

	mu       sync.Mutex
	sessions map[string]Session
	order    []string
	clashes  map[string]bool // crew names two windows claim, as last logged
	unread   map[string]bool // sessions seen but unreadable (their row was malformed)
	subs     map[chan Event]*subscriber

	cmdMu sync.Mutex // one command at a time on the control connection
	stdin io.Writer
	rep   chan reply
	// bound replaces the wait for a command's reply, so a test ends it on a signal; nil is answerWithin.
	bound commandBound
	queue []*inflight // command lists tmux has not finished answering, oldest first

	lost bool // set by a failed connection, until the next successful read

	deliverMu sync.Mutex // one delivery at a time, so a subscriber's Lagged precedes its later events

	pollMu sync.Mutex // a read and publishing it, together, so reads land in order
	wake   chan struct{}
	ready  chan struct{} // closed after the first successful read
	once   sync.Once
}

func New(tmux, sock string) *Host {
	return &Host{reap: reapServer, stalls: newStalls(), sock: sock, tmux: tmux, env: clientEnv("TMUX", "TMUX_PANE"), pollEvery: PollInterval, retryEvery: time.Second, sessions: map[string]Session{},
		subs: map[chan Event]*subscriber{}, wake: make(chan struct{}, 1), ready: make(chan struct{})}
}

func (h *Host) Socket() string { return h.sock }

// Sessions returns the ships' sessions in a stable order (by name).
func (h *Host) Sessions() []Session {
	out, _ := h.Snapshot()
	return out
}

// Snapshot is Sessions, and whether the connection to tmux is lost: then the
// list is empty because nothing is known, not because the ships are gone.
func (h *Host) Snapshot() (sessions []Session, lost bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Session, 0, len(h.order))
	for _, n := range h.order {
		out = append(out, h.sessions[n])
	}
	return out, h.lost
}

// Unreadable lists the sessions tmux reports but whose options could not be
// read (a value with a newline, say). They are alive: callers that decide
// what is gone, such as the position pruning, must count them.
func (h *Host) Unreadable() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.unread))
	for n := range h.unread {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// subscriber is read only under deliverMu.
type subscriber struct{ lagged bool }

// Subscribe returns a channel of events. A subscriber that doesn't keep up
// loses events rather than stalling the host; it gets Lagged before its next event and should call Sessions to catch up.
func (h *Host) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, SubscriberBuffer)
	h.mu.Lock()
	h.subs[ch] = &subscriber{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *Host) Ready() <-chan struct{} { return h.ready }

// Known says a read has succeeded and the connection is not lost; otherwise an
// empty list means nothing is known.
func (h *Host) Known() bool {
	select {
	case <-h.ready:
	default:
		return false
	}
	_, lost := h.Snapshot()
	return !lost
}

// Sync returns once the new read is published.
func (h *Host) Sync(ctx context.Context) error { return h.poll(ctx) }

// Refresh asks for a read now (after a launch, say) and returns without waiting.
func (h *Host) Refresh() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Run reconnects if tmux goes away; while the server is gone there are no ships.
func (h *Host) Run(ctx context.Context) {
	for ctx.Err() == nil {
		err := h.connect(ctx)
		h.set(nil, nil, false, false)
		// A server that stops answering is logged once, as it is marked.
		if err != nil && ctx.Err() == nil && !errors.Is(err, ErrNoAnswer) {
			fmt.Fprintln(os.Stderr, "admiral: tmux:", err)
		}
		if h.HoldReconnect != nil && ctx.Err() == nil {
			h.HoldReconnect(ctx)
		}
		select {
		case <-ctx.Done():
		case <-time.After(h.retryEvery):
		}
	}
}

// errNoPtyStart is a connect whose client could not open a pty for its first session, which a start can try again.
var errNoPtyStart = errors.New("tmux could not open a terminal to start its server")

func (h *Host) connect(ctx context.Context) error {
	err := h.connectOnce(ctx, false)
	if errors.Is(err, errStartedSince) {
		err = h.connectOnce(ctx, true)
	}
	return err
}

// errStartedSince is a connect refused by a server that was starting and now listens.
var errStartedSince = errors.New("the tmux server was still starting")

func (h *Host) connectOnce(ctx context.Context, retried bool) (err error) {
	args := []string{"-f", "/dev/null", "-S", h.sock, "-u"}
	served, err := guardStart(ctx, h.sock)
	if err != nil {
		if ctx.Err() == nil {
			h.stall(err)
		}
		return err
	}
	if h.noStart || served {
		args = append([]string{"-N"}, args...)
	}
	cmd := exec.CommandContext(ctx, h.tmux, append(args, "-C", "new-session", "-A", "-s", Internal, "tail", "-f", "/dev/null")...)
	cmd.Dir = filepath.Dir(h.sock)
	cmd.Env = h.env
	var errOut strings.Builder
	cmd.Stderr = &errOut
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	p := &parser{replies: make(chan reply, 16), notify: func(line string) {
		if strings.HasPrefix(line, "%sessions-changed") || h.moves.note(line) {
			h.Refresh()
		}
	}}
	parsed := make(chan error, 1)
	go func() { parsed <- p.run(stdout); close(p.replies) }()

	h.cmdMu.Lock()
	h.stdin, h.rep, h.queue = stdin, p.replies, nil
	h.cmdMu.Unlock()
	defer func() {
		_ = stdin.Close()
		h.cmdMu.Lock()
		h.stdin, h.rep = nil, nil
		h.cmdMu.Unlock()
		// The client of a stuck server exits only once the server wakes or dies, so say so before waiting.
		if errors.Is(err, ErrNoAnswer) {
			h.stall(err)
		}
		go func() {
			for range p.replies { // late ones would fill the channel and keep the client from exiting
			}
		}()
		_ = cmd.Wait()
		// A client that may not start a server is refused by a live one whose backlog filled up.
		if ctx.Err() == nil && refusedText(errOut.String()) {
			switch again, refused := afterRefusal(ctx, h.sock, retried); {
			case refused != nil:
				if ctx.Err() == nil {
					h.stall(refused)
				}
				err = refused
			case again:
				err = errStartedSince
			}
		}
		if strings.Contains(errOut.String(), noPty) {
			err = errors.Join(err, errNoPtyStart)
		}
	}()

	hook, err := h.bellHook()
	if err != nil {
		return err
	}
	for _, c := range []string{"set-option -g history-limit 10000", "set-option -g focus-events on", hook} {
		if _, err := h.command(ctx, c); err != nil {
			return err
		}
	}
	if h.focus != nil {
		v, err := h.command(ctx, "display-message -p '#{version}'")
		if err != nil {
			return err
		}
		if len(v) == 1 && !FocusFormats(v[0]) {
			h.noFocusLog.Do(func() {
				log.Printf("admiral: tmux %s at %s cannot say which panes want focus reports (3.8 can), so none are sent", v[0], h.sock)
			})
		}
	}
	for ctx.Err() == nil {
		if err := h.poll(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-h.wake:
		case <-time.After(h.pollEvery):
		case err := <-parsed:
			return fmt.Errorf("control connection closed: %v", err)
		}
	}
	return ctx.Err()
}

// The script stamps the ringing pane with the time and its own pid, so two bells in a second differ.
// It is one file for every server and takes the socket as its first argument, so a bell on one server marks only that server's pane.
func (h *Host) bellHook() (string, error) {
	h.mu.Lock()
	home := h.home
	h.mu.Unlock()
	if home == "" {
		home = filepath.Dir(h.sock)
	}
	script := filepath.Join(home, "harness", "bell.sh")
	body := "#!/bin/sh\n" + shQuote(h.tmux) + ` -S "$1" set-option -p -t "$3" @admiral-bell "$(date +%s)-$$"` + "\n" + crewBell(h.tmux)
	if err := os.MkdirAll(filepath.Dir(script), 0o700); err != nil {
		return "", err
	}
	// Written aside and renamed, so a server running the script never reads half of it while another host rewrites it.
	if err := savefile.Write(script, []byte(body), savefile.Options{Mode: 0o700}); err != nil {
		return "", err
	}
	run := "run-shell -b " + tmuxQuote(shQuote(script)+" #{q:socket_path} #{q:hook_session_name} #{hook_window}")
	return "set-hook -g alert-bell " + tmuxQuote(run), nil
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// # is left for format expansion.
func tmuxQuote(s string) string {
	// A raw line break would end the control-mode command line and start another.
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `"'$'"`, "\n", `\n`, "\r", `\r`).Replace(s) + `"`
}

// stall marks the server as not answering and publishes it as lost.
func (h *Host) stall(why error) {
	h.pollMu.Lock() // so no read that is under way publishes after this
	defer h.pollMu.Unlock()
	if h.onStall != nil {
		h.onStall()
	}
	h.stalls.mark(h.sock, why)
	h.set(nil, nil, false, false)
}

func (h *Host) poll(ctx context.Context) error {
	_, err := h.read(ctx)
	return err
}

// read is one poll; incomplete says a cut row left a known session unread, so the published sessions may lack a recent write.
func (h *Host) read(ctx context.Context) (incomplete bool, err error) {
	h.pollMu.Lock()
	defer h.pollMu.Unlock()
	var known map[string]bool
	rows, cut, reaped, err := readRows(func(nonce string) ([]string, error) {
		names, err := h.command(ctx, "list-sessions -F '#{session_name}'")
		if err != nil {
			return nil, err
		}
		known = map[string]bool{}
		for _, n := range names {
			known[n] = true
		}
		lines, err := h.command(ctx, "list-panes -a -F '"+rowFormat(nonce)+"'")
		for i := range lines {
			lines[i] = readBack(h.tmux, lines[i])
		}
		return lines, err
	}, h.reap) // a pane left unreaped reads as running, and the next poll asks again
	if err != nil {
		return false, err
	}
	next, unreadable, partial, cutKnown := parseRead(rows, cut, known)
	h.markLateReaps(next, reaped)
	h.noteClashes(crewClashes(rows, known))
	if h.onFirst != nil && !closed(h.ready) {
		h.onFirst(slices.Collect(maps.Keys(next)))
	}
	h.stalls.clear(h.sock)
	h.set(next, unreadable, partial, true)
	h.once.Do(func() { close(h.ready) })
	if h.focus != nil {
		// A failure here is the control connection's, which the next command reports.
		if lines, err := h.command(ctx, "list-panes -a -F '"+paneStateFormat+"'"); err == nil {
			// Taken after the rows, so every write tmux made before a noted move is answered by this pass.
			h.focus.read(ctx, h.sock, lines, h.moves.take())
		}
	}
	if h.onRead != nil {
		h.onRead()
	}
	return cutKnown, nil
}

// inflight is a command list written to tmux and not yet fully answered.
type inflight struct {
	left  int // replies still to come
	lines []string
	err   error
}

// take records the next reply for the list. tmux stops a list at its first
// failing command, so an error reply is the list's last.
func (s *inflight) take(r reply) {
	s.left--
	s.lines = r.lines
	if r.err != nil {
		s.err, s.left = r.err, 0
	}
}

var (
	errNotConnected = errors.New("not connected")
	errConnClosed   = errors.New("control connection closed")
)

// answerWithin is how long a tmux command may take before the server counts as stuck.
const answerWithin = 10 * time.Second

type commandBound func(parent context.Context, sock string) (context.Context, context.CancelFunc)

func (h *Host) boundCommand(ctx context.Context) (context.Context, context.CancelFunc) {
	if h.bound != nil {
		return h.bound(ctx, h.sock)
	}
	return context.WithTimeout(ctx, answerWithin)
}

func (h *Host) command(ctx context.Context, line string) ([]string, error) {
	return h.commandList(ctx, line)
}

// tmux runs the `;`-joined list as one unit, so no other client's command lands between them.
// A list that gives up stays in the queue and later lists discard its replies, so none reads another's.
func (h *Host) commandList(ctx context.Context, cmds ...string) ([]string, error) {
	if len(cmds) == 0 {
		return nil, fmt.Errorf("no commands to send")
	}
	h.cmdMu.Lock()
	defer h.cmdMu.Unlock()
	if h.stdin == nil {
		return nil, errNotConnected
	}
	line := strings.Join(cmds, " ; ")
	if _, err := io.WriteString(h.stdin, line+"\n"); err != nil {
		return nil, err
	}
	mine := &inflight{left: len(cmds)}
	h.queue = append(h.queue, mine)
	for mine.left > 0 {
		wait, cancel := h.boundCommand(ctx)
		select {
		case r, ok := <-h.rep:
			cancel()
			if !ok {
				return nil, errConnClosed
			}
			head := h.queue[0]
			if head.take(r); head.left == 0 {
				h.queue = h.queue[1:]
			}
		case <-wait.Done():
			cancel()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%q: %w", line, ErrNoAnswer)
		}
	}
	return mine.lines, mine.err
}

// A crew boat's row never sets a session field, only joins Crew. An option value can split or
// forge a row, so a session whose rows have the wrong length or disagree is unreadable.
func parseRows(rows []string, known map[string]bool) (sessions map[string]Session, unreadable []string) {
	sessions = map[string]Session{}
	bad := map[string]bool{}
	paths := map[string][]string{}
	for _, row := range rows {
		f := strings.Split(row, sep)
		name := f[0]
		if name == Internal || !known[name] {
			continue
		}
		if len(f) != fixedFields+len(optionNames)+tailFields {
			bad[name] = true
			continue
		}
		paths[name] = append(paths[name], f[fixedFields+len(optionNames)+7])
		if f[fixedFields+len(optionNames)] != "" {
			continue // a crew boat's pane: its window options shadow the ship's
		}
		s := Session{Name: name, PaneDead: paneEnded(f), Signal: signalName(f[3]), BellStamp: f[5], State: f[6], Reason: f[7],
			Options: map[string]string{}, PaneID: f[fixedFields+len(optionNames)+1]}
		if !s.PaneDead {
			s.Subagents = DecodeSubagents(f[fixedFields+len(optionNames)+6])
		}
		s.ExitStatus, _ = strconv.Atoi(f[2])
		if t, err := time.Parse(time.RFC3339, f[fixedFields+len(optionNames)+3]); err == nil {
			s.Activity = t
		}
		if sec, err := strconv.ParseInt(f[4], 10, 64); err == nil && sec > 0 {
			s.DeadTime = time.Unix(sec, 0)
		}
		for i, n := range optionNames {
			s.Options[n] = f[fixedFields+i]
		}
		if first, dup := sessions[name]; dup {
			// The hook sets the conversation on one pane, so a split ship's other panes have none.
			conversation := cmp.Or(first.Options[OptConversation], s.Options[OptConversation])
			first.Options[OptConversation], s.Options[OptConversation] = conversation, conversation
			if !maps.Equal(first.Options, s.Options) {
				bad[name] = true
			}
			continue
		}
		sessions[name] = s
	}
	crew, clashes := readCrew(rows, known)
	clashed := map[string][]string{}
	for _, c := range clashes {
		i := strings.LastIndex(c, "/") // a session name may hold a slash, a crew name cannot
		clashed[c[:i]] = append(clashed[c[:i]], c[i+1:])
	}
	for name, s := range sessions {
		s.Crew, s.PanePaths, s.ClashedCrew = crew[name], paths[name], clashed[name]
		sessions[name] = s
	}
	for name := range bad {
		delete(sessions, name)
		unreadable = append(unreadable, name)
	}
	sort.Strings(unreadable)
	return sessions, unreadable
}

// noteClashes says once, on stderr, for each crew name that two windows of a
// session claim (the name is read for neither), and again if it clashes anew.
func (h *Host) noteClashes(now []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	next := map[string]bool{}
	for _, c := range now {
		next[c] = true
		if !h.clashes[c] {
			fmt.Fprintf(os.Stderr, "admiral: crew boat %s: two windows claim this name, so neither is listed\n", c)
		}
	}
	h.clashes = next
}

// set replaces the last read and publishes the difference as events. A failed
// connection (ok false) clears the sessions and sends one Reset instead of a
// removal per session, which would look like the ships were closed. A partial read removes none.
func (h *Host) set(next map[string]Session, unreadable []string, partial, ok bool) {
	h.mu.Lock()
	prev := h.sessions
	h.unread = map[string]bool{}
	for _, name := range unreadable { // keep what we knew, rather than lose the ship
		h.unread[name] = true
		if old, had := prev[name]; had {
			if _, read := next[name]; !read {
				next[name] = old
			}
		}
	}
	if partial {
		for name, old := range prev {
			if _, read := next[name]; !read {
				next[name] = old
			}
		}
	}
	var events []Event
	wasLost := h.lost
	if !ok {
		h.lost = true
	} else if h.lost {
		h.lost = false
		events = append(events, Event{Kind: Resumed})
	}
	for name, s := range next {
		s.Socket = h.sock
		next[name] = s
		old, had := prev[name]
		if !had {
			events = append(events, Event{Kind: SessionAdded, Session: name})
		}
		for _, n := range optionNames {
			if v := s.Options[n]; v != old.Options[n] {
				events = append(events, Event{Kind: OptionChanged, Session: name, Option: n, Value: v})
			}
		}
		if s.State != old.State {
			events = append(events, Event{Kind: OptionChanged, Session: name, Option: "state", Value: s.State})
		}
		// What happened before Admiral looked is state, not an event.
		if had && s.PaneDead && !old.PaneDead {
			events = append(events, Event{Kind: PaneDied, Session: name, Status: s.ExitStatus, Signal: s.Signal})
		}
		if had && s.BellStamp != "" && s.BellStamp != old.BellStamp {
			events = append(events, Event{Kind: Bell, Session: name})
		}
	}
	for name := range prev {
		if _, there := next[name]; !there && ok {
			events = append(events, Event{Kind: SessionRemoved, Session: name})
		}
	}
	if !ok && ((h.alwaysReset && !wasLost) || len(prev) > 0) {
		events = append(events, Event{Kind: Reset})
	}
	for i := range events {
		events[i].Socket = h.sock
	}
	forward := h.forward
	if next == nil {
		next = map[string]Session{}
	}
	h.sessions = next
	h.order = h.order[:0]
	for n := range next {
		h.order = append(h.order, n)
	}
	sort.Strings(h.order)
	subs := make(map[chan Event]*subscriber, len(h.subs))
	for ch, sub := range h.subs {
		subs[ch] = sub
	}
	h.mu.Unlock()

	h.deliverMu.Lock()
	defer h.deliverMu.Unlock()
	for _, ev := range events {
		for ch, sub := range subs {
			if sub.lagged {
				select {
				case ch <- Event{Kind: Lagged, Socket: h.sock}:
					sub.lagged = false
				default:
				}
			}
			if sub.lagged {
				continue
			}
			select {
			case ch <- ev:
			default:
				sub.lagged = true
			}
		}
		if forward != nil {
			forward(ev)
		}
	}
}

// readOnceUnbounded uses no control connection, so it starts no tmux server. It passes -u because
// without a UTF-8 locale tmux prints the separator as "_" and every row is unreadable.
func readOnceUnbounded(tmux, sock string) ([]Session, error) {
	return readOnce(context.Background(), tmux, sock)
}

// readOnceWithin is readOnce with its own wait for a child that keeps the pipe open.
func readOnceWithin(waitDelay time.Duration) func(ctx context.Context, tmux, sock string) ([]Session, error) {
	return func(ctx context.Context, tmux, sock string) ([]Session, error) {
		var attempt func(retried bool, args []string) ([]string, error)
		attempt = func(retried bool, args []string) ([]string, error) {
			cmd := exec.CommandContext(ctx, tmux, append([]string{"-f", "/dev/null", "-S", sock, "-u"}, args...)...)
			cmd.WaitDelay = waitDelay // a child that keeps the pipe open must not outlast the deadline
			out, err := cmd.Output()
			if err != nil {
				var exit *exec.ExitError
				var stderr string
				if errors.As(err, &exit) {
					stderr = string(exit.Stderr)
				}
				if refusedText(stderr) {
					again, err := afterRefusal(ctx, sock, retried)
					if err != nil {
						return nil, err
					}
					if again {
						return attempt(true, args)
					}
				}
				return nil, &CallError{Command: args[0], Output: stderr, Err: err}
			}
			return strings.Split(strings.TrimRight(readBack(tmux, string(out)), "\n"), "\n"), nil
		}
		run := func(args ...string) ([]string, error) { return attempt(false, args) }
		rows, err := readSessions(run, reapServer)
		// A killed call reads like any other failure, so the deadline is reported here.
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("the tmux server did not answer: %w", cerr)
		}
		return rows, err
	}
}

func readOnce(ctx context.Context, tmux, sock string) ([]Session, error) {
	return readOnceWithin(time.Second)(ctx, tmux, sock)
}

func readSessions(run func(args ...string) ([]string, error), reap func(pid int) error) ([]Session, error) {
	names, err := run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		if noSocketAnswers(err) || strings.Contains(err.Error(), "no server running") {
			return nil, nil // nothing is running
		}
		return nil, err
	}
	known := map[string]bool{}
	for _, n := range names {
		known[n] = true
	}
	rows, cut, _, err := readRows(func(nonce string) ([]string, error) {
		return run("list-panes", "-a", "-F", rowFormat(nonce))
	}, reap)
	if err != nil {
		return nil, err
	}
	found, _, _, _ := parseRead(rows, cut, known)
	out := make([]Session, 0, len(found))
	for _, s := range found {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
