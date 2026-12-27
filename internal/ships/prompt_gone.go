package ships

// The needs-you of a Copilot ship or boat without a server, whose prompts only its terminal can answer: the
// transcript raises it, keeps it and clears it, whatever the hooks or the engineer's keys say meanwhile.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/textsafe"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// promptLineLag is longer than Copilot takes to write a prompt's request line once its hook has run.
const promptLineLag = 2 * time.Second

// unreadFor is how long a transcript must stay unreadable before Copilot may be waiting unseen.
const unreadFor = 30 * time.Second

// The reasons for a dialog Copilot's notification names, and for one Admiral only suspects.
const (
	elicitationReason  = "notification:elicitation_dialog"
	terminalWaitReason = "notification:terminal_wait"
)

// terminalStop is what a pane last waited on in its terminal. The pane holds it, so a restart keeps the wait.
type terminalStop struct {
	Launched string
	Waits    []string // the open requests and waiting question the transcript showed; none while it has not
	StopID   string
	Reason   string
	Wait     TerminalWait
	Raised   int64 // the hook's stamp last seen, so a later one is another prompt
	Stopped  int64 // when the lead's turn end was seen over the wait
	Unread   bool  // a read has failed since the prompt was last seen
}

// maxRecord keeps the record well inside what one tmux command takes.
const maxRecord = 6000

func (w terminalStop) encode() string {
	b, _ := json.Marshal(w)
	if len(b) > maxRecord {
		w.Wait.Asks, w.Wait.Question, w.Wait.Choices = nil, "", nil
		b, _ = json.Marshal(w)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func decodeStop(v, launched string) (terminalStop, bool) {
	w, ok := readStop(v)
	if !ok || w.Launched != launched {
		return terminalStop{}, false
	}
	return w, true
}

func readStop(v string) (terminalStop, bool) {
	var w terminalStop
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil || json.Unmarshal(b, &w) != nil {
		return terminalStop{}, false
	}
	return w, true
}

// TerminalWait is set on a ship or boat whose prompt only its terminal can answer. It holds what is known of the prompts, for reading only.
type TerminalWait struct {
	Permission bool     `json:"permission"`
	Asks       []string `json:"asks,omitempty"` // the command, file or URL of each open permission, front first
	Question   string   `json:"question,omitempty"`
	Choices    []string `json:"choices,omitempty"`
	// Uncertain says the transcript can't be read, so the prompt may be gone or may never have been there.
	Uncertain bool `json:"uncertain,omitempty"`
}

// maxAsk keeps what a list of ships carries of one command short.
const maxAsk = 500

func shown(s string) string {
	s = strings.Map(func(r rune) rune {
		if textsafe.Hidden(r) && r != '\n' {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxAsk {
		return string(r[:maxAsk]) + "…"
	}
	return s
}

func waitFor(p conversation.Prompts) TerminalWait {
	w := TerminalWait{Permission: len(p.Open) > 0, Question: shown(p.Asking)}
	for _, o := range p.Open {
		if o.Ask != "" {
			w.Asks = append(w.Asks, shown(o.Ask))
		}
	}
	for _, c := range p.Choices {
		w.Choices = append(w.Choices, shown(c))
	}
	return w
}

// terminalWait is the Terminal of a ship or boat that needs you for reason, nil when the card can answer it or no prompt
// waits, and the stop it was settled as, "" when the record is of another reason.
func (s *Service) terminalWait(harness, launched, reason string, pane sessionhost.PaneID) (*TerminalWait, string) {
	if !promptReason(reason) || !s.terminalOnly(harness, launched, pane) {
		return nil, ""
	}
	bare := &TerminalWait{Permission: permissionReason(reason), Uncertain: reason == terminalWaitReason}
	v, ok := s.recorded(launched, pane)
	if !ok {
		return bare, ""
	}
	// A hook words one approval its own way.
	last := v.(terminalStop)
	if last.Reason != reason && !(permissionReason(last.Reason) && permissionReason(reason)) {
		return bare, ""
	}
	if len(last.Waits) == 0 && !last.Wait.Uncertain {
		return bare, last.StopID
	}
	return &last.Wait, last.StopID
}

// recorded is the pane's wait, read from the pane when a restart has emptied the memory of it.
func (s *Service) recorded(launched string, pane sessionhost.PaneID) (any, bool) {
	if v, ok := s.terminalStops.Load(string(pane)); ok {
		return v, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	held, err := s.Host.ReadOptions(ctx, sessionhost.PaneTarget(pane), []string{sessionhost.OptWaiting})
	if err != nil {
		return nil, false
	}
	last, ok := decodeStop(held[sessionhost.OptWaiting], launched)
	if !ok {
		return nil, false
	}
	v, _ := s.terminalStops.LoadOrStore(string(pane), last)
	return v, true
}

// terminalOnly is whether a Copilot pane was launched without --ui-server, so only its terminal answers its prompts.
// A start command that can't be read counts as without one, and is read again.
func (s *Service) terminalOnly(harness, launched string, pane sessionhost.PaneID) bool {
	if harness != "copilot" {
		return false
	}
	key := string(pane) + "\x00" + launched
	if v, ok := s.terminalPanes.Load(key); ok {
		return v.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd, err := s.Host.ReadPaneStartCommand(ctx, pane)
	if err != nil || cmd == "" {
		return true
	}
	_, served := transcriptfs.StartFlag(cmd, "--ui-server")
	s.terminalPanes.Store(key, !served)
	return !served
}

// promptReason is whether a needs-you reason names a prompt, which a finished turn's stop does not.
func promptReason(reason string) bool {
	return reason == "question" || reason == elicitationReason || reason == terminalWaitReason || permissionReason(reason)
}

func permissionReason(reason string) bool {
	return strings.HasPrefix(reason, "permission:") || strings.HasPrefix(reason, permissionPromptReason)
}

// showsPrompt is whether something says a terminal-only ship or boat has a prompt open. Nothing saying so is not enough to press Esc.
func (s *Service) showsPrompt(ctx context.Context, t target, session string) (bool, error) {
	held, err := s.Host.ReadOptions(ctx, sessionhost.PaneTarget(t.pane), []string{sessionhost.OptRaised, "state", "reason"})
	if err != nil {
		return false, err
	}
	if held["state"] == "needs_you" && promptReason(held["reason"]) && held["reason"] != terminalWaitReason {
		return true, nil
	}
	// A prompt's request line can trail its hook.
	if raised, err := strconv.ParseInt(held[sessionhost.OptRaised], 10, 64); err == nil && s.promptClock().UnixMilli()-raised < promptLineLag.Milliseconds() {
		return true, nil
	}
	if s.TranscriptPrompts == nil {
		return false, nil
	}
	p, _ := s.TranscriptPrompts(session, t.crew)
	return len(p.Open) > 0 || p.Question > 0, nil
}

// settleGonePrompts looks at every Copilot ship and crew boat whose transcript Admiral reads for prompts.
func (s *Service) settleGonePrompts() {
	if s.TranscriptPrompts == nil {
		return
	}
	for _, sess := range s.sessions() {
		if !sess.IsShip() {
			continue
		}
		if sess.Options["harness"] == "copilot" && !sess.PaneDead && sess.PaneID != "" {
			s.settleGonePrompt(sess.Name, "", sess.PaneID, sess.Options["launched"])
		}
		for _, b := range sess.Crew {
			if b.Harness == "copilot" && b.State != sessionhost.CrewAnchored && b.PaneID != "" {
				s.settleGonePrompt(sess.Name, b.Name, b.PaneID, b.Launched)
			}
		}
	}
}

func (s *Service) settleGonePrompt(session, crew, paneID, launched string) {
	// Taken before the transcript is read, so whatever answers a question raised here is written after it.
	at := s.promptClock()
	now := at.UnixMilli()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pane := sessionhost.PaneID(paneID)
	// What the decision is made from, read before the transcript: a hook that writes afterwards wins.
	held, err := s.Host.ReadOptions(ctx, sessionhost.PaneTarget(pane), []string{sessionhost.OptStopID, sessionhost.OptRaised, sessionhost.OptAnswered, "state", "reason", sessionhost.OptWaiting})
	if err != nil {
		return
	}
	p, applies := s.TranscriptPrompts(session, crew)
	if !applies {
		return
	}
	raised, err := strconv.ParseInt(held[sessionhost.OptRaised], 10, 64)
	stamped := err == nil
	state, reason, standing := held["state"], held["reason"], held[sessionhost.OptStopID]
	stopped := state == "needs_you" && promptReason(reason)
	turnEnded := state == "needs_you" && reason == "stop"
	finished := turnEnded || state == sessionhost.CrewIdle
	prev, had := decodeStop(held[sessionhost.OptWaiting], launched)

	// Its stamp, or a grace for a hook that never came: an answered question can read as waiting until its line is written.
	question := p.Question > 0 && p.Aborted < raised && p.Answered < raised
	if !stamped {
		answered, _ := strconv.ParseInt(held[sessionhost.OptAnswered], 10, 64)
		question = p.Question > 0 && now-p.Question >= promptLineLag.Milliseconds() && max(p.Aborted, p.Answered, answered) < p.Question
	}
	seen := len(p.Open) > 0 || question

	var opts []sessionhost.Option
	var next *terminalStop
	alert := false
	// wait leaves the pane needing you for next, whatever the hooks have written since.
	wait := func() {
		if state != "needs_you" || reason != next.Reason || standing != next.StopID {
			opts = sessionhost.StateOptions(next.Reason, false, "needs_you")
			setStopID(opts, next.StopID)
		}
	}
	// gone ends the wait, and leaves the pane as to says unless the hooks already have.
	gone := func(to, why string) {
		if stamped {
			opts = sessionhost.UnsetOptions(sessionhost.OptRaised)
		}
		if turnEnded && to == "needs_you" || to == state && (why == "" || why == reason) {
			return
		}
		if crew != "" && to == "working" {
			// A boat that is working with no stamp would read as not started again.
			opts = append(opts, sessionhost.ActivityOptions(at)...)
		}
		opts = append(opts, sessionhost.StateOptions(why, false, to)...)
	}
	// keep leaves the pane and the record as they are.
	keep := func() {
		switch {
		case had:
			next = &prev
		case stopped:
			next = &terminalStop{StopID: standing, Reason: reason, Raised: raised}
		}
	}

	switch {
	// A read that failed part way still shows what it saw open, which counts when nothing is yet known.
	case !p.Known && !(seen && !had && !stopped):
		// Copilot writes no transcript before the first turn, so one missing is a failure only after it.
		if p.Absent && !had && !stopped && !finished && state != "working" {
			s.unreadSince.Delete(paneID)
			return
		}
		v, _ := s.unreadSince.LoadOrStore(paneID, at)
		lasting := at.Sub(v.(time.Time)) >= unreadFor
		switch {
		case stopped:
			next = &terminalStop{StopID: standing, Reason: reason, Raised: raised}
			if had && prev.StopID == standing {
				next = &prev
			}
			alert = had && prev.StopID != standing
		case had:
			next = &prev
		case lasting:
			next, alert = &terminalStop{StopID: sessionhost.NewStopID(), Reason: terminalWaitReason}, true
		default:
			return
		}
		next.Unread = true
		if lasting {
			next.Wait.Uncertain = true
			next.Wait.Permission = permissionReason(next.Reason)
		}
		// A hook's later stamp is another prompt behind the one already waiting.
		if had && stamped && raised > next.Raised {
			next.StopID, alert = sessionhost.NewStopID(), true
		}
		if stamped {
			next.Raised = raised
		}
		if finished {
			next.Stopped = now
		}
		wait()
	case seen:
		s.unreadSince.Delete(paneID)
		// An Enter meant for a question approves a permission in front of it, so an open permission names the stop.
		next = &terminalStop{Reason: permissionPromptReason, Stopped: prev.Stopped}
		if len(p.Open) == 0 {
			next.Reason = "question"
		}
		if stopped && permissionReason(reason) == (len(p.Open) > 0) && (reason == "question") == (len(p.Open) == 0) {
			next.Reason = reason
		}
		for _, o := range p.Open {
			next.Waits = append(next.Waits, o.Request)
		}
		next.Wait = waitFor(p)
		if p.Question > 0 {
			next.Waits = append(next.Waits, "question@"+strconv.FormatInt(p.Question, 10))
		}
		ended := slices.ContainsFunc(prev.Waits, func(w string) bool { return !slices.Contains(next.Waits, w) })
		// A permission that turns up behind a question's alert needs an alert of its own.
		unnamed := stopped && !permissionReason(reason)
		escalated := len(p.Open) > 0 && (unnamed || had && !permissionReason(prev.Reason))
		// A wait that only may have been there was never alerted as this prompt.
		ended = ended || escalated || had && prev.Reason == terminalWaitReason
		switch {
		// A question's own stop may already have been alerted as that.
		case ended && standing != "" && standing != prev.StopID && !(escalated && unnamed):
			next.StopID = standing
		case ended:
			next.StopID = sessionhost.NewStopID()
		case had && (!stopped || standing == prev.StopID || len(prev.Waits) > 0):
			next.StopID = prev.StopID
		case stopped:
			next.StopID = standing // the hook's, or the one standing when Admiral started
		}
		if next.StopID == "" {
			next.StopID = sessionhost.NewStopID()
		}
		alert = ended
		if finished {
			next.Stopped = now
		}
		next.Raised = raised
		wait()
		// A later hook's working write is told from the prompt's end by this stamp.
		if !stamped {
			next.Raised = now
			opts = append(opts, sessionhost.Option{Name: sessionhost.OptRaised, Value: strconv.FormatInt(now, 10)})
		}
	case reason == elicitationReason && state == "needs_you" || had && prev.Reason == elicitationReason:
		// No recording shows this dialog in a transcript, so only the lead going on ends it.
		s.unreadSince.Delete(paneID)
		switch {
		case !stamped || turnEnded:
			gone(state, reason)
		case p.Aborted >= raised:
			gone("needs_you", "stop")
		case p.Moved >= raised+promptLineLag.Milliseconds():
			gone("working", "")
		default:
			next = &terminalStop{StopID: standing, Reason: elicitationReason, Raised: raised}
			if had && prev.Reason == elicitationReason {
				next = &prev
			}
			if next.StopID == "" {
				next.StopID = sessionhost.NewStopID()
			}
			wait()
		}
	case had && (prev.Unread || prev.Reason == terminalWaitReason):
		s.unreadSince.Delete(paneID)
		switch {
		// A newer hook's stamp may be a prompt whose line is not written yet.
		case stamped && now-raised < promptLineLag.Milliseconds():
			keep()
		case finished:
			gone(state, reason)
		case p.Aborted > 0 && p.Aborted >= prev.Raised:
			gone("needs_you", "stop")
		case p.Refused && !p.Went:
			keep()
		case prev.Stopped > 0 && p.Moved <= prev.Stopped:
			if crew != "" {
				gone(sessionhost.CrewIdle, "")
			} else {
				gone("needs_you", "stop")
			}
		default:
			gone("working", "")
		}
	default:
		s.unreadSince.Delete(paneID)
		if !stamped || turnEnded {
			break // the hooks saw the turn move on
		}
		if state != "working" && !stopped {
			keep()
			break
		}
		// A request not written yet would read as nothing open, with an earlier prompt's end at or after this one's stamp.
		if now-raised < promptLineLag.Milliseconds() || p.Ended == 0 && p.Aborted == 0 && p.Answered == 0 {
			keep()
			break
		}
		// A question on screen ends only by its answer or an abort, never by a prompt's end.
		if reason == "question" && p.Aborted < raised && p.Answered < raised {
			keep()
			break
		}
		to, why, settled := afterPrompt(p, raised)
		if !settled {
			keep()
			break
		}
		gone(to, why)
	}

	record := ""
	if next != nil {
		next.Launched = launched
		record = next.encode()
	}
	if record != held[sessionhost.OptWaiting] {
		opts = append(opts, sessionhost.Option{Name: sessionhost.OptWaiting, Value: record, Unset: record == ""})
	}
	// Published only once the pane says the same, so a list never pairs this stop with the reason before it.
	publish := func() (changed bool) {
		if next == nil {
			_, changed = s.terminalStops.LoadAndDelete(paneID)
		} else {
			old, ok := s.terminalStops.Swap(paneID, *next)
			changed = !ok || old.(terminalStop).StopID != next.StopID || !reflect.DeepEqual(old.(terminalStop).Wait, next.Wait)
		}
		if alert && crew == "" {
			s.newStop(session, at)
		}
		return changed
	}
	if len(opts) == 0 {
		// Nothing to write, but the list now says what is asked.
		if publish() {
			s.broadcast()
		}
		return
	}
	mu, _ := s.answering.LoadOrStore(paneID, new(sync.Mutex))
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	wrote, err := s.Host.SetPaneOptionsIf(ctx, pane, held, opts)
	// The host may have written and lost the reply, and the next pass then sees nothing new in this stop.
	if err != nil && alert && crew == "" {
		s.newStop(session, at)
	}
	if err == nil && wrote {
		publish()
		_ = s.Host.SyncSession(ctx, session)
		s.broadcast()
	}
}

func setStopID(opts []sessionhost.Option, id string) {
	for i := range opts {
		if opts[i].Name == sessionhost.OptStopID && id != "" {
			opts[i].Value = id
		}
	}
}

// Announced is whether the ship's or boat's pane says this terminal prompt has been announced.
func (s *Service) Announced(session, crew, stop string) bool {
	pane := s.paneOf(session, crew)
	if pane == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v, err := s.Host.ReadOptions(ctx, sessionhost.PaneTarget(pane), []string{sessionhost.OptTold})
	return err == nil && v[sessionhost.OptTold] == stop
}

// Announce records it on the pane, so a restart of Admiral does not announce it again.
func (s *Service) Announce(session, crew, stop string) {
	pane := s.paneOf(session, crew)
	if pane == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Held on the record, not the pane's stop id, which a hook blanks until the next pass.
	for ctx.Err() == nil {
		held, err := s.Host.ReadOptions(ctx, sessionhost.PaneTarget(pane), []string{sessionhost.OptWaiting})
		if err != nil {
			return
		}
		if w, ok := readStop(held[sessionhost.OptWaiting]); !ok || w.StopID != stop {
			return
		}
		if wrote, err := s.Host.SetPaneOptionsIf(ctx, pane, held, []sessionhost.Option{{Name: sessionhost.OptTold, Value: stop}}); wrote || err != nil {
			return
		}
	}
}

func (s *Service) paneOf(session, crew string) sessionhost.PaneID {
	for _, sess := range s.sessions() {
		if sess.Name != session {
			continue
		}
		if crew == "" {
			return sessionhost.PaneID(sess.PaneID)
		}
		for _, b := range sess.Crew {
			if b.Name == crew {
				return sessionhost.PaneID(b.PaneID)
			}
		}
	}
	return ""
}

// newStop starts the ship's stop over, so the prompt now waiting is one the engineer has not looked at.
func (s *Service) newStop(session string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tr := s.tracks[session]; tr != nil && !tr.Since.IsZero() {
		tr.Since = at
	}
}

func (s *Service) promptClock() time.Time {
	if s.promptNow != nil {
		return s.promptNow()
	}
	return time.Now()
}

// afterPrompt is the state a pane reads as once the prompt raised at raised is gone, settled false while the transcript has not shown it.
func afterPrompt(p conversation.Prompts, raised int64) (state, reason string, settled bool) {
	switch {
	case p.Aborted >= raised:
		return "needs_you", "stop", true
	case p.Answered >= raised:
		return "working", "", true
	case p.Ended < raised: // the hook can run before the request's line is written
		return "", "", false
	case p.Refused && !p.Went:
		return "", "", false
	}
	return "working", "", true
}
