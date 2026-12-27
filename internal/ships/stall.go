// Stalled ships: the signs that a ship waiting at an ended turn will not carry on by itself, and the nudge it gets.
package ships

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

// The stall signs, as a stall_nudged record names them.
const (
	signNoReport = "no_report"
	signCrewDone = "crew_done"
	signOpenTask = "open_task"
)

const (
	stallWait = 10 * time.Minute
	// nudgeCap is how many nudges one stall gets before the engineer is told.
	nudgeCap = 2
)

// StallLine is the chat line saying a stalled ship needs the engineer.
type StallLine struct{ Ship, Name, Text string }

// stall is what the pass remembers of one ship. A stall goes on while each new stop follows a stop a nudge was typed at.
type stall struct {
	stop     string
	since    time.Time // when the stop was first seen, then when its last nudge was typed
	msg      string    // the nudge posted for this stop and not yet typed or dropped
	typed    bool      // a nudge was typed at this stop
	spent    bool      // this stop gets no further nudge
	crewDone bool      // the hook drops the mark once the lead takes the nudge
	nudges   int
	gaveUp   bool
}

func (st *stall) end() {
	st.msg, st.typed, st.crewDone, st.nudges, st.gaveUp = "", false, false, 0, false
}

// stallSight is what one pass sees of a ship.
type stallSight struct {
	sess     sessionhost.Session
	reported bool
	ready    bool   // it takes a message now
	holds    bool   // a message is waiting for it
	nudge    string // the status of the stall's posted nudge, when it has one
}

type stallAct int

const (
	stallNone stallAct = iota
	stallNudge
	stallGiveUp
)

// observe moves one ship's stall on by what a pass saw, and says what is due and for which sign.
func (st *stall) observe(in stallSight, now time.Time, wait time.Duration) (stallAct, string) {
	// A typed nudge counts before a newer stop is looked at: that stop followed it.
	if st.msg != "" {
		switch in.nudge {
		case state.MessageDelivered:
			st.msg, st.typed, st.nudges, st.since = "", true, st.nudges+1, now
		case state.MessageUndelivered, state.MessageUnconfirmed:
			st.msg, st.spent = "", true
		}
	}
	if id := in.sess.Options[sessionhost.OptStopID]; id != st.stop {
		if !st.typed {
			st.end()
		}
		st.stop, st.since, st.msg, st.typed, st.spent = id, now, "", false, false
	}
	if status(in.sess, time.Now()) == StatusNeedsYou && reasonOf(in.sess) != "stop" {
		st.end()
		return stallNone, ""
	}
	if !in.ready {
		return stallNone, ""
	}
	sign := signOf(in.sess, in.reported, st.crewDone)
	if sign == "" {
		st.end()
		return stallNone, ""
	}
	st.crewDone = st.crewDone || in.sess.Options[sessionhost.OptCrewDone] != ""
	// A message already waiting will reach the ship, and its stop is that message's.
	switch {
	case now.Sub(st.since) < wait || st.gaveUp || in.holds:
		return stallNone, ""
	// A nudge typed a whole wait ago that left the ship at the same stop was ignored, so it counts here too.
	case st.nudges >= nudgeCap:
		return stallGiveUp, sign
	case st.spent || st.msg != "":
		return stallNone, ""
	}
	return stallNudge, sign
}

// answer moves the stall on by how storing the due nudge went: 200 stored it, 0 says to ask again, 409 that the stop has moved on.
// A refusal that will not pass gives the stall up.
func (st *stall) answer(code int) stallAct {
	if code == 0 || code == http.StatusOK {
		return stallNone
	}
	st.spent = true
	if code != http.StatusForbidden && code != http.StatusTooManyRequests {
		return stallNone
	}
	st.gaveUp = true
	return stallGiveUp
}

// disown ends a stall whose sign was not the ship's own, and leaves its stop alone from then on.
func (st *stall) disown() {
	st.end()
	st.spent = true
}

// signOf is the sign that sess is stalled, "" when it is not. crewDone says the stall already saw its last crew boat go idle.
func signOf(sess sessionhost.Session, reported, crewDone bool) string {
	if !waitsAtEndedTurn(sess) {
		return ""
	}
	o := sess.Options
	switch {
	case o[sessionhost.OptAutopilot] == "1" && !reported:
		return signNoReport
	case o[sessionhost.OptCrewDone] != "" || crewDone:
		return signCrewDone
	case slices.ContainsFunc(sess.Subagents, func(a sessionhost.Subagent) bool { return a.Kind == sessionhost.KindShell && a.End == "" }):
		return signOpenTask
	}
	return ""
}

// nudgeText is built from Admiral's own words only: nothing a ship or its crew wrote is typed back into it.
func nudgeText(sign string) string {
	saw := map[string]string{
		signNoReport: "it is in autopilot, its turn ended, and it has not filed its report",
		signCrewDone: "its last crew boat went idle and nothing has picked up their work",
		signOpenTask: "a background task is still marked open and nothing has woken it",
	}[sign]
	return "Admiral found this ship stalled: " + saw + ". Check on your crew or your task, and carry on."
}

// advanceStalls nudges each ship that has waited too long with a sign of a stall.
func (s *Service) advanceStalls() {
	if s.State == nil {
		return
	}
	wait := delay.From("ADMIRAL_STALL_WAIT", stallWait)
	listed := map[string]bool{}
	for _, sess := range s.sessions() {
		if sess.IsShip() {
			listed[sess.Name] = true
			s.checkStall(sess, s.messageTime(), wait)
		}
	}
	for name := range s.stalls {
		if !listed[name] && s.surelyGone(name) {
			delete(s.stalls, name)
		}
	}
}

// checkStall reads what observe needs and does what it says is due.
func (s *Service) checkStall(sess sessionhost.Session, now time.Time, wait time.Duration) {
	if !sessionhost.ValidStopID(sess.Options[sessionhost.OptStopID]) {
		return
	}
	st := s.stalls[sess.Name]
	if st == nil {
		if s.stalls == nil {
			s.stalls = map[string]*stall{}
		}
		st = &stall{}
		s.stalls[sess.Name] = st
	}
	_, reported := s.stampOf(sess.Name)
	in := stallSight{sess: sess, reported: reported, ready: s.takesMessage(sess), holds: s.messageWaits(sess.Name)}
	if st.msg != "" {
		in.nudge = s.nudgeStatus(sess.Name, st.msg)
	}
	act, _ := st.observe(in, now, wait)
	if act == stallNone {
		return
	}
	sign, err := s.ownSign(sess, reported, st.crewDone && st.nudges > 0)
	switch {
	case err != nil:
		return
	case sign == "":
		// Only an inherited mark said so.
		st.disown()
	case act == stallGiveUp:
		s.giveUp(sess, st, "")
	default:
		s.nudge(sess, st, sign)
	}
}

// ownSign is signOf with each mark read where it is written, so that a tmux "set -g" can't mark every ship.
func (s *Service) ownSign(sess sessionhost.Session, reported, crewDone bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	own := maps.Clone(sess.Options)
	var err error
	if own[sessionhost.OptAutopilot] != "" {
		if own[sessionhost.OptAutopilot], err = s.Host.ReadSessionOption(ctx, sess.Name, sessionhost.OptAutopilot); err != nil {
			return "", err
		}
	}
	if own[sessionhost.OptCrewDone] != "" {
		if own[sessionhost.OptCrewDone], err = s.Host.ReadOwnOption(ctx, sessionhost.PaneID(sess.PaneID), sessionhost.OptCrewDone); err != nil {
			return "", err
		}
	}
	sess.Options = own
	return signOf(sess, reported, crewDone), nil
}

func (s *Service) messageWaits(session string) bool {
	return slices.ContainsFunc(s.State.AdmiralBotMessages(session), func(m state.AdmiralBotMessage) bool { return m.Status == state.MessageWaiting })
}

// nudgeStatus is what became of a posted nudge. While one is being typed it still waits: typing can fail and put it back.
func (s *Service) nudgeStatus(session, id string) string {
	if _, busy := s.delivering.Load(session); busy {
		return state.MessageWaiting
	}
	for _, m := range s.State.AdmiralBotMessages(session) {
		if m.ID == id {
			return m.Status
		}
	}
	return state.MessageUndelivered
}

// nudgedAt is whether a nudge was typed at this stop, so the stop's answered mark is Admiral's own.
func (s *Service) nudgedAt(session, stop string) bool {
	return slices.ContainsFunc(s.State.AdmiralBotMessages(session), func(m state.AdmiralBotMessage) bool {
		return m.Nudge && m.Stop == stop && m.Status == state.MessageDelivered
	})
}

// nudgeMayAnswer is whether stop is still the live one and nobody but Admiral's own nudge has answered it.
func (s *Service) nudgeMayAnswer(session, stop, live, answered string) bool {
	return live == stop && (stopStillOpen(stop, live, answered) || s.nudgedAt(session, stop))
}

// nudgeStillDue also reads the pane's state and reason, which a prompt changes before the cache says so.
func (s *Service) nudgeStillDue(ctx context.Context, session string, pane sessionhost.PaneID, stop, live, answered string) (bool, error) {
	if !s.nudgeMayAnswer(session, stop, live, answered) {
		return false, nil
	}
	turn, err := s.readPaneOption(ctx, pane, "state")
	if err != nil {
		return false, err
	}
	reason, err := s.readPaneOption(ctx, pane, "reason")
	return turn == "needs_you" && reason == "stop", err
}

// dropNudge gives up on a nudge whose stop has moved on, been answered or turned into a prompt.
func (s *Service) dropNudge(name string, msg state.AdmiralBotMessage) {
	fmt.Fprintf(s.log(), "admiral: ship %s: the nudge was not typed: the stop it was for is no longer open\n", name)
	if err := s.State.SettleAdmiralBotMessage(name, msg.ID, state.MessageUndelivered); err != nil {
		s.deliveryFailed(name, err)
		return
	}
	s.statusChanged(msg.Fleet)
}

// nudge sends a stalled ship Admiral's message, through the same store, limits and typing as AdmiralBot's.
func (s *Service) nudge(sess sessionhost.Session, st *stall, sign string) {
	name := sess.Name
	msg, code, why := s.addNudge(name, st.stop, sign)
	act := st.answer(code)
	if code != http.StatusOK {
		if code != 0 && code != http.StatusConflict {
			fmt.Fprintf(s.log(), "admiral: ship %s: stalled, and not nudged: %s\n", name, why)
		}
		if act == stallGiveUp {
			s.giveUp(sess, st, why)
		}
		return
	}
	defer s.unposted.Delete(msg.ID)
	if err := s.postMessage(msg.Fleet, name, msg); err != nil {
		st.spent = true
		fmt.Fprintf(s.log(), "admiral: ship %s: stalled, and not nudged: %v\n", name, err)
		return
	}
	st.msg = msg.ID
}

// addNudge stores the nudge under the ship's lock. Code 0 means to ask again next pass, 409 that the stop has moved on or been answered.
func (s *Service) addNudge(name, stop, sign string) (msg state.AdmiralBotMessage, code int, why string) {
	defer s.lockShip(name)()
	sess, ok := s.find(name)
	if !ok || !s.takesMessage(sess) || s.messageWaits(name) {
		return msg, 0, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	live, answered, err := s.readStopBinding(ctx, sessionhost.PaneID(sess.PaneID))
	if err != nil {
		return msg, 0, ""
	}
	if !s.nudgeMayAnswer(name, stop, live, answered) {
		return msg, http.StatusConflict, ""
	}
	fleet := sess.Options["fleet"]
	if fleet == "" {
		return msg, http.StatusForbidden, "it is in no fleet, so there is no chat to show the message in"
	}
	return s.storeMessage(name, state.AdmiralBotMessage{Fleet: fleet, Text: nudgeText(sign), Nudge: true, Stop: stop, Sign: sign})
}

// giveUp tells the engineer once; the ship gets no more nudges until its stall ends. refused says why no nudge could be sent.
func (s *Service) giveUp(sess sessionhost.Session, st *stall, refused string) {
	st.gaveUp = true
	s.record(outcomes.Record{Ship: sess.Name, Event: "stall_given_up"}, nil)
	fleet := sess.Options["fleet"]
	// With no fleet there is no chat to say it in.
	if s.PostStallLine == nil || fleet == "" {
		return
	}
	name := cmpFirst(sess.Options["name"], sess.Name)
	why := fmt.Sprintf("%d nudges did not get it going again", st.nudges)
	if refused != "" {
		why = "Admiral could not nudge it (" + refused + ")"
	}
	line := StallLine{Ship: sess.Name, Name: name, Text: fmt.Sprintf("%s stalled and needs the engineer: %s.", name, why)}
	if err := s.PostStallLine(fleet, line); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: could not say in the chat that it is stalled: %v\n", sess.Name, err)
	}
}
