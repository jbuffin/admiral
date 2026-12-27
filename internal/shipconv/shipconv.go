// Package shipconv serves a Claude Code, Codex or Copilot ship's conversation over HTTP and WebSocket (docs/api.md).
package shipconv

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/proctree"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

const (
	pageSize      = 200
	MaxOpen       = server.MaxOpenConversations
	pollEvery     = 250 * time.Millisecond
	findEvery     = time.Second // how often to search the other project dirs for a moved file
	relocateEvery = time.Second // how often a Codex ship's recorded rollout is read again
	maxBefore     = 256
)

// The states of the endpoint.
const (
	StateOK         = "ok"
	StateNone       = "none"
	StateUnreadable = "unreadable"
	StateGone       = "gone"
)

// codexThreads is the part of the state store that keeps each Codex ship's thread.
type codexThreads interface {
	CodexThread(session, launched string) (string, bool)
	SetCodexThread(session, launched, thread string) error
}

type Service struct {
	goos string // the station's OS; empty is this process's

	Ships  *ships.Service
	Config func() *config.Config

	// Tests replace these two lookups, which need a live tmux.
	ship   func(session string) (ships.Ship, bool)
	option func(sh ships.Ship) (raw, startCmd, configDir string, ok bool)
	home   func(fleet, harness string) (string, bool)                        // a fleet's config dir for a harness
	owns   func(pane string, port int, client netip.AddrPort) proctree.Owner // stands in for ownsPort's real check
	crew   func(sh ships.Ship, name string) (sessionhost.Crew, string, bool) // the boat and its fleet's config dir for the boat's harness

	// Asking is told when a Codex server starts or stops waiting on a question the observer holds; crew is empty for the ship.
	Asking func(session, crew string, asking bool)
	// TerminalAnswered is told when a permission prompt closes that Admiral did not answer.
	TerminalAnswered func(session string, denied bool)
	// RuleAnswered is told when an allow rule answered a permission prompt and no other is open.
	RuleAnswered func(session string)
	// RuleSettled records what a rule's answer to an item came to.
	RuleSettled func(session, itemID, requestID string, outcome conversation.AnswerOutcome)

	// LiveFrame gets every frame an observer reads under the ship's or boat's key, for the live usage store; it must not block.
	LiveFrame func(key string, frame []byte)

	// Permissions gets the permission log events the app-server of a Codex ship or its boats tells of.
	Permissions func(session string, evs []permlog.Event)

	// Tests replace these lookups of a ship's rounds.
	moored    func(session string) (ships.Ship, bool)    // a ship with no live session but a moored record
	rounds    func(sh ships.Ship) ([]moor.Round, error)  // the ship's recorded rounds
	fleetDir  func(fleet, harness string) (string, bool) // a fleet's config dir for a harness
	liveRound func(sh ships.Ship) int                    // the round a live ship is in

	// Tests replace these for the live observers: the listed ships, a ship's or boat's pane socket and start command,
	// Codex's socket directory, and the timings.
	liveShips   func() []ships.Ship
	liveSocket  func(sh ships.Ship, crew string) (sock, startCmd string)
	liveDir     string
	liveTimeout time.Duration
	liveBackoff func(failures int) time.Duration
	// liveReadEvery is how often a running Codex ship's or boat's pane options are read again when its panes have not changed.
	liveReadEvery time.Duration
	observers     map[string]*observer
	promptReaders sync.Map                // *promptReader by key(session, crew)
	servedLaunch  sync.Map                // whether a launch passed --ui-server, by servedKey
	repoKey       func(dir string) string // tests replace launcher.RepoKey

	threads  codexThreads                     // where each Codex ship's thread is recorded
	rollouts func(ships.Ship) (string, error) // tests replace the pane's rollouts list, which needs a live tmux
	peers    func() []ships.Ship              // tests replace the ships with a session, which needs the host

	// Tests set these delays short; zero keeps the production value.
	pollEvery, findEvery, relocateEvery, reconcileEvery, uiRetry, stopHold time.Duration

	cands candidates

	botLogs botLogs

	mu      sync.Mutex
	seen    map[string]string // session -> option value a file was seen for: tells gone from none
	clients map[*server.Client][]string
	outbox  map[*server.Client]chan map[string]any // one sender per client, so a stalled one holds up no other
	watches map[string]*watch
	links   map[string]*uiLink
	opens   map[*opening]struct{} // the opens in flight, so End can refuse one that looked before it
	running bool
}

// opening is a conversation_open that has not stored its watch yet.
type opening struct {
	session, crew string
	ended         bool
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ships/{session}/conversation", s.serveConversation)
	mux.HandleFunc("GET /api/ships/{session}/crew/{name}/conversation", s.serveConversation)
}

func (s *Service) Connected(*server.Client) {}

func (s *Service) Messages() map[string]server.MessageHandler {
	return map[string]server.MessageHandler{
		"conversation_open":  s.handleOpen,
		"conversation_close": s.handleClose,
	}
}

type where struct {
	ship         ships.Ship
	crew         string // the boat's name, empty for the ship
	boatLaunched string
	raw          string // the option's value
	path         string
	id           string // the session id
	configDir    string
	harness      string // of the ship, or of the boat
	port         int    // of the pane's --ui-server, zero when it has none
	served       bool   // started with a --ui-server, whether or not its transcript bound
	sandboxArg   bool   // the launch passed --sandbox
	pane         string // the ship's own pane, or the boat's
}

// key names a ship's conversation, or a crew boat's, in the maps below.
func key(session, crew string) string { return sessionhost.CrewKey(session, crew) }

func (s *Service) shipOf(session string, sync bool) (ships.Ship, bool) {
	if s.ship != nil {
		return s.ship(session)
	}
	sh, ok := s.Ships.Get(session)
	if !ok && sync {
		// A ship just launched may not be listed yet.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.Ships.Host.Sync(ctx)
		cancel()
		sh, ok = s.Ships.Get(session)
	}
	return sh, ok
}

// optionOf reads the ship's @admiral-transcript, the command its pane started with and the harness's config dir in its fleet.
func (s *Service) optionOf(sh ships.Ship) (raw, startCmd, configDir string, ok bool) {
	if s.option != nil {
		return s.option(sh)
	}
	row, _ := s.rowOf(sh.Session)
	pane := row.PaneID
	if pane == "" {
		return "", "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// startCmd is returned whenever it was read, so served hears of a server even when the rest fails.
	startCmd, err := s.Ships.Host.ReadPaneStartCommand(ctx, sessionhost.PaneID(pane))
	if err != nil {
		return "", "", "", false
	}
	raw, err = s.Ships.Host.ReadOption(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), "transcript")
	if err != nil {
		return "", startCmd, "", false
	}
	dir, found := s.configDir(sh, sh.Harness)
	if !found {
		return "", startCmd, "", false
	}
	return raw, startCmd, dir, true
}

func (s *Service) configDir(sh ships.Ship, harness string) (string, bool) {
	if s.home != nil {
		return s.home(sh.Fleet, harness)
	}
	f, found := s.Config().Fleet(sh.Fleet)
	if !found {
		return "", false
	}
	var env map[string]string
	if d, has := f.Harness(harness); has {
		env = d.Env
	}
	return config.IdentityDir(harness, env), true
}

// crewOf finds a boat of the ship by name.
func (s *Service) crewOf(sh ships.Ship, name string) (sessionhost.Crew, string, bool) {
	if s.crew != nil {
		return s.crew(sh, name)
	}
	find := func() (sessionhost.Crew, bool) {
		boats, _ := s.Ships.Crew(sh.Session)
		for _, b := range boats {
			if b.Name == name {
				return b, true
			}
		}
		return sessionhost.Crew{}, false
	}
	b, ok := find()
	if !ok {
		// A boat just launched may not be listed yet.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.Ships.Host.Sync(ctx)
		cancel()
		if b, ok = find(); !ok {
			return sessionhost.Crew{}, "", false
		}
	}
	// The polled row can trail the pane by a poll, so read the recorded path itself.
	if b.PaneID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if raw, err := s.Ships.Host.ReadOption(ctx, sessionhost.PaneTarget(sessionhost.PaneID(b.PaneID)), "crew-transcript"); err == nil {
			b.Transcript = ""
			if sessionhost.ValidCrewTranscriptPath(raw) {
				b.Transcript = raw
			}
		}
	}
	dir, _ := s.configDir(sh, b.Harness)
	return b, dir, true
}

// locate finds the ship and its transcript. ok is false for an unknown ship;
// none is true when the ship has no conversation of ours to read.
func (s *Service) locate(session string) (w where, ok, none bool) { return s.locateBoat(session, "") }

// locateBoat is locate for a crew boat of the ship, or for the ship itself when crew is empty.
func (s *Service) locateBoat(session, crew string) (w where, ok, none bool) {
	sh, ok := s.shipOf(session, true)
	if !ok {
		return where{}, false, false
	}
	return s.locateShip(sh, crew)
}

func (s *Service) locateShip(sh ships.Ship, crew string) (w where, ok, none bool) {
	w.ship, w.harness = sh, sh.Harness
	if crew != "" {
		return s.locateCrew(w, crew)
	}
	if !ships.HasConversation(sh.Harness) {
		return w, true, true
	}
	raw, startCmd, configDir, has := s.optionOf(sh)
	w.served = s.served(sh.Harness, key(sh.Session, ""), sh.Launched, startCmd)
	if !has {
		return w, true, true
	}
	var codex transcriptfs.CodexShip
	if sh.Harness == "codex" {
		codex = s.codexShip(sh, startCmd)
	}
	bound, none := bindRecorded(sh.Harness, raw, startCmd, configDir, codex)
	row, _ := s.rowOf(sh.Session)
	w.pane = row.PaneID
	_, w.sandboxArg = transcriptfs.StartFlag(startCmd, "--sandbox")
	w.raw, w.path, w.id, w.configDir, w.port = bound.raw, bound.path, bound.id, bound.configDir, bound.port
	return w, true, none
}

// bindRecorded is ADR 0019's check of a ship's transcript option against its start command; none when the option
// does not bind to the conversation the launch gave the harness. A Codex launch may give no id, so BindCodex decides.
func bindRecorded(harness, raw, startCmd, configDir string, codex transcriptfs.CodexShip) (w where, none bool) {
	if harness == "codex" {
		path, id, ok := transcriptfs.BindCodex(configDir, transcriptfs.HookPath(raw), codex)
		if !ok {
			return w, true
		}
		// The bound path is what was seen: it may be from the rollouts list or a search, not the option.
		w.raw, w.path, w.id, w.configDir = path, path, id, configDir
		return w, false
	}
	path, id, ok := transcriptfs.LaunchRecord(harness, raw, startCmd)
	if !ok {
		return w, true
	}
	if harness == "copilot" {
		w.port, _ = uiServerPort(startCmd)
	}
	w.raw, w.path, w.id, w.configDir = raw, path, id, configDir
	return w, false
}

func servedKey(k, launched string) string { return k + "\x00" + launched }

// served is whether a Copilot launch passed --ui-server. It is remembered, since a failed read of the start command
// must not turn a launch known to have a server into one without.
func (s *Service) served(harness, k, launched, startCmd string) bool {
	if harness != "copilot" {
		return false
	}
	if startCmd == "" {
		v, _ := s.servedLaunch.Load(servedKey(k, launched))
		on, _ := v.(bool)
		return on
	}
	on := copilotServed(harness, startCmd)
	s.servedLaunch.Store(servedKey(k, launched), on)
	return on
}

func copilotServed(harness, startCmd string) bool {
	_, on := uiServerPort(startCmd)
	return harness == "copilot" && on
}

// codexShip is what binds a Codex rollout to the ship.
func (s *Service) codexShip(sh ships.Ship, startCmd string) transcriptfs.CodexShip {
	src := ships.CodexSource{Rollouts: s.rollouts, Ships: s.peers}
	if src.Rollouts == nil {
		src.Rollouts = func(sh ships.Ship) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return s.Ships.Rollouts(ctx, sh.Session)
		}
	}
	if src.Ships == nil {
		src.Ships = s.Ships.SessionShips
	}
	if threads := s.threadStore(); threads != nil {
		src.Thread = threads.CodexThread
	}
	return ships.CodexShipOf(sh, startCmd, src)
}

func (s *Service) threadStore() codexThreads {
	if s.threads == nil && s.Ships != nil && s.Ships.State != nil {
		return s.Ships.State
	}
	return s.threads
}

// locateCrew binds a Copilot boat's launch option as a ship's. Without one, the path comes from a hook
// payload the boat controls, and transcriptfs confines it to the fleet's transcript dir and nothing more.
func (s *Service) locateCrew(w where, name string) (where, bool, bool) {
	boat, configDir, ok := s.crewOf(w.ship, name)
	if !ok {
		return where{}, false, false
	}
	w.crew, w.boatLaunched, w.harness, w.pane = name, boat.Launched, boat.Harness, boat.PaneID
	var raw, startCmd string
	var launched bool
	// Only Copilot: a Claude or Codex boat's hooks write this option too.
	if boat.Harness == "copilot" {
		raw, startCmd, launched = s.boatLaunch(boat.PaneID)
		w.served = s.served(boat.Harness, key(w.ship.Session, name), boat.Launched, startCmd)
	}
	if !ships.HasConversation(boat.Harness) || configDir == "" {
		return w, true, true
	}
	if boat.Harness == "copilot" {
		if launched {
			bound, none := bindRecorded(boat.Harness, raw, startCmd, configDir, transcriptfs.CodexShip{})
			w.raw, w.path, w.id, w.configDir, w.port = bound.raw, bound.path, bound.id, bound.configDir, bound.port
			return w, true, none
		}
	}
	if !sessionhost.ValidCrewTranscriptPath(boat.Transcript) {
		return w, true, true
	}
	var id string
	if boat.Harness != "codex" { // a rollout's path names no session to look for elsewhere
		id, _ = transcriptfs.SessionIDFor(boat.Harness, boat.Transcript)
	}
	w.raw, w.path, w.id, w.configDir = boat.Transcript, boat.Transcript, id, configDir
	return w, true, false
}

// boatLaunch reads the boat pane's start command and own transcript option; ok is false when it has no option.
func (s *Service) boatLaunch(pane string) (raw, startCmd string, ok bool) {
	if pane == "" || s.Ships == nil || s.Ships.Host == nil {
		return "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// A failed read leaves no start command, which binds nothing.
	startCmd, _ = s.Ships.Host.ReadPaneStartCommand(ctx, sessionhost.PaneID(pane))
	raw, err := s.Ships.Host.ReadOwnOption(ctx, sessionhost.PaneID(pane), "transcript")
	return raw, startCmd, err == nil && raw != ""
}

// open tries the recorded path, then (find) any project dir holding the session id.
// A missing file is fs.ErrNotExist; a refused one is transcriptfs.ErrRefused.
func (w where) open(find bool) (*os.File, os.FileInfo, string, error) {
	f, info, err := transcriptfs.OpenFor(w.harness, w.configDir, w.path)
	if err == nil {
		return f, info, w.path, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || !find {
		return nil, nil, "", err
	}
	if w.id == "" || w.harness == "copilot" || w.harness == "codex" { // only Claude's file moves between project dirs
		return nil, nil, "", err
	}
	p, err := transcriptfs.Find(w.configDir, w.id)
	if err != nil {
		return nil, nil, "", err
	}
	f, info, err = transcriptfs.OpenFor(w.harness, w.configDir, p)
	return f, info, p, err
}

type Page struct {
	State string              `json:"state"`
	Items []conversation.Item `json:"items"`
	More  bool                `json:"more"`
}

func (s *Service) serveConversation(w http.ResponseWriter, r *http.Request) {
	session, crew := r.PathValue("session"), r.PathValue("name")
	k := key(session, crew)
	sh, live := s.shipOf(session, false)
	moored := false
	if !live && crew == "" { // a moored ship has no session to sync for
		sh, moored = s.mooredOf(session)
	}
	if !live && !moored {
		sh, live = s.shipOf(session, true)
	}
	var segs []segment
	var loc where
	var ok, none bool
	switch {
	case live:
		loc, ok, none = s.locateShip(sh, crew)
		if crew == "" {
			segs = s.segmentsOf(sh, true)
		}
	case moored:
		ok = true
		segs = s.segmentsOf(sh, false)
		none = segs == nil
	}
	if !ok {
		s.forget(k)
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	before, okBefore := beforeOf(r.URL.Query())
	if !okBefore {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "before must be the id of an item"})
		return
	}
	page := Page{State: StateNone, Items: []conversation.Item{}}
	if segs != nil {
		stitched, err := stitch(segs, before)
		if errors.Is(err, conversation.ErrUnknownID) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "before is not the id of an item"})
			return
		}
		if moored && len(stitched.Items) == 0 { // nothing to show: the no-conversation state
			stitched.State = StateNone
		}
		stitched.Items = s.shown(session, crew, stitched.Items, judged{older: olderStitched(segs)})
		writeJSON(w, http.StatusOK, stitched)
		return
	}
	if all, whole, up := s.liveItems(k); up {
		s.serveLive(w, s.markBotMessages(session, crew, all, judged{items: all, whole: whole}), before)
		return
	}
	if none {
		writeJSON(w, http.StatusOK, page)
		return
	}
	status, v := s.pageOf(k, loc, before, page)
	if p, ok := v.(Page); ok {
		p.Items = s.shown(session, crew, p.Items, judged{older: olderInFile(loc)})
		v = p
	}
	writeJSON(w, status, v)
}

// shown is a page's items with what the ship's open handles say about them. The page is what j judges, unless j holds more.
func (s *Service) shown(session, crew string, items []conversation.Item, j judged) []conversation.Item {
	j.items = items
	return s.markBotMessages(session, crew, s.annotated(session, crew, s.noAnswerChannel(session, crew, items)), j)
}

// noAnswerChannel flags each pending Copilot form that keys can't answer when the ship holds no handle for its call,
// so the card shows read-only before a tap. A crew boat never has a handle. It flags copies: the reader's items stay as decoded.
func (s *Service) noAnswerChannel(session, crew string, items []conversation.Item) []conversation.Item {
	out := items
	for i, it := range items {
		q := it.Question
		if q == nil || !q.Pending || q.Unanswerable != "" || q.ToolCallID == "" || len(q.Fields) == 0 || keysAnswer(q) {
			continue
		}
		if _, open := s.OpenHandle(session, q.ToolCallID); open && crew == "" {
			continue
		}
		if len(out) > 0 && &out[0] == &items[0] {
			out = slices.Clone(items)
		}
		c := *q
		c.Unanswerable = "Admiral can't answer this from here: the ship has no answer channel for this form"
		out[i].Question = &c
		conversation.LogUnanswerable(q.ToolCallID, c.Unanswerable)
	}
	return out
}

// keysAnswer is a one-field single choice with a key for each option, which the terminal's menu takes as it takes any question.
func keysAnswer(q *conversation.Question) bool {
	return len(q.Fields) == 1 && q.Fields[0].Kind == conversation.FieldChoice && len(q.Fields[0].Choices) <= 9
}

// annotated marks the ship's tool calls that an open permission prompt can answer, in the ids the client holds.
func (s *Service) annotated(session, crew string, items []conversation.Item) []conversation.Item {
	if crew != "" {
		return items
	}
	if r := s.serverOf(session); r != nil {
		return r.Annotate(items, false)
	}
	return items
}

// pageOf reads one page of the conversation at loc; page carries the no-conversation default. An empty k is a read with no ship to remember.
func (s *Service) pageOf(k string, loc where, before string, page Page) (int, any) {
	f, info, _, err := loc.open(true)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.mu.Lock()
		was := k != "" && s.seen[k] == loc.raw
		s.mu.Unlock()
		if was {
			page.State = StateGone
		}
		return http.StatusOK, page
	case err != nil:
		page.State = StateUnreadable
		return http.StatusOK, page
	}
	defer f.Close()
	if k != "" { // a recorded binding has no ship to remember
		s.markSeen(k, loc.raw)
	}
	items, more, err := conversation.Page(f, info, conversation.Options{Harness: loc.harness}, before, pageSize)
	switch {
	case errors.Is(err, conversation.ErrUnknownID):
		return http.StatusBadRequest, map[string]string{"error": "before is not the id of an item"}
	case err != nil:
		page.State = StateUnreadable
		return http.StatusOK, page
	}
	page.State, page.More = StateOK, more
	if items != nil {
		page.Items = items
	}
	return http.StatusOK, page
}

// beforeOf is the validated "before" query value; ok is false when it is not an item id's shape.
func beforeOf(q url.Values) (before string, ok bool) {
	v, has := q["before"]
	if !has {
		return "", true
	}
	before = v[0]
	if before == "" || len(before) > maxBefore || !utf8.ValidString(before) || strings.ContainsAny(before, "\x00\n\r") {
		return "", false
	}
	return before, true
}

// RecordedConversation reads the conversation a ship ended with, through the binding recorded then and the checks a
// live ship's gets (ADR 0019): an option that fails them gives the no-conversation page. The config dir comes from the
// fleet's current config, never from the record.
func (s *Service) RecordedConversation(ship, harness, fleet, raw, startCmd, thread, dir, query string) (int, []byte) {
	q, _ := url.ParseQuery(query)
	before, ok := beforeOf(q)
	if !ok {
		return encodePage(http.StatusBadRequest, map[string]string{"error": "before must be the id of an item"})
	}
	page := Page{State: StateNone, Items: []conversation.Item{}}
	if !ships.HasConversation(harness) {
		return encodePage(http.StatusOK, page)
	}
	configDir, found := s.configDir(ships.Ship{Fleet: fleet}, harness)
	if !found {
		return encodePage(http.StatusOK, page)
	}
	codex := transcriptfs.CodexShip{Thread: thread, Dir: dir, Legacy: thread == "" && dir == ""}
	if thread == "" { // an item with no recorded thread: its own path, checked against its first line
		codex.Rollouts = []string{transcriptfs.HookPath(raw)}
	}
	loc, none := bindRecorded(harness, raw, startCmd, configDir, codex)
	if none {
		return encodePage(http.StatusOK, page)
	}
	loc.harness = harness
	status, v := s.pageOf("", loc, before, page)
	if p, ok := v.(Page); ok {
		p.Items = s.markBotMessages(ship, "", p.Items, judged{items: p.Items, older: olderInFile(loc)})
		v = p
	}
	return encodePage(status, v)
}

func encodePage(status int, v any) (int, []byte) {
	b, _ := json.Marshal(v)
	return status, append(b, '\n')
}

func (s *Service) markSeen(session, raw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]string{}
	}
	s.seen[session] = raw
}

func (s *Service) forget(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.seen, session)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type watch struct {
	session  string
	crew     string
	round    int    // the live round, whose ids carry its prefix from round 1
	launched string // tells a reused ship name from the ship that was watched
	loc      where
	svc      *Service
	reader   *conversation.Reader
	path     string // where the file was found
	lastFind time.Time
	// lastLocate and reset follow a Codex ship's recorded rollout: reset is set when the file switched and the client has not been told.
	lastLocate time.Time
	reset      bool   // the file switched and the client has not been told
	wasLive    bool   // the last poll found the app-server observer serving this ship
	formCalls  string // the forms the server held open at the last poll, so a handle opening or closing re-sends their cards
	subs       map[*server.Client]struct{}
}

func (s *Service) handleOpen(ctx context.Context, c *server.Client, raw json.RawMessage) {
	var m struct {
		Ship string `json:"ship"`
		Crew string `json:"crew"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Ship == "" {
		return
	}
	k := key(m.Ship, m.Crew)
	s.mu.Lock()
	for _, have := range s.clients[c] {
		if have == k {
			s.ackLocked(c, m.Ship, m.Crew)
			s.mu.Unlock()
			return
		}
	}
	o := &opening{session: m.Ship, crew: m.Crew}
	if s.opens == nil {
		s.opens = map[*opening]struct{}{}
	}
	s.opens[o] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.opens, o)
	}()

	loc, ok, none := s.locateBoat(m.Ship, m.Crew)
	if !ok && m.Crew == "" {
		if _, moored := s.mooredOf(m.Ship); moored {
			s.ackMoored(ctx, c, m.Ship) // its rounds are all recorded: nothing to watch
			return
		}
	}
	if !ok || none && !s.liveUp(k) {
		return // an unknown ship or boat, or one with no conversation, is ignored
	}
	w := &watch{session: m.Ship, crew: m.Crew, launched: launchedOf(loc), loc: loc, svc: s, reader: conversation.NewReader(conversation.Options{Harness: loc.harness}),
		subs: map[*server.Client]struct{}{}}
	if m.Crew == "" {
		w.round = s.liveRoundOf(loc.ship)
	}
	// Prime the reader: what is already there is not sent (the client reads the
	// page), and a tool result that arrives later still finds its call.
	if f, info, p, err := loc.open(true); err == nil {
		_, _ = w.reader.Refresh(f, info)
		f.Close()
		w.path = p
		s.markSeen(k, loc.raw)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if o.ended {
		return // the ship or boat ended after it was looked up
	}
	if s.clients == nil {
		s.clients, s.watches, s.outbox = map[*server.Client][]string{}, map[string]*watch{}, map[*server.Client]chan map[string]any{}
	}
	for _, have := range s.clients[c] {
		if have == k {
			s.ackLocked(c, m.Ship, m.Crew)
			return
		}
	}
	if cur, has := s.watches[k]; has && cur.launched == w.launched {
		w = cur
	} else {
		if has {
			cur.close()
		}
		s.watches[k] = w
		if loc.port > 0 {
			l := s.linkLocked(k, loc)
			l.watched = true
			l.reader.Rejoin()
		}
	}
	w.subs[c] = struct{}{}
	if s.liveObserver(k) != nil {
		w.wasLive = true // so a drop is noticed even before the next poll
	}
	s.clients[c] = append(s.clients[c], k)
	for len(s.clients[c]) > MaxOpen {
		s.unsubscribeLocked(c, s.clients[c][0])
	}
	s.ensureOutboxLocked(ctx, c)
	s.ackLocked(c, m.Ship, m.Crew)
	if !s.running {
		s.running = true
		go s.run()
	}
}

// ensureOutboxLocked starts the client's one sender; it ends, and drops the client, with ctx.
func (s *Service) ensureOutboxLocked(ctx context.Context, c *server.Client) {
	if s.clients == nil {
		s.clients, s.watches, s.outbox = map[*server.Client][]string{}, map[string]*watch{}, map[*server.Client]chan map[string]any{}
	}
	if _, has := s.outbox[c]; has {
		return
	}
	q := make(chan map[string]any, 64)
	s.outbox[c] = q
	go func() {
		for {
			select {
			case msg := <-q:
				_ = c.SendConversation(msg)
			case <-ctx.Done():
				s.dropClient(c)
				return
			}
		}
	}()
}

// ackMoored answers a moored ship's open: there is nothing to watch, but the client waits for the ack before it reads the page.
func (s *Service) ackMoored(ctx context.Context, c *server.Client, ship string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureOutboxLocked(ctx, c)
	s.ackLocked(c, ship, "")
}

// ackLocked tells the client its open is in effect: items appended from now on are pushed, so it may read the page.
func (s *Service) ackLocked(c *server.Client, ship, crew string) {
	s.enqueueLocked(c, tagged(map[string]any{"type": "conversation_opened", "ship": ship}, crew))
}

// tagged adds the boat's name to a message about a crew boat's conversation.
func tagged(msg map[string]any, crew string) map[string]any {
	if crew != "" {
		msg["crew"] = crew
	}
	return msg
}

// enqueueLocked drops the message when the client's queue is full: its writes are stalled and the hub will close it.
func (s *Service) enqueueLocked(c *server.Client, msg map[string]any) {
	select {
	case s.outbox[c] <- msg:
	default:
	}
}

func (s *Service) handleClose(_ context.Context, c *server.Client, raw json.RawMessage) {
	var m struct {
		Ship string `json:"ship"`
		Crew string `json:"crew"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unsubscribeLocked(c, key(m.Ship, m.Crew))
}

func (s *Service) unsubscribeLocked(c *server.Client, session string) { // session is a key
	list := s.clients[c]
	for i, have := range list {
		if have == session {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(s.clients, c)
	} else {
		s.clients[c] = list
	}
	if w := s.watches[session]; w != nil {
		delete(w.subs, c)
		if len(w.subs) == 0 {
			w.close()
			delete(s.watches, session)
		}
	}
}

func (s *Service) dropClient(c *server.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.outbox, c)
	for _, session := range append([]string(nil), s.clients[c]...) {
		s.unsubscribeLocked(c, session)
	}
}

// orDefault is d, or def when d is unset.
func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func (s *Service) run() {
	t := time.NewTicker(orDefault(s.pollEvery, pollEvery))
	defer t.Stop()
	for range t.C {
		s.mu.Lock()
		if len(s.watches) == 0 {
			s.running = false
			s.mu.Unlock()
			return
		}
		ws := make([]*watch, 0, len(s.watches))
		for _, w := range s.watches {
			ws = append(ws, w)
		}
		s.mu.Unlock()
		for _, w := range ws {
			s.poll(w)
		}
	}
}

func (s *Service) poll(w *watch) {
	if !s.alive(w) {
		s.endWatch(w)
		return
	}
	fell := false // the observer was serving and is not now
	s.mu.Lock()
	up, was := s.liveObserver(w.key()) != nil, w.wasLive
	if !up {
		w.wasLive = false
	}
	s.mu.Unlock()
	if up {
		return // the observer pushes; one source per view between resets
	}
	if was {
		fell = true
		w.reset, w.path = true, ""
		w.reader = conversation.NewReader(conversation.Options{Harness: w.loc.harness})
	}
	items, reset := w.fileItems()
	server := s.readerOf(w.key())
	if server != nil {
		items = mergeLive(server.Changed(), items)
	}
	if server != nil {
		if calls := server.FormCalls(); calls != w.formCalls {
			w.formCalls = calls
			items = mergeLive(s.pendingQuestions(w.session, w.crew), items)
		}
	}
	items = s.noAnswerChannel(w.session, w.crew, items)
	if fell && !reset && len(items) == 0 {
		// Nothing to fall back to: the view must not keep the dead server's items, a pending question among them.
		reset, items, w.reset = true, []conversation.Item{}, false
	}
	wire := prefixed(w.round, items)
	if server != nil && w.crew == "" {
		wire = server.Annotate(wire, true)
		wire = append(wire, server.Restated(prefixed(w.round, append(w.reader.Items(), items...)))...)
	}
	held := w.reader.Items()
	wire = s.markBotMessages(w.session, w.crew, wire, judged{items: prefixed(w.round, held), whole: w.reader.Whole()})
	if len(wire) == 0 && !reset {
		return
	}
	// The ship may have been dismissed during the read, and the items be newer than that.
	if !s.alive(w) {
		s.endWatch(w)
		return
	}
	msg := tagged(map[string]any{"type": "conversation", "ship": w.session, "items": wire}, w.crew)
	if reset {
		msg["reset"] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.liveObserver(w.key()) != nil {
		return // the observer came back while the file was read: its reset is the view's, and this one would land after it
	}
	for c := range w.subs {
		s.enqueueLocked(c, msg)
	}
}

// fileItems is what the file gained since the last poll; reset is true when the items replace what the client holds,
// because the file was truncated or replaced, or a Codex ship recorded another rollout.
func (w *watch) fileItems() (items []conversation.Item, reset bool) {
	if w.loc.harness == "codex" && time.Since(w.lastLocate) >= orDefault(w.svc.relocateEvery, relocateEvery) {
		// A Codex ship's SessionStart fires again on /new, resume and fork, and records a new rollout.
		w.lastLocate = time.Now()
		if loc, ok, none := w.svc.locateBoat(w.session, w.crew); ok && !none && loc.path != w.loc.path {
			w.loc, w.path, w.reader, w.reset = loc, "", conversation.NewReader(conversation.Options{Harness: loc.harness}), true
		}
	}
	var (
		f    *os.File
		info os.FileInfo
		err  error
	)
	if w.path != "" {
		f, info, err = transcriptfs.OpenFor(w.loc.harness, w.loc.configDir, w.path)
	}
	if f == nil {
		find := time.Since(w.lastFind) >= orDefault(w.svc.findEvery, findEvery)
		if find {
			w.lastFind = time.Now()
		}
		var p string
		if f, info, p, err = w.loc.open(find); err == nil {
			w.path = p
		}
	}
	if err != nil || f == nil {
		return nil, false
	}
	defer f.Close()
	w.svc.markSeen(w.key(), w.loc.raw)
	up, _ := w.reader.Refresh(f, info)
	reset = w.reset || up.Reset
	w.reset = false
	return up.Items, reset
}

// mergeLive puts the file's items over the live ones with the same id, so the finished reply replaces the
// text shown while it ran. Order is the live items', then the file's new ones.
func mergeLive(live, file []conversation.Item) []conversation.Item {
	at := map[string]int{}
	out := make([]conversation.Item, 0, len(live)+len(file))
	for _, it := range append(live, file...) {
		if i, dup := at[it.ID]; dup {
			out[i] = it
			continue
		}
		at[it.ID] = len(out)
		out = append(out, it)
	}
	return out
}

// End unsubscribes a dismissed ship's views, or one closed boat's, under mu: a poll or open in flight then reaches no one, so End waits for neither.
func (s *Service) End(session, crew string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ends := func(of, boat string) bool { return of == session && (crew == "" || boat == crew) }
	for o := range s.opens {
		o.ended = o.ended || ends(o.session, o.crew)
	}
	for _, w := range s.watches {
		if ends(w.session, w.crew) {
			s.endLocked(w)
		}
	}
	for k, l := range s.links {
		if ends(l.session, l.crew) {
			s.releaseLocked(k, unrule)
		}
	}
}

func (s *Service) endWatch(w *watch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watches[w.key()] == w {
		s.endLocked(w)
	}
}

func (s *Service) endLocked(w *watch) {
	for c := range w.subs {
		s.unsubscribeLocked(c, w.key())
	}
	w.close()
	delete(s.watches, w.key())
}

// close gives up the watch's hold on the server's connection. The service's mu is held.
func (w *watch) close() { w.svc.releaseLocked(w.key(), unwatch) }

func (w *watch) key() string { return key(w.session, w.crew) }

// alive is false once the ship, or the boat's window, is gone or replaced under the same name.
func (s *Service) alive(w *watch) bool {
	sh, ok := s.shipOf(w.session, false)
	if !ok || sh.Launched != w.loc.ship.Launched {
		return false
	}
	if w.crew == "" {
		return true
	}
	boat, _, ok := s.crewOf(sh, w.crew)
	return ok && boat.Launched == w.loc.boatLaunched
}

// PendingQuestions gives the pending questions of the current turn of a ship's conversation, or of a crew boat's,
// oldest first: a question left pending by an earlier turn is not on the pane any more.
func (s *Service) PendingQuestions(session, crew string) []conversation.Item {
	if crew == "" {
		return s.inLiveRound(session, s.pendingQuestions(session, crew))
	}
	return s.pendingQuestions(session, crew)
}

// inLiveRound gives the items the ids the conversation shows them under: a ship relaunched into a later round
// (a hand to Commodore) prefixes them, and an answer names the item by that id.
func (s *Service) inLiveRound(session string, items []conversation.Item) []conversation.Item {
	if sh, ok := s.shipOf(session, false); ok {
		return prefixed(s.liveRoundOf(sh), items)
	}
	return items
}

func (s *Service) pendingQuestions(session, crew string) []conversation.Item {
	if q, up := s.livePending(key(session, crew)); up {
		return q
	}
	loc, ok, none := s.locateBoat(session, crew)
	if !ok || none {
		return nil
	}
	f, info, _, err := loc.open(true)
	if err != nil {
		return nil
	}
	defer f.Close()
	items, _, err := conversation.Page(f, info, conversation.Options{Harness: loc.harness}, "", pageSize)
	if err != nil {
		return nil
	}
	var start time.Time
	if loc.harness == "copilot" && !loc.served {
		start, _ = launchStart(loc, crew)
	}
	var out []conversation.Item
	for _, it := range items {
		if at, err := time.Parse(time.RFC3339, it.At); err == nil && it.Kind == conversation.KindQuestion && at.Before(start) {
			continue
		}
		if it.Kind == conversation.KindUser || it.Kind == conversation.KindTurnEnd || it.Kind == conversation.KindInterrupted {
			out = nil
		}
		if it.Kind == conversation.KindQuestion && it.Question != nil && it.Question.Pending {
			out = append(out, it)
		}
	}
	return out
}

// rowOf is the listed session of a ship, with the socket of the server it runs on.
func (s *Service) rowOf(session string) (sessionhost.Session, bool) {
	if s.Ships == nil || s.Ships.Host == nil {
		return sessionhost.Session{}, false
	}
	rows, _ := s.Ships.Host.Snapshot()
	for _, sess := range rows {
		if sess.Name == session {
			return sess, true
		}
	}
	return sessionhost.Session{}, false
}
