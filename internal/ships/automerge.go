package ships

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/moor"
)

// autoMerges says whether the poll merges this moored ship's pull requests: by its own switch or its campaign's.
func (s *Service) autoMerges(rec moor.Record, campaigns map[string]bool) bool {
	rest, ok := strings.CutPrefix(s.State.CommitmentKey(rec.Session), "commitment:")
	id, _, _ := strings.Cut(rest, ":")
	return rec.AutoMerge || ok && campaigns[id]
}

func (s *Service) campaignSwitches(fleet string) map[string]bool {
	if s.CampaignAutoMerge == nil {
		return nil
	}
	return s.CampaignAutoMerge(fleet)
}

// serveAutoMerge is the engineer's switch, behind the merge token like Merge itself.
func (s *Service) serveAutoMerge(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	var body struct {
		On *bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	if body.On == nil {
		writeError(w, http.StatusBadRequest, "send on as true or false")
		return
	}
	on := *body.On
	if status, msg := s.setAutoMerge(session, on); status != 0 {
		writeError(w, status, msg)
		return
	}
	if on {
		s.RefreshMoored()
	}
	s.broadcast()
	writeJSON(w, http.StatusOK, map[string]any{"auto_merge": on})
}

// setAutoMerge switches a live or moored ship; a zero status is success.
func (s *Service) setAutoMerge(session string, on bool) (int, string) {
	// a wake or merge committing meanwhile would use the old record
	if !s.startWaking(session) {
		return http.StatusConflict, "ship " + session + " is waking or merging"
	}
	defer s.endWaking(session)
	sess, live := s.find(session)
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	rec, moored := s.mooredRecord(session)
	var prs, reviewing []string
	switch {
	case live:
		s.mooredMu.Lock()
		prs, reviewing = s.carried(sess), s.reviewingOf(sess)
		s.mooredMu.Unlock()
	case moored:
		prs, reviewing = rec.PRs, rec.Reviewing
	default:
		return http.StatusNotFound, "ship " + session + " not found"
	}
	own := without(prs, reviewing)
	if len(reviewing) > 0 && len(own) == 0 {
		return http.StatusConflict, "ship " + session + " only reviews pull requests, and a review ship does not merge them"
	}
	// Only turning on is refused: a switch already on can always be turned off.
	if on && len(own) > 0 && len(s.notLaunchedOn(session, own)) == 0 {
		return http.StatusConflict, "ship " + session + " was launched or ordered on all its pull requests, and auto-merge leaves those"
	}
	was := s.State.AutoMerge(session)
	failed := func(err error) (int, string) {
		_ = s.State.SetAutoMerge(session, was) // it changes memory even when its write fails
		fmt.Fprintf(s.log(), "admiral: ship %s: its auto-merge switch cannot be written: %v\n", session, err)
		return http.StatusInternalServerError, "ship " + session + "'s auto-merge cannot be set"
	}
	if err := s.State.SetAutoMerge(session, on); err != nil {
		return failed(err)
	}
	// a ship whose kill failed is live and has a record too
	if !moored {
		return 0, ""
	}
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	for i, r := range s.moored {
		if r.Session != session {
			continue
		}
		r.AutoMerge = on
		if err := moor.Write(s.Launcher.Home, r); err != nil {
			return failed(err)
		}
		s.moored[i] = r
		delete(s.autoFailed, session) // turning it on again is asking for another try
	}
	return 0, ""
}

// ownPRs is what the ship may merge: its pull requests but the ones it reviews.
func ownPRs(r moor.Record) []string { return without(r.PRs, r.Reviewing) }

func without(prs, drop []string) []string {
	return slices.DeleteFunc(slices.Clone(prs), func(u string) bool { return slices.Contains(drop, u) })
}

// landable is the one readiness rule of Merge and auto-merge.
func landable(st moor.Status, found bool) bool {
	return found && st.Ready() && st.ConflictsWithBase == ""
}

// openedByShip bounds auto-merge: the ship can write its own PR list, but not GitHub's answer or the server's launch stamp.
func (s *Service) openedByShip(session string, st moor.Status) bool {
	first, ok := s.State.FirstLaunch(session)
	return ok && st.Viewer != "" && st.Author == st.Viewer && !st.CreatedAt.Before(first)
}

// autoLog logs why auto-merge left something, once until the reason changes.
func (s *Service) autoLog(session, about, why string) {
	why = strings.Join(strings.Fields(strings.Map(noControl, why)), " ")
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	key := session + " " + about
	if s.autoLogged[key] == why {
		return
	}
	if s.autoLogged == nil {
		s.autoLogged = map[string]string{}
	}
	s.autoLogged[key] = why
	fmt.Fprintf(s.log(), "admiral: ship %s: auto-merge waits: %s\n", session, why)
}

// autoTargets is what the poll would merge of a moored ship now: nothing, its one pull request or stack, or each ready independent one.
func (s *Service) autoTargets(ctx context.Context, gh moor.GitHub, r moor.Record, polled map[string]moor.Status, campaigns map[string]bool) []mergeTarget {
	own := ownPRs(r)
	if !s.autoMerges(r, campaigns) {
		return nil
	}
	var ready, left []string
	open := 0
	for _, u := range own {
		st, found := polled[u]
		if found && st.State != "OPEN" {
			continue
		}
		// A recorded URL is left whether or not it is ready, so it never holds back the ship's own.
		pointedAt := len(s.notLaunchedOn(r.Session, []string{u})) == 0
		if !pointedAt {
			if !landable(st, found) {
				open++
				continue
			}
			var err error
			if pointedAt, err = s.launchedOn(ctx, gh, r.Session, u); err != nil {
				s.autoLog(r.Session, "", "cannot read the pull request's stack on GitHub: "+err.Error())
				return nil
			}
		}
		if pointedAt {
			s.autoLog(r.Session, u, u+" is left: "+launchedOnWhy)
			left = append(left, u)
			continue
		}
		open++
		if !s.openedByShip(r.Session, st) {
			s.autoLog(r.Session, u, u+" is not a pull request Admiral can tell the ship opened")
			continue
		}
		if !s.autoFailedAt(r.Session, u, st) {
			ready = append(ready, u)
		}
	}
	if len(ready) == 0 {
		return nil
	}
	// A ship that reviews reads the shape even for one PR, which may sit on a reviewed one.
	if len(r.PRs) == 1 {
		return []mergeTarget{{auto: true, seen: polled}}
	}
	shape, err := moor.ReadShape(ctx, gh, without(own, left))
	if err != nil {
		s.autoLog(r.Session, "", "cannot read how the pull requests relate on GitHub: "+err.Error())
		return nil
	}
	var out []mergeTarget
	switch shape.Kind {
	case moor.ShapeStacked:
		if len(ready) == open {
			out = []mergeTarget{{auto: true, seen: polled}}
		}
	case moor.ShapeIndependent:
		for _, u := range ready {
			out = append(out, mergeTarget{pr: u, auto: true, seen: polled})
		}
	}
	return out
}

// land merges in its own goroutine: PollMoored holds pollMu and must not wait for gh.
func (s *Service) land(ctx context.Context, session string, targets []mergeTarget) {
	ctx = context.WithoutCancel(ctx)
	s.landings.Add(1)
	go func() {
		defer s.landings.Done()
		for _, t := range targets {
			// a refusal waits for a later poll
			if _, _, refused := s.merge(ctx, session, t); refused != nil && !refused.quiet {
				s.autoLog(session, t.pr, refused.msg)
			}
		}
	}()
}

func (s *Service) autoFailedAt(session, url string, now moor.Status) bool {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	was, ok := s.autoFailed[session][url]
	return ok && reflect.DeepEqual(was, now)
}

func (s *Service) noteAutoFailed(session string, urls []string, seen map[string]moor.Status) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if s.autoFailed == nil {
		s.autoFailed = map[string]map[string]moor.Status{}
	}
	if s.autoFailed[session] == nil {
		s.autoFailed[session] = map[string]moor.Status{}
	}
	for _, u := range urls {
		s.autoFailed[session][u] = seen[u]
	}
}
