package ships

import (
	"context"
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
	case resumeBlock(r, records) != "" || s.Launcher.CanResume(s.resumeRequest(r)) != nil:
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
func resumeBlock(r moor.LaunchRecord, records []moor.LaunchRecord) string {
	switch {
	case r.OwnSession:
		return "its launch chose its own harness session"
	case r.ResumeFailed:
		return "an earlier Resume of it did not start"
	case r.Conversation == "":
		return "its record names no conversation"
	}
	for _, o := range records {
		if o.Session != r.Session && o.LostAt.IsZero() && o.Harness == r.Harness && o.Conversation == r.Conversation {
			return "ship " + o.Name + " has its conversation"
		}
	}
	return ""
}

// resumeRequest is the ship's own request again, from its record.
func (s *Service) resumeRequest(r moor.LaunchRecord) launcher.Request {
	return launcher.Request{Fleet: r.Fleet, Harness: r.Harness, Dir: cmpName(r.Dir, r.Checkout), Model: r.Model, Effort: r.Effort, ExtraArgs: r.ExtraArgs,
		Skill: launcher.Skill{Kind: r.Skill.Kind, Name: r.Skill.Name}, Text: r.LaunchText, Note: r.Note, Crew: r.Crew, Member: r.Member,
		Source: r.Source, OrderID: r.OrderID, OrderStation: r.OrderStation, LaunchingStation: r.LaunchingStation, LaunchingFleet: r.LaunchingFleet,
		Title: r.Title, URL: r.URL, Link: r.Link, Issues: r.Issues, Panel: r.Panel, PRs: r.PRs, LaunchPRs: r.LaunchPRs, Stack: r.Stack,
		Resources: r.Resources, Name: r.Name, Session: r.Session, Round: r.Round, Via: r.Via, FirstLaunched: cmpFirst(r.FirstLaunched, r.Launched),
		ChatKey: r.Chat, PromptKey: r.PromptKey, RoutineKey: r.Routine, CommitmentKey: r.Commitment,
		Autopilot: r.Autopilot, AutoMerge: r.AutoMerge, Scout: r.Scout, Drafting: r.Drafting, OnInstruction: r.OnInstruction,
		Context: r.Context, Words: r.WakeText, By: lostReason,
		ResumeConversation: r.Conversation, KeepShipFiles: true, InWorktree: r.Worktree, Prompt: resumeNote(r), Bare: true}
}

// resumeNote is what a ship that was at work is told; one that waited on the engineer gets no prompt.
func resumeNote(r moor.LaunchRecord) string {
	if r.Status == StatusNeedsYou && r.Skill.Kind != "commodore" {
		return ""
	}
	note := "Admiral lost this session at " + r.LostAt.Local().Format("2006-01-02 15:04") +
		" (the Mac restarted or tmux stopped) and resumed it in the same conversation. Background tasks, Monitors and crew boats from before are gone."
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
	why := resumeBlock(rec, records)
	if s.fenced(rec) {
		why = "it ran restricted, for an event or promoted"
	}
	if why != "" {
		return Ship{}, &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " cannot be resumed: " + why}
	}
	req := s.resumeRequest(rec)
	req.WokenVia = viaOfCtx(ctx)
	if lerr := s.Launcher.CanResume(req); lerr != nil {
		return Ship{}, s.resumeRefused(session, lerr)
	}
	// From here to the end of the launch a Dismiss is turned away, and no pass judges the new session.
	req.Before = func(string) error {
		s.recordsMu.Lock()
		defer s.recordsMu.Unlock()
		if r, ok := s.launchRecord(session); !ok || !r.LostAt.Equal(rec.LostAt) || s.forgetting[session] {
			return &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " was dismissed"}
		}
		s.relaunchingLost.Store(session, true)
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
	if req.Prompt == "" {
		s.stopResumed(rec)
		if sess, ok := s.find(session); ok {
			got = s.ship(sess)
		}
	}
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

// resumePending says a dead pane of the ship may be a failed Resume, so nothing else takes it for the ship's end.
func (s *Service) resumePending(session string) bool {
	if _, ok := s.relaunchingLost.Load(session); ok {
		return true
	}
	r, ok := s.launchRecord(session)
	return ok && !r.Resuming.IsZero()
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
		if !r.Resuming.IsZero() {
			resuming[r.Session] = r
		}
	}
	for _, sess := range sessions {
		if r, ok := resuming[sess.Name]; ok && !skip[sess.Name] && sess.PaneDead && !s.resumeStarted(ctx, sess, r) {
			failed[sess.Name], skip[sess.Name] = sess, true
		}
	}
	return failed, skip
}

// failResume ends a Resume whose harness exited before its conversation started: the ship is lost as it was.
func (s *Service) failResume(ctx context.Context, sess sessionhost.Session) {
	lost, ok := s.launchRecord(sess.Name)
	if !ok || lost.Resuming.IsZero() {
		return
	}
	code := sess.ExitStatus
	lost.LostAt, lost.Resuming, lost.Ended = lost.Resuming, time.Time{}, false
	lost.ResumeFailed, lost.FailedExit, lost.ResumeStopped = true, &code, false
	s.recordLoss(lost) // before the record says lost, so no one reads the loss ahead of its outcome
	s.amendLaunch(sess.Name, func(r *moor.LaunchRecord) { *r = lost })
	defer s.holdKill(sess.Name)()
	if err := s.Host.KillTarget(ctx, sessionhost.Target{Session: sess.Name, Socket: sess.Socket}); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its failed Resume cannot be closed: %v\n", sess.Name, err)
	}
	_ = s.Host.Sync(ctx)
	s.broadcast()
}

// resumeFailedRecord is the `ended` of a failed Resume.
func resumeFailedRecord(r moor.LaunchRecord) outcomes.Record {
	return outcomes.Record{Ship: r.Session, Event: "ended",
		Fields: map[string]any{"reason": resumeFailedReason, "harness_exit": *r.FailedExit, "launched": r.Launched}}
}
