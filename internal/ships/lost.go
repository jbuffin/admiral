package ships

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// A launch record outlives its tmux session, so a ship that loses the session stays listed as lost.

const lostReason = "lost"

// recordsUnknown is what a running session cannot say about its own launch.
var recordsUnknown = []string{"effort", "extra_args", "launch_text", "note", "context", "restricted", "event", "promoted",
	"crew", "member", "own_session", "by", "pr", "stack", "on_instruction", "wake_text", "layers"}

func (s *Service) launchRecords() []moor.LaunchRecord {
	recs, err := moor.ListLaunches(s.Launcher.Home)
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: the launch records cannot be read: %v\n", err)
	}
	for i := range recs {
		s.liveSwitch(&recs[i])
	}
	return recs
}

func (s *Service) launchRecord(session string) (moor.LaunchRecord, bool) {
	r, ok, err := moor.ReadLaunch(s.Launcher.Home, session)
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its launch record cannot be read: %v\n", session, err)
	}
	if ok {
		s.liveSwitch(&r)
	}
	return r, ok
}

// liveSwitch: the auto-merge switch changes after the launch, so State has its value, not the file.
func (s *Service) liveSwitch(r *moor.LaunchRecord) { r.AutoMerge = s.State.AutoMerge(r.Session) }

// saveLaunch logs a failing write once, until one succeeds. recordsMu is held.
func (s *Service) saveLaunch(r moor.LaunchRecord) error {
	err := moor.WriteLaunch(s.Launcher.Home, r)
	switch {
	case err == nil:
		delete(s.saveFailed, r.Session)
	case !s.saveFailed[r.Session]:
		if s.saveFailed == nil {
			s.saveFailed = map[string]bool{}
		}
		s.saveFailed[r.Session] = true
		fmt.Fprintf(s.log(), "admiral: ship %s: its launch record cannot be written: %v\n", r.Name, err)
	}
	return err
}

// amendLaunch changes the session's record, if it still has one, and writes it only when that changed it.
func (s *Service) amendLaunch(session string, change func(*moor.LaunchRecord)) {
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	r, ok := s.launchRecord(session)
	if !ok {
		return
	}
	next := r
	change(&next)
	if !reflect.DeepEqual(r, next) {
		_ = s.saveLaunch(next)
	}
}

func (s *Service) dropLaunch(session string) {
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	s.removeLaunch(session)
}

// removeLaunch: recordsMu is held.
func (s *Service) removeLaunch(session string) {
	if err := moor.RemoveLaunch(s.Launcher.Home, session); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its launch record cannot be removed: %v\n", session, err)
	}
	delete(s.saveFailed, session)
	s.keepDue.Store(true) // the record kept the ship's state, and no session event may follow
	if s.drops == nil {
		s.drops = map[string]int{}
	}
	s.drops[session]++
}

// setLaunchEnded says whether the record was already flagged.
func (s *Service) setLaunchEnded(session string, ended bool) (was bool) {
	s.amendLaunch(session, func(r *moor.LaunchRecord) { was, r.Ended = r.Ended, ended })
	return was
}

// sessionRecord is what a session's options say of its launch.
func sessionRecord(session string, o map[string]string) moor.Record {
	return moor.Record{Name: o["name"], Session: session, Fleet: o["fleet"], Harness: o["harness"], Model: o["model"],
		Skill: moor.Skill{Kind: o["skill-kind"], Name: o["skill"]}, Checkout: o["dir"],
		Source: o["source"], Panel: o["panel"], OrderID: o["order"], OrderStation: o["order_station"], LaunchingStation: o["launching-station"], LaunchingFleet: o["launching-fleet"], SentByStation: o["sent-by-station"],
		URL: o["url"], Issues: splitIssues(o["issues"]), Title: o["title"], Link: o["link"],
		Round: roundOf(o), Via: o["via"], Chat: o["chat"], Routine: o["routine"], Commitment: o["commitment"],
		Launched: o["launched"], FirstLaunched: firstLaunched(o), Resources: splitResources(o["resources"])}
}

// keepLaunch writes a launch's record from what was asked and what started, never from what the ship can rewrite.
func (s *Service) keepLaunch(req launcher.Request, got *launcher.Launched, layers []string) {
	r := moor.LaunchRecord{Record: sessionRecord(got.Session, got.Options), Dir: got.Options["dir"], Socket: got.Socket,
		Conversation: got.Conversation, Effort: req.Effort, ExtraArgs: req.ExtraArgs, LaunchText: req.Text, Note: req.Note,
		Autopilot: req.Autopilot, Scout: req.Scout, Context: req.Context, Crew: req.Crew, Member: req.Member, MemberArgs: got.MemberArgs, Drafting: req.Drafting,
		Restricted: got.Restricted, Event: got.Event, Promoted: got.Promoted, OwnSession: got.OwnSession,
		PromptKey: req.PromptKey, LaunchPRs: req.LaunchPRs, By: req.By, PR: req.PR, OnInstruction: req.OnInstruction,
		Stack:    req.Stack || isStackOrder(got.Options["order"]), // a wake asks for no stack, though its order is one
		WakeText: req.Words, Layers: layers, Worktree: launcher.HasWorktree(s.Launcher.Home, got.Session),
		Handed: req.Handed, Wake: req.Wake, FromEvent: req.FromEvent}
	r.PRs, r.AutoMerge = req.PRs, req.AutoMerge
	// A relaunch that ends before its first hook is lost again, as a Resume is.
	r.Resuming = req.RelaunchOf
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	_ = s.saveLaunch(r)
}

// checkLaunches is one pass over the records; it says a ship changed.
func (s *Service) checkLaunches(ctx context.Context) bool {
	_, lost := s.Host.Snapshot()
	// Sockets not to ask again this pass: a hung server would stall every ship on it in turn.
	skip := map[string]bool{}
	maps.Copy(skip, lost)
	s.updateLaunches(ctx, skip)
	return s.detectLost(ctx, skip)
}

// backfillLaunch records a running ship from its session options, unless it has a record or is moving.
func (s *Service) backfillLaunch(ctx context.Context, sess sessionhost.Session, skip map[string]bool) {
	o := sess.Options
	if o["name"] == "" || sess.PaneDead || o[sessionhost.OptEnded] != "" || skip[sess.Socket] || s.moving(sess.Name) {
		return
	}
	if _, moored := s.mooredRecord(sess.Name); moored {
		return
	}
	s.recordsMu.Lock()
	drops := s.drops[sess.Name]
	s.recordsMu.Unlock()
	// A killed ship's row outlives its record until the host reads the kill.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if live, err := s.Launcher.OpsOn(sess.Socket).HasSession(ctx, sess.Name); err != nil || !live {
		skip[sess.Socket] = err != nil
		return
	}
	r := moor.LaunchRecord{Record: sessionRecord(sess.Name, o), Dir: o["dir"], Socket: sess.Socket,
		Autopilot: o[sessionhost.OptAutopilot] != "", Scout: o["scout"] != "", Drafting: o["drafting"] != "",
		PromptKey: o["prompt-key"], Unknown: slices.Clone(recordsUnknown),
		Worktree: launcher.HasWorktree(s.Launcher.Home, sess.Name)}
	r.PRs, r.LaunchPRs, r.AutoMerge = splitResources(o["prs"]), splitResources(o["launch-prs"]), s.State.AutoMerge(sess.Name)
	if _, _, id, ok := s.conversationBinding(sess, o["harness"]); ok {
		r.Conversation = id
	}
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	if _, ok := s.launchRecord(sess.Name); !ok && s.drops[sess.Name] == drops && !s.moving(sess.Name) {
		_ = s.saveLaunch(r)
	}
}

// updateLaunches copies what a running ship changes onto its record.
func (s *Service) updateLaunches(ctx context.Context, skip map[string]bool) {
	now := time.Now()
	sessions, _ := s.Host.Snapshot()
	records := s.launchRecords()
	s.forgetStartedIDs(sessions)
	recorded := map[string]int{}
	for i, r := range records {
		recorded[r.Session] = i
	}
	for _, sess := range sessions {
		if !sess.IsShip() {
			continue
		}
		i, ok := recorded[sess.Name]
		if !ok {
			s.backfillLaunch(ctx, sess, skip)
			continue
		}
		if _, resuming := s.relaunchingLost.Load(sess.Name); resuming || s.isKilling(sess.Name) || leftover(records[i], sess) {
			continue
		}
		started := !records[i].Resuming.IsZero() && s.resumeStarted(ctx, sess, records[i])
		if !records[i].Resuming.IsZero() && !started && sess.PaneDead {
			continue
		}
		o, state, reason := sess.Options, status(sess, now), ""
		if state == StatusNeedsYou {
			reason = reasonOf(sess)
		}
		conversation := ""
		if o["harness"] == "codex" {
			_, _, conversation, _ = s.conversationBinding(sess, "codex")
		} else if conversation = s.followedConversation(sess, records[i], records, sessions); conversation != "" {
			records[i].Conversation = conversation // a later ship in this pass must see it held
		}
		s.amendLaunch(sess.Name, func(r *moor.LaunchRecord) {
			if r.Launched != o["launched"] || leftover(*r, sess) { // a newer launch, or a Resume that failed since the pass read it
				return
			}
			r.Status, r.Reason, r.Ended, r.LostAt = state, reason, sess.PaneDead, time.Time{}
			r.Title, r.Link = o["title"], o["link"]
			r.PRs, r.Reviewing = splitResources(o["prs"]), splitResources(o["reviewing"]) // what it carries by now, for a Resume
			boats := slices.Clone(r.CrewBoats)
			if started { // the boats of before the loss are gone once the ship has had its note
				r.Resuming, r.ResumeStopped, boats = time.Time{}, false, nil
			}
			for _, c := range sess.Crew { // a ship has one boat of a name at a time, so a name is listed once
				b := moor.Boat{Name: c.Name, Role: c.Role}
				if i := slices.IndexFunc(boats, func(old moor.Boat) bool { return old.Name == b.Name }); i >= 0 {
					boats[i] = b
				} else {
					boats = append(boats, b)
				}
			}
			r.CrewBoats = boats
			if conversation != "" {
				r.Conversation = conversation
			}
		})
	}
}

// moving says Admiral is between sessions with the ship, so a missing one means nothing.
func (s *Service) moving(session string) bool {
	if _, ok := s.hands.Load(session); ok {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.unseen[session]
	unseen := ok && time.Since(at) < listedWithin
	tr := s.tracks[session]
	return s.launching > 0 || unseen || s.waking[session] || s.relaunching[session] || s.settling[session] ||
		s.killing[session] > 0 || (tr != nil && tr.end != nil)
}

// holdKill keeps a ship Admiral is killing from reading as lost, until the returned func.
func (s *Service) holdKill(session string) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killing == nil {
		s.killing = map[string]int{}
	}
	s.killing[session]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.killing[session]--; s.killing[session] == 0 {
			delete(s.killing, session)
		}
	}
}

func (s *Service) isKilling(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.killing[session] > 0
}

// listedSessions is every session the host lists, readable or not, and the servers it has lost.
func (s *Service) listedSessions() (listed, lost map[string]bool) {
	rows, lost := s.Host.Snapshot()
	listed = map[string]bool{}
	for _, sess := range rows {
		listed[sess.Name] = true
	}
	for _, name := range s.Host.Unreadable() {
		listed[name] = true
	}
	return listed, lost
}

// serverRead says the record's tmux server has been read; a socket that is no longer its fleet's waits for them all.
func (s *Service) serverRead(r moor.LaunchRecord) bool {
	if sock, err := s.Launcher.FleetServer(r.Fleet); err == nil && sock == r.Socket {
		return s.Host.ReadFor(r.Fleet)
	}
	return s.Host.ReadAll()
}

// Started is closed once Run has listed the ships, the ones lost while Admiral was down included.
func (s *Service) Started() <-chan struct{} { return s.startedCh() }

func (s *Service) startedCh() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started == nil {
		s.started = make(chan struct{})
	}
	return s.started
}

// detectLost marks each recorded ship whose session is gone though its server can be read, and says it changed one.
func (s *Service) detectLost(ctx context.Context, skip map[string]bool) (changed bool) {
	// A server can be lost since skip was made, and the rows read here no longer hold its ships.
	listed, lost := s.listedSessions()
	maps.Copy(skip, lost)
	for _, r := range s.launchRecords() {
		if !r.LostAt.IsZero() {
			s.logLossAgain(r)
			continue
		}
		if r.Socket == "" || listed[r.Session] || skip[r.Socket] || s.moving(r.Session) || !s.serverRead(r) {
			continue
		}
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		has, err := s.Launcher.OpsOn(r.Socket).HasSession(check, r.Session)
		cancel()
		skip[r.Socket] = err != nil
		if err != nil || has {
			continue
		}
		changed = s.lose(r) || changed
	}
	return changed
}

// loseStopped brings back, as lost, a ship Admiral stopped to start again and could not.
func (s *Service) loseStopped(r moor.LaunchRecord) {
	s.recordsMu.Lock()
	r.LostAt = time.Now().UTC().Truncate(time.Second)
	r.Resuming, r.ResumeStopped, r.FailedExit = time.Time{}, false, nil
	err := s.saveLaunch(r)
	s.recordsMu.Unlock()
	if err == nil {
		s.recordLoss(r)
		s.broadcast()
	}
}

// lose takes a ship whose session went: an ended or moored one just goes, any other is now lost.
func (s *Service) lose(seen moor.LaunchRecord) bool {
	if _, moored := s.mooredRecord(seen.Session); moored {
		s.dropLaunch(seen.Session)
		return true
	}
	s.recordsMu.Lock()
	r, ok := s.launchRecord(seen.Session)
	if !ok || r.Launched != seen.Launched || !r.LostAt.IsZero() || s.moving(r.Session) {
		s.recordsMu.Unlock()
		return false
	}
	if r.Ended {
		s.recordsMu.Unlock()
		return s.forgetLost(r)
	}
	// Whole seconds, as the log writes them, so a restart can tell the line is there.
	r.LostAt = time.Now().UTC().Truncate(time.Second)
	r.Resuming, r.ResumeStopped, r.FailedExit = time.Time{}, false, nil
	err := s.saveLaunch(r)
	s.recordsMu.Unlock()
	if err != nil { // logged only once the mark is on disk, or the next pass would log it again
		return false
	}
	s.recordLoss(r)
	return true
}

// recordLoss is the loss's `ended`: nothing exited, so it has no exit code, signal or result.
func (s *Service) recordLoss(r moor.LaunchRecord) {
	end := outcomes.Record{Ship: r.Session, Event: "ended", At: r.LostAt,
		Fields: map[string]any{"reason": lostReason, "launched": r.Launched}}
	if r.FailedExit != nil {
		end = resumeFailedRecord(r)
	}
	s.record(end, func(err error) {
		if err != nil { // no lock: a dropped record calls this on the caller's goroutine
			s.unlogged.Store(r.Session, true)
		}
	})
}

// logLossAgain writes an `ended` that failed to write, unless the log turns out to have it.
func (s *Service) logLossAgain(r moor.LaunchRecord) {
	if _, failed := s.unlogged.LoadAndDelete(r.Session); failed && !r.LostAt.IsZero() && !s.lossLogged(r) {
		s.recordLoss(r)
	}
}

func (s *Service) lossLogged(r moor.LaunchRecord) bool {
	at, month := r.LostAt.UTC().Format(time.RFC3339), r.LostAt
	if r.FailedExit != nil {
		month = r.FailedAt
	}
	return s.Outcomes != nil && s.Outcomes.Logged(month, func(l map[string]any) bool {
		if r.FailedExit != nil {
			return l["ship"] == r.Session && l["reason"] == resumeFailedReason && l["launched"] == r.Launched
		}
		return l["ship"] == r.Session && l["event"] == "ended" && l["reason"] == lostReason && l["launched"] == r.Launched && l["ts"] == at
	})
}

// repairLost logs the losses a stop of Admiral cut off between the mark and the log.
func (s *Service) repairLost() {
	for _, r := range s.launchRecords() {
		if !r.LostAt.IsZero() && !s.lossLogged(r) {
			s.recordLoss(r)
		}
	}
}

// forgetLost frees what a ship with no session still holds: its files, its name and its following. One caller does it
// for a launch; false means another has, or the name is a newer launch's.
func (s *Service) forgetLost(r moor.LaunchRecord) bool {
	s.recordsMu.Lock()
	cur, ok := s.launchRecord(r.Session)
	if _, resuming := s.relaunchingLost.Load(r.Session); resuming || !ok || cur.Launched != r.Launched || s.forgetting[r.Session] {
		s.recordsMu.Unlock()
		return false
	}
	if s.forgetting == nil {
		s.forgetting = map[string]bool{}
	}
	s.forgetting[r.Session] = true
	s.recordsMu.Unlock()
	s.logLossAgain(r) // before the record goes, and before a `dismissed`
	s.undeliverMessages(r.Session)
	// Before the record goes, which is what keeps the name from a new launch.
	if home, err := filepath.Abs(s.Launcher.Home); err == nil {
		if _, kept := s.State.KeptInbox(r.Session); !kept {
			launcher.RemoveShipFiles(home, r.Session)
		}
	}
	s.removeWake(r.Name)
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	delete(s.forgetting, r.Session)
	if cur, ok := s.launchRecord(r.Session); ok && cur.Launched == r.Launched {
		s.removeLaunch(r.Session)
	}
	return true
}

// lostRecord is the lost ship with this session.
func (s *Service) lostRecord(session string) (moor.LaunchRecord, bool) {
	r, ok := s.launchRecord(session)
	if !ok || r.LostAt.IsZero() {
		return moor.LaunchRecord{}, false
	}
	if sess, live := s.find(session); live && !leftover(r, sess) {
		return moor.LaunchRecord{}, false
	}
	if _, moored := s.mooredRecord(session); moored {
		return moor.LaunchRecord{}, false
	}
	return r, true
}

func (s *Service) dismissLost(w http.ResponseWriter, r *http.Request, rec moor.LaunchRecord) {
	// Not the request's context: a client that hangs up must not abandon the write.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unlock, err := s.lockClose(ctx, rec.Session)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the session of its failed Resume is being closed. Try again")
		return
	}
	defer unlock()
	if sess, live := s.find(rec.Session); live && leftover(rec, sess) { // a failed Resume's session goes first, or the ship is kept
		defer s.holdKill(rec.Session)() // until the record is gone
		if err := s.closeFailedResume(ctx, sess); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if !s.forgetLost(rec) {
		writeError(w, http.StatusNotFound, "ship "+rec.Session+" not found")
		return
	}
	s.record(outcomes.Record{Ship: rec.Session, Event: "dismissed", Fields: withVia(nil, viaOf(r))}, nil)
	_ = s.Host.Sync(ctx)
	s.keep()
	s.broadcast()
	s.tellEnded(rec.Session, "")
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": rec.Session})
}

// Known is the ship with this session, live or lost. A lost one has no Recover: that takes every record to work out.
func (s *Service) Known(session string) (Ship, bool) {
	if sh, ok := s.Get(session); ok {
		return sh, true
	}
	r, ok := s.launchRecord(session)
	if !ok {
		return Ship{}, false
	}
	lost := s.lostShips(nil, []moor.LaunchRecord{r}) // which keeps the ship while a Resume is replacing its record
	if len(lost) == 0 {
		return Ship{}, false
	}
	lost[0].Recover = ""
	return lost[0], true
}

// lostShips lists the lost ships that no session or mooring lists.
func (s *Service) lostShips(live map[string]bool, records []moor.LaunchRecord) []Ship {
	listed := maps.Clone(live)
	var out []Ship
	cfg := s.Launcher.Config()
	for _, r := range records {
		// A Resume or Relaunch replaces the record before the host lists its session.
		if v, ok := s.relaunchingLost.Load(r.Session); ok {
			if before, ok := v.(moor.LaunchRecord); ok {
				r = before
			}
		}
		if _, moored := s.mooredRecord(r.Session); moored || listed[r.Session] || r.LostAt.IsZero() {
			continue
		}
		sh := Ship{Session: r.Session, Name: r.Name, Fleet: r.Fleet, Harness: r.Harness, Dir: r.Checkout,
			Repo: filepath.Base(r.Checkout), Status: StatusLost, LostAt: r.LostAt.UTC().Format(time.RFC3339),
			Station: s.StationID, Source: r.Source, Panel: r.Panel, OrderID: r.OrderID, OrderStation: r.OrderStation, LaunchingStation: r.LaunchingStation, LaunchingFleet: r.LaunchingFleet, SentByStation: r.SentByStation,
			URL: r.URL, Issues: r.Issues, Title: r.Title, Link: r.Link, Titled: true, Via: r.Via, Chat: r.Chat, Routine: r.Routine, Commitment: r.Commitment, Scout: r.Scout, PromptKey: r.PromptKey,
			Round: r.Round, Launched: r.Launched, FirstLaunched: cmpFirst(r.FirstLaunched, r.Launched), SkillKind: r.Skill.Kind, AutoMerge: r.AutoMerge,
			Crew: []CrewBoat{}, Subagents: []sessionhost.Subagent{}, Agents: []sessionhost.Subagent{}}
		sh.Worktree, _ = launcher.WorktreeOf(s.Launcher.Home, r.Session)
		sh.OriginRepo = s.originRepo(CheckoutOf(sh))
		if f, ok := cfg.Fleet(r.Fleet); ok {
			sh.FleetName, sh.FleetColor = f.Name, f.Color
		}
		if r.Skill.Name != "" {
			name := r.Skill.Name
			sh.Skill = &name
		}
		if p, ok := s.State.Position(r.Session); ok {
			sh.Position = &p
		}
		sh.Recover = s.recovery(r, records)
		// A refusal sets the record's ResumeFailed too, and there no harness ran.
		sh.ResumeFailed, sh.FailedExit = r.FailedExit != nil, r.FailedExit
		if r.FailedSignal != "" {
			sh.FailedExit = nil
		}
		out = append(out, sh)
	}
	return out
}
