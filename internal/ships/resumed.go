package ships

// A ship that resumes a build takes on the PRs the earlier ships of that build left open.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

var runName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// resumedRun is the Commodore run a launch resumes, if its first line says it resumes one.
func resumedRun(req launcher.Request) (string, bool) {
	if req.Skill.Kind != "commodore" {
		return "", false
	}
	line, _, _ := strings.Cut(strings.TrimSpace(req.Text), "\n")
	line = strings.TrimSpace(line)
	if tok, ok := commodoreToken(line); ok {
		line = strings.TrimSpace(strings.TrimPrefix(line, tok))
	}
	name, ok := strings.CutPrefix(line, "resume ")
	if !ok || !runName.MatchString(name) || strings.Contains(name, "..") {
		return "", false
	}
	return name, true
}

// recordBuild keeps what a fresh launch was asked to build, from the request alone: a ship can rewrite its options.
func (s *Service) recordBuild(session string, at time.Time, req launcher.Request) {
	var issues []string
	for _, u := range claimed(req) {
		if k, ok := ClaimKey(u); ok {
			issues = append(issues, k)
		}
	}
	slices.Sort(issues)
	run, _ := resumedRun(req)
	err := s.State.SetBuild(state.Build{Session: session, Launched: at, Fleet: req.Fleet, SkillKind: req.Skill.Kind,
		Issues: slices.Compact(issues), Run: run, Updated: at})
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its launch record cannot be written, so a restart loses it for a resume: %v\n", session, err)
	}
}

// buildOf is the launch record of the session's current ship.
func (s *Service) buildOf(session string) (state.Build, bool) {
	if s.State == nil {
		return state.Build{}, false
	}
	at, ok := s.State.FirstLaunch(session)
	if !ok {
		return state.Build{}, false
	}
	return s.State.Build(session, at)
}

// addBuildPRs records PRs GitHub confirmed for the ship; the caller does not hold mooredMu, since it writes the state file.
func (s *Service) addBuildPRs(session string, urls []string, inherited bool) {
	b, ok := s.buildOf(session)
	if !ok || len(urls) == 0 {
		return
	}
	if err := s.State.AddBuildPRs(session, b.Launched, urls, inherited, time.Now()); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its PRs cannot be written to its launch record: %v\n", session, err)
	}
}

// sameBuild is whether next, a resume, continues the build earlier was launched on.
func sameBuild(next, earlier state.Build) bool {
	if next.Run == "" || next.SkillKind != "commodore" || earlier.SkillKind != "commodore" ||
		next.Fleet != earlier.Fleet || !earlier.Launched.Before(next.Launched) {
		return false
	}
	switch earlier.Run {
	case next.Run:
		return len(next.Issues) == 0 || len(earlier.Issues) == 0 || shareRepo(next.Issues, earlier.Issues)
	case "":
		return len(next.Issues) > 0 && slices.Equal(next.Issues, earlier.Issues)
	}
	return false
}

// shareRepo is whether two sets of ClaimKeys name a repository in common.
func shareRepo(a, b []string) bool {
	repo := func(key string) string { r, _, _ := strings.Cut(key, "/issues/"); return r }
	return slices.ContainsFunc(a, func(x string) bool {
		return slices.ContainsFunc(b, func(y string) bool { return repo(x) == repo(y) })
	})
}

// addUnlisted adds to ships those with no session that are not over: moored, waking, relaunching or just launched; the caller holds mu.
func (s *Service) addUnlisted(ships, listed map[string]bool, records []moor.Record) {
	for _, r := range records {
		ships[r.Session] = true
	}
	for session := range s.waking {
		ships[session] = true
	}
	for session := range s.relaunching {
		ships[session] = true
	}
	for session, at := range s.unseen {
		if listed[session] || time.Since(at) >= listedWithin {
			delete(s.unseen, session)
			continue
		}
		ships[session] = true
	}
}

// stillAround is whether the record's own ship is among ships; a later ship under a reused name is not it.
func (s *Service) stillAround(ships map[string]bool, b state.Build) bool {
	at, ok := s.State.FirstLaunch(b.Session)
	return ships[b.Session] && (!ok || at.Equal(b.Launched))
}

// afloatShips is every ship that is not over, as read once for a poll.
type afloatShips struct {
	ships   map[string]bool // by session
	records []moor.Record   // the moored ones
}

// afloat reads which ships are not over; ok is false when that cannot be told now, so nothing is taken from any ship.
func (s *Service) afloat() (afloatShips, bool) {
	s.mu.Lock()
	launches, busy := s.launches, s.launching > 0 // before the sessions are read, as in keep
	s.mu.Unlock()
	rows, lost := s.Host.Snapshot()
	if busy || len(lost) > 0 || !s.Host.ReadAll() {
		return afloatShips{}, false
	}
	records, err := moor.List(s.Launcher.Home)
	if err != nil {
		return afloatShips{}, false
	}
	listed, ships := map[string]bool{}, map[string]bool{}
	for _, sess := range rows {
		listed[sess.Name] = true
		if mayHold(sess) {
			ships[sess.Name] = true
		}
	}
	for _, name := range s.Host.Unreadable() {
		listed[name], ships[name] = true, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.launching > 0 || s.launches != launches {
		return afloatShips{}, false
	}
	s.addUnlisted(ships, listed, records)
	return afloatShips{ships, records}, true
}

// mayHold is whether a listed ship still holds its PRs: an anchored one does not, one that exited cleanly is about to moor.
func mayHold(sess sessionhost.Session) bool { return !sess.PaneDead || exitedCleanly(sess) }

// inheritable is, by session, the PRs each live resumed ship may take on from earlier ships of its build that are over.
func (s *Service) inheritable(ships []sessionhost.Session) (map[string][]string, afloatShips) {
	if s.State == nil {
		return nil, afloatShips{}
	}
	builds := s.State.Builds()
	earlier := map[string][]state.Build{}
	for _, sess := range ships {
		next, ok := s.buildOf(sess.Name)
		if !ok || sess.PaneDead {
			continue
		}
		for _, b := range builds {
			if len(b.PRs) > 0 && sameBuild(next, b) {
				earlier[sess.Name] = append(earlier[sess.Name], b)
			}
		}
	}
	if len(earlier) == 0 {
		return nil, afloatShips{}
	}
	now, ok := s.afloat()
	if !ok {
		return nil, afloatShips{}
	}
	out := map[string][]string{}
	for session, bs := range earlier {
		for _, b := range bs {
			if !s.stillAround(now.ships, b) {
				out[session] = append(out[session], b.PRs...)
			}
		}
	}
	return out, now
}

// heldElsewhere is every PR a ship other than session holds that is not over; the caller holds mooredMu.
func (s *Service) heldElsewhere(session string, now afloatShips) map[string]bool {
	held := map[string]bool{}
	add := func(urls []string) {
		for _, u := range urls {
			held[u] = true
		}
	}
	for _, sess := range s.sessions() {
		if sess.IsShip() && sess.Name != session && mayHold(sess) {
			add(s.carried(sess))
		}
	}
	s.loadMoored()
	for _, r := range slices.Concat(now.records, s.moored) {
		add(r.PRs)
	}
	for _, b := range s.State.Builds() {
		if b.Session != session && s.stillAround(now.ships, b) {
			add(b.PRs)
		}
	}
	return held
}

// askInherited asks GitHub about the PRs a fleet's ships may inherit, apart from the other asks so neither's failure holds back the other.
// An unanswered PR is left out, and the next poll asks again.
func askInherited(ctx context.Context, gh moor.GitHub, runs []runAsk, fleet string, route func(host, repo string) string) map[string]moor.Status {
	var urls []string
	for i := range runs {
		var on []string
		for _, raw := range runs[i].inherit {
			u, repo, ok := prURLOn(raw, gh.Host())
			if !ok || route(gh.Host(), repo) != fleet || slices.Contains(runs[i].urls, u) || slices.Contains(on, u) {
				continue
			}
			on = append(on, u)
			if !slices.Contains(urls, u) {
				urls = append(urls, u)
			}
		}
		runs[i].inherit = on
	}
	if len(urls) == 0 {
		return nil
	}
	answer, err := gh.PullRequests(ctx, urls) // a partial answer counts, but not what it names unanswered
	var un *moor.Unanswered
	if errors.As(err, &un) {
		for _, u := range un.URLs {
			delete(answer, u)
		}
	}
	return answer
}

// join carries the inherited PRs GitHub answers as open and the viewer's, and returns their answers. The created-after-launch
// rule was applied at the ship that opened them, and a rejection of the URL as a candidate does not count here.
func (s *Service) join(run runAsk, answer map[string]moor.Status, now afloatShips) map[string]moor.Status {
	if len(run.inherit) == 0 {
		return nil
	}
	s.mooredMu.Lock()
	rs := s.runState(run.sess)
	held := s.heldElsewhere(run.sess.Name, now)
	got := map[string]moor.Status{}
	for _, u := range run.inherit {
		st, ok := answer[u]
		if !ok || st.State != "OPEN" || st.Viewer == "" || st.Author != st.Viewer || held[u] || slices.Contains(s.carried(run.sess), u) {
			continue
		}
		rs.found = append(rs.found, u)
		rs.sawOpen[u] = true
		got[u] = st
	}
	// A poll that fails keeps the last answer, which must name these or they show as not found.
	if len(got) > 0 && rs.poll.status != nil {
		status := maps.Clone(rs.poll.status) // readers hold the old map outside the lock
		maps.Copy(status, got)
		rs.poll.status = status
	}
	s.mooredMu.Unlock()
	s.addBuildPRs(run.sess.Name, slices.Sorted(maps.Keys(got)), true)
	return got
}
