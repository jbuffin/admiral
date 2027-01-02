package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// MoorPoll is how often every moored ship's PRs are polled.
var MoorPoll = delay.From("ADMIRAL_MOOR_POLL", 2*time.Minute)

// polled is what the last answered poll said about one moored ship's PRs.
type polled struct {
	status map[string]moor.Status // a URL left out is NOT_FOUND
	at     time.Time              // the last poll that answered
	stale  bool                   // the latest poll failed
	// waiting is why a due feedback round has not started; a new answer replaces the whole value, so it clears
	waiting string
	// feedback is each PR's count of waking events past its cursor, as the last decision found it
	feedback map[string]int
	// fix is the Fix PR / Fix stack on offer, as the last decision found it
	fix *FixOffer
}

func (s *Service) kickChan() chan struct{} {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if s.moorKick == nil {
		s.moorKick = make(chan struct{}, 1)
	}
	return s.moorKick
}

// RefreshMoored asks the poller for a poll now; a kick during a poll coalesces with the next.
func (s *Service) RefreshMoored() {
	select {
	case s.kickChan() <- struct{}{}:
	default:
	}
}

func (s *Service) RunMoored(ctx context.Context) {
	defer s.landings.Wait()
	kick := s.kickChan()
	tick := time.NewTicker(MoorPoll)
	defer tick.Stop()
	for {
		s.PollMoored(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-kick:
		}
	}
}

// PollMoored runs one pass: one batched query per fleet's client for every moored ship's PRs and the PRs live ships carry,
// a second when a live ship has candidates to judge and a third when one may inherit PRs, so neither's failure stales the first.
func (s *Service) PollMoored(ctx context.Context) {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	s.mooredMu.Lock()
	s.loadMoored()
	recs := s.notLive(s.moored)
	s.mooredMu.Unlock()
	view := s.groupView()                                                            // one read for the drop and for the rounds this poll decides
	recs, dropped := s.dropTakenOver(recs, slices.Concat(view.peers, s.sentShips())) // before any round or landing, and with no GitHub needed
	if dropped {
		s.broadcast()
	}
	if s.GitHub == nil {
		return
	}
	byFleet := map[string][]moor.Record{}
	var fleets []string
	for _, r := range recs {
		if _, ok := byFleet[r.Fleet]; !ok {
			fleets = append(fleets, r.Fleet)
		}
		byFleet[r.Fleet] = append(byFleet[r.Fleet], r)
	}
	runs, afloat := s.runningAsks()
	for f := range runs {
		if _, ok := byFleet[f]; !ok {
			fleets = append(fleets, f)
		}
	}
	var route func(host, repo string) string
	changed := false
	for _, fleet := range fleets {
		gh := s.GitHub(fleet)
		if gh == nil || ctx.Err() != nil {
			continue
		}
		var urls, cands []string
		seen := map[string]bool{}
		add := func(to *[]string, us []string) {
			for _, u := range us {
				if !seen[u] {
					seen[u] = true
					*to = append(*to, u)
				}
			}
		}
		for _, r := range byFleet[fleet] {
			add(&urls, r.PRs)
		}
		for i, run := range runs[fleet] {
			add(&urls, run.urls)
			if route == nil {
				route = github.RouterFromFleets(s.Launcher.Config()).Route
			}
			if len(run.raw) > 0 {
				runs[fleet][i].cands = s.freshCandidates(run, fleet, gh.Host(), route)
				add(&cands, runs[fleet][i].cands)
			}
			runs[fleet][i].order = s.orderTargets(ctx, run, gh, fleet, route)
			if len(runs[fleet][i].order) > 0 {
				s.recordOrder(run.sess.Name, run.sess.Options["url"], runs[fleet][i].order)
			}
			for _, u := range runs[fleet][i].order {
				if !slices.Contains(run.urls, u) {
					add(&cands, []string{u})
				}
			}
		}
		inherits := slices.ContainsFunc(runs[fleet], func(r runAsk) bool { return len(r.inherit) > 0 })
		if len(urls) == 0 && len(cands) == 0 && !inherits {
			continue
		}
		var candAnswer map[string]moor.Status
		candFailed := map[string]bool{}
		if len(cands) > 0 {
			var cerr error
			candAnswer, cerr = gh.PullRequests(ctx, cands)
			if ctx.Err() != nil {
				return
			}
			var un *moor.Unanswered
			switch {
			case errors.As(cerr, &un):
				for _, u := range un.URLs {
					candFailed[u] = true
				}
			case cerr != nil:
				for _, u := range cands {
					candFailed[u] = true
				}
			}
		}
		var answer map[string]moor.Status
		var err error
		if len(urls) > 0 {
			answer, err = gh.PullRequests(ctx, urls)
			if ctx.Err() != nil {
				return
			}
		}
		var inherited map[string]moor.Status
		if inherits {
			if route == nil {
				route = github.RouterFromFleets(s.Launcher.Config()).Route
			}
			inherited = s.askInherited(ctx, gh, runs[fleet], fleet, route)
			if ctx.Err() != nil {
				return
			}
		}
		// Some of the PRs unanswered: the ships holding one are stale, the others are answered.
		var unanswered *moor.Unanswered
		partial := errors.As(err, &unanswered)
		changed = true
		for _, run := range runs[fleet] {
			// Before the stale check, so a carried PR's failure holds no inherited one back.
			joined := s.join(run, inherited, afloat)
			if err != nil && (!partial || slices.ContainsFunc(run.urls, func(u string) bool { return slices.Contains(unanswered.URLs, u) })) {
				s.markRunStale(run.sess)
				if len(joined) > 0 {
					s.persistCarried(ctx, run.sess)
				}
				continue
			}
			with := answer
			if len(joined) > 0 {
				with = map[string]moor.Status{}
				maps.Copy(with, answer)
				maps.Copy(with, joined)
			}
			added, confirmed := s.storeRun(run, with, candAnswer, candFailed)
			s.addBuildRecordPRs(run.sess, confirmed, false)
			if added || len(joined) > 0 {
				s.persistCarried(ctx, run.sess)
			}
			s.tellPRsDone(run.sess)
		}
		s.fetchMergeMethods(ctx, fleet, gh, byFleet[fleet]) // before the landings, so an auto-merge that a method refusal held back is tried this poll
		campaigns := s.campaignSwitches(fleet)
		for _, r := range byFleet[fleet] {
			// Backfills a ship moored before the record was kept; before autoTargets, and whatever GitHub answered.
			s.logUnrecorded(r.Session, s.State.AddLaunchedOn(r.Session, urlAndPR(r.URL)...))
			if err != nil && (!partial || slices.ContainsFunc(r.PRs, func(u string) bool { return slices.Contains(unanswered.URLs, u) })) {
				s.markStale(r)
				continue
			}
			st := map[string]moor.Status{}
			for _, u := range r.PRs {
				if v, ok := answer[u]; ok {
					st[u] = v
				}
			}
			s.checkStackBase(ctx, fleet, gh, r, st)
			prs, ok := s.storePoll(r, polled{status: st, at: time.Now().UTC().Truncate(time.Second)})
			if !ok {
				continue
			}
			if reason, ended := moor.EndReason(prs); ended {
				if reason == "closed" || !s.returnMerged(r, reason, prs) {
					_, _ = s.endMoored(r.Session, reason)
				}
				continue
			}
			if targets := s.autoTargets(ctx, gh, r, st, campaigns); len(targets) > 0 {
				s.land(ctx, r.Session, targets) // landing comes before a feedback round
				continue
			}
			s.decide(ctx, r, st, view)
		}
	}
	if changed {
		s.broadcast()
	}
}

// decide reads a ship's wake state and the answered PRs, and either wakes the ship for a feedback round or
// saves what the poll first saw. A refusal that clears later leaves the state alone, so the next poll decides the same way.
func (s *Service) decide(ctx context.Context, r moor.Record, answers map[string]moor.Status, view groupView) {
	if ctx.Err() != nil {
		return
	}
	state, err := moor.ReadWake(s.Launcher.Home, r.Name)
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its wake state cannot be read: %v\n", r.Name, err)
		return
	}
	reviewers := s.wakeReviewers(r)
	now := time.Now().UTC()
	// A reviewing ship never wakes or counts feedback for the PRs it reviews: Re-review is the engineer's to ask for.
	wr := r
	wr.PRs = slices.DeleteFunc(slices.Clone(r.PRs), func(u string) bool { return slices.Contains(r.Reviewing, u) })
	s.setFeedback(r, moor.FeedbackCounts(moor.WakeInput{Record: wr, State: state, Answers: answers, Reviewers: reviewers, Now: now}))
	var fix *FixOffer
	noResume := !moor.ValidResume(r.Resume)
	if round, ok := s.fixRound(wr, state, answers); ok {
		fix = &FixOffer{PR: round.PR, Stack: round.Stack, Problems: round.Problems}
		if noResume {
			fix.Command = resolvePrompt(r, answers)
		} else {
			fix.Command = answerPrompt(r, round.PR)
		}
	}
	s.setFix(r, fix)
	if len(wr.PRs) == 0 {
		return
	}
	d := moor.DecideWake(moor.WakeInput{Record: wr, State: state, Answers: answers, Reviewers: reviewers, Now: now, Debounce: s.WakeDebounce, NoResume: noResume})
	if d.Wake && !view.settled() { // a station not yet heard from may carry one of these PRs
		s.holdRound(r, view.unsettled)
		return
	}
	next, batches, ok := s.propose(r, state, d, now)
	if !ok {
		return
	}
	d.Next = next
	if !d.Wake {
		s.saveNext(r, state, d.Next)
		return
	}
	var lerr *launcher.Error
	if noResume {
		_, lerr = s.resolveRound(r.Session, answers, "feedback", d.PR, "", s.decidedHook(d.Feedback, &state, d.Next))
	} else {
		_, lerr = s.feedbackRound(r.Session, d.PR, d.Feedback, &state, d.Next)
	}
	if lerr != nil {
		s.setWaiting(r, waitingText(lerr))
		// The round did not start, so its cursor stays; the proposals it made are recorded so the next poll does not make them again.
		s.saveNext(r, state, withProposed(state, batches))
	}
}

func (s *Service) wakeReviewers(r moor.Record) []string {
	if f, ok := s.Launcher.Config().Fleet(r.Fleet); ok {
		return f.WakeReviewers
	}
	return nil
}

func (s *Service) setFeedback(r moor.Record, counts map[string]int) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if !s.stillMoored(r) {
		return
	}
	p := s.polls()[r.Session]
	p.feedback = counts
	s.polls()[r.Session] = p
}

// waitingText is what a moored ship shows for a refused round: the refusal's own wait text when a later poll can clear it, else the refusal.
func waitingText(lerr *launcher.Error) string {
	if lerr.Wait != "" {
		return lerr.Wait
	}
	return "Can't wake: " + lerr.Msg
}

func (s *Service) setWaiting(r moor.Record, text string) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if !s.stillMoored(r) {
		return
	}
	p := s.polls()[r.Session]
	p.waiting = text
	s.polls()[r.Session] = p
}

// saveNext keeps a first-seen time the decision found. It skips a ship whose wake has committed or whose record
// has gone, and one whose state changed since the decision read it.
func (s *Service) saveNext(r moor.Record, was, next moor.WakeState) {
	if sameWake(was, next) {
		return
	}
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	s.mooredMu.Lock()
	skip := s.committed[r.Session] || !s.stillMoored(r)
	s.mooredMu.Unlock()
	if skip {
		return
	}
	if now, err := moor.ReadWake(s.Launcher.Home, r.Name); err != nil || !sameWake(now, was) {
		return
	}
	if err := moor.WriteWake(s.Launcher.Home, r.Name, next); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its wake state cannot be saved: %v\n", r.Name, err)
	}
}

func sameWake(a, b moor.WakeState) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// markStale keeps the ship's last chips and marks its poll stale, unless the ship has ended or been moored again.
func (s *Service) markStale(r moor.Record) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if !s.stillMoored(r) {
		return
	}
	p := s.polls()[r.Session]
	p.stale = true
	s.polls()[r.Session] = p
}

// storePoll keeps an answer only for the record that was asked about: a poll can answer after its ship ended.
func (s *Service) storePoll(r moor.Record, p polled) ([]moor.PR, bool) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if !s.stillMoored(r) {
		return nil, false
	}
	p.fix = s.polls()[r.Session].fix
	p.feedback = s.polls()[r.Session].feedback // until decide counts again, so the list does not drop the bar between the two
	s.polls()[r.Session] = p
	prs := s.prsOf(r)
	if definitelyNotReady(prs) {
		s.forgetReadySeen(r.Session)
	}
	return prs, true
}

// stillMoored: the record is in the cache and is the one r read, by session and moored time; the caller holds mooredMu.
func (s *Service) stillMoored(r moor.Record) bool {
	for _, c := range s.moored {
		if c.Session == r.Session {
			return c.MooredAt.Equal(r.MooredAt)
		}
	}
	return false
}

// notLive is the records whose ship has no live session, the ones mooredShips lists.
func (s *Service) notLive(recs []moor.Record) []moor.Record {
	live := map[string]bool{}
	for _, sess := range s.sessions() {
		live[sess.Name] = true
	}
	var out []moor.Record
	for _, r := range recs {
		if !live[r.Session] {
			out = append(out, r)
		}
	}
	return out
}

// polls is the poll state by session; the caller holds mooredMu.
func (s *Service) polls() map[string]polled {
	if s.mooredPolls == nil {
		s.mooredPolls = map[string]polled{}
	}
	return s.mooredPolls
}

// prsOf is the record's PRs as last polled, each OPEN until a poll answers; the caller holds mooredMu.
func (s *Service) prsOf(r moor.Record) []moor.PR {
	p, ok := s.mooredPolls[r.Session]
	out := make([]moor.PR, 0, len(r.PRs))
	for _, u := range r.PRs {
		pr := moor.PR{URL: u, State: "OPEN"}
		if ok && p.status != nil {
			st, found := p.status[u]
			pr = moor.View(u, st, found)
			pr.ConflictsWithBase = st.ConflictsWithBase
		}
		if n := p.feedback[u]; ok && n > 0 && pr.State == "OPEN" {
			pr.Feedback = n
			if moor.ValidResume(r.Resume) {
				pr.Answer = answerPrompt(r, u)
			}
		}
		pr.Reviewing = slices.Contains(r.Reviewing, u)
		pr.Responded = pr.Reviewing && ok && p.status != nil && moor.Responded(p.status[u])
		out = append(out, pr)
	}
	return out
}

// mooredRecord finds a moored ship's record by session; a record whose session is still live is not moored yet.
func (s *Service) mooredRecord(session string) (moor.Record, bool) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	for _, r := range s.notLive(s.moored) {
		if r.Session == session {
			return r, true
		}
	}
	return moor.Record{}, false
}

// endMoored sails a moored ship off. Whoever takes the ship out of the cache writes the event and removes the
// record; an ending that lost the race reports false, and one whose record cannot be removed an error.
func (s *Service) endMoored(session, reason string) (bool, error) {
	return s.endMooredVia(session, reason, "")
}

// endMooredVia is endMoored for a request, whose `unmoored` record carries via when AdmiralBot made it.
func (s *Service) endMooredVia(session, reason, via string) (bool, error) {
	s.mooredMu.Lock()
	s.loadMoored()
	idx := -1
	for i, r := range s.moored {
		if r.Session == session {
			idx = i
		}
	}
	if idx < 0 {
		s.mooredMu.Unlock()
		return false, nil
	}
	rec := s.moored[idx]
	if s.committed[session] { // a wake is making the session: it wins
		s.mooredMu.Unlock()
		return false, nil
	}
	if err := moor.Remove(s.Launcher.Home, rec.Name); err != nil { // kept, so the next poll ends it
		s.mooredMu.Unlock()
		fmt.Fprintf(s.log(), "admiral: ship %s: its moored record cannot be removed: %v\n", rec.Name, err)
		return false, err
	}
	prs := s.prsOf(rec)
	s.moored = append(s.moored[:idx:idx], s.moored[idx+1:]...)
	delete(s.mooredPolls, session)
	s.forgetReadySeen(session)
	delete(s.autoFailed, session)
	s.mooredMu.Unlock()
	s.removeWake(rec.Name) // after the record leaves the cache, so a saveNext that has not written yet sees it gone

	if _, live := s.find(session); !live { // a ship whose kill failed still needs its entries
		s.State.ForgetShip(session)
	}
	final := make([]map[string]string, 0, len(prs))
	for _, p := range prs {
		final = append(final, map[string]string{"url": p.URL, "state": p.State})
	}
	s.record(outcomes.Record{Ship: session, Event: "unmoored", Fields: withVia(map[string]any{"reason": reason, "prs": final}, via)}, nil)
	s.broadcast()
	return true, nil
}

// endByRequest ends a moored ship for a request and answers it: 404 for an ending that lost the race, 500 for a record that stays (the cause is in the log, not the answer, since it names a path).
func (s *Service) endByRequest(w http.ResponseWriter, r *http.Request, session, reason, key string) bool {
	ended, err := s.endMooredVia(session, reason, viaOf(r))
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, "ship "+session+" cannot be ended: its moored record cannot be removed")
	case !ended:
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
	default:
		s.tellEnded(session, "")
		writeJSON(w, http.StatusOK, map[string]any{key: session})
	}
	return err == nil && ended
}

func (s *Service) serveMooredRefresh(w http.ResponseWriter, r *http.Request) {
	s.RefreshMoored()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Service) serveUnfollow(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	if rec, ok := s.mooredRecord(session); ok {
		if len(rec.Reviewing) > 0 {
			writeError(w, http.StatusConflict, "ship "+session+" reviews a pull request, and has no reviews to stop following")
			return
		}
		s.endByRequest(w, r, session, "unfollowed", "unfollowed")
		return
	}
	sess, ok := s.find(session)
	if !ok {
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return
	}
	writeError(w, http.StatusConflict, "ship "+session+" is "+status(sess, time.Now())+", and only a moored ship can stop following reviews")
}

func methodKey(fleet, nameWithOwner string) string {
	return fleet + "|" + strings.ToLower(nameWithOwner)
}

// repoOfPRs is the repository of a record's PRs, the first one's.
func repoOfPRs(prs []string) (string, bool) {
	if len(prs) == 0 {
		return "", false
	}
	return moor.RepoOf(prs[0])
}

// fetchMergeMethods asks GitHub once for each repository's default and allowed merge methods; a failed ask is tried again by the next poll.
func (s *Service) fetchMergeMethods(ctx context.Context, fleet string, gh moor.GitHub, recs []moor.Record) {
	asked := map[string]bool{}
	for _, r := range recs {
		repo, ok := repoOfPRs(r.PRs)
		if !ok || asked[repo] || ctx.Err() != nil {
			continue
		}
		asked[repo] = true
		s.mooredMu.Lock()
		_, known := s.mergeMethods[methodKey(fleet, repo)]
		s.mooredMu.Unlock()
		if known {
			continue
		}
		if def, allowed, err := gh.DefaultMergeMethod(ctx, repo); err == nil {
			rm := repoMethods{def: def, allowed: allowed}
			s.setMergeMethods(fleet, repo, rm)
			s.mooredMu.Lock()
			failed, wasFailed := s.failedMethods[methodKey(fleet, repo)]
			delete(s.failedMethods, methodKey(fleet, repo))
			s.mooredMu.Unlock()
			if wasFailed && failed != effectiveMethod(s.Launcher.Config(), fleet, repo, rm) {
				s.retryAutoMerges(fleet, repo)
			}
		}
	}
}

func (s *Service) setMergeMethods(fleet, repo string, rm repoMethods) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if s.mergeMethods == nil {
		s.mergeMethods = map[string]repoMethods{}
	}
	s.mergeMethods[methodKey(fleet, repo)] = rm
}

// forgetMergeMethods drops what GitHub said of a repository, so the next poll asks again; failed is the method whose merge it refused.
func (s *Service) forgetMergeMethods(fleet, repo, failed string) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	delete(s.mergeMethods, methodKey(fleet, repo))
	if s.failedMethods == nil {
		s.failedMethods = map[string]string{}
	}
	s.failedMethods[methodKey(fleet, repo)] = failed
}

// retryAutoMerges lets the poll try the auto-merges that failed under a method the repository now merges differently.
func (s *Service) retryAutoMerges(fleet, repo string) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	for _, r := range s.moored {
		if got, ok := repoOfPRs(r.PRs); ok && r.Fleet == fleet && strings.EqualFold(got, repo) {
			delete(s.autoFailed, r.Session)
		}
	}
}
