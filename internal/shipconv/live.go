package shipconv

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jbuffin/admiral/internal/codexlive"
	"github.com/jbuffin/admiral/internal/codexpane"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

const reconcileEvery = 500 * time.Millisecond

// observer is the one connection to the app-server of a running Codex ship or crew boat, shared by its views.
type observer struct {
	session, crew  string // crew is the boat's name, empty for the ship
	launched       string
	dir            string // the ship's directory
	sock, startCmd string
	rollout        string       // the recorded rollout this observer picked its thread by; a new one means the TUI moved on
	prefer         string       // the thread the server last told of, kept across reconnects; only observe reads it
	asking         *atomic.Bool // the pane was told a question waits; an observer's replacement shares it
	cancel         context.CancelFunc
	live           *conversation.Live    // set while connected; guarded by Service.mu
	conn           *codexlive.Conn       // the client behind live, nil once it ends; guarded by Service.mu
	panePID        func() int            // the pane's process, 0 when unknown
	perms          *permlog.CodexTracker // only the observer's goroutine touches it
}

func (o *observer) key() string { return key(o.session, o.crew) }

// codexPane is one that runs a Codex app-server: a ship's, or a crew boat's under any ship.
type codexPane struct {
	sh             ships.Ship
	crew, launched string
}

// liveRead is what the panes said about a ship or boat at, so the tmux reads are not repeated every tick.
type liveRead struct {
	sock, startCmd, rollout string
	at                      time.Time
	panes                   string
}

// codexPanes is the running Codex ships and boats by key; a boat outlives its ship's anchoring.
func (s *Service) codexPanes() map[string]codexPane {
	list := s.liveShips
	if list == nil {
		list = s.Ships.List
	}
	out := map[string]codexPane{}
	for _, sh := range list() {
		ended := sh.Status == ships.StatusAnchored || sh.Status == ships.StatusSailingOff || sh.Status == ships.StatusMoored || sh.Status == ships.StatusLost
		if sh.Harness == "codex" && !ended {
			out[sh.Session] = codexPane{sh: sh, launched: sh.Launched}
		}
		for _, b := range sh.Crew {
			if b.Harness == "codex" && b.Status != sessionhost.CrewAnchored {
				out[key(sh.Session, b.Name)] = codexPane{sh: sh, crew: b.Name, launched: b.Launched}
			}
		}
	}
	return out
}

// paneOf is the ship's or crew boat's pane, "" when it has none.
func (s *Service) paneOf(sh ships.Ship, crew string) string {
	if crew == "" {
		row, _ := s.rowOf(sh.Session)
		return row.PaneID
	}
	boat, _, _ := s.crewOf(sh, crew)
	return boat.PaneID
}

// socketOf is the socket the pane recorded and the command it started with.
func (s *Service) socketOf(sh ships.Ship, crew string) (sock, startCmd string) {
	if s.liveSocket != nil {
		return s.liveSocket(sh, crew)
	}
	pane := s.paneOf(sh, crew)
	if pane == "" {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sock, err := s.Ships.Host.ReadOption(ctx, sessionhost.PaneTarget(sessionhost.PaneID(pane)), "codex-socket")
	if err != nil {
		return "", ""
	}
	startCmd, err = s.Ships.Host.ReadPaneStartCommand(ctx, sessionhost.PaneID(pane))
	if err != nil {
		return "", ""
	}
	return sock, startCmd
}

// StartLive keeps an observer on each running Codex ship and crew boat, and a connection to each Copilot ship an
// allow rule could answer or a permission prompt stops, until ctx ends.
func (s *Service) StartLive(ctx context.Context) {
	go func() {
		t := time.NewTicker(orDefault(s.reconcileEvery, reconcileEvery))
		defer t.Stop()
		reads, rules, stops := map[string]liveRead{}, map[string]ruleRead{}, map[string]ruleRead{}
		for {
			s.reconcile(ctx, reads)
			s.reconcileRules(rules)
			s.reconcileStops(stops)
			select {
			case <-ctx.Done():
				s.mu.Lock()
				for k, o := range s.observers {
					o.cancel()
					delete(s.observers, k)
				}
				s.mu.Unlock()
				s.releaseRules()
				return
			case <-t.C:
			}
		}
	}()
}

// paneSig changes when a running Codex ship or boat gains, loses or replaces a pane, which is when options are read again.
func (s *Service) paneSig(want map[string]codexPane) string {
	var parts []string
	sessions := map[string]bool{}
	for k, p := range want {
		parts = append(parts, k+"|"+p.launched)
		sessions[p.sh.Session] = true
	}
	if s.liveSocket == nil && s.Ships != nil && s.Ships.Host != nil {
		rows, _ := s.Ships.Host.Snapshot()
		for _, sess := range rows {
			if !sessions[sess.Name] {
				continue
			}
			parts = append(parts, sess.Name+"="+sess.Socket+sess.PaneID)
			for _, b := range sess.Crew {
				parts = append(parts, sess.Name+"/"+b.Name+"="+b.PaneID)
			}
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func (s *Service) readEvery() time.Duration {
	if s.liveReadEvery > 0 {
		return s.liveReadEvery
	}
	return 5 * time.Second
}

func (s *Service) reconcile(ctx context.Context, reads map[string]liveRead) {
	want := s.codexPanes()
	sig := s.paneSig(want)
	for k := range reads {
		if _, ok := want[k]; !ok {
			delete(reads, k)
		}
	}
	s.mu.Lock()
	if s.observers == nil {
		s.observers = map[string]*observer{}
	}
	for k, o := range s.observers {
		if p, ok := want[k]; !ok || p.launched != o.launched {
			o.cancel()
			delete(s.observers, k)
		}
	}
	have := map[string]*observer{}
	for k, o := range s.observers {
		have[k] = o
	}
	s.mu.Unlock()
	for k, p := range want {
		r, known := reads[k]
		if !known || r.panes != sig || time.Since(r.at) >= s.readEvery() {
			r = liveRead{panes: sig, at: time.Now()}
			r.sock, r.startCmd = s.socketOf(p.sh, p.crew)
			if loc, ok, none := s.locateBoat(p.sh.Session, p.crew); ok && !none {
				r.rollout = loc.path
			}
			reads[k] = r
		}
		asking := new(atomic.Bool)
		if o := have[k]; o != nil {
			// No rollout bound is the recorded thread having moved ahead of the hook: the observer keeps what it was told.
			if o.sock == r.sock && o.startCmd == r.startCmd && (o.rollout == r.rollout || r.rollout == "") {
				continue
			}
			asking = o.asking
			s.mu.Lock()
			o.cancel()
			delete(s.observers, k)
			s.mu.Unlock()
		}
		if r.sock == "" {
			continue
		}
		octx, cancel := context.WithCancel(ctx)
		o := &observer{session: p.sh.Session, crew: p.crew, launched: p.launched, dir: ships.CheckoutOf(p.sh), sock: r.sock, startCmd: r.startCmd, rollout: r.rollout, cancel: cancel, asking: asking, perms: permlog.NewCodexTracker()}
		o.panePID = func() int {
			pid, _ := s.panePID(s.paneOf(p.sh, p.crew))
			return pid
		}
		s.mu.Lock()
		s.observers[k] = o
		s.mu.Unlock()
		go s.observeLive(octx, o)
	}
}

func (s *Service) dir() string {
	if s.liveDir != "" {
		return s.liveDir
	}
	return codexpane.DaemonDir()
}

func (s *Service) timeout() time.Duration {
	if s.liveTimeout > 0 {
		return s.liveTimeout
	}
	return 5 * time.Second
}

func (s *Service) backoff(failures int) time.Duration {
	if s.liveBackoff != nil {
		return s.liveBackoff(failures)
	}
	d := time.Second << min(failures, 5)
	return min(d, 30*time.Second)
}

// observeLive connects, serves the connection until it drops, and tries again with a growing pause. A thread the server
// told of is attached to at once.
func (s *Service) observeLive(ctx context.Context, o *observer) {
	for failures := 0; ctx.Err() == nil; failures++ {
		conn, err := codexlive.Connect(ctx, codexlive.Config{Socket: o.sock, StartCmd: o.startCmd, DaemonDir: s.dir(), Rollout: o.rollout, Prefer: o.prefer, Timeout: s.timeout(), PanePID: o.panePID()})
		if err == nil {
			failures = 0
			if s.serveObserved(ctx, o, conn) {
				failures = -1 // the loop adds one: no pause
				continue
			}
		} else {
			s.mu.Lock()
			o.live = nil // a switch kept the old thread's items only until the new one answered
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
		case <-time.After(s.backoff(failures)):
		}
	}
}

// moved is the thread a thread/started frame says the TUI has started, resumed or forked, when it is not the one attached to.
func moved(frame []byte, current string) string {
	var f struct {
		Method string `json:"method"`
		Params struct {
			Thread struct {
				ID        string          `json:"id"`
				Ephemeral bool            `json:"ephemeral"`
				Source    json.RawMessage `json:"source"`
			} `json:"thread"`
		} `json:"params"`
	}
	if json.Unmarshal(frame, &f) != nil || f.Method != "thread/started" {
		return ""
	}
	t := f.Params.Thread
	// A sub-agent's thread runs beside the TUI's, which stays where it was.
	if t.ID == "" || t.ID == current || t.Ephemeral || strings.Contains(string(t.Source), "subAgent") {
		return ""
	}
	return t.ID
}

// serveObserved serves one connection; it reports whether it ended to follow the TUI to another thread.
func (s *Service) serveObserved(ctx context.Context, o *observer, conn *codexlive.Conn) (switched bool) {
	defer conn.Close()
	s.recordThread(o, conn)
	live := conversation.NewLive(conversation.Options{}, conn.Thread)
	live.Apply(conn.Resume)
	all := live.Items()
	history := s.markBotMessages(o.session, o.crew, all, judged{items: all, whole: live.Whole()}) // reads records, so before the lock
	s.mu.Lock()
	o.live, o.conn = live, conn
	// A view that was on the rollout, or on another thread, starts over from the server's history.
	s.sendLocked(o, map[string]any{"items": history, "reset": true})
	if w := s.watches[o.key()]; w != nil {
		w.wasLive = true
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		o.conn = nil
		if !switched { // the next connection replaces it without a gap the rollout could fill
			o.live = nil
		}
	}()
	s.signal(o, live)
	for {
		frame, err := conn.Next(ctx)
		if err != nil {
			return false
		}
		if s.LiveFrame != nil {
			s.LiveFrame(o.key(), frame)
		}
		if evs := o.perms.Frame(frame); len(evs) > 0 && s.Permissions != nil {
			for i := range evs {
				evs[i].Crew = o.crew
				if evs[i].Ev == "ask" { // the launch line names the ship's harness, which a boat's may not be
					evs[i].Harness = "codex"
				}
			}
			s.Permissions(o.session, evs)
		}
		if id := moved(frame, conn.Thread); id != "" {
			o.prefer = id
			s.signal(o, live) // the thread it leaves asks nothing now
			return true
		}
		s.mu.Lock()
		items := live.Apply(frame)
		var held []conversation.Item
		var whole bool
		if slices.ContainsFunc(items, func(it conversation.Item) bool { return it.Kind == conversation.KindUser }) {
			held, whole = live.Items(), live.Whole()
		}
		s.mu.Unlock()
		if len(items) > 0 {
			items = s.markBotMessages(o.session, o.crew, items, judged{items: held, whole: whole}) // reads records, so outside the lock
			s.mu.Lock()
			s.sendLocked(o, map[string]any{"items": items})
			s.mu.Unlock()
		}
		s.signal(o, live)
	}
}

// recordThread keeps the thread the ship's own server attached to, unless it is a sub-agent's or runs elsewhere.
// A boat's thread is not kept: the record is the ship's.
func (s *Service) recordThread(o *observer, conn *codexlive.Conn) {
	threads := s.threadStore()
	if o.crew != "" || threads == nil || conn.Info.ID != conn.Thread || conn.Info.Parent != "" || !transcriptfs.SameDir(o.dir, conn.Info.Cwd) {
		return
	}
	if err := threads.SetCodexThread(o.session, o.launched, conn.Thread); err != nil {
		log.Printf("admiral: ship %s: its Codex thread cannot be recorded: %v", o.session, err)
	}
}

// signal tells the ship or boat when a question starts or stops waiting on the server. Codex's TUI rings no bell for a
// question in a pane it thinks is focused, and no hook fires for one, so the pending request is the signal. A drop
// leaves the pane as it is.
func (s *Service) signal(o *observer, live *conversation.Live) {
	asking := len(live.Pending()) > 0
	if o.asking.Swap(asking) == asking {
		return
	}
	if s.Asking != nil {
		s.Asking(o.session, o.crew, asking)
	}
}

// sendLocked sends a conversation message to the views of the observer's ship or boat.
func (s *Service) sendLocked(o *observer, msg map[string]any) {
	w := s.watches[o.key()]
	if w == nil {
		return
	}
	msg["type"], msg["ship"] = "conversation", o.session
	for c := range w.subs {
		s.enqueueLocked(c, tagged(msg, o.crew))
	}
}

func (s *Service) liveObserver(k string) *observer {
	o := s.observers[k]
	if o == nil || o.live == nil {
		return nil
	}
	return o
}

func (s *Service) liveUp(k string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liveObserver(k) != nil
}

func (s *Service) liveItems(k string) (items []conversation.Item, whole, up bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.liveObserver(k); o != nil {
		return o.live.Items(), o.live.Whole(), true
	}
	return nil, false, false
}

func (s *Service) livePending(k string) ([]conversation.Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.liveObserver(k); o != nil {
		return o.live.Pending(), true
	}
	return nil, false
}

// ApprovalPending is whether the app-server of a Codex ship or boat waits on an approval.
func (s *Service) ApprovalPending(session, crew string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.liveObserver(key(session, crew))
	return o != nil && o.live.Approving()
}

// CopilotPromptOpen is whether Enter in a Copilot ship's pane could answer a prompt, as its server or its transcript
// says. A transcript that cannot be read counts as open.
func (s *Service) CopilotPromptOpen(session string) bool {
	if r := s.serverOf(session); r != nil && r.PromptOpen() {
		return true
	}
	loc, ok, none := s.locate(session)
	if !ok || none {
		return true
	}
	f, info, _, err := loc.open(true)
	if err != nil || f == nil {
		return true
	}
	defer f.Close()
	r := conversation.NewReader(conversation.Options{Harness: loc.harness})
	if _, err := r.Refresh(f, info); err != nil {
		return true
	}
	return r.ApprovalPending()
}

// CopilotDelivery notes the prompts in a Copilot ship's or boat's transcript; written says whether one of that text
// has been added since.
func (s *Service) CopilotDelivery(session, crew string) (written func(text string) bool) {
	before := map[string]bool{}
	for _, it := range s.prompts(session, crew) {
		before[it.ID] = true
	}
	return func(text string) bool {
		for _, it := range s.prompts(session, crew) {
			// The transcript reader trims a prompt and cuts a long one short.
			got, cut := strings.CutSuffix(it.Text, "…")
			want := strings.TrimSpace(text)
			if !before[it.ID] && (strings.TrimSpace(it.Text) == want || cut && strings.HasPrefix(want, got)) {
				return true
			}
		}
		return false
	}
}

// prompts is the prompts of the transcript's tail, none when it can't be read.
func (s *Service) prompts(session, crew string) []conversation.Item {
	loc, ok, none := s.locateBoat(session, crew)
	if !ok || none {
		return nil
	}
	f, info, _, err := loc.open(true)
	if err != nil || f == nil {
		return nil
	}
	defer f.Close()
	r := conversation.NewReader(conversation.Options{Harness: loc.harness})
	if _, err := r.Refresh(f, info); err != nil {
		return nil
	}
	var out []conversation.Item
	for _, it := range r.Items() {
		if it.Kind == conversation.KindUser {
			out = append(out, it)
		}
	}
	return out
}

// MayAnswer is whether the client of a Codex ship or boat may answer its app-server; live is false with none connected.
func (s *Service) MayAnswer(session, crew string) (may, live bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.observers[key(session, crew)]
	if o == nil || o.conn == nil {
		return false, false
	}
	return o.conn.MayAnswer(), true
}

// serveLive pages the server's conversation the way the rollout's is paged.
func (s *Service) serveLive(w http.ResponseWriter, all []conversation.Item, before string) {
	end := len(all)
	if before != "" {
		end = -1
		for i, it := range all {
			if it.ID == before {
				end = i
			}
		}
		if end < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "before is not the id of an item"})
			return
		}
	}
	start := max(0, end-pageSize)
	page := Page{State: StateOK, Items: append([]conversation.Item{}, all[start:end]...), More: start > 0}
	writeJSON(w, http.StatusOK, page)
}
