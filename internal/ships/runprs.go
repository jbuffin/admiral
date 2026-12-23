package ships

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// running is what the poll learned about one live ship's PRs; it belongs to one launch of the session.
type running struct {
	launched string
	found    []string        // candidates the poll confirmed, in the order it found them; the session's prs option holds them too
	rejected map[string]bool // candidates the ship did not open, or that GitHub never answered
	tries    map[string]int  // failed asks per candidate
	poll     polled

	order     orderCheck
	reviewing []string // carried PRs the ship reviews, found by the order check; the session's reviewing option holds them too

	sawOpen map[string]bool // carried PRs a poll of this launch answered open
	asked   map[string]int  // asks per inheritable PR, so those past the cap get their turn
	merged  map[string]bool // inheritable PRs answered merged
	told    map[string]bool // carried PRs the ship was told merged or closed

	resolvePrompts int    // times this launch was told to resolve conflicts before mooring
	resolveStop    string // the stop already acted on, so only a new one is checked again
}

// orderCheck is the launch's one look at its order URL: a PR or stack someone else opened is carried as reviewing.
// It keeps its own state, apart from the printed candidates', which reject any PR the viewer did not open.
type orderCheck struct {
	done     bool
	tries    int
	resolved bool     // a stack's layers are known
	layers   []string // the open layers of a stack order, bottom first
	open     []string // the order's PRs judged open, carried or not
}

// maxFreshPerPoll bounds how many unjudged candidates one ship puts to GitHub in one poll.
const maxFreshPerPoll = 20

// maxCandidateTries is how many failed asks reject a candidate for the launch.
const maxCandidateTries = 3

// runAsk is one live ship in a poll: the PRs it carries, and every URL its transcripts printed.
type runAsk struct {
	sess  sessionhost.Session
	urls  []string // carried
	raw   []string // printed in tool results
	cands []string // raw, filtered and not yet judged; set per fleet
	order []string // the PRs the order check judges this poll; set per fleet

	inherit []string // PRs of earlier ships of its build that are over; filtered per fleet
}

// runState is the live ship's state, replaced when the session is a later launch; the caller holds mooredMu.
func (s *Service) runState(sess sessionhost.Session) *running {
	if s.running == nil {
		s.running = map[string]*running{}
	}
	rs := s.running[sess.Name]
	if rs == nil || rs.launched != sess.Options["launched"] {
		rs = newRunning(sess.Options["launched"])
		s.running[sess.Name] = rs
	}
	return rs
}

// carried is the PRs the ship holds as confirmed: the session's prs option plus any found since it was read; the caller holds mooredMu.
func (s *Service) carried(sess sessionhost.Session) []string {
	var urls []string
	if v := sess.Options["prs"]; v != "" {
		urls = strings.Split(v, ",")
	}
	for _, u := range s.runState(sess).found {
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	return urls
}

// reviewingOf is the carried PRs the ship reviews: the session's reviewing option plus any found since it was read; the caller holds mooredMu.
func (s *Service) reviewingOf(sess sessionhost.Session) []string {
	var urls []string
	if v := sess.Options["reviewing"]; v != "" {
		urls = strings.Split(v, ",")
	}
	for _, u := range s.runState(sess).reviewing {
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	return urls
}

// runPRs is a live ship's carried PRs as last polled, each OPEN until a poll answers.
func (s *Service) runPRs(sess sessionhost.Session) ([]moor.PR, polled) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	urls := s.carried(sess)
	reviewing := s.reviewingOf(sess)
	p := s.runState(sess).poll
	var out []moor.PR
	for _, u := range urls {
		pr := moor.PR{URL: u, State: "OPEN"}
		if p.status != nil {
			st, found := p.status[u]
			pr = moor.View(u, st, found)
		}
		pr.Reviewing = slices.Contains(reviewing, u)
		pr.Responded = pr.Reviewing && p.status != nil && moor.Responded(p.status[u])
		out = append(out, pr)
	}
	return out, p
}

// carriesPRs is true while a live ship holds a PR that is still open.
func (s *Service) carriesPRs(sess sessionhost.Session) bool {
	prs, _ := s.runPRs(sess)
	return slices.ContainsFunc(prs, func(p moor.PR) bool { return p.State == "OPEN" })
}

// runningAsks lists the live ships GitHub is asked about, by fleet; it reads candidates before taking mooredMu because Candidates re-enters Get.
func (s *Service) runningAsks() (map[string][]runAsk, afloatShips) {
	var ships []sessionhost.Session
	cands := map[string][]string{}
	for _, sess := range s.sessions() {
		if !sess.IsShip() {
			continue
		}
		ships = append(ships, sess)
		if s.Candidates != nil {
			cands[sess.Name] = s.Candidates(sess.Name)
		}
	}
	if s.KeepCandidates != nil {
		names := make([]string, len(ships))
		for i, sess := range ships {
			names[i] = sess.Name
		}
		s.KeepCandidates(names)
	}
	inherit, afloat := s.inheritable(ships)
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	live := map[string]bool{}
	out := map[string][]runAsk{}
	for _, sess := range ships {
		live[sess.Name] = true
		s.runState(sess)
		urls := s.carried(sess)
		if len(urls)+len(cands[sess.Name])+len(inherit[sess.Name]) == 0 && !s.orderPending(sess) {
			continue
		}
		f := sess.Options["fleet"]
		out[f] = append(out[f], runAsk{sess: sess, urls: urls, raw: cands[sess.Name], inherit: inherit[sess.Name]})
	}
	for name := range s.running {
		if !live[name] {
			delete(s.running, name)
		}
	}
	return out, afloat
}

// freshCandidates is the ship's printed URLs worth asking about, on the client's host and routed to the fleet, capped at maxFreshPerPoll.
func (s *Service) freshCandidates(run runAsk, fleet string, host string, route func(host, repo string) string) []string {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	rs := s.runState(run.sess)
	var out []string
	for _, raw := range run.raw {
		u, repo, ok := prURLOn(raw, host)
		if !ok || route(host, repo) != fleet {
			continue
		}
		if slices.Contains(run.urls, u) || slices.Contains(out, u) || rs.rejected[u] {
			continue
		}
		if out = append(out, u); len(out) == maxFreshPerPoll {
			break
		}
	}
	return out
}

// storeRun keeps an answer for a live ship, reporting whether a candidate joined its carried PRs and which its launch record may take; a candidate whose ask fails is rejected after maxCandidateTries.
func (s *Service) storeRun(run runAsk, answer, candAnswer map[string]moor.Status, candFailed map[string]bool) (added bool, confirmed []string) {
	build, recorded := s.launchRecordOf(run.sess.Name)
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	rs := s.runState(run.sess)
	launched, err := time.Parse(time.RFC3339, run.sess.Options["launched"])
	added = s.judgeOrder(rs, run, answer, candAnswer, candFailed)
	for _, u := range run.cands {
		if slices.Contains(rs.found, u) {
			continue
		}
		st, ok := candAnswer[u]
		switch {
		case candFailed[u]:
			if rs.tries[u]++; rs.tries[u] >= maxCandidateTries {
				rs.rejected[u] = true
			}
		case ok && err == nil && st.Viewer != "" && st.Author == st.Viewer && !st.CreatedAt.Before(launched):
			rs.found = append(rs.found, u)
			added = true
			// launched is the ship's to rewrite, so the record's own stamp is checked too.
			if recorded && !st.CreatedAt.Before(build.Launched) {
				confirmed = append(confirmed, u)
			}
		default:
			rs.rejected[u] = true
		}
	}
	status := map[string]moor.Status{}
	for _, u := range s.carried(run.sess) {
		if v, ok := answer[u]; ok {
			status[u] = v
		} else if v, ok := candAnswer[u]; ok {
			status[u] = v
		}
	}
	rs.poll = polled{status: status, at: time.Now().UTC().Truncate(time.Second)}
	for u, st := range status {
		if st.State == "OPEN" {
			rs.sawOpen[u] = true
		}
	}
	return added, confirmed
}

func newRunning(launched string) *running {
	return &running{launched: launched, rejected: map[string]bool{}, tries: map[string]int{}, sawOpen: map[string]bool{}, told: map[string]bool{},
		asked: map[string]int{}, merged: map[string]bool{}}
}

// persistCarried writes the ship's carried and reviewed PRs to its session, so a restarted Admiral reads them back.
func (s *Service) persistCarried(ctx context.Context, sess sessionhost.Session) {
	s.mooredMu.Lock()
	v := strings.Join(s.carried(sess), ",")
	rv := strings.Join(s.reviewingOf(sess), ",")
	s.mooredMu.Unlock()
	if err := s.setSessionOptions(ctx, sess.Name, map[string]string{"prs": v, "reviewing": rv}); err != nil && ctx.Err() == nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its carried PRs cannot be saved on the session: %v\n", sess.Name, err)
	}
}

// markRunStale keeps a live ship's last answer and marks it stale.
func (s *Service) markRunStale(sess sessionhost.Session) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.runState(sess).poll.stale = true
}

// carriedAll is every PR the ship carries, polled or not, for a check that asks GitHub itself.
func (s *Service) carriedAll(sess sessionhost.Session) []string {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	return s.carried(sess)
}

// carriedOpen is the PRs the last poll saw open on a live ship that exits; the exit asks GitHub again before they moor.
func (s *Service) carriedOpen(sess sessionhost.Session) []string {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	st := s.runState(sess).poll.status
	var out []string
	for _, u := range s.carried(sess) {
		if st[u].State == "OPEN" {
			out = append(out, u)
		}
	}
	return out
}

// orderOpen is the carried PRs the order named, the ship reviews or it inherited that the last poll saw open, in carried order.
func (s *Service) orderOpen(sess sessionhost.Session) []string {
	open := s.carriedOpen(sess)
	build, _ := s.launchRecordOf(sess.Name)
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	named, reviewing := s.runState(sess).order.open, s.reviewingOf(sess)
	return slices.DeleteFunc(open, func(u string) bool {
		return !slices.Contains(named, u) && !slices.Contains(reviewing, u) && !slices.Contains(build.Inherited, u)
	})
}
