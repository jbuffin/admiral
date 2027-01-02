package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/campaigns/follow"
	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/findings"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ledger"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/transcriptfs"
	"github.com/jbuffin/admiral/internal/usage"
)

// NotStarted holds until the first SessionStart: Claude may be on its folder-trust dialog,
// where a pasted message would land.
const NotStarted = "Open the terminal to finish starting the chat"

// A Codex chat with no transcript yet: SessionStart fires on its first turn, not at start, so a pane showing its composer
// is ready, and only these screens need the engineer.
const (
	CodexTrustHooks = "Codex is asking you to trust Admiral's hooks: open the terminal and trust them"
	CodexUpdate     = "Codex is offering to update itself, and Enter would run a brew upgrade: open the terminal and choose Skip"
	CodexUntrusted  = "Codex's hooks aren't trusted, so Admiral can't follow this chat: in the terminal type /hooks, press t to trust them, then /new (or end the chat and start a new one)"
)

// CopilotTrustFolder is what the panel says while a Copilot chat is on its folder-trust dialog.
const CopilotTrustFolder = "Copilot is asking whether to trust this folder: open the terminal and choose Yes"

const Unreadable = "Admiral can't read this chat's transcript"

const optionEvery = 200 * time.Millisecond

// watchEvery is how often Run rereads each running chat's transcript when no host event woke it.
var watchEvery = delay.From("ADMIRAL_CHAT_WATCH_EVERY", 500*time.Millisecond)

// HistoryWindow is how many of a fleet's newest log entries the session serves: as many as the
// old chat's transcript tail, so a page holds the same amount whatever the log's age.
const HistoryWindow = 200

// Questions are served whether or not the chat is running.
type Snapshot struct {
	Fleet     string     `json:"fleet"`
	Running   bool       `json:"running"`
	State     string     `json:"state"` // idle, working or waiting; "" while not running
	Messages  []Message  `json:"messages"`
	Questions []Question `json:"questions"`
	Error     string     `json:"error,omitempty"`
	// NeedsTerminal: Error is a startup prompt the engineer answers in the terminal.
	NeedsTerminal bool `json:"needsTerminal,omitempty"`
}

type wire struct {
	Type string `json:"type"`
	Snapshot
}

// Service runs one chat per fleet whose chat is on.
type Service struct {
	Host     sessionhost.SessionHost
	Hub      *server.Hub
	Launcher *launcher.Launcher
	Config   func() *config.Config
	// ConfigChanges fires after each config reload, so a running chat on another harness than its fleet's now starts afresh on it; nil follows no reload.
	ConfigChanges func() (<-chan struct{}, func())
	Tmux          string // the tmux binary
	Socket        string
	Home          string // $ADMIRAL_HOME, where chat/<fleet>/ is
	// goos and isFile are the host a recorded launch is judged for; empty and nil are this one, and a test sets them.
	goos      string
	isFile    func(string) bool
	FlushWait time.Duration // zero reads ADMIRAL_CHAT_FLUSH_WAIT, else 3 minutes
	// Outcomes takes a usage record at each reset; nil writes none.
	Outcomes *outcomes.Writer
	// LastLive gives a chat's last live figures when its transcript has none; nil when nothing keeps them.
	LastLive func(session string) (usage.Figures, bool)
	// ForgetLive drops a chat's live figures once a reset record has read them.
	ForgetLive func(session string)
	// Actor mints each chat's token for AdmiralBot; nil leaves the chats without one.
	Actor *actor.Minter
	// OnQuestions runs when a chat's questions may have changed, for the Inbox that lists them.
	OnQuestions func()
	// Ships and Campaigns feed the brief; nil reads as empty.
	Ships func() []ships.Ship
	// StationID is this station's ID, and StationShips the ships the paired stations list; with Ships they say which ships a fleet here launched on another station.
	StationID    string
	StationShips func() []ships.Ship
	// AnswerCrossedStop answers a stop of a ship on a paired station, failing as AnswerStop does.
	AnswerCrossedStop func(ctx context.Context, station, session string, a ships.StopAnswer) error
	// CrossedStations is every paired station's ships as it last listed them; nil when none is paired.
	CrossedStations func() []CrossedStation
	// AnswerCrossedItem takes action on an item of a ship on a paired station and returns that station's reply.
	AnswerCrossedItem func(ctx context.Context, station, session, item, action string, body []byte) ([]byte, error)
	// StandsBack says the station that launched the session's ship posts its item cards, so none is posted here.
	StandsBack func(session string) bool
	// AnswerStop answers a ship's stop through the ship answer gate; the need card route calls it. Nil refuses every answer.
	AnswerStop func(ctx context.Context, session string, a ships.StopAnswer) error
	Campaigns  func() []follow.Followed
	// MergeGuard wraps the campaign auto-merge route with its token check; a paired station's request passes, and with no guard everyone else is refused.
	MergeGuard func(http.Handler) http.Handler
	// StationOf names the paired station a request comes from, or "".
	StationOf func(*http.Request) string
	// FollowCampaign follows the campaign a reference names, or returns the one already followed; created says which.
	FollowCampaign func(ctx context.Context, reference string) (follow.Followed, bool, *launcher.Error)
	// CampaignFleet is the fleet a reference's campaign belongs to, resolved without reading it.
	CampaignFleet func(reference string) (string, *launcher.Error)
	// FollowedCampaign is the campaign already followed for a reference, without reading or following one.
	FollowedCampaign func(reference string) (follow.Followed, bool)
	// SourceFleet names the fleet an order source belongs to; OrderExists says whether a source lists an order.
	SourceFleet func(key string) (fleet string, known bool)
	OrderExists func(source, id string) bool
	// OrderRepo is an order's text and repo, which a clone launch derives its repository from.
	OrderRepo func(source, id string) (text, repo string, ok bool)
	// OnReply runs once for a report turn that ended with a reply in the log; Admiral pushes it.
	OnReply func(fleet string, r ReportReply)
	// OnDigestReply runs once for a fleet digest turn that ended with a reply in the log; Admiral pushes it.
	OnDigestReply func(fleet string, r DigestReply)
	// ShipPane is the fleet and pane of a live ship; nil refuses every ship message.
	ShipPane func(session string) (fleet, pane string, ok bool)
	// EventShip is ships.Service.EventShip; nil refuses every ship message.
	EventShip func(fleet, session string) (restricted, fromEvent bool, tier string, err error)
	// Now is the ship message clock; nil is time.Now.
	Now func() time.Time
	// AdmiralBotMessageStatus is where a message AdmiralBot sent a ship stands; nil or unknown serves none.
	AdmiralBotMessageStatus func(session, id string) (string, bool)

	msgMu   sync.Mutex
	msgSent map[string][]time.Time // fleet/ship to its accepted messages inside the limit window
	// readPromptKey replaces the tmux read of the prompt key; a test seam.
	readPromptKey func(fleet string) (string, bool)
	// Inbox is the Needs You inbox whose questions post need cards and which a need card's answer goes through; nil posts none.
	Inbox    *inbox.Service
	needOnce sync.Once
	need     *needStore
	// Findings says which voyages kept findings, for the ship cards; nil reads as none.
	Findings findings.Reader

	logOnce sync.Once
	log     *chatlog.Log

	ledgerOnce sync.Once
	ledger     *ledger.Ledger

	chatsMu sync.Mutex
	chats   map[string]*fleetChat
}

// fleetChat is one fleet's chat: its session, transcript follower and questions.
type fleetChat struct {
	*Service
	key string

	op  sync.Mutex // start, New chat and send, one at a time
	qmu sync.Mutex // answering and withdrawing chat questions, one at a time

	mu       sync.Mutex // everything below; no tmux call runs under it
	st       state
	ticket   uint64 // numbers the option reads, so a late one can't undo a newer
	startErr string // why the last start was refused, until a start works
	logErr   string // the last log failure reported, so a broken disk is logged once

	cmu      sync.Mutex // the question cache; the directory is read under it, never under mu
	qs       []Question // the questions as last read
	qAt      time.Time
	qItems   map[string]cachedQuestion
	qAnswers map[string]cachedAnswer
	qSig     string   // the waiting set the Inbox was last told of
	qOver    []string // answered questions past the listing's cap, from the last scan

	wmu     sync.Mutex     // the waiting calls below
	waiters map[string]int // question ids an ask_question call is waiting on right now, in memory only
	wgen    uint64         // moves each time the waiters are forgotten

	tq        turnState // the report-turn queue
	th        threadState
	resets    resetUsage
	rst       resetState
	resetting atomic.Bool // a flush and clear are running: a send is refused
	// restarting is an accepted restart still running, so a second request starts no other.
	restarting atomic.Bool

	tmu sync.Mutex // the brief state below
	tk  tickState
}

func (s *Service) notes() *ledger.Ledger {
	s.ledgerOnce.Do(func() { s.ledger = ledger.New(s.Home, time.Now) })
	return s.ledger
}

func (s *Service) history() *chatlog.Log {
	s.logOnce.Do(func() { s.log = chatlog.New(s.Home, time.Now) })
	return s.log
}

// chatFor is the fleet's chat, or the reason it has none: 404 for an unknown fleet, 409 when
// its chat is off.
func (s *Service) chatFor(key string) (*fleetChat, *launcher.Error) {
	_, off, ok := s.Config().ChatFleet(key)
	switch {
	case !ok:
		return nil, &launcher.Error{Status: http.StatusNotFound, Msg: "no fleet " + key}
	case off != "":
		return nil, &launcher.Error{Status: http.StatusConflict, Msg: "the chat is off for this fleet: " + off}
	}
	return s.chat(key), nil
}

func (s *Service) chat(key string) *fleetChat {
	s.chatsMu.Lock()
	defer s.chatsMu.Unlock()
	if s.chats == nil {
		s.chats = map[string]*fleetChat{}
	}
	fc, ok := s.chats[key]
	if !ok {
		fc = &fleetChat{Service: s, key: key}
		s.chats[key] = fc
	}
	return fc
}

// onFleets are the fleets whose chat is on, in config order.
func (s *Service) onFleets() []*fleetChat {
	cfg := s.Config()
	var out []*fleetChat
	for _, f := range cfg.Fleets {
		if cfg.ChatOffReason(f) == "" {
			out = append(out, s.chat(f.Key))
		}
	}
	return out
}

func (s *fleetChat) name() string { return sessionhost.ChatSession(s.key) }

// state is cleared when the pane changes.
type state struct {
	pane    string // the pane id of the fleet's chat session read last
	opts    chatOptions
	readAt  time.Time
	optRaw  string // the transcript option's value acted on last
	path    string // the transcript path in it
	rd      *conversation.Reader
	cleared bool   // a clear could not find the file's end: serve nothing until one does
	refused string // a path already logged as refused
	unread  bool   // the recorded path is one Admiral refuses to read
	optSeq  uint64 // the ticket of the option read applied last
	flush   flushAnchors
}

type chatOptions struct {
	model, effort, fleet string
	harness              string // the harness the session was launched under; "" for one started before it was recorded
	build                string // the Admiral build that started the session; "" for one started before it was recorded
	transcript           string // "<unix ns> <source> <path>", "" before the first SessionStart
	screen               string // a Codex chat's pane text while it has no transcript
}

// matches is whether the running session was launched by this build with the settings the fleet has now, so New chat
// can clear it instead of restarting it. A session that predates the harness or build record never matches: it restarts
// and gains the environment its hooks read and this build's MCP tools.
func (o chatOptions) matches(f config.Fleet, build string) bool {
	return o.model == f.Chat.Model && o.effort == f.Chat.Effort && o.fleet == f.Key && o.harness == f.Chat.Harness && o.build == build
}

// route resolves the path's fleet first, so an unknown fleet or one whose chat is off is refused
// with the reason before a handler runs.
func (s *Service) route(h func(*fleetChat, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fc, err := s.chatFor(r.PathValue("fleet"))
		if err != nil {
			writeError(w, err.Status, err.Msg)
			return
		}
		h(fc, w, r)
	}
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/chat/questions", s.serveAsk)
	mux.HandleFunc("GET /api/chat/questions/{id}/answer", s.serveAskAnswer)
	mux.HandleFunc("POST /api/chat/notes", s.serveNoteAdd)
	mux.HandleFunc("GET /api/chat/{fleet}/notes", s.serveNotes)
	mux.HandleFunc("DELETE /api/chat/{fleet}/notes/{id}", s.serveNoteDelete)
	mux.HandleFunc("POST /api/chat/{fleet}/notes/{id}/promote", s.serveNotePromote)
	mux.HandleFunc("POST /api/chat/commitments", s.serveCommitmentAdd)
	mux.HandleFunc("POST /api/chat/campaign-commitments", s.serveCampaignCommitment)
	mux.HandleFunc("GET /api/chat/{fleet}/commitments", s.serveCommitments)
	mux.HandleFunc("DELETE /api/chat/{fleet}/commitments/{id}", s.serveCommitmentDelete)
	mux.Handle("PUT /api/chat/{fleet}/commitments/{id}/auto-merge", s.stationOrGuarded(http.HandlerFunc(s.serveCommitmentAutoMerge)))
	mux.HandleFunc("GET /api/chat/{fleet}/instructions", s.serveInstructions)
	mux.HandleFunc("PUT /api/chat/{fleet}/instructions", s.serveInstructionsSet)
	mux.HandleFunc("GET /api/chat/{fleet}/session", s.route((*fleetChat).serveSession))
	mux.HandleFunc("POST /api/chat/{fleet}/start", s.route((*fleetChat).serveStart))
	mux.HandleFunc("POST /api/chat/{fleet}/messages", s.route((*fleetChat).serveSend))
	mux.HandleFunc("POST /api/chat/{fleet}/ship-messages", s.route((*fleetChat).serveShipMessage))
	mux.HandleFunc("POST /api/chat/{fleet}/new", s.route((*fleetChat).serveNew))
	mux.HandleFunc("POST /api/chat/{fleet}/restart", s.route((*fleetChat).serveRestart))
	mux.HandleFunc("POST /api/chat/{fleet}/interrupt", s.route((*fleetChat).serveInterrupt))
	mux.HandleFunc("POST /api/chat/{fleet}/questions/{id}/answer", s.route((*fleetChat).serveAnswer))
	mux.HandleFunc("POST /api/chat/{fleet}/need-cards/{card}/answer", s.serveNeedCardAnswer)
}

// Connected sends one message per fleet whose chat is on.
func (s *Service) Connected(c *server.Client) {
	for _, fc := range s.onFleets() {
		fc.sendTo(c)
	}
}

// FleetOpened sends a station the chat of a fleet it opened, while that chat is on.
func (s *Service) FleetOpened(c *server.Client, fleet string) {
	for _, fc := range s.onFleets() {
		if fc.key == fleet {
			fc.sendTo(c)
		}
	}
}

func (s *fleetChat) sendTo(c *server.Client) {
	m := wire{Type: "chat", Snapshot: s.currentFresh()}
	_ = c.SendOnce("chat:"+s.key, func() any { return m })
}

// Run also ticks, for what the host doesn't see: each chat's options and its transcript. It
// follows every running chat whether or not a browser is connected, since the log is Admiral's
// and must not miss what is said while nobody watches.
func (s *Service) Run(ctx context.Context) {
	if s.Host == nil {
		return
	}
	events, cancel := s.Host.Subscribe()
	defer cancel()
	// Its own goroutine, one tick at a time: the brief never holds up a broadcast.
	var done sync.WaitGroup
	done.Add(1)
	go func() {
		defer done.Done()
		s.tickLoop(ctx)
	}()
	done.Add(1)
	go func() {
		defer done.Done()
		s.RunTurns(ctx)
	}()
	if s.ConfigChanges != nil {
		changes, unsubscribe := s.ConfigChanges()
		defer unsubscribe()
		done.Add(1)
		go func() {
			defer done.Done()
			// A config changed while Admiral was down is followed once the sessions are listed.
			select {
			case <-ctx.Done():
				return
			case <-s.Host.Ready():
			}
			for {
				for _, fc := range s.onFleets() {
					fc.followHarness()
				}
				select {
				case <-ctx.Done():
					return
				case <-changes:
				}
			}
		}()
	}
	defer done.Wait()
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-events:
			if !sessionhost.IsChatSession(ev.Session) && ev.Kind != sessionhost.Reset && ev.Kind != sessionhost.Resumed && ev.Kind != sessionhost.Gone {
				continue
			}
		case <-tick.C:
		}
		s.watch()
	}
}

// watch is one pass of Run over the chats.
func (s *Service) watch() {
	windows := s.Hub.Windows() > 0
	for _, fc := range s.onFleets() {
		// A station holding the fleet open watches it as a window does.
		watched := windows || s.Hub.FleetHeld(fc.key)
		// Nobody to tell and nothing running: a request reads the chat itself.
		if _, running := fc.session(); running || watched {
			fc.broadcastIf(watched)
		}
	}
}

func (s *fleetChat) broadcast() { s.broadcastIf(true) }

func (s *fleetChat) broadcastIf(send bool) {
	m := s.message()
	if send {
		if s.Hub != nil {
			s.Hub.BroadcastOnce("chat:"+s.key, func() any { return m })
		}
		if s.questionsMoved() {
			s.questionsChanged()
		}
	}
}

// questionsMoved reports whether the questions differ from those the Inbox was last given: the ids
// and whether each is answered.
func (s *fleetChat) questionsMoved() bool {
	sig := questionsSig(s.questions(false))
	s.cmu.Lock()
	defer s.cmu.Unlock()
	moved := s.qSig != sig
	s.qSig = sig
	return moved
}

func questionsSig(qs []Question) string {
	var sig strings.Builder
	for _, q := range qs {
		sig.WriteString(q.Item.ID)
		if len(q.Answer) > 0 {
			sig.WriteString(":answered")
		}
		sig.WriteByte(' ')
	}
	return sig.String()
}

func (s *Service) questionsChanged() {
	if s.OnQuestions != nil {
		s.OnQuestions()
	}
}

func (s *fleetChat) message() wire { return wire{Type: "chat", Snapshot: s.current()} }

// A request, and a new connection, must not see a stale question list.
func (s *fleetChat) currentFresh() Snapshot {
	snap, _ := s.refreshQ(false, true)
	return snap
}

func (s *fleetChat) current() Snapshot {
	snap, _ := s.refresh(false)
	return snap
}

func (s *fleetChat) session() (sessionhost.Session, bool) {
	if s.Host == nil {
		return sessionhost.Session{}, false
	}
	// The row of the one server the writes by name reach.
	sock, err := s.socketOf(s.key)
	if err != nil {
		return sessionhost.Session{}, false
	}
	rows, _ := s.Host.Snapshot()
	for _, sess := range rows {
		if sess.Name == s.name() && !sess.PaneDead && sess.Socket == sock {
			return sess, true
		}
	}
	return sessionhost.Session{}, false
}

// The tmux call runs outside the lock, so a stuck tmux holds up only the caller that made it.
func (s *fleetChat) refresh(force bool) (Snapshot, error) { return s.refreshQ(force, force) }

// refreshQ reads the chat, writes what is new to the fleet's log and serves the log's recent
// window, which outlives New chat, a stopped chat and a restart.
func (s *fleetChat) refreshQ(force, fresh bool) (Snapshot, error) {
	snap, err := s.read(force, fresh)
	s.record(snap)
	snap.Fleet = s.key
	snap.Messages = s.recent()
	return snap, err
}

func (s *fleetChat) read(force, fresh bool) (Snapshot, error) {
	qs := s.questions(fresh)
	sess, running := s.session()
	var (
		opts    chatOptions
		have    bool
		readErr error
		ticket  uint64
	)
	if running {
		s.mu.Lock()
		need := force || sess.PaneID != s.st.pane || time.Since(s.st.readAt) >= optionEvery
		s.ticket++
		ticket = s.ticket
		s.mu.Unlock()
		if need {
			opts, readErr = s.readOptions(sess.PaneID)
			have = readErr == nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := &s.st
	if !running {
		*st = state{}
		return Snapshot{Messages: []Message{}, Questions: qs, Error: s.startErr}, nil
	}
	if sess.PaneID != st.pane {
		// A new session (the first one Admiral sees, or a restart): nothing of the
		// old one's conversation carries over, and a transcript is read from its start.
		*st = state{pane: sess.PaneID}
	}
	if have && ticket > st.optSeq {
		st.opts, st.readAt, st.optSeq = opts, time.Now(), ticket
	}
	if st.opts.transcript != st.optRaw {
		s.transcriptChangedLocked(st.opts.transcript)
	}
	s.followLocked()

	snap := Snapshot{Running: true, State: mapState(sess.State, sess.Reason), Messages: st.flush.hide(st.served()), Questions: qs}
	if s.callWaiting(qs) {
		snap.State = "waiting"
	}
	snap.Error, snap.NeedsTerminal = s.noteLocked()
	if force && readErr != nil {
		return snap, readErr
	}
	return snap, nil
}

func mapState(state, reason string) string {
	switch {
	case state == "working":
		return "working"
	case state == "needs_you" && reason != "stop":
		return "waiting"
	}
	return "idle"
}

// The same path with source "clear" empties the conversation and serves only what is written after.
func (s *fleetChat) transcriptChangedLocked(raw string) {
	st := &s.st
	first := st.optRaw == ""
	st.optRaw = raw
	stamp, source, path, ok := parseTranscriptOption(raw)
	if !ok {
		st.path, st.rd, st.unread, st.cleared = "", nil, false, false
		return
	}
	switch {
	case path != st.path || st.rd == nil:
		o := conversation.TextView()
		o.Harness = s.readHarnessLocked()
		st.path, st.rd, st.unread, st.cleared = path, conversation.NewReader(o), false, false
	case source == "clear" && !first:
		s.clearAtLocked(clearedAt(stamp))
	}
}

// clearedAt is the transcript's size the hook measured at a clear ("<unix ns>,<bytes>"), or -1 when the stamp has none.
func clearedAt(stamp string) int64 {
	_, size, ok := strings.Cut(stamp, ",")
	if !ok {
		return -1
	}
	n, err := strconv.ParseInt(size, 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

func parseTranscriptOption(raw string) (stamp, source, path string, ok bool) {
	parts := strings.SplitN(raw, " ", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// Login is the identity dir of the harness login a fleet's chat session runs under; "" for any other session.
func (s *Service) Login(session string) string {
	key, ok := sessionhost.ChatFleetOfSession(session)
	if !ok {
		return ""
	}
	if _, ok := s.Config().Fleet(key); !ok {
		return ""
	}
	return s.chat(key).loginDir()
}

// harness is the fleet's chat harness, from its config and never the session option.
func (s *fleetChat) harness() string {
	f, _ := s.Config().Fleet(s.key)
	return f.Chat.Harness
}

// paneHarness is the harness the running session was launched under, as recorded at its start: "" for a session
// that predates the record, which no flush or scheduled reset may touch.
func (s *fleetChat) paneHarness() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.opts.harness
}

// readHarnessLocked is the harness whose files and rules the running session follows: the one it was launched under,
// or the config's for a session that records none. A config switched since the start does not move a running pane's
// transcript, and the caller holds mu.
func (s *fleetChat) readHarnessLocked() string {
	if h := s.st.opts.harness; h != "" {
		return h
	}
	return s.harness()
}

// loginDir is the engineer's identity dir for the chat's harness: where the login lives, which is not always where
// the chat keeps its transcripts. Copilot's chat has none until it launches.
func (s *fleetChat) loginDir() string { return s.loginDirFor(s.harness()) }

func (s *fleetChat) loginDirFor(h string) string {
	// The fleet this chat belongs to, never the session option: anything in the chat can write that.
	f, _ := s.Config().Fleet(s.key)
	if h != "claude" && h != "codex" && h != "copilot" {
		return ""
	}
	var env map[string]string
	if d, ok := f.Harness(h); ok {
		env = d.Env
	}
	return config.IdentityDir(h, env)
}

// configDir is the dir the chat's transcripts are read under and fenced to: Claude's identity dir, or the Codex
// chat's own CODEX_HOME so a rollout in the engineer's sessions/ is never read.
func (s *fleetChat) configDir() string {
	h := s.readHarnessLocked()
	switch h {
	case "claude":
		return s.loginDirFor(h)
	case "codex":
		return launcher.ChatCodexHome(s.Home, s.key)
	case "copilot":
		return launcher.ChatCopilotHome(s.Home, s.key)
	}
	return ""
}

func (s *fleetChat) openLocked() (*os.File, os.FileInfo, error) {
	st := &s.st
	if st.path == "" {
		return nil, nil, fs.ErrNotExist
	}
	dir := s.configDir()
	if dir == "" {
		return nil, nil, transcriptfs.ErrRefused
	}
	f, info, err := transcriptfs.OpenFor(s.readHarnessLocked(), dir, st.path)
	if errors.Is(err, transcriptfs.ErrRefused) && st.refused != st.path {
		st.refused = st.path
		log.Printf("admiral: chat: not reading %q: %v", st.path, err)
	}
	return f, info, err
}

func (s *fleetChat) followLocked() {
	st := &s.st
	if st.rd == nil {
		return
	}
	f, info, err := s.openLocked()
	if err != nil {
		st.unread = errors.Is(err, transcriptfs.ErrRefused)
		return
	}
	defer f.Close()
	st.unread = false
	if st.cleared {
		return
	}
	// ErrUnreadable (content, but no line that parses) shows an empty chat.
	_, _ = st.rd.Refresh(f, info)
}

// served is nothing after a clear whose file could not be opened.
func (st *state) served() []Message {
	if st.rd == nil || st.cleared {
		return []Message{}
	}
	return messages(st.rd.Items())
}

func (s *fleetChat) readOptions(pane string) (chatOptions, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.oneServer(); err != nil {
		return chatOptions{}, err
	}
	// The chat can write any of these options; the transcript is read last, so a separator in it can't shift the others.
	transcript := sessionhost.TranscriptOption[len(sessionhost.Prefix):]
	o, err := s.Host.ReadOptions(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), []string{sessionhost.ChatModelOpt,
		sessionhost.ChatEffortOpt, sessionhost.ChatFleetOpt, sessionhost.ChatHarnessOpt, sessionhost.ChatBuildOpt, transcript})
	// A failed read keeps what was read before; a gone server's pane fails as ErrPaneGone.
	if err != nil {
		return chatOptions{}, err
	}
	opts := chatOptions{model: o[sessionhost.ChatModelOpt], effort: o[sessionhost.ChatEffortOpt], fleet: o[sessionhost.ChatFleetOpt],
		harness: o[sessionhost.ChatHarnessOpt], build: o[sessionhost.ChatBuildOpt], transcript: o[transcript]}
	if opts.transcript == "" && (s.harness() == "codex" || s.harness() == "copilot") {
		opts.screen = s.readScreen(pane)
	}
	return opts, nil
}

// oneServer refuses while the chat is on two servers, so neither is read or written.
func (s *fleetChat) oneServer() error {
	_, err := s.socketOf(s.key)
	return err
}

// target names the chat's session on its own server, so no other server is asked about it.
func (s *fleetChat) target() (sessionhost.Target, error) {
	sock, err := s.socketOf(s.key)
	return sessionhost.Target{Session: s.name(), Socket: sock}, err
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *fleetChat) serveSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.currentFresh())
}

// sync makes what a start or restart did known before the answer.
func (s *fleetChat) sync() {
	if s.Host == nil || s.oneServer() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.Host.SyncSession(ctx, s.name())
}

func (s *fleetChat) exists() (bool, *launcher.Error) {
	target, err := s.target()
	if err != nil {
		return false, s.clash()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = s.Host.ReadOption(ctx, target, sessionhost.ChatFleetOpt)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, sessionhost.ErrNoSession), errors.Is(err, sessionhost.ErrNoHost):
		return false, nil
	case errors.Is(err, sessionhost.ErrHostClosing):
		return false, launcher.OutdatedRefusal(err)
	}
	// A lost server holds nothing that can be reached; the launch is what brings it back.
	if _, lost := s.Host.Snapshot(); lost[target.Socket] {
		return false, nil
	}
	return false, &launcher.Error{Status: http.StatusBadGateway, Msg: "could not look for the chat: " + err.Error()}
}

func (s *Service) hasHost() bool {
	if s.Launcher != nil {
		return s.Launcher.HasHost()
	}
	return s.Tmux != ""
}

// ActorToken is the token of the fleet's running chat session, or "" when it has none. The nonce stays on the
// session in tmux, so the token outlives an Admiral restart while the chat lives and changes with a new session.
func (s *Service) ActorToken(fleet string) string {
	if s.Actor == nil || !s.hasHost() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := s.socketOf(fleet); err != nil {
		return ""
	}
	nonce, err := s.Host.ReadSessionOption(ctx, sessionhost.ChatSession(fleet), sessionhost.ChatNonceOpt)
	if err != nil || nonce == "" {
		return ""
	}
	return s.Actor.Token(fleet, nonce)
}

// PromptKey names the prompt the fleet's chat is answering, "<session nonce>-<prompt stamp>", or "" when the chat
// isn't running. The nonce starts a new series with each session; the stamp is the hook's, so a message typed
// in the terminal moves it too.
func (s *Service) PromptKey(fleet string) string {
	key, _ := s.promptKey(fleet)
	return key
}

// promptKey is PromptKey that says whether the read worked, so a caller that compares keys can tell a failed read
// from a value. A stamp that was never written reads as "0".
func (s *Service) promptKey(fleet string) (string, bool) {
	if s.readPromptKey != nil {
		return s.readPromptKey(fleet)
	}
	if !s.hasHost() {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sock, err := s.socketOf(fleet)
	if err != nil {
		return "", false
	}
	session := sessionhost.ChatSession(fleet)
	nonce, err := s.Host.ReadSessionOption(ctx, session, sessionhost.ChatNonceOpt)
	if err != nil || nonce == "" {
		return "", false
	}
	stamp, err := s.Host.ReadOption(ctx, sessionhost.Target{Session: session, Socket: sock}, sessionhost.ChatPromptOpt)
	if err != nil {
		return "", false
	}
	if !sessionhost.SafeToken.MatchString(stamp) {
		stamp = "0"
	}
	return nonce + "-" + stamp, true
}

func (s *fleetChat) start() *launcher.Error {
	if s.Launcher != nil && s.Launcher.Unavailable != nil {
		return s.Launcher.NoHost("the chat cannot run")
	}
	if s.Launcher == nil || !s.hasHost() {
		return &launcher.Error{Status: http.StatusServiceUnavailable, Msg: "the chat needs tmux"}
	}
	// Ahead of the look for the chat, which an outdated host cannot answer.
	if lerr := s.Launcher.Outdated(context.Background()); lerr != nil {
		return lerr
	}
	if there, cerr := s.exists(); there || cerr != nil {
		return cerr
	}
	err := s.Launcher.StartChat(s.key)
	var le *launcher.Error
	switch {
	case err == nil:
	case errors.As(err, &le):
	default:
		le = &launcher.Error{Status: http.StatusInternalServerError, Msg: err.Error()}
	}
	s.mu.Lock()
	s.startErr = ""
	if le != nil {
		s.startErr = le.Msg
	}
	s.mu.Unlock()
	if le != nil {
		return le
	}
	return nil
}

func (s *fleetChat) serveStart(w http.ResponseWriter, r *http.Request) {
	s.op.Lock()
	defer s.op.Unlock()
	if err := s.start(); err != nil {
		writeJSON(w, err.Status, err.Body())
		return
	}
	s.sync()
	s.broadcast()
	writeJSON(w, http.StatusOK, map[string]bool{"running": true})
}

func (s *fleetChat) serveSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text     string `json:"text"`
		NeedCard string `json:"need_card"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	text := req.Text
	if req.NeedCard != "" {
		header, lerr := s.needCardHeader(req.NeedCard)
		if lerr != nil {
			writeError(w, lerr.Status, lerr.Msg)
			return
		}
		if t := sessionhost.CleanMessage(text); t != "" {
			text = header + "\n\n" + t
		}
	}
	if err := s.send(text); err != nil {
		writeError(w, err.Status, err.Msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// send pastes a message into the running chat; the error is the HTTP answer the engineer's send gets.
func (s *fleetChat) send(raw string) *launcher.Error {
	text := sessionhost.CleanMessage(raw)
	switch {
	case text == "":
		return &launcher.Error{Status: http.StatusBadRequest, Msg: "the message is empty"}
	case len(text) > sessionhost.MaxPaste:
		return &launcher.Error{Status: http.StatusBadRequest, Msg: fmt.Sprintf("the message is %d bytes; at most %d", len(text), sessionhost.MaxPaste)}
	}
	if s.resetting.Load() {
		return &launcher.Error{Status: http.StatusConflict, Msg: Refreshing}
	}
	if lerr := s.clash(); lerr != nil {
		return lerr
	}
	s.op.Lock()
	defer s.op.Unlock()
	pane, status, msg := s.ready()
	if pane == "" {
		return &launcher.Error{Status: status, Msg: msg}
	}
	key, _ := s.promptKey(s.key)
	if err := s.pasteMessage(pane, text); err != nil {
		return &launcher.Error{Status: http.StatusBadGateway, Msg: "could not send the message: " + err.Error()}
	}
	s.afterSend(key)
	return nil
}

func (s *fleetChat) serveInterrupt(w http.ResponseWriter, r *http.Request) {
	if lerr := s.clash(); lerr != nil {
		writeError(w, lerr.Status, lerr.Msg)
		return
	}
	if s.resetting.Load() {
		writeError(w, http.StatusConflict, Refreshing)
		return
	}
	s.op.Lock()
	defer s.op.Unlock()
	pane, state, status, msg := s.readyState()
	if pane == "" {
		writeError(w, status, msg)
		return
	}
	if state == "idle" {
		writeJSON(w, http.StatusOK, map[string]bool{"interrupted": false})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.oneServer()
	if err == nil {
		err = s.Host.SendKey(ctx, sessionhost.PaneID(pane), sessionhost.KeyEscape)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not interrupt: "+err.Error())
		return
	}
	// The turn is over, so no call is waiting on a question any more; the questions stay in the Inbox.
	s.dropWaiters()
	s.questionsChanged()
	writeJSON(w, http.StatusOK, map[string]bool{"interrupted": true})
}

// Send pastes a turn into the fleet's running chat, as a routine's prompt does; it errors when the chat is off or not running.
func (s *Service) Send(fleet, text string) error {
	if lerr := s.SendStatus(fleet, text); lerr != nil {
		return errors.New(lerr.Msg)
	}
	return nil
}

// SendStatus is Send with the chat's own refusal: 404 for no fleet, 409 for a chat that is off or not running, 502 for a failed paste.
func (s *Service) SendStatus(fleet, text string) *launcher.Error {
	fc, lerr := s.chatFor(fleet)
	if lerr != nil {
		return lerr
	}
	return fc.send(text)
}

func (s *fleetChat) ready() (pane string, status int, msg string) {
	pane, _, status, msg = s.readyState()
	return pane, status, msg
}

// readyState is ready with the state the chat reported on the same read.
func (s *fleetChat) readyState() (pane, state string, status int, msg string) {
	snap, err := s.refresh(true)
	switch {
	case !snap.Running:
		return "", "", http.StatusConflict, "the chat is not running"
	case err != nil:
		return "", "", http.StatusBadGateway, "could not read the chat's state: " + err.Error()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.optRaw == "" {
		if ok, why := s.notStartedLocked(); !ok {
			return "", "", http.StatusConflict, why
		}
	}
	return s.st.pane, snap.State, 0, ""
}

// noteLocked is what the panel says about a running chat, and whether only the terminal clears it.
func (s *fleetChat) noteLocked() (msg string, needsTerminal bool) {
	switch {
	case s.st.optRaw == "":
		_, msg = s.notStartedLocked()
		return msg, msg != ""
	case s.st.unread:
		return Unreadable, false
	}
	return "", false
}

// notStartedLocked says whether a chat with no transcript can take a message, and what to tell the engineer if not. A
// Claude chat waits for its SessionStart; a Codex chat is ready once its composer shows with its hooks trusted, because
// its SessionStart is the first turn's.
func (s *fleetChat) notStartedLocked() (ready bool, msg string) {
	screen := s.st.opts.screen
	switch s.readHarnessLocked() {
	case "codex":
	case "copilot":
		return copilotReady(screen, computer.GOOS(), s.loginDirFor("copilot"))
	default:
		return false, NotStarted
	}
	switch {
	case strings.Contains(screen, "Hooks need review"):
		return false, CodexTrustHooks
	case strings.Contains(screen, "Update now") && strings.Contains(screen, "Skip until next version"):
		return false, CodexUpdate
	case strings.Contains(screen, "enter confirm") || strings.Contains(screen, "esc skip"):
		return false, NotStarted
	case !strings.Contains(screen, "Ask Codex") && !strings.Contains(screen, "for shortcuts"):
		return false, NotStarted
	case !codexHooksTrusted(s.configDir()):
		return false, CodexUntrusted
	}
	return true, ""
}

// copilotReady: a Copilot chat's sessionStart fires on its first prompt, so a chat with no transcript is ready once its
// composer shows. The trust dialog's list also uses the prompt mark, so the footer tells the two apart.
func copilotReady(screen, goos, engineerHome string) (bool, string) {
	switch {
	case strings.Contains(screen, "Confirm folder trust") || strings.Contains(screen, "Do you trust the files in this folder"):
		return false, CopilotTrustFolder
	case strings.Contains(screen, "/ commands"):
		return true, ""
	}
	if hint := launcher.CopilotLoginHint(goos, engineerHome, screen); hint != "" {
		return false, NotStarted + ": " + hint
	}
	return false, NotStarted
}

// codexHooksTrusted reads the chat home's config.toml for the trust entry Codex writes when the engineer trusts the
// SessionStart hook; "Continue without trusting" writes none.
func codexHooksTrusted(home string) bool {
	b, err := os.ReadFile(filepath.Join(home, "config.toml"))
	return err == nil && strings.Contains(string(b), ":session_start:")
}

func (s *fleetChat) readScreen(pane string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if s.oneServer() != nil {
		return ""
	}
	out, _ := s.Host.Capture(ctx, sessionhost.PaneID(pane))
	return out
}

func (s *fleetChat) pasteMessage(pane, text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.oneServer(); err != nil {
		return err
	}
	return s.Host.PasteMessage(ctx, sessionhost.PaneID(pane), text)
}

// resetCommand is the slash command that starts a fresh conversation in the harness's TUI.
func resetCommand(harness string) string {
	if harness == "codex" {
		return "/new"
	}
	return "/clear"
}

// flushIfIdle gives an idle chat its flush turn before New chat acts, and refuses sends until serveNew returns.
// A turn that runs or a question that waits is cleared without one, since the engineer asked for the reset; a report
// turn that is queued or running holds the reset back before it gets here.
func (s *fleetChat) flushIfIdle(snap Snapshot) {
	if snap.State != "idle" || !flushesBeforeReset(s.paneHarness()) {
		return
	}
	s.mu.Lock()
	pane := s.st.pane
	s.mu.Unlock()
	s.resetting.Store(true)
	if !s.flush(pane) {
		log.Printf("admiral: chat %s: New chat cleared without a finished flush", s.key)
	}
}

// serveNew sends the reset command when the running session matches the config, else starts a new session. With a
// report turn queued or running it returns at once and the clear waits for the queue to drain.
func (s *fleetChat) serveNew(w http.ResponseWriter, r *http.Request) {
	s.op.Lock()
	defer s.op.Unlock()
	defer s.resetting.Store(false)
	deferred, lerr := s.newChatLocked(true, false)
	switch {
	case lerr != nil:
		writeError(w, lerr.Status, lerr.Msg)
	case deferred:
		writeJSON(w, http.StatusOK, map[string]bool{"running": true, "deferred": true})
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"running": true})
	}
}

// serveRestart is New chat that always starts a new session, so its harness and MCP server run the current binary.
// It replies once the restart is accepted: the flush before it can outlast a client's wait.
func (s *fleetChat) serveRestart(w http.ResponseWriter, r *http.Request) {
	accepted := map[string]bool{"running": true}
	if lerr := s.clash(); lerr != nil {
		writeError(w, lerr.Status, lerr.Msg)
		return
	}
	if s.restarting.Load() {
		writeJSON(w, http.StatusOK, accepted)
		return
	}
	snap, err := s.refresh(true)
	switch {
	case !snap.Running:
		writeError(w, http.StatusConflict, "the chat is not running")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not read the chat's state: "+err.Error())
		return
	}
	if s.turnBusy() {
		s.deferReset(true)
		accepted["deferred"] = true
	} else if s.restarting.CompareAndSwap(false, true) {
		s.resetting.Store(true)
		go s.restartAccepted()
	}
	writeJSON(w, http.StatusOK, accepted)
}

func (s *fleetChat) restartAccepted() {
	defer s.restarting.Store(false)
	s.op.Lock()
	defer s.op.Unlock()
	defer s.resetting.Store(false)
	// The reset that held op until now cleared the flag on its way out.
	s.resetting.Store(true)
	if _, lerr := s.newChatLocked(true, true); lerr != nil {
		log.Printf("admiral: chat %s: restart: %s", s.key, lerr.Msg)
	}
}

// deferReset parks New chat, or a restart, until the report queue drains.
func (s *fleetChat) deferReset(restart bool) {
	sess, _ := s.session()
	s.turns(func(t *turnState) {
		// A New chat asked after a pending restart must not turn it into a clear.
		t.clearRestart = restart || t.clearPending && t.clearPane == sess.PaneID && t.clearRestart
		t.clearPending, t.clearPane = true, sess.PaneID
	})
}

// followHarness starts a fresh chat on the fleet's harness when the running session was launched under another. A model
// or effort change, a stopped chat and a session that records no harness are left alone.
func (s *fleetChat) followHarness() {
	// Most reloads change nothing here: skip them without the lock a flush may hold.
	if h := s.paneHarness(); h != "" && h == s.harness() {
		return
	}
	s.op.Lock()
	defer s.op.Unlock()
	if _, running := s.session(); !running {
		return
	}
	if _, err := s.refresh(true); err != nil {
		return
	}
	if h := s.paneHarness(); h == "" || h == s.harness() {
		return
	}
	defer s.resetting.Store(false)
	if _, lerr := s.newChatLocked(true, false); lerr != nil {
		log.Printf("admiral: chat %s: could not start a fresh chat on the new harness: %s", s.key, lerr.Msg)
	}
}

// newChatLocked is New chat with op held. A deferrable one parks while a report turn is queued or running.
// restart starts a new session even when the running one could be cleared.
func (s *fleetChat) newChatLocked(deferrable, restart bool) (deferred bool, lerr *launcher.Error) {
	if lerr := s.clash(); lerr != nil {
		return false, lerr
	}
	snap, err := s.refresh(true)
	if !snap.Running {
		return false, &launcher.Error{Status: http.StatusConflict, Msg: "the chat is not running"}
	}
	if err != nil {
		// Without the options the settings can't be compared: don't restart a healthy session.
		return false, &launcher.Error{Status: http.StatusBadGateway, Msg: "could not read the chat's state: " + err.Error()}
	}
	s.mu.Lock()
	opts, pane, noPath := s.st.opts, s.st.pane, s.st.optRaw == ""
	path, dir, raw := s.st.path, s.configDir(), s.st.optRaw
	harness := s.harness()
	s.mu.Unlock()
	fleet, off, _ := s.Config().ChatFleet(s.key)
	if off != "" {
		return false, &launcher.Error{Status: http.StatusConflict, Msg: "the chat is off for this fleet: " + off}
	}
	if deferrable && s.turnBusy() {
		s.deferReset(restart)
		return true, nil
	}
	if !restart && opts.matches(fleet, s.Launcher.Build) {
		if noPath {
			return false, &launcher.Error{Status: http.StatusConflict, Msg: NotStarted}
		}
		s.flushIfIdle(snap)
		if err := s.clearChat(pane, path, dir, raw, MarkerNewChat); err != nil {
			return false, &launcher.Error{Status: http.StatusBadGateway, Msg: "could not clear the chat: " + err.Error()}
		}
		return false, nil
	}
	// A restart, or the settings or build changed since this session started: a new one takes them.
	if !noPath {
		s.flushIfIdle(snap)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target, err := s.target()
	if err == nil {
		err = s.Host.KillTarget(ctx, target)
	}
	if err != nil && !errors.Is(err, sessionhost.ErrNoSession) {
		return false, &launcher.Error{Status: http.StatusBadGateway, Msg: "could not end the chat: " + err.Error()}
	}
	if opts.harness != "" {
		harness = opts.harness
	}
	s.recordReset(harness, path, dir, s.key, "")
	s.markReset(MarkerNewChat)
	s.mu.Lock()
	s.st = state{}
	s.mu.Unlock()
	if err := s.start(); err != nil {
		s.sync()
		s.broadcast()
		return false, &launcher.Error{Status: err.Status, Msg: err.Msg}
	}
	s.sync()
	s.broadcast()
	return false, nil
}

func (s *fleetChat) clearLocked() { s.clearAtLocked(-1) }

// clearAtLocked skips what the transcript held at size at (the whole file when at is -1), never re-reading what was
// already read.
func (s *fleetChat) clearAtLocked(at int64) {
	st := &s.st
	if st.rd == nil {
		return
	}
	f, info, err := s.openLocked()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Nothing to skip: the file is read from its start once it appears.
		st.rd.Clear(0)
		st.cleared = false
		return
	case err != nil:
		st.cleared = true
		return
	}
	f.Close()
	size := info.Size()
	if at >= 0 && at < size {
		size = max(at, st.rd.Offset())
	}
	st.rd.Clear(size)
	st.cleared = false
}

// socketOf is the socket of the one server holding the fleet's chat session, the station's when none does. A name on
// two servers is an error naming both, never one of them.
func (s *Service) socketOf(fleet string) (string, error) {
	if s.Host == nil {
		return s.Socket, nil
	}
	var socks []string
	rows, _ := s.Host.Snapshot()
	for _, row := range rows {
		if row.Name == sessionhost.ChatSession(fleet) && !slices.Contains(socks, row.Socket) {
			socks = append(socks, row.Socket)
		}
	}
	switch len(socks) {
	case 0:
		return s.Socket, nil
	case 1:
		return socks[0], nil
	default:
		slices.Sort(socks)
		return "", fmt.Errorf("the chat is on more than one tmux server: %s", strings.Join(socks, ", "))
	}
}

// clash is socketOf's refusal as the answer a write gets.
func (s *fleetChat) clash() *launcher.Error {
	if _, err := s.socketOf(s.key); err != nil {
		return &launcher.Error{Status: http.StatusConflict, Msg: err.Error()}
	}
	return nil
}
