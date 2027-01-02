package inbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/allowrules"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/fsnotify"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

// settle lets a ship finish writing before the inbox is read again.
const settle = 100 * time.Millisecond

// rescanEvery applies only when the inbox cannot be watched.
const rescanEvery = 30 * time.Second

// The inbox message one station sends another is bounded, and the receiver skips one past either bound.
const (
	MaxStationBytes = 4 << 20 // under the receiver's read limit, which would end the connection
	MaxStationItems = 2000
)

// ShipInfo is what the inbox shows beside an item of a known ship.
type ShipInfo struct {
	Name, Title, Harness, Fleet, FleetName, FleetColor string
}

// StationAttention is what one station says waits on the engineer there. It is here so that the relay, which ships'
// tests import, need not import the attention package.
type StationAttention struct {
	Station string
	Count   int
	Entries [][]string
	Unread  []string
}

type Service struct {
	Home string // absolute
	Hub  *server.Hub
	// Self is this Admiral's station ID.
	Self string
	// StationItems is the connected stations' items.
	StationItems func() []json.RawMessage
	// StationComplete is the stations whose list is held whole.
	StationComplete func() []string
	Ship            func(session string) (ShipInfo, bool)
	// Fleet looks a configured fleet up by key; a crew item carries its fleet's tags only while it is configured.
	Fleet func(key string) (FleetInfo, bool)
	// BuiltIns names a fleet's built-in crew members; Keep refuses an ad hoc member of one of those names.
	BuiltIns func(key string) []string
	// BuiltInMissions names the missions the fleet's installed Commodore ships; no kept or restored mission takes one of them.
	BuiltInMissions func(key string) []string
	Outcomes        *outcomes.Writer
	// AllowRules is where an answered allow rule proposal adds and skips rules.
	AllowRules *allowrules.Store
	// Dock's why says which of the ship and its dock is unknown.
	Dock func(session string) (env []string, why string)
	Kept *state.Store
	// Afloat is whether a session is a ship that is underway or needs you; a ship
	// that is not afloat has no resume.
	Afloat func(session string) bool
	// TypeResume types only while the ship waits at its prompt because its turn ended.
	TypeResume func(session, text string) (afloat, typed bool, err error)
	// Unsent tells the ship its answers may not have arrived.
	Unsent func(session string, why error)
	// AwaitHost holds a wake proposal's launch until the ships host's first read, outside the answer lock; nil never waits.
	AwaitHost AwaitHostFunc
	// HostRefusal is why the session host can start nothing, or nil.
	HostRefusal func(ctx context.Context) *launcher.Error
	// LaunchProposal starts a feedback round for a wake proposal.
	LaunchProposal LaunchProposalFunc
	// LaunchRoutine runs a routine proposal.
	LaunchRoutine LaunchRoutineFunc
	// LaunchEvent runs an event proposal.
	LaunchEvent LaunchEventFunc
	// FleetRepos lists the repos a fleet may draft and create a campaign for: its projects that route to it.
	FleetRepos func(fleet string) []string
	// CreateCampaign files a campaign draft; PostCampaignCard tells the fleet's chat the outcome.
	CreateCampaign   CreateCampaignFunc
	PostCampaignCard func(fleet string, c CampaignCard)
	// DraftingConversation reads a drafting ship's conversation through the binding its item recorded: the HTTP status and body of the page.
	DraftingConversation func(d DraftingEnded, query string) (status int, body []byte)
	// DismissRoutine hears that a routine proposal was dismissed, after the item is answered.
	DismissRoutine func(p RoutineProposal)
	// ChatQuestions lists the waiting AdmiralBot chat questions, named and tagged with their fleet.
	ChatQuestions func() []Item
	// AnswerChat answers a chat question where the chat keeps it; the inbox has no copy.
	AnswerChat func(session, id string, req QuestionRequest) error
	// RemoveChat dismisses a chat question where the chat keeps it, sending AdmiralBot no turn.
	RemoveChat func(session, id string) error
	// Now is the clock routine proposals expire and crew note plans wait by; nil is the wall clock.
	Now func() time.Time
	// After is the timer of a crew note plan's wait; time.After when nil.
	After func(time.Duration) <-chan time.Time
	// OnChange runs after every change to the list is sent. It must not block.
	OnChange func()
	// OnSettled runs synchronously after an item's answer file is written, before a kept inbox's files are released; via is the Guard's, empty for the Inbox's own.
	OnSettled func(session, id string, removed bool, via string)
	// Choose is the fleet's judge harness for the crew note check; an error means none is proven, and nil judges nothing.
	Choose func(fleet string) (judge.Choice, error)
	// Judge runs the check's call; judge.Run when nil.
	Judge func(context.Context, judge.Choice, judge.Call) (judge.Reply, error)

	scanned   atomic.Bool
	truncated atomic.Bool // the last message to a station left items out, which is logged once
	unencoded atomic.Bool // the same, for an item that could not be encoded

	answerMu  sync.Mutex               // one answer at a time
	offlineAt map[string]time.Time     // the last offline or return event applied per station; under answerMu
	launchMu  sync.Mutex               // guards launching
	launching map[string]int           // routine proposals with a launch in flight, by item id
	actMu     sync.Mutex               // guards acting
	acting    map[string]bool          // the items a gh action is running on
	filed     map[string]filedCampaign // parents filed whose answer is not yet saved, by item id
	resumeMu  sync.Mutex               // one pass over the resume texts at a time
	lastErr   map[string]string        // the last failure logged for a resume text; under resumeMu
	resume    chan struct{}            // resume texts may be ready; buffered; under mu
	crewMu    sync.Mutex               // one pass over the crew check queue at a time
	// crewNotBefore holds back a scope whose plan could not be saved; under crewMu.
	crewNotBefore map[dueScope]time.Time
	// unsavedTries is each automatic try whose result could not be saved; under crewMu.
	unsavedTries map[dueScope]triedPlan
	drainMu      sync.Mutex
	drainFailed  map[string]drainRetry // overflow that could not be drained, by fleet; under drainMu
	settleAt     time.Time             // when to settle a change left halfway, zero when none is; under drainMu
	// crewQueued is the kick for the crew check job; buffered; under mu.
	crewQueued chan struct{}
	scanMu     sync.Mutex // one refresh at a time
	mu         sync.Mutex // guards items
	items      []Item
	notify     chan struct{} // a ship changed; buffered, so Notify never blocks
	watched    map[string]os.FileInfo
	wholeMu    sync.Mutex
	listGen    uint64 // a new one for each change to the list
	whole      *bool  // StationListWhole's answer for this one, nil until asked
	watcher    *fsnotify.Watcher
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) List() []Item {
	s.mu.Lock()
	items := append([]Item{}, s.items...)
	s.mu.Unlock()
	now := s.now()
	items = slices.DeleteFunc(items, func(it Item) bool {
		if p, ok := it.EventProposal(); ok {
			if !p.expired(now) {
				return false
			}
			removeEventDetail(s.Home, it.ID) // the event's text outlives no longer than its proposal
			return true
		}
		p, ok := it.RoutineProposal()
		return ok && p.expired(now)
	})
	records := &changeRecords{home: s.Home}
	for i := range items {
		if items[i].Session == AdmiralSession {
			items[i].Name = "Admiral"
			if p, ok := items[i].RoutineProposal(); ok {
				items[i].Fleet = p.Fleet
				if f, ok := s.fleetOf(p.Fleet); ok {
					items[i].FleetName, items[i].FleetColor = f.Name, f.Color
				}
			}
			if d, ok := items[i].CampaignDraft(); ok {
				items[i].Name = "AdmiralBot"
				items[i].Fleet = d.Fleet
				if f, ok := s.fleetOf(d.Fleet); ok {
					items[i].FleetName, items[i].FleetColor = f.Name, f.Color
				}
			}
			if d, ok := items[i].DraftingEnded(); ok {
				items[i].Fleet = d.Fleet
				if f, ok := s.fleetOf(d.Fleet); ok {
					items[i].FleetName, items[i].FleetColor = f.Name, f.Color
				}
			}
			if p, ok := items[i].EventProposal(); ok {
				items[i].Fleet = p.Fleet
				if f, ok := s.fleetOf(p.Fleet); ok {
					items[i].FleetName, items[i].FleetColor = f.Name, f.Color
				}
			}
			items[i] = s.servedWaiting(s.servedScopes(items[i], records))
			if o, ok := items[i].CrewObject(); ok && s.Fleet != nil {
				if f, ok := s.Fleet(o.Fleet); ok {
					items[i].Fleet, items[i].FleetName, items[i].FleetColor = f.Key, f.Name, f.Color
				}
			}
			if o, ok := items[i].consolidation(); ok && s.Fleet != nil {
				if f, ok := s.Fleet(o.Fleet); ok {
					items[i].Fleet, items[i].FleetName, items[i].FleetColor = f.Key, f.Name, f.Color
				}
			}
			if o, ok := items[i].RiskUnaccepted(); ok && s.Fleet != nil {
				if f, ok := s.Fleet(o.Fleet); ok {
					items[i].Fleet, items[i].FleetName, items[i].FleetColor = f.Key, f.Name, f.Color
				}
			}
			if o, ok := items[i].AllowRulesObject(); ok && s.Fleet != nil {
				if f, ok := s.Fleet(o.Fleet); ok {
					items[i].Fleet, items[i].FleetName, items[i].FleetColor = f.Key, f.Name, f.Color
				}
			}
			if o, ok := items[i].MissionObject(); ok && s.Fleet != nil {
				if f, ok := s.Fleet(o.Fleet); ok {
					items[i].Fleet, items[i].FleetName, items[i].FleetColor = f.Key, f.Name, f.Color
				}
			}
		}
	}
	if s.Ship != nil {
		for i := range items {
			if items[i].Session == AdmiralSession {
				continue
			}
			if info, ok := s.Ship(items[i].Session); ok {
				items[i].Name, items[i].Harness, items[i].ShipTitle = info.Name, info.Harness, info.Title
				items[i].Fleet, items[i].FleetName, items[i].FleetColor = info.Fleet, info.FleetName, info.FleetColor
			}
		}
	}
	if s.ChatQuestions != nil {
		if qs := s.ChatQuestions(); len(qs) > 0 {
			items = append(items, qs...)
			sort.SliceStable(items, func(i, j int) bool { return before(items[i], items[j]) })
		}
	}
	return items
}

// Scanned is whether the first scan of the inbox directory has finished.
func (s *Service) Scanned() bool { return s.scanned.Load() }

// Changed sends the list to every client, for a change the inbox does not watch for itself.
func (s *Service) Changed() { s.broadcast() }

// StationItemsChanged sends the list again after a station's items change.
func (s *Service) StationItemsChanged() { s.send() }

func (s *Service) send() { s.Hub.BroadcastOnceEach("inbox", s.messageFor) }

// messageFor is the inbox message c gets. As with ships, other stations' items go only to a /ws/v1 client that is not a
// station, and only such a client is told which station each item is on.
func (s *Service) messageFor(c *server.Client) any {
	if _, station := c.Station(); station {
		return s.stationMessage()
	}
	items := s.List()
	if !c.Versioned() || s.StationItems == nil {
		return map[string]any{"type": "inbox", "items": items}
	}
	// Read before the items, which are then at least as new as what it says of them.
	whole := []string{}
	if s.StationComplete != nil {
		whole = append(whole, s.StationComplete()...)
	}
	all := []any{}
	for _, it := range items {
		all = append(all, ownItem{it, s.Self})
	}
	for _, it := range s.StationItems() {
		all = append(all, it)
	}
	m := map[string]any{"type": "inbox", "items": all, "complete_stations": whole}
	encoded, err := server.Encode(m)
	if err != nil {
		return m
	}
	return encoded
}

// ownItem is an item of this Admiral's, listed beside other stations'.
type ownItem struct {
	item    Item
	station string
}

func (o ownItem) MarshalJSON() ([]byte, error) {
	b, err := o.item.MarshalJSON()
	if err != nil {
		return nil, err
	}
	id, err := json.Marshal(o.station)
	if err != nil {
		return nil, err
	}
	// An item always has a session, so a comma follows.
	return slices.Concat([]byte(`{"station":`), id, []byte(","), b[1:]), nil
}

// stationMessage holds the items that fit the bounds, so the receiver never skips the whole list. It is complete once
// the Inbox has been scanned and none is left out.
func (s *Service) stationMessage() server.Encoded {
	scanned := s.Scanned() // before the list, which an earlier scan could leave empty
	out, whole := s.stationList(s.List())
	if scanned && whole {
		out = bytes.Replace(out, []byte(`"complete":false`), []byte(`"complete":true`), 1)
	}
	return out
}

// stationList is the message holding the items that fit, and whether that is all of them.
func (s *Service) stationList(items []Item) ([]byte, bool) {
	const head, tail = `{"type":"inbox","complete":false,"items":[`, `]}`
	out := []byte(head)
	sent, unencodable := 0, 0
	for _, it := range items {
		b, err := server.Encode(it)
		if err != nil {
			unencodable++
			if s.unencoded.CompareAndSwap(false, true) {
				log.Printf("admiral: inbox item left out of a station's list, since it cannot be encoded: %v", err)
			}
			continue
		}
		if sent == MaxStationItems || len(out)+len(",")+len(b)+len(tail) > MaxStationBytes {
			break
		}
		if sent > 0 {
			out = append(out, ',')
		}
		out = append(out, b...)
		sent++
	}
	if unencodable == 0 {
		s.unencoded.Store(false)
	}
	if left := len(items) - unencodable - sent; left == 0 {
		s.truncated.Store(false)
	} else if s.truncated.CompareAndSwap(false, true) {
		log.Printf("admiral: the inbox is too large to send a station whole: %d of %d items left out", left, len(items))
	}
	out = append(out, tail...)
	return out, sent == len(items)
}

// StationListWhole is whether a station reading this Inbox now is told its list is complete.
func (s *Service) StationListWhole() bool {
	if !s.Scanned() {
		return false
	}
	s.wholeMu.Lock()
	gen, memo := s.listGen, s.whole
	s.wholeMu.Unlock()
	if memo != nil {
		return *memo
	}
	// Unlocked: List can expire a chat question, which comes back here as a change.
	_, whole := s.stationList(s.List())
	s.wholeMu.Lock()
	defer s.wholeMu.Unlock()
	if s.listGen == gen {
		s.whole = &whole
	}
	return whole
}

// listChanged forgets whether the list goes out whole.
func (s *Service) listChanged() {
	s.wholeMu.Lock()
	defer s.wholeMu.Unlock()
	s.listGen++
	s.whole = nil
}

// Notify never blocks.
func (s *Service) Notify() {
	s.kickResume()
	select {
	case s.notifyChan() <- struct{}{}:
	default:
	}
}

func (s *Service) notifyChan() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notify == nil {
		s.notify = make(chan struct{}, 1)
	}
	return s.notify
}

func (s *Service) broadcast() {
	s.listChanged()
	s.send()
	if s.OnChange != nil {
		s.OnChange()
	}
}

func (s *Service) Connected(c *server.Client) {
	_ = c.SendOnce("inbox", func() any { return s.messageFor(c) })
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/inbox", s.serveList)
	mux.HandleFunc("POST /api/inbox/{session}/{id}/answer", s.serveAnswer)
	mux.HandleFunc("POST /api/inbox/{session}/{id}/submit", s.serveSubmit)
	mux.HandleFunc("POST /api/inbox/{session}/{id}/discard", s.serveDiscard)
	mux.HandleFunc("POST /api/inbox/{session}/{id}/findings", s.serveFindings)
	mux.HandleFunc("POST /api/inbox/{session}/{id}/remove", s.serveRemove)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/crew-notes/retry", s.serveRetry)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/crew-notes/accept", s.serveAcceptPlans)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/crew-notes/undo", s.serveUndoPlans)
	mux.HandleFunc("POST /api/fleets/{fleet}/crew/notes/consolidate", s.serveConsolidate)
	mux.HandleFunc("GET /api/fleets/{fleet}/crew/notes/change", s.serveLatestChange)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/crew-member", s.serveCrewMember)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/mission", s.serveMission)
	mux.HandleFunc("GET /api/fleets/{fleet}/missions/dropped", s.serveDroppedMissions)
	mux.HandleFunc("POST /api/fleets/{fleet}/missions/dropped/{id}/restore", s.serveRestoreMission)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/allow-rules", s.serveAllowRules)
	mux.HandleFunc("GET /api/inbox/"+AdmiralSession+"/{id}/event", s.serveEventDetail)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/launch", s.serveLaunchProposal)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/dismiss", s.serveDismissProposal)
	mux.HandleFunc("POST /api/inbox/"+AdmiralSession+"/{id}/create", s.serveCreateCampaign)
	mux.HandleFunc("GET /api/inbox/"+AdmiralSession+"/{id}/conversation", s.serveDraftingConversation)
	mux.HandleFunc("POST /api/fleets/{fleet}/campaign-drafts", s.serveCampaignDraft)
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

func (s *Service) serveList(w http.ResponseWriter, r *http.Request) {
	items := s.List()
	if fleet, ok := actor.FleetOf(r.Context()); ok {
		items = slices.DeleteFunc(items, func(it Item) bool { return it.Fleet != fleet })
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func decode(w http.ResponseWriter, r *http.Request, max int64, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, max)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "the request is not a valid JSON object: "+err.Error())
		return false
	}
	return true
}

// serveAnswer is for question items only: a review is answered by submit or
// discard, and findings by findings.
func (s *Service) serveAnswer(w http.ResponseWriter, r *http.Request) {
	session, id := r.PathValue("session"), r.PathValue("id")
	if s.AnswerChat != nil && sessionhost.IsChatSession(session) {
		var req QuestionRequest
		if !decode(w, r, 256<<10, &req) {
			return
		}
		respond(w, session, id, ReviewResult{}, s.AnswerChat(session, id, req))
		return
	}
	it, err := s.open(session, id)
	if err == nil && it.Kind != KindQuestion {
		err = invalid("item %s is a %s: answer it with %s", id, it.Kind, map[string]string{KindReview: "submit or discard", KindFindings: "findings", KindCrewNotes: "crew-notes/accept", KindCrewMember: "crew-member", KindMission: "mission", KindAllowRules: "allow-rules", KindRoutineProposal: "launch or dismiss", KindEventProposal: "launch or dismiss", KindWakeProposal: "launch or dismiss", KindCampaignDraft: "create or dismiss", KindDraftingEnded: "remove"}[it.Kind])
	}
	if err == nil {
		var req QuestionRequest
		if !decode(w, r, 256<<10, &req) {
			return
		}
		via := ""
		if _, ok := actor.FleetOf(r.Context()); ok {
			via = actor.Via
		}
		err = s.AnswerQuestionVia(session, id, req, via)
	}
	respond(w, session, id, ReviewResult{}, err)
}

func (s *Service) serveSubmit(w http.ResponseWriter, r *http.Request) {
	session, id := r.PathValue("session"), r.PathValue("id")
	var req SubmitRequest
	if !decode(w, r, 64<<10, &req) {
		return
	}
	res, err := s.SubmitReview(session, id, req)
	respond(w, session, id, res, err)
}

func (s *Service) serveDiscard(w http.ResponseWriter, r *http.Request) {
	session, id := r.PathValue("session"), r.PathValue("id")
	var req struct {
		Forget bool `json:"forget"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "the request is not a valid JSON object: "+err.Error())
		return
	}
	discard := s.DiscardReview
	if req.Forget {
		discard = s.ForgetReview
	}
	res, err := discard(session, id)
	respond(w, session, id, res, err)
}

func (s *Service) serveFindings(w http.ResponseWriter, r *http.Request) {
	session, id := r.PathValue("session"), r.PathValue("id")
	var req FindingsRequest
	if !decode(w, r, 1<<20, &req) {
		return
	}
	respond(w, session, id, ReviewResult{}, s.AnswerFindings(session, id, req))
}

func respond(w http.ResponseWriter, session, id string, res ReviewResult, err error) {
	var bad *InvalidError
	var gh *GhError
	var crewRefused *crewRefusedError
	var stale *crewStaleError
	var choice *crewChoiceError
	var refused *RefusedError
	var missionRefused *crewapi.MissionRefusedError
	switch {
	case errors.As(err, &missionRefused):
		writeMissionRefusal(w, missionRefused)
	case errors.As(err, &refused):
		writeError(w, http.StatusConflict, refused.Msg)
	case err == nil:
		out := map[string]any{"answered": id}
		if res.Action != "" {
			out["action"] = res.Action
		}
		if res.InvalidTarget {
			out["invalid_target"] = true // nothing was changed on GitHub
		}
		if res.Forgotten {
			out["forgotten"] = true // likewise
		}
		if res.FileRemoved != nil {
			out["file_removed"] = *res.FileRemoved
		}
		writeJSON(w, http.StatusOK, out)
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "no item "+id+" in the inbox of "+session)
	case errors.Is(err, ErrAnswered):
		writeError(w, http.StatusConflict, ItemAnsweredSays(id))
	case errors.Is(err, ErrBusy):
		writeError(w, http.StatusConflict, err.Error())
	case errors.As(err, &choice):
		body := map[string]any{"error": choice.Msg}
		if choice.Over != nil {
			body["over_limit"] = choice.Over
		} else {
			body["change"], body["reason"] = choice.Change, choice.Reason
		}
		writeJSON(w, http.StatusBadRequest, body)
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, bad.Msg)
	case errors.As(err, &stale):
		writeJSON(w, http.StatusConflict, map[string]any{"error": stale.Error(), "stale": stale.Scopes})
	case errors.As(err, &crewRefused):
		body := map[string]any{"error": crewRefused.Msg}
		if crewRefused.Note != "" {
			body["note"] = crewRefused.Note
		}
		writeJSON(w, http.StatusConflict, body)
	case errors.As(err, &gh):
		status := http.StatusBadGateway
		if gh.Missing {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, gh.Msg)
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// Refresh syncs the watches first, so a directory that came back cannot hide a
// file renamed into it.
func (s *Service) Refresh() {
	s.scanMu.Lock()
	s.syncWatches()
	items := scan(s.Home)
	s.mu.Lock()
	s.items = items // under scanMu, so an older scan cannot land after a newer one
	s.mu.Unlock()
	s.listChanged()
	s.scanMu.Unlock()
	s.captureAll() // answers written by someone else count too
	s.scanned.Store(true)
	s.broadcast()
}

// Run also watches $ADMIRAL_HOME, since inbox/ may not exist yet.
func (s *Service) Run(ctx context.Context) {
	_ = os.MkdirAll(filepath.Join(s.Home, "inbox"), 0o700)
	var events <-chan fsnotify.Event
	var errs <-chan error
	if w, err := fsnotify.NewWatcher(); err != nil {
		fmt.Fprintln(os.Stderr, "admiral: the inbox cannot be watched:", err)
	} else {
		defer w.Close()
		s.scanMu.Lock()
		s.watcher, s.watched = w, map[string]os.FileInfo{}
		s.scanMu.Unlock()
		events, errs = w.Events, w.Errors
	}
	go s.resumeLoop(ctx)
	s.captureAll() // before the sweep deletes the report of an inbox answered while Admiral was down
	s.sweepKept()
	s.Refresh()
	crewCtx, stopCrew := context.WithCancel(ctx)
	crewDone := make(chan struct{})
	go func() {
		defer close(crewDone)
		s.crewLoop(crewCtx)
	}()
	defer func() {
		stopCrew()
		<-crewDone // so nothing is written after Run returns
	}()
	changed := s.notifyChan()
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	var rescan <-chan time.Time // with no watcher, the inbox is read on a clock
	if events == nil {
		t := time.NewTicker(rescanEvery)
		defer t.Stop()
		rescan = t.C
	}
	for {
		select {
		case <-changed:
			s.broadcast()
		case ev, ok := <-events:
			if !ok {
				return
			}
			if s.relevant(ev) {
				timer.Reset(settle)
				if strings.HasPrefix(ev.Name, filepath.Join(s.Home, "fleets")) {
					s.KickCrewCheck() // a notes file was edited, and no page need read the item for it to be planned
				}
			}
		case <-errs: // events may have been lost: read again
			timer.Reset(settle)
		case <-rescan:
			s.Refresh()
		case <-timer.C:
			s.Refresh()
		case <-ctx.Done():
			return
		}
	}
}

// relevant skips dot files: they are temp files, and the rename that publishes
// one is its own event.
func (s *Service) relevant(ev fsnotify.Event) bool {
	base := filepath.Base(ev.Name)
	if ev.Op == fsnotify.Chmod || (base[0] == '.' && filepath.Dir(ev.Name) != s.Home) {
		return false
	}
	return filepath.Dir(ev.Name) != s.Home || base == "inbox" || base == "fleets"
}

// syncWatches renews the watch of a directory that was replaced. It lists the directories again after adding a
// watch: one that appeared between the listing and the watch on its parent raises no event, and the file written
// into it before it is watched would never be read.
func (s *Service) syncWatches() {
	for range 4 {
		if !s.syncWatchesOnce() {
			return
		}
	}
}

// syncWatchesOnce reports whether it added a watch.
func (s *Service) syncWatchesOnce() (added bool) {
	if s.watcher == nil {
		return false
	}
	want := map[string]os.FileInfo{}
	add := func(path string, follow bool) {
		stat := os.Lstat
		if follow {
			stat = os.Stat
		}
		if fi, err := stat(path); err == nil && fi.IsDir() {
			want[path] = fi
		}
	}
	add(s.Home, true)
	inbox := filepath.Join(s.Home, "inbox")
	add(inbox, false)
	if _, ok := want[inbox]; ok {
		names, _ := os.ReadDir(inbox)
		for _, e := range names {
			if validSession(e.Name()) {
				add(filepath.Join(inbox, e.Name()), false)
			}
		}
	}
	notes := noteDirs(s.Home)
	for _, path := range notes {
		add(path, false)
	}
	for path, fi := range s.watched {
		if now, ok := want[path]; !ok || !os.SameFile(fi, now) {
			_ = s.watcher.Remove(path)
			delete(s.watched, path)
		}
	}
	for path, fi := range want {
		if _, ok := s.watched[path]; !ok && s.watcher.Add(path) == nil {
			s.watched[path] = fi
			added = true
			if slices.Contains(notes, path) {
				s.KickCrewCheck() // a notes file written before the watch raised no event
			}
		}
	}
	return added
}
