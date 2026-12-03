package ships

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"

	"github.com/jbuffin/admiral/internal/moor"
)

// autoMerges says whether the poll merges this moored ship's pull requests.
func (s *Service) autoMerges(rec moor.Record) bool { return rec.AutoMerge }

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
	if _, live := s.find(session); live {
		value := ""
		if on {
			value = "1"
		}
		if err := s.Host.SetOptions(r.Context(), session, map[string]string{"auto-merge": value}); err != nil {
			writeError(w, http.StatusInternalServerError, "ship "+session+"'s auto-merge cannot be set")
			return
		}
		// a pane's own option wins over the session's
		_ = s.Host.UnsetPaneOption(r.Context(), session, "auto-merge")
		_ = s.Host.Sync(r.Context())
	} else if status, msg := s.setMooredAutoMerge(session, on); status != 0 {
		writeError(w, status, msg)
		return
	}
	if on {
		s.RefreshMoored()
	}
	s.broadcast()
	writeJSON(w, http.StatusOK, map[string]any{"auto_merge": on})
}

// setMooredAutoMerge rewrites a moored ship's record; a zero status is success.
func (s *Service) setMooredAutoMerge(session string, on bool) (int, string) {
	// a wake committing meanwhile would launch from the old record and lose the flag
	if !s.startWaking(session) {
		return http.StatusConflict, "ship " + session + " is waking or merging"
	}
	defer s.endWaking(session)
	rec, ok := s.mooredRecord(session)
	if !ok {
		return http.StatusNotFound, "ship " + session + " not found"
	}
	if len(rec.Reviewing) > 0 {
		return http.StatusConflict, "ship " + session + " reviews a pull request, and a review ship does not merge it"
	}
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	for i, r := range s.moored {
		if r.Session != session {
			continue
		}
		r.AutoMerge = on
		if err := moor.Write(s.Launcher.Home, r); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its moored record cannot be written: %v\n", session, err)
			return http.StatusInternalServerError, "ship " + session + "'s auto-merge cannot be set"
		}
		s.moored[i] = r
		delete(s.autoFailed, session) // turning it on again is asking for another try
		return 0, ""
	}
	return http.StatusNotFound, "ship " + session + " not found"
}

// landable is the one readiness rule of Merge and auto-merge.
func landable(st moor.Status, found bool) bool {
	return found && st.Ready() && st.ConflictsWithBase == ""
}

// autoTargets is what the poll would merge of a moored ship now: nothing, its one pull request or stack, or each ready independent one.
func (s *Service) autoTargets(ctx context.Context, gh moor.GitHub, r moor.Record, polled map[string]moor.Status) []mergeTarget {
	if !s.autoMerges(r) || len(r.Reviewing) > 0 {
		return nil
	}
	var ready []string
	open := 0
	for _, u := range r.PRs {
		st, found := polled[u]
		if found && st.State != "OPEN" {
			continue
		}
		open++
		if landable(st, found) && !s.autoFailedAt(r.Session, u, st) {
			ready = append(ready, u)
		}
	}
	if len(ready) == 0 {
		return nil
	}
	if len(r.PRs) == 1 {
		return []mergeTarget{{auto: true, seen: polled}}
	}
	shape, err := moor.ReadShape(ctx, gh, r.PRs)
	if err != nil {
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
			// a refusal waits for a later poll; a failed merge is logged where it happens
			_, _, _ = s.merge(ctx, session, t)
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
