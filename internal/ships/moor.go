package ships

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

const StatusMoored = "moored"

// settle ends a ship that exited cleanly: it moors when GitHub confirms an open PR
// it carries, and sails off otherwise. The check can wait on gh, so it runs apart
// from the pass loop, one at a time per ship.
func (s *Service) settle(ctx context.Context, sess sessionhost.Session) {
	s.mu.Lock()
	if s.settling[sess.Name] {
		s.mu.Unlock()
		return
	}
	if s.settling == nil {
		s.settling = map[string]bool{}
	}
	s.settling[sess.Name] = true
	s.mu.Unlock()
	s.settleWG.Add(1)
	go func() {
		defer s.settleWG.Done()
		defer func() {
			s.mu.Lock()
			delete(s.settling, sess.Name)
			s.mu.Unlock()
		}()
		// A ref written just before the end counts, and a ship that moors keeps drafting, so only a ship that sails off is reported.
		drafted := s.captureDraftEnd(sess)
		stillDrafting := drafted != nil && s.followEndRef(drafted)
		prs := s.countedPRs(ctx, sess)
		if ctx.Err() != nil { // Admiral is stopping: the next start checks again
			return
		}
		if len(prs) == 0 || !s.moor(ctx, sess, prs) {
			if stillDrafting {
				s.postDraftEnded(drafted)
			}
			s.endMooring(sess)
		}
		if err := s.killShip(ctx, sess.Name, true); err == nil {
			_ = s.syncShip(ctx, sess.Name)
			s.broadcast()
		}
	}()
}

// ReportResult is the result the ship's Admiral report gives, "" when the report is gone or has none.
func (s *Service) ReportResult(session string) string { return s.report(session).Result }

func (s *Service) report(session string) moor.Report {
	return moor.ParseReport(s.readReport(session))
}

// countedPRs is the PRs GitHub confirms open in the ship's fleet out of its report's and the ones it carries. When GitHub
// cannot be asked, the carried PRs the last poll saw open stand.
func (s *Service) countedPRs(ctx context.Context, sess sessionhost.Session) []string {
	if sess.Options["scout"] != "" {
		return nil
	}
	carried := s.carriedOpen(sess)
	prs, _, answered := s.countedFrom(ctx, sess, withCarried(s.carriedAll(sess), s.report(sess.Name).PRs))
	if !answered || s.GitHub == nil {
		return carried
	}
	return prs
}

// moor writes the record before the session goes, so a crash between leaves the ship in one place or both.
// It reports whether the ship has a record.
func (s *Service) moor(ctx context.Context, sess sessionhost.Session, prs []string) bool {
	return s.moorVia(ctx, sess, prs, "")
}

// moorVia stamps the moored outcome with who asked, as Stop's records are.
func (s *Service) moorVia(ctx context.Context, sess sessionhost.Session, prs []string, via string) bool {
	name, o := sess.Name, sess.Options
	s.mooredMu.Lock()
	s.loadMoored()
	round := roundOf(o)
	for _, r := range s.moored {
		if r.Session == name && r.Round >= round { // a kill that failed is retried: the first record and time stand
			s.mooredMu.Unlock()
			return true
		}
	}
	s.mooredMu.Unlock()
	if s.CaptureResume != nil {
		s.CaptureResume(name) // before the report goes
	}
	rec := moor.Record{Name: o["name"], Session: name, Fleet: o["fleet"], Harness: o["harness"], Model: o["model"],
		Skill: moor.Skill{Kind: o["skill-kind"], Name: o["skill"]}, Checkout: o["dir"], PRs: prs, Reviewing: s.reviewingIn(sess, prs),
		Source: o["source"], Panel: o["panel"], OrderID: o["order"], OrderStation: o["order_station"], LaunchingStation: o["launching-station"], LaunchingFleet: o["launching-fleet"], SentByStation: o["sent-by-station"], URL: o["url"], Issues: splitIssues(o["issues"]), Title: o["title"], Link: o["link"],
		Resume: s.report(name).Resume, Round: round, Via: o["via"], Chat: o["chat"], Routine: o["routine"], Commitment: o["commitment"], Launched: o["launched"], FirstLaunched: firstLaunched(o), Resources: splitResources(o["resources"]), MooredAt: time.Now().UTC().Truncate(time.Second)}
	if err := s.recordRound(ctx, sess, rec, time.Now().UTC()); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its round history cannot be written, so it keeps no dividers: %v\n", name, err)
	}
	// Held until the record is listed, so a switch turned off meanwhile is not lost.
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	rec.AutoMerge = s.State.AutoMerge(name)
	if err := moor.Write(s.Launcher.Home, rec); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its moored record cannot be written, so it sails off: %v\n", name, err)
		return false
	}
	if e := s.captureDraftEnd(sess); e != nil { // its pane goes with the session, so the end a later stop reports is read now
		e.keepMoored()
	}
	s.setMoored(rec)
	s.dropLaunch(name) // the moored record holds the name from here
	s.record(outcomes.Record{Ship: name, Event: "moored", Fields: withVia(map[string]any{"prs": prs}, via)}, nil)
	s.endRound(sess, "moored")
	return true
}

func (s *Service) reviewingIn(sess sessionhost.Session, prs []string) []string {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	var out []string
	for _, u := range s.reviewingOf(sess) {
		if slices.Contains(prs, u) {
			out = append(out, u)
		}
	}
	return out
}

// recordRound appends the round the pane just finished to the ship's history, before the record goes, under wakeMu so an end cannot leave a file behind.
// The transcript is kept only when the pane's option binds to its start command; any other round keeps its place with none.
func (s *Service) recordRound(ctx context.Context, sess sessionhost.Session, rec moor.Record, ended time.Time) error {
	o := sess.Options
	r := moor.Round{Round: rec.Round, Fleet: rec.Fleet, Ended: ended}
	r.Started, _ = time.Parse(time.RFC3339, o["launched"])
	if sess.PaneID != "" && (o["harness"] == "claude" || o["harness"] == "copilot") {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		pane := sessionhost.PaneID(sess.PaneID)
		raw, rerr := s.readPaneOption(c, pane, "transcript")
		cmd, cerr := s.Host.ReadPaneStartCommand(c, pane)
		if rerr == nil && cerr == nil {
			if path, id, ok := transcriptfs.BindFor(o["harness"], raw, cmd); ok {
				r.Transcript, r.SessionID = path, id
			}
		}
	}
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	return moor.AppendRound(s.Launcher.Home, rec.Name, r)
}

func splitResources(v string) []string {
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// endMooring ends a woken ship's last round for good: its mooring will not come back, so its wake state goes.
func (s *Service) endMooring(sess sessionhost.Session) {
	s.endRound(sess, "sailed")
	name := sess.Options["name"]
	if name == "" {
		return
	}
	s.removeWake(name)
}

// endRound logs how a woken ship's round ended, once per round; a ship that was never woken has no round.
func (s *Service) endRound(sess sessionhost.Session, end string) {
	round, _ := strconv.Atoi(sess.Options["round"])
	if round == 0 {
		return
	}
	// The launch time and pane tell this ship from a later one under the same name, so the name's one entry is replaced.
	id := fmt.Sprintf("%s/%s/%d", sess.Options["launched"], sess.PaneID, round)
	s.mu.Lock()
	logged := s.roundLogged[sess.Name] == id
	if s.roundLogged == nil {
		s.roundLogged = map[string]string{}
	}
	s.roundLogged[sess.Name] = id
	s.mu.Unlock()
	if !logged {
		s.record(outcomes.Record{Ship: sess.Name, Event: "round", Fields: map[string]any{"round": round, "end": end}}, nil)
	}
}

func (s *Service) setMoored(rec moor.Record) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	var live polled
	if rs := s.running[rec.Session]; rs != nil {
		live = polled{status: rs.poll.status, at: rs.poll.at, stale: rs.poll.stale} // a woken ship's poll still holds the counts its wake answered
	}
	delete(s.running, rec.Session)
	delete(s.mooredPolls, rec.Session) // a poll answered for an earlier ship of this session says nothing of this one
	if covers(live, rec.PRs) {         // a fresh poll shows its chips and authors before the first moored poll
		s.polls()[rec.Session] = live
	}
	for i, r := range s.moored {
		if r.Session == rec.Session {
			s.moored[i] = rec
			return
		}
	}
	s.moored = append(s.moored, rec)
}

// loadMoored reads the records once; the caller holds mooredMu.
func (s *Service) loadMoored() {
	if s.mooredLoaded {
		return
	}
	s.mooredLoaded = true
	recs, err := moor.List(s.Launcher.Home)
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: the moored records cannot be read: %v\n", err)
	}
	s.moored = recs
	s.loadReadySeen()
}

// mooredShips lists the records whose ship has no live session.
func (s *Service) mooredShips(live map[string]bool) []Ship {
	s.mooredMu.Lock()
	s.loadMoored()
	recs := append([]moor.Record(nil), s.moored...)
	prs := make([][]moor.PR, len(recs))
	polls := make([]polled, len(recs))
	seen := make([]bool, len(recs))
	methods := make([]repoMethods, len(recs))
	known := make([]bool, len(recs))
	for i, r := range recs {
		prs[i], polls[i] = s.prsOf(r), s.mooredPolls[r.Session]
		seen[i] = s.readySeen[r.Session] == mooringID(r)
		if repo, ok := repoOfPRs(r.PRs); ok {
			methods[i], known[i] = s.mergeMethods[methodKey(r.Fleet, repo)]
		}
	}
	s.mooredMu.Unlock()
	var out []Ship
	cfg := s.Launcher.Config()
	for i, r := range recs {
		if live[r.Session] {
			continue
		}
		sh := Ship{Session: r.Session, Name: r.Name, Fleet: r.Fleet, Harness: r.Harness, Dir: r.Checkout,
			Repo: filepath.Base(r.Checkout), Status: StatusMoored,
			Station: s.StationID, Source: r.Source, Panel: r.Panel, OrderID: r.OrderID, OrderStation: r.OrderStation, LaunchingStation: r.LaunchingStation, LaunchingFleet: r.LaunchingFleet, SentByStation: r.SentByStation, URL: r.URL, Issues: r.Issues, Title: r.Title, Link: r.Link, Titled: true, Via: r.Via, Chat: r.Chat, Routine: r.Routine, Commitment: r.Commitment, Round: r.Round, Launched: r.Launched, FirstLaunched: cmpFirst(r.FirstLaunched, r.Launched), PRs: prs[i], MooredAt: mooringID(r), ReadySeen: seen[i], Stale: polls[i].stale, Waiting: polls[i].waiting, NoResume: !moor.ValidResume(r.Resume), AutoMerge: r.AutoMerge,
			Crew: []CrewBoat{}, Subagents: []sessionhost.Subagent{}, Agents: []sessionhost.Subagent{}}
		sh.Worktree, _ = launcher.WorktreeOf(s.Launcher.Home, r.Session)
		sh.OriginRepo = s.originRepo(CheckoutOf(sh))
		sh.Fix = polls[i].fix
		if sh.OpenDir = sh.Worktree; sh.OpenDir == "" {
			var open []string
			for _, pr := range prs[i] {
				if pr.State == "OPEN" {
					open = append(open, pr.URL)
				}
			}
			head := ownHead(open, prs[i], func(u string) string { return polls[i].status[u].HeadBranch })
			sh.OpenDir = s.openDir(sh.Dir, nil, head)
		}
		s.showDrafting(&sh)
		sh.StackReady, sh.ReadyUpTo = moor.StackReady(prs[i])
		if known[i] {
			repo, _ := repoOfPRs(r.PRs)
			sh.MergeMethod, sh.MergeMethods, sh.MergeMethodDefault = effectiveMethod(cfg, r.Fleet, repo, methods[i]), methods[i].allowed, methods[i].def
		}
		if !polls[i].at.IsZero() {
			sh.PolledAt = polls[i].at.Format(time.RFC3339)
		}
		if f, ok := cfg.Fleet(r.Fleet); ok {
			sh.FleetName, sh.FleetColor = f.Name, f.Color
		}
		if r.Skill.Name != "" {
			name := r.Skill.Name
			sh.Skill = &name
		}
		sh.SkillKind = r.Skill.Kind
		sh.CommodoreReason = s.commodoreReason(r.Fleet, r.Harness, r.Checkout, r.Skill.Kind, r.Skill.Name, resumeCommand(r.Resume), s.listedRefusal)
		if p, ok := s.State.Position(r.Session); ok {
			sh.Position = &p
		}
		out = append(out, sh)
	}
	return out
}

// Moored is the moored ship with this session when it has no live one; only its identity is filled.
func (s *Service) Moored(session string) (Ship, bool) {
	if _, live := s.Get(session); live {
		return Ship{}, false
	}
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	for _, r := range s.moored {
		if r.Session == session {
			return Ship{Session: r.Session, Name: r.Name, Fleet: r.Fleet, Harness: r.Harness, Status: StatusMoored}, true
		}
	}
	return Ship{}, false
}

// Round is the feedback round a live ship is in; 0 is its first.
func (s *Service) Round(session string) int {
	for _, sess := range s.sessions() {
		if sess.Name == session {
			n, _ := strconv.Atoi(sess.Options["round"])
			return n
		}
	}
	return 0
}

// Rounds is the history of a ship's earlier rounds, oldest first.
func (s *Service) Rounds(name string) ([]moor.Round, error) {
	return moor.ReadRounds(s.Launcher.Home, name)
}

// covers says a poll answered for every one of the PRs.
func covers(p polled, urls []string) bool {
	return p.status != nil && !p.stale && !slices.ContainsFunc(urls, func(u string) bool { _, ok := p.status[u]; return !ok })
}
