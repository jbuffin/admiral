package ships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

// Wait texts are what a moored ship shows while a refusal that a later poll can clear holds its round back.
const (
	WaitCap      = "Waiting for room under the cap"
	WaitHost     = "Waiting for Admiral's terminal host"
	WaitInFlight = "Waiting for the current wake to finish"
)

// undoFunc puts back what a launch hook wrote, when the launch fails after the hook ran.
type undoFunc func()

// Wake relaunches a moored ship by hand, with the engineer's optional text after its resume text. A record with no
// resume text wakes bare: the text alone is the prompt, and with none the harness starts idle, waiting for a message.
// Like a hand launch it counts toward the cap and is never blocked by it.
func (s *Service) Wake(ctx context.Context, session, text string) (Ship, *launcher.Error) {
	if lerr := s.AwaitHost(ctx); lerr != nil {
		return Ship{}, lerr
	}
	t := strings.TrimSpace(text)
	start := 0 // where t begins in the prompt
	prompt := func(rec moor.Record, doc string) string {
		p := t
		if moor.ValidResume(rec.Resume) {
			p = rec.Resume
			if t != "" {
				p += " " + t
				start = len(rec.Resume) + 1
			}
		}
		if p == "" {
			return doc + "\n" + wakeWaitLine
		}
		return p + s.wakePRsSection(rec) + "\n\n" + doc
	}
	opts := wakeOpts{noResume: true, bare: true, handPrompt: prompt, words: t}
	via := viaOfCtx(ctx)
	if via != "" && t != "" {
		opts.botSent = func(given string) conversation.Sent {
			sent := conversation.NewSent(given, start, start+len(t))
			sent.Wake = true
			return sent
		}
	}
	return s.wakeWith(opts, session, nil, "hand", "", via, s.handRoundStart)
}

// FeedbackRound relaunches a moored ship, unattended, for the feedback on one of its PRs. The text reaches
// the ship only as a file in its checkout; at the cap or on a harness with no guard it is refused. next is the
// wake state the round starts from: it is saved once the launch is certain to be tried, and put back if the launch fails.
func (s *Service) FeedbackRound(ctx context.Context, session, pr, feedback string, next moor.WakeState) (Ship, *launcher.Error) {
	return s.feedbackRound(session, pr, feedback, nil, next)
}

// feedbackRound is FeedbackRound for a decision made from the wake state was: if the stored state has changed
// by the time the launch is certain, the round is refused and the next poll decides again from the new one.
func (s *Service) feedbackRound(session, pr, feedback string, was *moor.WakeState, next moor.WakeState) (Ship, *launcher.Error) {
	prompt := func(rec moor.Record) string {
		return answerPrompt(rec, pr)
	}
	return s.wake(session, prompt, "feedback", pr, "", s.decidedHook(feedback, was, next))
}

// decidedHook is the launch hook of a round decided ahead of the launch.
func (s *Service) decidedHook(feedback string, was *moor.WakeState, next moor.WakeState) func(moor.Record, string) (undoFunc, error) {
	return s.roundHook(func(rec moor.Record, cur moor.WakeState) (moor.WakeState, string, *launcher.Error) {
		if was != nil && !sameWake(cur, *was) {
			return moor.WakeState{}, "", &launcher.Error{Status: http.StatusConflict, Msg: "the ship's wake state changed since the round was decided", Wait: WaitInFlight}
		}
		return next, feedback, nil
	})
}

// roundHook is the launch hook of a feedback round: it saves the state change gives with the round's feedback text, then writes the
// text into the checkout. A refused change or a failed write refuses the wake, and a failed write puts the state back.
func (s *Service) roundHook(change func(rec moor.Record, cur moor.WakeState) (moor.WakeState, string, *launcher.Error)) func(moor.Record, string) (undoFunc, error) {
	return func(rec moor.Record, dir string) (undoFunc, error) {
		var feedback string
		undo, err := s.saveWake(rec.Name, func(cur moor.WakeState) (moor.WakeState, *launcher.Error) {
			next, text, lerr := change(rec, cur)
			feedback = text
			return next, lerr
		})
		if err != nil {
			return nil, err
		}
		if feedback == "" {
			return undo, nil
		}
		if _, err := moor.WriteFeedback(dir, rec.Round+1, feedback); err != nil {
			undo()
			return nil, err
		}
		return undo, nil
	}
}

// handRoundStart is the hand wake's hook: it opens the round's window, and gives a PR with no cursor the old
// mooring as its boundary, so feedback that queues during the round survives the next mooring. A wake state
// that cannot be read or saved costs the round its window and never blocks the wake.
func (s *Service) handRoundStart(rec moor.Record, _ string) (undoFunc, error) {
	now := time.Now().UTC()
	undo, err := s.saveWake(rec.Name, func(cur moor.WakeState) (moor.WakeState, *launcher.Error) {
		out := cur
		out.PRs = map[string]moor.PRWake{}
		for k, v := range cur.PRs {
			out.PRs[k] = v
		}
		for _, pr := range rec.PRs {
			ps := out.PRs[pr]
			if ps.Cursor.At.IsZero() {
				ps.Cursor = moor.Cursor{At: rec.MooredAt}
			}
			ps.RoundStart = now
			out.PRs[pr] = ps
		}
		return out, nil
	})
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: waking by hand without a round window: %v\n", rec.Name, err)
		return nil, nil
	}
	return undo, nil
}

// saveWake replaces a ship's wake state with change of the stored one, under wakeMu, and returns what puts the old one back.
// change refuses by returning an error, and then nothing is written.
func (s *Service) saveWake(name string, change func(moor.WakeState) (moor.WakeState, *launcher.Error)) (undoFunc, error) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	prev, err := moor.ReadWake(s.Launcher.Home, name)
	if err != nil {
		return nil, &launcher.Error{Status: http.StatusInternalServerError, Msg: "the ship's wake state cannot be read"}
	}
	next, lerr := change(prev)
	if lerr != nil {
		return nil, lerr
	}
	if err := moor.WriteWake(s.Launcher.Home, name, next); err != nil {
		return nil, &launcher.Error{Status: http.StatusInternalServerError, Msg: "the ship's wake state cannot be saved"}
	}
	return func() {
		s.wakeMu.Lock()
		defer s.wakeMu.Unlock()
		var err error
		if len(prev.PRs) == 0 {
			err = moor.RemoveWake(s.Launcher.Home, name)
		} else {
			err = moor.WriteWake(s.Launcher.Home, name, prev)
		}
		if err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its wake state cannot be put back after the failed wake: %v\n", name, err)
		}
	}, nil
}

// removeWake deletes a ship's wake state under wakeMu, so it cannot interleave with a save.
func (s *Service) removeWake(name string) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if err := moor.RemoveWake(s.Launcher.Home, name); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its wake state cannot be removed: %v\n", name, err)
	}
	if err := moor.RemoveRounds(s.Launcher.Home, name); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its round history cannot be removed: %v\n", name, err)
	}
	if err := inbox.RemoveWakeProposals(s.Launcher.Home, name); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its wake proposals cannot be removed: %v\n", name, err)
	}
}

// wake is the one relaunch: a moored ship's session is recreated under its name with its record's fleet,
// harness, model, skill, checkout and resources, and the record then hands over to tmux.
func (s *Service) wake(session string, prompt func(moor.Record) string, by, pr, wokenVia string, beforeLaunch func(rec moor.Record, dir string) (undoFunc, error)) (Ship, *launcher.Error) {
	return s.wakeWith(wakeOpts{}, session, prompt, by, pr, wokenVia, beforeLaunch)
}

// wakeOpts changes wake for a hand wake, a Re-review or a round with no resume text: it checks the record wake read before any side effect, and needs no resume text.
type wakeOpts struct {
	check    func(moor.Record) *launcher.Error
	noResume bool
	bare     bool   // a record with no resume text launches with the prompt as given, even an empty one
	text     string // the launch text: the launcher builds the prompt from it and the resolved skill
	words    string // what was typed to the wake, kept in the launch record
	stack    string // the stack an Answer all reviews wake starts its run on, kept in the launch record
	// handPrompt carries the ship-context document in a prompt no skill parses; a parsed one gets it through the hook instead.
	handPrompt func(rec moor.Record, doc string) string
	// botSent says where AdmiralBot's words are in the prompt the harness is given.
	botSent func(given string) conversation.Sent
}

func (s *Service) wakeWith(opts wakeOpts, session string, prompt func(moor.Record) string, by, pr, wokenVia string, beforeLaunch func(rec moor.Record, dir string) (undoFunc, error)) (Ship, *launcher.Error) {
	if lerr := s.Launcher.Outdated(context.Background()); lerr != nil {
		return Ship{}, lerr
	}
	if !s.startWaking(session) {
		return Ship{}, &launcher.Error{Status: http.StatusConflict, Msg: "a wake of ship " + session + " is already in progress", Wait: WaitInFlight}
	}
	defer s.endWaking(session)
	rec, lerr := s.wakeable(session, !opts.noResume)
	if lerr != nil {
		return Ship{}, lerr
	}
	if opts.check != nil {
		if lerr := opts.check(rec); lerr != nil {
			return Ship{}, lerr
		}
	}
	if reason := s.commodoreReason(rec.Fleet, rec.Harness, rec.Checkout, rec.Skill.Kind, rec.Skill.Name, resumeCommand(rec.Resume), commodore.RefusalFor); reason != "" {
		return Ship{}, &launcher.Error{Status: http.StatusConflict, Msg: reason}
	}
	if (by == "feedback" || by == "proposal") && !slices.Contains(rec.PRs, pr) {
		return Ship{}, &launcher.Error{Status: http.StatusBadRequest, Msg: "ship " + session + " carries no PR " + pr}
	}
	if !s.Host.StationKnown() {
		return Ship{}, &launcher.Error{Status: http.StatusServiceUnavailable, Msg: NotKnownMsg, Wait: WaitHost}
	}
	round := rec.Round + 1
	doc, orderText, haveOrder, shipCopy := s.wakeContext(rec, round)
	var promptText string
	if opts.handPrompt != nil {
		promptText = opts.handPrompt(rec, doc)
	} else {
		promptText = prompt(rec)
	}
	// A ship that doesn't lead Commodore can still be woken with text that starts it.
	if reason := s.commodoreReason(rec.Fleet, rec.Harness, rec.Checkout, "", "", promptText, commodore.RefusalFor); reason != "" {
		return Ship{}, &launcher.Error{Status: http.StatusConflict, Msg: reason}
	}
	req := launcher.Request{Fleet: rec.Fleet, Harness: rec.Harness, Dir: rec.Checkout, Model: rec.Model,
		Skill: launcher.Skill{Kind: rec.Skill.Kind, Name: rec.Skill.Name}, Source: rec.Source, OrderID: rec.OrderID, OrderStation: rec.OrderStation, LaunchingStation: rec.LaunchingStation, LaunchingFleet: rec.LaunchingFleet, SentByStation: rec.SentByStation,
		Title: rec.Title, URL: rec.URL, Link: rec.Link, Issues: rec.Issues, Panel: rec.Panel, Resources: rec.Resources, PRs: rec.PRs,
		Name: rec.Name, Session: rec.Session, Round: round, Prompt: promptText, Context: doc, Bare: opts.bare && !moor.ValidResume(rec.Resume), Text: opts.text, Words: opts.words, Autopilot: by == "feedback" || by == "proposal", Unattended: by == "feedback", By: by, PR: pr, WokenVia: wokenVia, Via: rec.Via, FirstLaunched: cmpFirst(rec.FirstLaunched, rec.Launched), ChatKey: rec.Chat, RoutineKey: rec.Routine, CommitmentKey: rec.Commitment, AutoMerge: rec.AutoMerge}
	req.Wake = wakeLaunch(rec.Resume, opts.stack, promptText, doc)
	var undo undoFunc
	// The launcher runs this after the name is held, just before the session is made: a Dismiss or a merged PR that
	// ended the mooring while this wake waited wins, and from here on an ending loses to the wake.
	req.Before = func(dir string) error {
		if !s.commitWake(rec) {
			return &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " was ended while it waited to be woken"}
		}
		if beforeLaunch != nil {
			u, err := beforeLaunch(rec, dir)
			if err != nil {
				s.uncommitWake(session)
				var le *launcher.Error
				if errors.As(err, &le) {
					return le
				}
				return &launcher.Error{Status: http.StatusInternalServerError, Msg: "the feedback cannot be written into the ship's checkout"}
			}
			undo = u
		}
		// After the hook, so a round it refuses leaves no file behind.
		if err := writeOrderCopy(dir, orderText, haveOrder); err != nil {
			if undo != nil {
				undo()
			}
			s.uncommitWake(session)
			return err
		}
		// The launch clears the report and inbox right after this hook, so the copies are the ship's only way to read them.
		if err := moor.WriteShipCopy(dir, shipCopy); err != nil {
			if undo != nil {
				undo()
			}
			s.uncommitWake(session)
			return &launcher.Error{Status: http.StatusInternalServerError, Msg: "the ship's last report and inbox cannot be copied into its checkout"}
		}
		return nil
	}
	defer s.uncommitWake(session)
	if req.Autopilot {
		s.admitMu.Lock()
		defer s.admitMu.Unlock()
	}
	release, lerr := s.admit(req)
	if lerr != nil {
		return Ship{}, lerr
	}
	if opts.botSent != nil {
		sent := opts.botSent(strings.TrimSpace(promptText))
		req.BotSent = &sent
		s.holdBotSend(rec.Session, sent)
	}
	got, lerr := s.LaunchOrder(req)
	if lerr != nil {
		if req.BotSent != nil {
			s.dropBotSend(rec.Session, *req.BotSent)
		}
		release()
		if undo != nil {
			undo()
		}
		return Ship{}, lerr
	}
	s.releaseWhenListed(got.Session, release)
	if kept := s.dropMoored(session, got.Launched); len(kept) > 0 {
		if err := s.setSessionOptions(context.Background(), got.Session, map[string]string{"reviewing": strings.Join(kept, ",")}); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its reviewed PRs cannot be saved on the session: %v\n", got.Session, err)
		}
		s.amendLaunch(got.Session, func(r *moor.LaunchRecord) { r.Reviewing = kept })
	}
	s.broadcast()
	return got, nil
}

// commitWake says the record is still the one the wake read, and from then on endMoored leaves it to the wake.
func (s *Service) commitWake(rec moor.Record) bool {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	if !s.stillMoored(rec) {
		return false
	}
	if s.committed == nil {
		s.committed = map[string]bool{}
	}
	s.committed[rec.Session] = true
	return true
}

func (s *Service) uncommitWake(session string) {
	s.mooredMu.Lock()
	delete(s.committed, session)
	s.mooredMu.Unlock()
}

// wakeable is the record of a ship that can be woken: 404 when it has none and is not live, 409 for a live
// ship or, when needResume, a record with no resume text to prompt with.
func (s *Service) wakeable(session string, needResume bool) (moor.Record, *launcher.Error) {
	s.mooredMu.Lock()
	s.loadMoored()
	var rec moor.Record
	found := false
	for _, r := range s.moored {
		if r.Session == session {
			rec, found = r, true
		}
	}
	s.mooredMu.Unlock()
	sess, live, err := s.findOne(session)
	if err != nil {
		return rec, &launcher.Error{Status: http.StatusConflict, Msg: err.Error()}
	}
	switch {
	case live && found:
		return rec, &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " is live, and only a moored ship can be woken"}
	case live:
		return rec, &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " is " + status(sess, time.Now()) + ", and only a moored ship can be woken"}
	case !found:
		return rec, &launcher.Error{Status: http.StatusNotFound, Msg: "ship " + session + " not found"}
	case needResume && !moor.ValidResume(rec.Resume):
		return rec, &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " has no valid resume text in its report, so it cannot be woken"}
	}
	return rec, nil
}

func (s *Service) startWaking(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waking[session] {
		return false
	}
	if s.waking == nil {
		s.waking = map[string]bool{}
	}
	s.waking[session] = true
	return true
}

func (s *Service) endWaking(session string) {
	s.mu.Lock()
	delete(s.waking, session)
	s.mu.Unlock()
}

// dropMoored removes the record of a ship that is live again: tmux is its record now. The record's last poll answer
// goes to the new launch, which shows it until its first poll. It returns the PRs the ship keeps reviewing.
func (s *Service) dropMoored(session, launched string) []string {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	for i, r := range s.moored {
		if r.Session != session {
			continue
		}
		if err := moor.Remove(s.Launcher.Home, r.Name); err != nil {
			// kept: the live session hides it from the list, and moor replaces a record of an earlier round
			fmt.Fprintf(s.log(), "admiral: ship %s: its moored record cannot be removed after the wake: %v\n", r.Name, err)
			return nil
		}
		s.moored = slices.Delete(s.moored, i, i+1)
		if s.running == nil {
			s.running = map[string]*running{}
		}
		kept := slices.DeleteFunc(slices.Clone(r.Reviewing), func(u string) bool { return !slices.Contains(r.PRs, u) })
		rs := newRunning(launched)
		rs.poll, rs.reviewing = s.mooredPolls[session], kept
		s.running[session] = rs
		delete(s.mooredPolls, session)
		s.forgetReadySeen(session)
		return kept
	}
	return nil
}

func (s *Service) serveWake(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text        string   `json:"text"`
		KnownClosed []string `json:"known_closed"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	// only the request's text: Wake also serves Admiral's own prompts
	unchecked, refused := s.staleText(w, r, body.Text, body.KnownClosed)
	if refused {
		return
	}
	got, lerr := s.Wake(r.Context(), r.PathValue("session"), body.Text)
	if lerr != nil {
		writeRefusal(w, r, lerr)
		return
	}
	writeJSON(w, http.StatusCreated, withUnchecked(map[string]any{"ship": got}, unchecked))
}

// writeOrderCopy puts the order's text in the checkout, or takes away a file the context no longer names.
func writeOrderCopy(dir, text string, have bool) error {
	if !have {
		if err := moor.RemoveOrder(dir); err != nil {
			return &launcher.Error{Status: http.StatusInternalServerError, Msg: "the ship's old order text cannot be removed from its checkout"}
		}
		return nil
	}
	if _, err := moor.WriteOrder(dir, text); err != nil {
		return &launcher.Error{Status: http.StatusInternalServerError, Msg: "the order's text cannot be written into the ship's checkout"}
	}
	return nil
}

// answerPrompt is what Answer review sends for a PR of the record.
func answerPrompt(rec moor.Record, pr string) string {
	return rec.Resume + " feedback round " + strconv.Itoa(rec.Round+1) + " on " + pr
}

// answerReview is the feedback round on one PR, started by hand: the automatic round's work for pr, launched attended.
// The state it saves comes from the stored poll answers and the wake state read under wakeMu, so a stale page cannot hand it old events.
func (s *Service) answerReview(ctx context.Context, session, pr string) (Ship, *launcher.Error) {
	if lerr := s.AwaitHost(ctx); lerr != nil {
		return Ship{}, lerr
	}
	prompt := func(rec moor.Record) string { return answerPrompt(rec, pr) }
	write := s.roundHook(func(rec moor.Record, cur moor.WakeState) (moor.WakeState, string, *launcher.Error) {
		if !slices.Contains(rec.PRs, pr) {
			return moor.WakeState{}, "", &launcher.Error{Status: http.StatusBadRequest, Msg: "ship " + rec.Session + " carries no PR " + pr}
		}
		s.mooredMu.Lock()
		answers := maps.Clone(s.mooredPolls[rec.Session].status)
		s.mooredMu.Unlock()
		in := moor.WakeInput{Record: rec, State: cur, Answers: answers, Reviewers: s.wakeReviewers(rec), Now: time.Now().UTC()}
		round, ok := moor.DecideHandRound(in, pr)
		if !ok {
			return moor.WakeState{}, "", &launcher.Error{Status: http.StatusConflict, Msg: "PR " + pr + " has no new feedback to answer"}
		}
		return round.Next, round.Feedback, nil
	})
	return s.wake(session, prompt, "hand", pr, viaOfCtx(ctx), write)
}

// commodoreToken is the skill token a resume text starts with, when that skill is Commodore: `/commodore`, `$commodore` or `/plugin:commodore`.
func commodoreToken(resume string) (string, bool) {
	tok, _, _ := strings.Cut(resume, " ")
	if !moor.ValidResume(resume) {
		return "", false
	}
	return tok, commodore.IsSkill(tok[1:])
}

// resumeCommand is the command a resume text starts with; an invalid resume text is never sent, so it has none.
func resumeCommand(resume string) string {
	tok, _ := commodoreToken(resume)
	return tok
}

// commodoreReason is why this computer can't run the Commodore that a ship leads or that text starts, or "".
func (s *Service) commodoreReason(fleetKey, harness, dir, kind, skill, text string, refusal func(config.Harness, string) string) string {
	if !commodore.Leads(kind, skill, text) || s.Launcher == nil || s.Launcher.Config == nil {
		return ""
	}
	fleet, ok := s.Launcher.Config().Fleet(fleetKey)
	if !ok {
		return ""
	}
	dock, ok := fleet.Harness(harness)
	if !ok {
		return ""
	}
	return refusal(dock, dir)
}

func notCommodore(session string) *launcher.Error {
	return &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " was not launched with Commodore, so Answer all reviews cannot start a run on its stack"}
}

// stackOpen reports the ship's PRs as the poll answered them: whether more than one is OPEN and every OPEN one has feedback.
// A PR the poll has not answered counts as OPEN with none. The caller holds mooredMu.
func (s *Service) stackOpen(rec moor.Record) bool {
	p := s.mooredPolls[rec.Session]
	open := 0
	for _, u := range rec.PRs {
		if st, ok := p.status[u]; ok && st.State != "OPEN" {
			continue
		}
		if p.feedback[u] == 0 {
			return false
		}
		open++
	}
	return open > 1
}

// stackHoldsShipsPRs says the stack's layers and the PRs the ship carries are the same set of URLs.
func stackHoldsShipsPRs(st *moor.DetailStack, rec moor.Record) bool {
	if st == nil {
		return false
	}
	for _, e := range st.Entries {
		if !slices.Contains(rec.PRs, e.URL) {
			return false
		}
	}
	for _, u := range rec.PRs {
		if !slices.ContainsFunc(st.Entries, func(e moor.DetailStackEntry) bool { return e.URL == u }) {
			return false
		}
	}
	return true
}

// answerAllPrompt is what Answer all reviews sends for the stack st of rec, or "" when the stack is not offered it.
// It decides from the poll's stored answers, so a detail and the route agree.
func (s *Service) answerAllPrompt(rec moor.Record, st *moor.DetailStack) string {
	tok, ok := commodoreToken(rec.Resume)
	if !ok || !stackHoldsShipsPRs(st, rec) || st.URL == "" {
		return ""
	}
	s.mooredMu.Lock()
	offered := s.stackOpen(rec)
	s.mooredMu.Unlock()
	if !offered {
		return ""
	}
	return tok + " " + st.URL
}

// answerAll is the Answer all reviews wake, started by hand: one new Commodore run on the stack, launched attended.
// It bumps the round once and advances every open PR's cursor, and writes no feedback file because the run reads GitHub itself.
func (s *Service) answerAll(ctx context.Context, session string, stack *moor.DetailStack) (Ship, *launcher.Error) {
	if lerr := s.AwaitHost(ctx); lerr != nil {
		return Ship{}, lerr
	}
	write := s.roundHook(func(rec moor.Record, cur moor.WakeState) (moor.WakeState, string, *launcher.Error) {
		if _, ok := commodoreToken(rec.Resume); !ok {
			return moor.WakeState{}, "", notCommodore(rec.Session)
		}
		for _, e := range stack.Entries {
			if !slices.Contains(rec.PRs, e.URL) {
				return moor.WakeState{}, "", &launcher.Error{Status: http.StatusBadRequest, Msg: "ship " + rec.Session + " carries no PR " + e.URL}
			}
		}
		s.mooredMu.Lock()
		answers := maps.Clone(s.mooredPolls[rec.Session].status)
		s.mooredMu.Unlock()
		open := 0
		for _, u := range rec.PRs {
			if st, ok := answers[u]; !ok || st.State == "OPEN" {
				open++
			}
		}
		in := moor.WakeInput{Record: rec, State: cur, Answers: answers, Reviewers: s.wakeReviewers(rec), Now: time.Now().UTC()}
		next, ok := moor.DecideStackRound(in)
		if !ok || open < 2 || len(answers) < len(rec.PRs) {
			return moor.WakeState{}, "", &launcher.Error{Status: http.StatusConflict, Msg: "not every open PR of the stack has feedback to answer"}
		}
		return next, "", nil
	})
	// The hook has refused a resume that is not Commodore's, so the token is there by the time the prompt is used.
	prompt := func(rec moor.Record) string {
		tok, _ := commodoreToken(rec.Resume)
		return tok + " " + stack.URL
	}
	return s.wakeWith(wakeOpts{stack: stack.URL}, session, prompt, "hand", "", viaOfCtx(ctx), write)
}

// stackFor reads the ship's stack fresh from GitHub: the first of its PRs that sits in one. nil means GitHub reports none.
func (s *Service) stackFor(ctx context.Context, rec moor.Record) (*moor.DetailStack, *launcher.Error) {
	var gh moor.GitHub
	if s.GitHub != nil {
		gh = s.GitHub(rec.Fleet)
	}
	if gh == nil {
		return nil, &launcher.Error{Status: http.StatusBadGateway, Msg: "fleet " + rec.Fleet + " has no GitHub access"}
	}
	ctx, cancel := context.WithTimeout(ctx, s.detailTimeout())
	defer cancel()
	for _, u := range rec.PRs {
		d, err := gh.PullRequestDetail(ctx, u)
		if err != nil {
			return nil, &launcher.Error{Status: http.StatusBadGateway, Msg: "GitHub did not answer for " + u + ": " + err.Error()}
		}
		if d.Stack != nil {
			return d.Stack, nil
		}
	}
	return nil, nil
}

func (s *Service) serveAnswerAll(w http.ResponseWriter, r *http.Request, rec moor.Record, stack string) {
	if _, ok := commodoreToken(rec.Resume); !ok {
		lerr := notCommodore(rec.Session)
		writeError(w, lerr.Status, lerr.Msg)
		return
	}
	st, lerr := s.stackFor(r.Context(), rec)
	switch {
	case lerr != nil:
		writeError(w, lerr.Status, lerr.Msg)
		return
	case !stackHoldsShipsPRs(st, rec):
		writeError(w, http.StatusConflict, "GitHub reports no stack made of exactly the PRs of ship "+rec.Session)
		return
	case st.URL == "" || stack != st.URL:
		writeError(w, http.StatusBadRequest, "stack "+stack+" is not the ship's stack")
		return
	}
	got, lerr := s.answerAll(r.Context(), rec.Session, st)
	if lerr != nil {
		writeRefusal(w, r, lerr)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ship": got})
}

func (s *Service) serveAnswerReview(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	var body struct {
		PR    string `json:"pr"`
		Stack string `json:"stack"`
	}
	decodeErr := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	rec, lerr := s.wakeable(session, true)
	switch {
	case lerr != nil:
		writeError(w, lerr.Status, lerr.Msg)
		return
	case decodeErr != nil:
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+decodeErr.Error())
		return
	case (body.PR == "") == (body.Stack == ""):
		writeError(w, http.StatusBadRequest, "give either pr or stack")
		return
	case body.Stack != "":
		s.serveAnswerAll(w, r, rec, body.Stack)
		return
	case !slices.Contains(rec.PRs, body.PR):
		writeError(w, http.StatusBadRequest, "ship "+session+" carries no PR "+body.PR)
		return
	case slices.Contains(rec.Reviewing, body.PR):
		writeError(w, http.StatusConflict, "ship "+session+" reviews "+body.PR+": Re-review it instead")
		return
	}
	got, lerr := s.answerReview(r.Context(), session, body.PR)
	if lerr != nil {
		writeRefusal(w, r, lerr)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ship": got})
}

// rereviewPrompt spells out the request, or Commodore resumes its finished run; url stays alone on line one, for titles.
func rereviewPrompt(url string) string {
	return url + `

This is a re-review. The engineer is asking you to review the pull request or stack above again, because its author has responded since your last review or asked for another look.

- This is a new review request, not a resume. If an earlier review run of yours says it is finished, don't stop there and don't republish its report: start a new review run under a new name.
- First fetch the latest from GitHub: the current head commit of each pull request, and the commits, review comments and replies since your last review.
- Review again against them: check whether each earlier finding was fixed or answered, and review the new commits for new problems.
- Finish with your review and a new Admiral report for this round at $ADMIRAL_REPORT. Don't end without one. If nothing has changed since your last review, say so in that report, with each head commit you checked.`
}

// Rereview wakes a moored reviewing ship by hand with its Commodore skill on url, which must be one of the PRs
// the record reviews or the stack its order named; the launcher puts the Commodore name the wake resolves in front
// of rereviewPrompt(url).
func (s *Service) Rereview(ctx context.Context, session, url string) (Ship, *launcher.Error) {
	if lerr := s.AwaitHost(ctx); lerr != nil {
		return Ship{}, lerr
	}
	check := func(rec moor.Record) *launcher.Error {
		if rec.Skill.Kind != "commodore" {
			return &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " was not launched as Commodore, so it cannot be re-reviewed"}
		}
		_, _, _, _, isStack := moor.ParseStack(rec.URL)
		if !slices.Contains(rec.Reviewing, url) && !(isStack && len(rec.Reviewing) > 0 && rec.URL == url) {
			return &launcher.Error{Status: http.StatusBadRequest, Msg: "ship " + session + " is not reviewing " + url}
		}
		return nil
	}
	return s.wakeWith(wakeOpts{check: check, noResume: true, text: rereviewPrompt(url)}, session, func(moor.Record) string { return "" }, "hand", url, viaOfCtx(ctx), s.handRoundStart)
}

func (s *Service) serveRereview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	got, lerr := s.Rereview(r.Context(), r.PathValue("session"), body.URL)
	if lerr != nil {
		writeRefusal(w, r, lerr)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ship": got})
}
