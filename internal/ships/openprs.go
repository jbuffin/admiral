package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// openState is what the server knows of one live ship's report, kept until the report's stamp changes.
type openState struct {
	stamp  reportStamp
	result string
	inbox  []string          // the ids of the Inbox items the report lists
	prs    []string          // the report's PRs that GitHub confirms open, in report order
	heads  map[string]string // head branch by PR URL, as GitHub answered
	tried  bool              // a moor was attempted for this report
	over   bool              // that attempt has returned, so while tried nothing more will moor the ship on it

	parked  string // the stop whose prompt was held or unconfirmed: nothing more is read for it
	held    bool   // the parked stop's prompt was typed none of, so a box that takes text lifts the parking
	looking bool   // a look at that box is under way
	said    bool   // the hold was logged, until a prompt is next typed

	pending  []string // the report's PRs until GitHub answers
	inflight bool
	retryAt  time.Time
	backoff  time.Duration
}

// A check GitHub did not answer is retried with a doubling wait, so a long outage costs a few calls, not one per tick.
const openRetryMax = 4 * time.Minute

func (s *Service) openRetryFirst() time.Duration {
	if s.OpenRetryFirst == 0 {
		return 30 * time.Second
	}
	return s.OpenRetryFirst
}

// reportStamp says a report file changed without reading it.
type reportStamp struct {
	mtime time.Time
	size  int64
}

func (s *Service) stampOf(session string) (reportStamp, bool) {
	_, path, _, ok := s.shipFiles(session)
	if !ok {
		return reportStamp{}, false
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return reportStamp{}, false
	}
	return reportStamp{fi.ModTime(), fi.Size()}, true
}

// openPRsOf is a live ship's open PRs as the last check left them. This is the one place that answers it,
// so live discovery without a report can feed it later.
func (s *Service) openPRsOf(session string) []string {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	if st := s.open[session]; st != nil && len(st.prs) > 0 {
		return slices.Clone(st.prs)
	}
	return nil
}

// reportResult is the result of the ship's latest report as last read, or "".
func (s *Service) reportResult(session string) string {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	if st := s.open[session]; st != nil {
		return st.result
	}
	return ""
}

// escalation is reportResult, less a partial whose every listed item was answered after the report was written.
func (s *Service) escalation(session string) string {
	result := s.reportResult(session)
	if result != "partial" {
		return result
	}
	s.openMu.Lock()
	st := s.open[session]
	s.openMu.Unlock()
	// Checked on each read, since an answer leaves the report as it was.
	if home, _, _, ok := s.shipFiles(session); ok && st != nil && inbox.AnsweredSince(home, session, st.inbox, st.stamp.mtime) {
		return ""
	}
	return result
}

// openHeadsOf is the head branches of a live ship's report PRs; the map is replaced, never changed.
func (s *Service) openHeadsOf(session string) map[string]string {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	if st := s.open[session]; st != nil {
		return st.heads
	}
	return nil
}

// refreshOpenPRs reads each live ship's report when its file changed and asks GitHub about its PRs, off the pass loop.
func (s *Service) refreshOpenPRs(ctx context.Context) {
	live := map[string]bool{}
	for _, sess := range s.sessions() {
		if !sess.IsShip() || sess.PaneDead {
			continue
		}
		live[sess.Name] = true
		stamp, ok := s.stampOf(sess.Name)
		s.openMu.Lock()
		st := s.open[sess.Name]
		switch {
		case !ok:
			delete(s.open, sess.Name)
			s.openMu.Unlock()
			continue
		case st != nil && st.stamp == stamp:
			s.dueCheck(ctx, sess, st)
			continue
		}
		raw, _ := s.loadReport(sess.Name)
		rep := moor.ParseReport(raw)
		if s.open == nil {
			s.open = map[string]*openState{}
		}
		st = &openState{stamp: stamp, result: rep.Result, inbox: rep.Inbox, pending: rep.PRs}
		s.open[sess.Name] = st
		s.dueCheck(ctx, sess, st)
	}
	s.openMu.Lock()
	for name := range s.open {
		if !live[name] {
			delete(s.open, name)
		}
	}
	s.openMu.Unlock()
}

// dueCheck starts the GitHub check of a report's PRs when one is pending and due. It takes openMu held and releases it.
func (s *Service) dueCheck(ctx context.Context, sess sessionhost.Session, st *openState) {
	if len(st.pending) == 0 || st.inflight || s.GitHub == nil || time.Now().Before(st.retryAt) {
		s.openMu.Unlock()
		return
	}
	st.inflight = true
	listed := st.pending
	s.openMu.Unlock()
	s.settleWG.Add(1)
	go func() {
		defer s.settleWG.Done()
		prs, heads, answered := s.countedFrom(ctx, sess, listed)
		s.openMu.Lock()
		current := s.open[sess.Name] == st
		if current {
			st.inflight = false
			if answered {
				st.prs, st.heads, st.pending = prs, heads, nil
			} else {
				st.backoff = min(max(st.backoff*2, s.openRetryFirst()), openRetryMax)
				st.retryAt = time.Now().Add(st.backoff)
			}
		}
		s.openMu.Unlock()
		if current && answered && ctx.Err() == nil {
			s.broadcast()
		}
	}()
}

// autoMoor moors each live ship whose own turn has ended on a done report that has open PRs, or whose launch order has an
// open one; a ship whose own PRs conflict, or whose own checks fail or still run, is told to see to them first.
func (s *Service) autoMoor(ctx context.Context) {
	for _, sess := range s.sessions() {
		if !sess.IsShip() || sess.PaneDead || sess.Options["scout"] != "" || sess.Options[sessionhost.OptReturning] != "" || s.beingHanded(sess) ||
			status(sess, time.Now()) != StatusNeedsYou || reasonOf(sess) != "stop" {
			continue
		}
		carried := s.orderOpen(sess)
		s.mooredMu.Lock()
		acted := s.runState(sess).resolveStop
		s.mooredMu.Unlock()
		if acted != "" && acted == sess.Options[sessionhost.OptStopID] {
			continue
		}
		stop := sess.Options[sessionhost.OptStopID]
		s.openMu.Lock()
		st := s.open[sess.Name]
		if st != nil && st.parked != "" {
			switch {
			case st.parked != stop:
				st.parked, st.tried = "", false
			case st.held && !st.looking:
				st.looking = true
				s.settleWG.Add(1)
				go s.unpark(ctx, sess, st)
			}
		}
		due := st != nil && !st.tried && moorsOn(st, carried)
		var prs []string
		if due {
			st.tried, st.over = true, false
			prs = withCarried(carried, st.prs)
		}
		s.openMu.Unlock()
		if !due {
			continue
		}
		s.settleWG.Add(1)
		go func() {
			defer s.settleWG.Done()
			s.moorOrResolve(ctx, sess, st, prs)
			s.openMu.Lock()
			st.over = true
			s.openMu.Unlock()
		}()
	}
}

// unpark lifts the parking of a held prompt once the box takes text, so a later pass reads GitHub afresh.
func (s *Service) unpark(ctx context.Context, sess sessionhost.Session, st *openState) {
	defer s.settleWG.Done()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pane := sessionhost.PaneID(sess.PaneID)
	free := s.copilotFree(ctx, pane, sess.Name, "")
	// A message that went in meanwhile has answered this stop.
	answered, err := s.readPaneOption(ctx, pane, sessionhost.OptStopAnswered)
	s.openMu.Lock()
	defer s.openMu.Unlock()
	st.looking = false
	if free && err == nil && !strings.HasPrefix(answered, st.parked) {
		st.parked, st.tried = "", false
	}
}

// park leaves the ship's stop alone after a prompt that was held or unconfirmed; first is a hold not yet logged.
func (s *Service) park(st *openState, stop string, held bool) (first bool) {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	first = held && !st.said
	st.parked, st.held, st.said = stop, held, held
	return first
}

// moorOrResolve moors a done ship, or types a prompt into it when a fresh read finds a conflict on its own PRs, or else
// own checks that are failing or still running. GitHub is read with no lock held, so Stop never waits for it.
func (s *Service) moorOrResolve(ctx context.Context, sess sessionhost.Session, st *openState, prs []string) {
	own, answers := s.readOwn(ctx, sess, prs)
	if ctx.Err() != nil {
		return
	}
	prompt, holds := "", 0
	if conflicts := moor.Conflicts(own, answers); len(conflicts) > 0 {
		prompt, holds = moor.ResolvePrompt(own, conflicts), len(conflicts)
	} else if checks := moor.HeldByChecks(own, answers); len(checks) > 0 {
		prompt, holds = moor.ChecksPrompt(own, checks), len(checks)
	}
	s.mooredMu.Lock()
	prompted := s.runState(sess).resolvePrompts
	s.mooredMu.Unlock()
	moorNow := func() {
		s.moorShip(ctx, sess, prs, "", true)
		if cur, ok := s.find(sess.Name); ok && !sameStop(cur, sess) {
			s.rearm(sess, st)
		}
	}
	// With no stop id a later stop cannot be told from this one, so such a ship is never prompted.
	if sess.Options[sessionhost.OptStopID] == "" || !moor.PromptFirst(prompted, holds) {
		moorNow()
		return
	}
	// A ship the prompt did not reach moors, so the moored poll covers its conflict or failing check.
	if !s.promptResolve(ctx, sess, st, prompt) {
		moorNow()
	}
}

// promptResolve types the prompt into a ship still waiting at the stop sess was seen at; false is a prompt that failed to
// be typed and submitted.
func (s *Service) promptResolve(ctx context.Context, sess sessionhost.Session, st *openState, prompt string) bool {
	unlock := s.lockShip(sess.Name)
	defer unlock()
	cur, ok := s.find(sess.Name)
	if !ok || cur.PaneDead || cur.Options[sessionhost.OptReturning] != "" || s.beingHanded(cur) {
		return true
	}
	s.mooredMu.Lock()
	acted := s.runState(sess).resolveStop
	s.mooredMu.Unlock()
	if !sameStop(cur, sess) || acted != "" && acted == sess.Options[sessionhost.OptStopID] {
		s.rearm(sess, st)
		return true
	}
	done := s.answeringStop(ctx, target{pane: sessionhost.PaneID(cur.PaneID), needsYou: true, harness: cur.Options["harness"]}, "", "")
	_, typed, err := s.TypeResume(sess.Name, prompt)
	done(typed && err == nil)
	// Nothing was typed, so the ship is neither moored nor counted as prompted: it is tried again once the box is free.
	if errors.Is(err, keymap.ErrHeld) {
		if s.park(st, sess.Options[sessionhost.OptStopID], true) {
			fmt.Fprintf(s.log(), "admiral: ship %s: the prompt to fix its PRs before it moors: %v\n", sess.Name, err)
		}
		return true
	}
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: the prompt to fix its PRs before it moors: %v\n", sess.Name, err)
	}
	unconfirmed := errors.Is(err, keymap.ErrUnconfirmed)
	if !unconfirmed && (!typed || err != nil) {
		return false
	}
	s.mooredMu.Lock()
	rs := s.runState(sess)
	if !unconfirmed {
		rs.resolvePrompts++
	}
	rs.resolveStop = sess.Options[sessionhost.OptStopID]
	s.mooredMu.Unlock()
	if unconfirmed {
		s.park(st, sess.Options[sessionhost.OptStopID], false)
		s.noteUnsent(sess.Name, "The prompt to fix its PRs", err)
		return true
	}
	s.park(st, "", false)
	s.rearm(sess, st)
	return true
}

// sameStop is whether cur still waits at the stop sess was seen at.
func sameStop(cur, sess sessionhost.Session) bool {
	return status(cur, time.Now()) == StatusNeedsYou && reasonOf(cur) == "stop" && cur.Options[sessionhost.OptStopID] == sess.Options[sessionhost.OptStopID]
}

// rearm lets the ship's next stop be checked even if its report does not change; without a stop id only a new report does.
func (s *Service) rearm(sess sessionhost.Session, st *openState) {
	if sess.Options[sessionhost.OptStopID] == "" {
		return
	}
	s.openMu.Lock()
	defer s.openMu.Unlock()
	st.tried = false
}

// readOwn reads the PRs the ship would moor on that it does not review, fresh, and returns those still open with the answers.
func (s *Service) readOwn(ctx context.Context, sess sessionhost.Session, prs []string) (own []string, answers map[string]moor.Status) {
	s.mooredMu.Lock()
	reviewing := s.reviewingOf(sess)
	s.mooredMu.Unlock()
	own = slices.DeleteFunc(slices.Clone(prs), func(u string) bool { return slices.Contains(reviewing, u) })
	fleet := sess.Options["fleet"]
	if len(own) == 0 || s.GitHub == nil {
		return own, nil
	}
	gh := s.GitHub(fleet)
	if gh == nil {
		return own, nil
	}
	answers = moor.ReadMergeability(ctx, gh, own, s.MoorRetry)
	// A PR that merged or closed since the report is no longer the ship's to fix.
	own = slices.DeleteFunc(own, func(u string) bool { st, ok := answers[u]; return ok && st.State != "OPEN" })
	s.checkStackBase(ctx, fleet, gh, moor.Record{Session: sess.Name, PRs: own}, answers)
	return own, answers
}

// finishLocal ends each live local-only quick ship whose own turn has ended on a done report with no PRs: there is no PR
// to moor, so the ship sails off as finished and keeps its worktree and branch.
func (s *Service) finishLocal(ctx context.Context) {
	for _, sess := range s.sessions() {
		o := sess.Options
		if !sess.IsShip() || sess.PaneDead || !finishesWithoutPR(o) || o[sessionhost.OptReturning] != "" || s.beingHanded(sess) || status(sess, time.Now()) != StatusNeedsYou || reasonOf(sess) != "stop" {
			continue
		}
		s.openMu.Lock()
		st := s.open[sess.Name]
		due := st != nil && !st.tried && finishesOn(st)
		if due {
			st.tried = true
		}
		s.openMu.Unlock()
		if !due {
			continue
		}
		s.settleWG.Add(1)
		go func() {
			defer s.settleWG.Done()
			s.finishShip(ctx, sess)
		}()
	}
}

// moorsOn is whether a stop on this report moors the ship, given the PRs its launch order has open.
func moorsOn(st *openState, carried []string) bool {
	return st.result == "done" && len(st.pending) == 0 && (len(st.prs) > 0 || len(carried) > 0)
}

// finishesOn is whether a stop on this report finishes a ship that ends without a PR.
func finishesOn(st *openState) bool {
	return st.result == "done" && len(st.pending) == 0 && len(st.prs) == 0
}

// finishesWithoutPR is whether the ship is a local-only quick one.
func finishesWithoutPR(o map[string]string) bool {
	return o["local-only"] != "" && o["scout"] == "" && (o["skill-kind"] == "" || o["skill-kind"] == "none")
}

// finishShip ends a live ship with a `finished` record, which the ship card reads as done, then the killed `ended` that keeps its
// findings and usage and cleans its files. A session that would not end is tried again on the next pass.
// It holds the ship's lock, so a Stop that came first leaves nothing to finish.
func (s *Service) finishShip(ctx context.Context, sess sessionhost.Session) {
	unlock := s.lockShip(sess.Name)
	defer unlock()
	cur, ok := s.find(sess.Name)
	if !ok || cur.PaneDead || cur.Options[sessionhost.OptReturning] != "" || s.beingHanded(cur) {
		return
	}
	s.record(outcomes.Record{Ship: sess.Name, Event: "finished"}, nil)
	s.recordKilled(cur)
	if err := s.endSession(ctx, sess.Name, true); err != nil {
		s.openMu.Lock()
		if st := s.open[sess.Name]; st != nil {
			st.tried = false
		}
		s.openMu.Unlock()
	}
}

// moorShip moors a live ship: its record first, then the end of its session, so a crash between leaves it in one place or both.
// recorded says the ship has a record; err is a session that would not end, which a retried Moor ends again. A ship whose
// record cannot be written stays live. It holds the ship's lock, so a Stop that came first leaves nothing to moor, and an
// automatic moor also yields to a Return to port or a new turn that began meanwhile.
func (s *Service) moorShip(ctx context.Context, sess sessionhost.Session, prs []string, via string, auto bool) (recorded bool, err error) {
	unlock := s.lockShip(sess.Name)
	defer unlock()
	cur, ok := s.find(sess.Name)
	if !ok || cur.PaneDead || auto && (cur.Options[sessionhost.OptReturning] != "" || s.beingHanded(cur) || !sameStop(cur, sess)) {
		return false, nil
	}
	if !s.moorVia(ctx, cur, prs, via) {
		return false, nil
	}
	s.recordKilled(cur)
	return true, s.endSession(ctx, sess.Name, true)
}

// lockShip serializes the endings of one ship (Stop, Moor and an automatic moor) and returns the release.
func (s *Service) lockShip(name string) func() {
	s.mu.Lock()
	if s.ending == nil {
		s.ending = map[string]*sync.Mutex{}
	}
	m := s.ending[name]
	if m == nil {
		m = &sync.Mutex{}
		s.ending[name] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// moorWanted reads the optional body of Stop and Return to port; ok is false once it has answered an unreadable one.
func moorWanted(w http.ResponseWriter, r *http.Request) (moor, ok bool) {
	var req struct {
		Moor bool `json:"moor"`
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req)
	if err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return false, false
	}
	return req.Moor, true
}

// serveMoor answers Stop or Return to port with the Moor choice: a fresh check of the ship's PRs, then the mooring.
func (s *Service) serveMoor(w http.ResponseWriter, r *http.Request, sess sessionhost.Session) {
	// Not the request's context: a client that hangs up must not leave a ship half moored.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	carried := s.carriedOpen(sess)
	prs, _, answered := s.countedFrom(ctx, sess, withCarried(s.carriedAll(sess), s.report(sess.Name).PRs))
	if !answered && s.GitHub != nil {
		prs = carried
	}
	if len(prs) == 0 {
		msg := "ship " + sess.Name + " has no open PR to moor"
		if !answered {
			msg = "ship " + sess.Name + ": GitHub did not confirm its PRs, so it is not moored"
		}
		writeError(w, http.StatusConflict, msg)
		return
	}
	recorded, err := s.moorShip(ctx, sess, prs, viaOf(r), false)
	if !recorded {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("ship %s: its moored record cannot be written, so it stays live", sess.Name))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"moored": sess.Name})
}

func (s *Service) countedFrom(ctx context.Context, sess sessionhost.Session, prs []string) (counted []string, heads map[string]string, answered bool) {
	if len(prs) == 0 || s.GitHub == nil {
		return nil, nil, true
	}
	fleet := sess.Options["fleet"]
	router := github.RouterFromFleets(s.Launcher.Config())
	return moor.CountedAnswered(ctx, moor.Check{Fleet: fleet, GitHub: s.GitHub(fleet), Route: router.Route, RetryWindow: s.MoorRetry}, prs)
}

// withCarried is the carried PRs then the report's, each URL once.
func withCarried(carried, report []string) []string {
	out := slices.Clone(carried)
	for _, u := range report {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}
