package ships

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

const (
	recoverResume      = "resume"
	recoverFresh       = "fresh"
	resumeFailedReason = "resume_failed"
)

// recovery is what the list offers a lost ship; nothing for one whose fence a relaunch could not rebuild.
func (s *Service) recovery(r moor.LaunchRecord, records []moor.LaunchRecord) string {
	switch {
	case s.fenced(r):
		return ""
	case s.resumeBlock(r, records) != "":
		return recoverFresh
	}
	// A rollout cannot appear while its ship is not running, and looking for one walks Codex's tree.
	key := r.Session + "\x00" + r.Conversation
	if _, missed := s.missedRollouts.Load(key); missed {
		return recoverFresh
	}
	if lerr := s.Launcher.CanResume(s.resumeRequest(r)); lerr != nil {
		if lerr.Cause == launcher.CauseNoConversation && r.Harness == "codex" { // the others are cheap to look for
			s.missedRollouts.Store(key, true)
		}
		return recoverFresh
	}
	return recoverResume
}

// fenced says the ship ran restricted, for an event or promoted. A record made from a running session does not know,
// but all three run in a checkout Admiral made.
func (s *Service) fenced(r moor.LaunchRecord) bool {
	if r.Restricted || r.Event || r.Promoted {
		return true
	}
	return slices.Contains(r.Unknown, "restricted") && strings.HasPrefix(resolved(r.Dir), resolved(filepath.Join(s.Launcher.Home, "checkouts"))+string(filepath.Separator))
}

// resumeBlock is why the record rules Resume out, whatever is on disk.
func (s *Service) resumeBlock(r moor.LaunchRecord, records []moor.LaunchRecord) string {
	switch {
	case r.OwnSession:
		return "its launch chose its own harness session"
	case r.ResumeFailed:
		return "an earlier Resume of it did not start"
	case r.Conversation == "":
		return "its record names no conversation"
	}
	for _, o := range records {
		_, resuming := s.relaunchingLost.Load(o.Session)
		if o.Session != r.Session && (o.LostAt.IsZero() || resuming) && o.Harness == r.Harness && o.Conversation == r.Conversation {
			return "ship " + o.Name + " has its conversation"
		}
	}
	return ""
}

// resumeRequest is the ship's own request again, from its record.
func (s *Service) resumeRequest(r moor.LaunchRecord) launcher.Request {
	return launcher.Request{Fleet: r.Fleet, Harness: r.Harness, Dir: cmpName(r.Dir, r.Checkout), Model: r.Model, Effort: r.Effort, ExtraArgs: r.ExtraArgs,
		Skill: launcher.Skill{Kind: r.Skill.Kind, Name: r.Skill.Name}, Text: r.LaunchText, Note: r.Note, Crew: r.Crew, Member: r.Member, MemberArgs: r.MemberArgs,
		Source: r.Source, OrderID: r.OrderID, OrderStation: r.OrderStation, LaunchingStation: r.LaunchingStation, LaunchingFleet: r.LaunchingFleet, SentByStation: r.SentByStation,
		Title: r.Title, URL: r.URL, Link: r.Link, Issues: r.Issues, Panel: r.Panel, PRs: r.PRs, LaunchPRs: r.LaunchPRs, Stack: r.Stack,
		Resources: r.Resources, Name: r.Name, Session: r.Session, Round: r.Round, Via: r.Via, FirstLaunched: cmpFirst(r.FirstLaunched, r.Launched),
		ChatKey: r.Chat, PromptKey: r.PromptKey, RoutineKey: r.Routine, CommitmentKey: r.Commitment,
		Autopilot: r.Autopilot, AutoMerge: r.AutoMerge, Scout: r.Scout, Drafting: r.Drafting, OnInstruction: r.OnInstruction,
		Context: r.Context, Words: r.WakeText, By: lostReason, FromEvent: r.FromEvent,
		ResumeConversation: r.Conversation, KeepShipFiles: true, InWorktree: r.Worktree, Prompt: resumeNote(r, s.Launcher.Pipe), Bare: true}
}

// resumeNote is what a ship that was at work is told; one that waited on the engineer gets no prompt.
func resumeNote(r moor.LaunchRecord, pipe bool) string {
	if r.Status == StatusNeedsYou && r.Skill.Kind != "commodore" {
		return ""
	}
	cause := "the Mac restarted or tmux stopped"
	if pipe {
		cause = "the computer restarted or the session host stopped"
	}
	note := "Admiral lost this session at " + r.LostAt.Local().Format("2006-01-02 15:04") +
		" (" + cause + ") and resumed it in the same conversation. Background tasks, Monitors and crew boats from before are gone."
	var boats []string
	for _, b := range r.CrewBoats {
		if b.Role != "" {
			boats = append(boats, b.Name+" ("+b.Role+")")
		} else {
			boats = append(boats, b.Name)
		}
	}
	if len(boats) > 0 {
		note += " Your crew boats were: " + strings.Join(boats, ", ") + "."
	}
	return note
}

func (s *Service) serveResume(w http.ResponseWriter, r *http.Request) {
	got, lerr := s.Resume(r.Context(), r.PathValue("session"))
	if lerr != nil {
		writeRefusal(w, r, lerr)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ship": got})
}

// Resume brings a lost ship back under its own name, in the conversation it had.
func (s *Service) Resume(ctx context.Context, session string) (Ship, *launcher.Error) {
	return s.restartLost(ctx, session, func(rec moor.LaunchRecord, records []moor.LaunchRecord) (lostStart, *launcher.Error) {
		refused := func(why string) *launcher.Error {
			return &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " cannot be resumed: " + why}
		}
		why := s.resumeBlock(rec, records)
		if s.fenced(rec) {
			why = "it ran restricted, for an event or promoted"
		}
		if why != "" {
			return lostStart{}, refused(why)
		}
		req := s.resumeRequest(rec)
		s.missedRollouts.Delete(session + "\x00" + rec.Conversation)
		if lerr := s.Launcher.CanResume(req); lerr != nil {
			return lostStart{}, s.resumeRefused(session, lerr)
		}
		out := lostStart{req: req}
		// Another Resume may have taken the conversation since the check above.
		out.before = func(string) error {
			if why := s.resumeBlock(rec, s.launchRecords()); why != "" {
				return refused(why)
			}
			return nil
		}
		out.started = func(got Ship) Ship {
			if req.Prompt == "" {
				s.stopResumed(rec)
				if sess, ok := s.find(session); ok {
					got = s.ship(sess)
				}
			}
			return got
		}
		return out, nil
	})
}

// lostStart is what a Resume and a Relaunch each do their own way.
type lostStart struct {
	req launcher.Request
	// before runs in the ship's directory under recordsMu, ahead of the harness.
	before  func(dir string) error
	started func(Ship) Ship
}

// restartLost starts a lost ship under its own name, one start of it at a time.
func (s *Service) restartLost(ctx context.Context, session string, plan func(moor.LaunchRecord, []moor.LaunchRecord) (lostStart, *launcher.Error)) (Ship, *launcher.Error) {
	if lerr := s.AwaitHost(ctx); lerr != nil {
		return Ship{}, lerr
	}
	if !s.startWaking(session) {
		return Ship{}, &launcher.Error{Status: http.StatusConflict, Msg: "a wake of ship " + session + " is already in progress", Wait: WaitInFlight}
	}
	defer s.endWaking(session)
	if !s.Host.StationKnown() {
		return Ship{}, &launcher.Error{Status: http.StatusServiceUnavailable, Msg: NotKnownMsg, Wait: WaitHost}
	}
	records := s.launchRecords()
	i := slices.IndexFunc(records, func(r moor.LaunchRecord) bool { return r.Session == session })
	if _, lost := s.lostRecord(session); i < 0 || !lost {
		return Ship{}, &launcher.Error{Status: http.StatusNotFound, Msg: "no lost ship " + session}
	}
	rec := records[i]
	start, lerr := plan(rec, records)
	if lerr != nil {
		return Ship{}, lerr
	}
	req := start.req
	req.WokenVia = viaOfCtx(ctx)
	// From here to the end of the launch a Dismiss is turned away, and no pass judges the new session.
	req.Before = func(dir string) error {
		s.recordsMu.Lock()
		defer s.recordsMu.Unlock()
		if r, ok := s.launchRecord(session); !ok || !r.LostAt.Equal(rec.LostAt) || s.forgetting[session] {
			return &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " was dismissed"}
		}
		if err := start.before(dir); err != nil {
			return err
		}
		s.relaunchingLost.Store(session, rec)
		return nil
	}
	defer s.relaunchingLost.Delete(session)
	if req.Autopilot {
		s.admitMu.Lock()
		defer s.admitMu.Unlock()
	}
	release, lerr := s.admit(req)
	if lerr != nil {
		return Ship{}, lerr
	}
	got, lerr := s.LaunchOrder(req)
	if lerr != nil {
		release()
		return Ship{}, s.resumeRefused(session, lerr)
	}
	s.releaseWhenListed(got.Session, release)
	if len(rec.Reviewing) > 0 {
		if err := s.setSessionOptions(context.Background(), got.Session, map[string]string{"reviewing": strings.Join(rec.Reviewing, ",")}); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its reviewed PRs cannot be saved on the session: %v\n", got.Session, err)
		}
	}
	got = start.started(got)
	s.broadcast()
	return got, nil
}

// resumeRefused leaves the ship lost, and offering only a fresh start once its conversation is known to be gone.
func (s *Service) resumeRefused(session string, lerr *launcher.Error) *launcher.Error {
	if lerr.Cause == launcher.CauseNoConversation {
		s.amendLaunch(session, func(r *moor.LaunchRecord) { r.ResumeFailed = true })
		s.broadcast()
	}
	return lerr
}

// keepResumed puts the lost ship's record on its new session; the rest of it stays what the launch before wrote.
func (s *Service) keepResumed(req launcher.Request, got *launcher.Launched) {
	s.amendLaunch(got.Session, func(r *moor.LaunchRecord) {
		r.Resuming, r.LostAt = r.LostAt, time.Time{}
		r.Socket, r.Launched = got.Socket, got.Options["launched"]
		r.Conversation = cmpName(got.Conversation, r.Conversation)
		r.Status, r.Reason, r.Ended, r.ResumeStopped = StatusUnderway, "", false, req.Prompt == ""
		if r.ResumeStopped {
			r.Status = StatusNeedsYou
		}
	})
}

// stopResumed shows a ship that got no prompt as waiting, unless its hooks have already said otherwise.
func (s *Service) stopResumed(rec moor.LaunchRecord) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reason := "idle"
	if rec.Reason == "stop" {
		reason = rec.Reason
	}
	pane, err := s.shipPane(ctx, rec.Session)
	if err == nil {
		err = s.Host.SetOptions(ctx, sessionhost.PaneTarget(pane), sessionhost.StateOptions(reason, true, "needs_you"))
	}
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: it cannot be shown as waiting: %v\n", rec.Session, err)
		return
	}
	s.mu.Lock()
	if tr := s.tracks[rec.Session]; tr != nil { // it was waiting before the loss: no new needs_you
		tr.tally.Status = StatusNeedsYou
	}
	s.mu.Unlock()
	_ = s.Host.Sync(ctx)
}

// resumeStarted says a hook of this launch has written, so the harness has its conversation.
func (s *Service) resumeStarted(ctx context.Context, sess sessionhost.Session, r moor.LaunchRecord) bool {
	if sess.Options[sessionhost.OptConversation] != "" || (sess.State != "" && !(r.ResumeStopped && sess.State == "needs_you")) {
		return true
	}
	if r.Harness != "codex" {
		return false
	}
	rollouts, err := s.readPaneOption(ctx, sessionhost.PaneID(sess.PaneID), "rollouts")
	return err == nil && rollouts != ""
}

// leftover says sess is a failed Resume's session that is not closed yet; the ship is already lost.
func leftover(r moor.LaunchRecord, sess sessionhost.Session) bool {
	return r.FailedExit != nil && !r.LostAt.IsZero() && sess.Options["launched"] == r.Launched
}

// unresumed says sess is a Resume that has not started, or failed and is yet to be closed: never the ship's end.
func (s *Service) unresumed(sess sessionhost.Session) bool {
	if _, ok := s.relaunchingLost.Load(sess.Name); ok {
		return true
	}
	r, ok := s.launchRecord(sess.Name)
	return ok && (!r.Resuming.IsZero() || leftover(r, sess))
}

// lostResume is the ship's record if its session is a Resume that has failed; one no pass has judged is judged first.
func (s *Service) lostResume(session string) (moor.LaunchRecord, bool) {
	sess, ok := s.find(session)
	if !ok || !s.unresumed(sess) {
		return moor.LaunchRecord{}, false
	}
	if sess.PaneDead {
		s.observe(context.Background())
	}
	return s.lostRecord(session)
}

// failedResumes is each Resume, by session, whose harness has exited without starting its conversation,
// and skip the sessions this pass must not take for ended.
func (s *Service) failedResumes(ctx context.Context, sessions []sessionhost.Session) (failed map[string]sessionhost.Session, skip map[string]bool) {
	failed, skip = map[string]sessionhost.Session{}, map[string]bool{}
	for _, sess := range sessions {
		if _, busy := s.relaunchingLost.Load(sess.Name); busy {
			skip[sess.Name] = true
		}
	}
	resuming := map[string]moor.LaunchRecord{}
	for _, r := range s.launchRecords() { // read after the busy check: a Resume done by then has stamped its record
		if !r.Resuming.IsZero() || r.FailedExit != nil {
			resuming[r.Session] = r
		}
	}
	for _, sess := range sessions {
		r, ok := resuming[sess.Name]
		if !ok || skip[sess.Name] {
			continue
		}
		if leftover(r, sess) || (!r.Resuming.IsZero() && sess.PaneDead && !s.resumeStarted(ctx, sess, r)) {
			failed[sess.Name], skip[sess.Name] = sess, true
		}
	}
	return failed, skip
}

// failResume ends a Resume whose harness exited before its conversation started: the ship is lost as it was.
// A session that will not die is tried again by the next pass.
func (s *Service) failResume(ctx context.Context, sess sessionhost.Session) {
	marked, closing := s.markResumeFailed(sess)
	if !closing {
		return
	}
	lock := s.closeLock(sess.Name)
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	default: // its holder is closing the session, and a later pass looks again
		if marked {
			s.broadcast()
		}
		return
	}
	err := s.closeFailedResume(ctx, sess)
	if err != nil && marked {
		fmt.Fprintf(s.log(), "admiral: ship %s: its failed Resume cannot be closed: %v\n", sess.Name, err)
	}
	if marked || err == nil {
		s.broadcast()
	}
}

// closeLock holds a value while a caller closes this ship's failed Resume.
func (s *Service) closeLock(session string) chan struct{} {
	lock, _ := s.closing.LoadOrStore(session, make(chan struct{}, 1))
	return lock.(chan struct{})
}

// lockClose waits for this ship's closeLock, so what the caller reads next is not halfway through another close.
func (s *Service) lockClose(ctx context.Context, session string) (unlock func(), err error) {
	lock := s.closeLock(session)
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// closeFailedResume is nil only once the view shows that sess no longer holds the name.
// It kills by pane id, which a live tmux server never reuses, so a late pass cannot reach a relaunched ship.
func (s *Service) closeFailedResume(ctx context.Context, sess sessionhost.Session) error {
	defer s.holdKill(sess.Name)()
	kill := func(t sessionhost.Target) (gone bool, err error) {
		err = s.Host.KillTarget(ctx, t)
		gone = errors.Is(err, sessionhost.ErrPaneGone) || errors.Is(err, sessionhost.ErrNoSession)
		if err != nil && !gone {
			return false, err
		}
		return gone, s.Host.SyncSocket(ctx, sess.Socket)
	}
	if sess.PaneID != "" {
		gone, err := kill(sessionhost.PaneTarget(sessionhost.PaneID(sess.PaneID)))
		if err != nil || !s.holdsName(sess) {
			return err
		}
		// Gone already, or unreadable: whatever holds the name may not be ours to kill, as launch stamps tell only seconds apart.
		if gone || slices.Contains(s.Host.Unreadable(), sess.Name) {
			return errors.New("a session still holds the ship's name, and it may not be the failed Resume's")
		}
		// Else a pane someone split off keeps the session, and its name, alive.
	}
	if _, err := kill(sessionhost.Target{Session: sess.Name, Socket: sess.Socket}); err != nil {
		return err
	}
	if s.holdsName(sess) {
		return errors.New("its session was closed and the view still shows the ship's name held")
	}
	return nil
}

// holdsName is whether the view shows sess's launch under its name, or cannot read the name's row.
func (s *Service) holdsName(sess sessionhost.Session) bool {
	if slices.Contains(s.Host.Unreadable(), sess.Name) {
		return true
	}
	live, ok := s.find(sess.Name)
	return ok && live.Options["launched"] == sess.Options["launched"]
}

// markResumeFailed puts the ship back to lost and logs it. closing says its session may be closed, which it may not
// until the mark is on disk.
func (s *Service) markResumeFailed(sess sessionhost.Session) (marked, closing bool) {
	s.recordsMu.Lock()
	r, ok := s.launchRecord(sess.Name)
	if ok && leftover(r, sess) {
		s.recordsMu.Unlock()
		return false, true
	}
	if !ok || r.Resuming.IsZero() || r.Launched != sess.Options["launched"] || s.forgetting[sess.Name] {
		s.recordsMu.Unlock()
		return false, false
	}
	code := sess.ExitStatus
	r.LostAt, r.Resuming, r.Ended = r.Resuming, time.Time{}, false
	r.ResumeFailed, r.ResumeStopped = true, false
	r.FailedExit, r.FailedAt = &code, time.Now().UTC().Truncate(time.Second)
	r.FailedSignal = sess.Signal
	err := s.saveLaunch(r)
	s.recordsMu.Unlock()
	if err != nil {
		return false, false
	}
	s.recordLoss(r)
	return true, true
}

// resumeFailedRecord is the `ended` of a failed Resume.
func resumeFailedRecord(r moor.LaunchRecord) outcomes.Record {
	return outcomes.Record{Ship: r.Session, Event: "ended", At: r.FailedAt,
		Fields: map[string]any{"reason": resumeFailedReason, "harness_exit": *r.FailedExit, "launched": r.Launched}}
}
