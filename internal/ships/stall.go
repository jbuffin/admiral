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
	signNoReport  = "no_report"
	signCrewDone  = "crew_done"
	signOpenShell = "open_task"
)

const (
	stallWait = 10 * time.Minute
	// nudgeCap is how many nudges one stall gets before the engineer is told.
	nudgeCap = 2
)

// StallLine is the chat line saying a stalled ship needs the engineer.
type StallLine struct{ Ship, Name, Text string }

// stall is what the pass remembers of one ship. A stall goes on while each new stop follows a stop a nudge answered.
type stall struct {
	stop          string
	since         time.Time // when the stop was first seen, then when it was nudged
	nudged, tried bool      // this stop: a nudge went to it, or was refused
	crewDone      bool      // the hook drops the mark once the lead takes the nudge
	nudges        int
	gaveUp        bool
}

func (st *stall) end() {
	st.nudged, st.crewDone, st.nudges, st.gaveUp = false, false, 0, false
}

// stallSign is the sign that sess is stalled, "" when it is not.
func stallSign(sess sessionhost.Session, reported bool, firstSeen, now time.Time, wait time.Duration) string {
	if now.Sub(firstSeen) < wait {
		return ""
	}
	return signOf(sess, reported)
}

// signOf is stallSign without the wait.
func signOf(sess sessionhost.Session, reported bool) string {
	o := sess.Options
	if sess.PaneDead || status(sess, time.Now()) != StatusNeedsYou || reasonOf(sess) != "stop" ||
		o["scout"] != "" || o[sessionhost.OptReturning] != "" || o[sessionhost.OptHanding] != "" {
		return ""
	}
	switch {
	case o[sessionhost.OptAutopilot] == "1" && !reported:
		return signNoReport
	case o[sessionhost.OptCrewDone] != "":
		return signCrewDone
	case slices.ContainsFunc(sess.Subagents, func(a sessionhost.Subagent) bool { return a.Kind == sessionhost.KindShell && a.End == "" }):
		return signOpenShell
	}
	return ""
}

// nudgeText is built from Admiral's own words only: nothing a ship or its crew wrote is typed back into it.
func nudgeText(sign string) string {
	saw := map[string]string{
		signNoReport:  "it is in autopilot, its turn ended, and it has not filed its report",
		signCrewDone:  "its last crew boat went idle and nothing has picked up their work",
		signOpenShell: "a background shell is still marked running and nothing has woken it",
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

func (s *Service) checkStall(sess sessionhost.Session, now time.Time, wait time.Duration) {
	id := sess.Options[sessionhost.OptStopID]
	if !sessionhost.ValidStopID(id) {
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
	if id != st.stop {
		if !st.nudged {
			st.end()
		}
		st.stop, st.since, st.nudged, st.tried = id, now, false, false
	}
	if status(sess, time.Now()) == StatusNeedsYou && reasonOf(sess) != "stop" {
		st.end()
		return
	}
	if !s.takesMessage(sess) {
		return
	}
	if st.crewDone {
		sess.Options = maps.Clone(sess.Options)
		sess.Options[sessionhost.OptCrewDone] = "1"
	}
	_, reported := s.stampOf(sess.Name)
	if signOf(sess, reported) == "" {
		st.end()
		return
	}
	st.crewDone = sess.Options[sessionhost.OptCrewDone] != ""
	sign := stallSign(sess, reported, st.since, now, wait)
	// A message already waiting will reach the ship, and its stop is that message's.
	if sign == "" || st.gaveUp || s.messageWaits(sess.Name) {
		return
	}
	switch {
	case st.nudges >= nudgeCap:
		s.giveUp(sess, st)
	case !st.nudged && !st.tried:
		s.nudge(sess.Name, st, sign)
	}
}

func (s *Service) messageWaits(session string) bool {
	return slices.ContainsFunc(s.State.AdmiralBotMessages(session), func(m state.AdmiralBotMessage) bool { return m.Status == state.MessageWaiting })
}

// nudge sends a stalled ship Admiral's message, through the same store, limits and typing as AdmiralBot's.
func (s *Service) nudge(name string, st *stall, sign string) {
	msg, fleet, code, why := s.addNudge(name, st.stop, nudgeText(sign))
	if code == 0 {
		return
	}
	// A refusal is this stop's one try: asking again each pass would only be refused again.
	st.tried = true
	if code != http.StatusOK {
		fmt.Fprintf(s.log(), "admiral: ship %s: stalled, and not nudged: %s\n", name, why)
		return
	}
	defer s.unposted.Delete(msg.ID)
	if err := s.postMessage(fleet, name, msg); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: stalled, and not nudged: %v\n", name, err)
		return
	}
	st.nudged, st.nudges, st.since = true, st.nudges+1, s.messageTime()
	s.record(outcomes.Record{Ship: name, Event: "stall_nudged", Fields: map[string]any{"sign": sign}}, nil)
}

// addNudge stores the nudge under the ship's lock, with code 0 if the stop it is for has moved on or been answered.
func (s *Service) addNudge(name, stop, text string) (msg state.AdmiralBotMessage, fleet string, code int, why string) {
	defer s.lockShip(name)()
	sess, ok := s.find(name)
	if !ok || !s.takesMessage(sess) || s.messageWaits(name) {
		return msg, "", 0, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	live, answered, err := s.readStopBinding(ctx, sessionhost.PaneID(sess.PaneID))
	if err != nil || !stopStillOpen(stop, live, answered) {
		return msg, "", 0, ""
	}
	if fleet = sess.Options["fleet"]; fleet == "" {
		return msg, "", http.StatusForbidden, "it is in no fleet, so there is no chat to show the message in"
	}
	msg, code, why = s.storeMessage(name, fleet, text, true)
	return msg, fleet, code, why
}

// giveUp tells the engineer once; the ship gets no more nudges until its stall ends.
func (s *Service) giveUp(sess sessionhost.Session, st *stall) {
	st.gaveUp = true
	s.record(outcomes.Record{Ship: sess.Name, Event: "stall_given_up"}, nil)
	if s.PostStallLine == nil {
		return
	}
	name := cmpFirst(sess.Options["name"], sess.Name)
	line := StallLine{Ship: sess.Name, Name: name, Text: fmt.Sprintf("%s stalled and needs the engineer: %d nudges did not get it going again.", name, st.nudges)}
	if err := s.PostStallLine(sess.Options["fleet"], line); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: could not say in the chat that it is stalled: %v\n", sess.Name, err)
	}
}
