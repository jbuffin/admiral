// The pass loop over stalled ships: the nudge it types, what it records, and when it stops.
package ships

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

type fleetStallLine struct {
	fleet string
	line  StallLine
}

// stallRig is a msgRig that records the give-up lines too.
type stallRig struct {
	*msgRig
	lines []fleetStallLine // guarded by mu
}

func newStallRig(t *testing.T) *stallRig {
	t.Helper()
	r := &stallRig{msgRig: newMsgRig(t, newNextRig(t))}
	r.s.PostStallLine = func(fleet string, l StallLine) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.lines = append(r.lines, fleetStallLine{fleet, l})
		return nil
	}
	return r
}

func (r *stallRig) stallLines() []fleetStallLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]fleetStallLine(nil), r.lines...)
}

func (r *stallRig) autopilot(t *testing.T) {
	t.Helper()
	r.option(t, "-t", "=saltpaw:", "@admiral-autopilot", "1")
}

func (r *stallRig) crewDone(t *testing.T) {
	t.Helper()
	r.option(t, "-p", "-t", "saltpaw", sessionhost.CrewDoneOption, "1")
}

// openShell records a background shell with no end.
func (r *stallRig) openShell(t *testing.T) {
	t.Helper()
	b, err := json.Marshal([]sessionhost.Subagent{{ID: "b1", Type: "bash", Start: "2026-12-01T08:59:00Z", Kind: sessionhost.KindShell}})
	if err != nil {
		t.Fatal(err)
	}
	r.option(t, "-p", "-t", "saltpaw", sessionhost.SubagentsOption, string(b))
	if sess, ok := r.s.find("saltpaw"); !ok || len(sess.Subagents) != 1 {
		t.Fatalf("subagents = %+v, want the open shell the rig set", sess.Subagents)
	}
}

func (r *stallRig) closeShell(t *testing.T) {
	t.Helper()
	r.option(t, "-p", "-u", "-t", "saltpaw", sessionhost.SubagentsOption)
}

// stop ends the turn with a new stop id and has Admiral see it.
func (r *stallRig) stop(t *testing.T) {
	t.Helper()
	r.endTurn(t)
	r.passes()
}

// nextTurn is a turn Admiral sees working that ends at a new stop.
func (r *stallRig) nextTurn(t *testing.T) {
	t.Helper()
	r.turn(t, "working", "")
	r.passes()
	r.stop(t)
}

func (r *stallRig) nudges() []state.AdmiralBotMessage {
	var out []state.AdmiralBotMessage
	for _, m := range r.s.State.AdmiralBotMessages("saltpaw") {
		if m.Nudge {
			out = append(out, m)
		}
	}
	return out
}

// nudged ticks until n nudges have been typed in all and a pass has seen the last one, then stops the loop.
func (r *stallRig) nudged(t *testing.T, n int) {
	t.Helper()
	r.until(t, "nudge "+strconv.Itoa(n)+" to be typed", func() bool {
		got := r.nudges()
		return len(got) == n && got[n-1].Status == state.MessageDelivered && strings.Count(r.screen(t), messageLead) >= n
	})
	r.halt()
	// The wait after a nudge runs from the pass that finds it typed, so the clock must not move before one has.
	r.passes()
}

// untouched checks that Admiral sent the ship nothing at all.
func (r *stallRig) untouched(t *testing.T) {
	t.Helper()
	if got := r.s.State.AdmiralBotMessages("saltpaw"); len(got) != 0 {
		t.Errorf("messages = %+v, want none", got)
	}
	if got := r.chatPosts(); len(got) != 0 {
		t.Errorf("chat posts = %+v, want none", got)
	}
	if got := r.screen(t); strings.Contains(got, messageLead) {
		t.Errorf("pane = %q, want nothing typed", got)
	}
}

// records closes the outcome log, which writes on its own goroutine, and reads saltpaw's records of one event.
func (r *stallRig) records(t *testing.T, event string) []map[string]any {
	t.Helper()
	r.s.Outcomes.Close()
	return outcomeLines(t, r.home, "saltpaw", event)
}

func TestAStalledShipIsTypedOneNudgeWithAChatPostAndARecord(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, sign string
		add        func(*stallRig, *testing.T)
	}{
		{"autopilot with no report", signNoReport, (*stallRig).autopilot},
		{"last crew boat went idle", signCrewDone, (*stallRig).crewDone},
		{"shell task left open", signOpenTask, (*stallRig).openShell},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newStallRig(t)
			hub := seedItems(r.s)
			c.add(r, t)
			r.stop(t)
			r.advance(stallWaitDefault)

			r.nudged(t, 1)
			r.passes()

			msgs := r.s.State.AdmiralBotMessages("saltpaw")
			if len(msgs) != 1 || !msgs[0].Nudge {
				t.Fatalf("messages = %+v, want one nudge", msgs)
			}
			msg := msgs[0]
			if got := r.chatPosts(); len(got) != 1 || got[0].fleet != "work" || got[0].session != "saltpaw" || got[0].id != msg.ID || got[0].text != msg.Text || got[0].nudge != c.sign {
				t.Errorf("chat posts = %+v, want the nudge %+v once with sign %q", got, msg, c.sign)
			}
			if got := r.screen(t); strings.Contains(got, replyLine) {
				t.Errorf("pane = %q, want the nudge typed with no reply line", got)
			}
			if got := r.records(t, "stall_nudged"); len(got) != 1 || got[0]["sign"] != c.sign {
				t.Errorf("stall_nudged records = %v, want one with sign %q", got, c.sign)
			}
			if n := hub.count(); n != 0 {
				t.Errorf("GitHub calls = %d, want none for a nudge", n)
			}
		})
	}
}

func TestAShipWaitingOnTheEngineerIsNeverTypedAnything(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, reason string
		sign         bool
	}{
		{"at a question", "question", true},
		{"at a permission prompt", "permission:Bash", true},
		{"at a notification", "notification", true},
		{"at a plain stop with no sign", "stop", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newStallRig(t)
			if c.sign {
				r.openShell(t)
			}
			r.endTurn(t)
			r.turn(t, "needs_you", c.reason)
			r.passes()
			r.advance(time.Hour)
			r.passes()
			r.untouched(t)

			// The same ship once stalled, so the silence above is the rule's.
			r.openShell(t)
			r.stop(t)
			r.advance(stallWaitDefault)
			r.nudged(t, 1)
		})
	}
}

func TestABusyShipIsNotNudged(t *testing.T) {
	t.Parallel()
	t.Run("working", func(t *testing.T) {
		t.Parallel()
		r := newStallRig(t)
		r.openShell(t)
		r.turn(t, "working", "")
		r.passes()
		r.advance(time.Hour)
		r.passes()
		r.untouched(t)

		r.stop(t)
		r.advance(stallWaitDefault)
		r.nudged(t, 1)
	})
	t.Run("left its stop before the wait ran out", func(t *testing.T) {
		t.Parallel()
		r := newStallRig(t)
		r.openShell(t)
		r.stop(t)
		r.advance(stallWaitDefault - time.Minute)
		r.passes()
		r.nextTurn(t)
		r.advance(stallWaitDefault - time.Minute)
		r.passes()
		r.untouched(t)

		r.advance(time.Minute)
		r.nudged(t, 1)
	})
	t.Run("one on its way back to port, which takes no message", func(t *testing.T) {
		t.Parallel()
		r := newStallRig(t)
		r.openShell(t)
		r.s.returning.Store("saltpaw", true)
		r.stop(t)
		r.advance(time.Hour)
		r.passes()
		r.untouched(t)

		r.s.returning.Delete("saltpaw")
		r.stop(t)
		r.advance(stallWaitDefault)
		r.nudged(t, 1)
	})
}

// A nudged ship is seen working before it stops again, as a real one is: that turn must not start a new count.
func TestAStallIsNudgedTwiceThenGivenUpOnceUntilItClears(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.openShell(t)
	r.stop(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 1)
	r.nextTurn(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 2)
	r.nextTurn(t)
	if got := r.stallLines(); len(got) != 0 {
		t.Fatalf("stall lines = %+v before the second nudge's wait ran out, want none", got)
	}

	r.advance(stallWaitDefault)
	r.until(t, "the give-up line", func() bool { return len(r.stallLines()) > 0 })
	r.halt()
	r.advance(time.Hour)
	r.passes()

	if got := r.stallLines(); len(got) != 1 || got[0].fleet != "work" || got[0].line.Ship != "saltpaw" || !strings.Contains(got[0].line.Text, "engineer") {
		t.Errorf("stall lines = %+v, want one in fleet work saying saltpaw needs the engineer", got)
	}
	if got := r.nudges(); len(got) != 2 {
		t.Errorf("nudges = %+v, want two", got)
	}
	if got := r.s.State.AdmiralBotMessages("saltpaw"); len(got) != 2 {
		t.Errorf("messages = %+v, want the give-up line kept off the ship", got)
	}
	if got := r.chatPosts(); len(got) != 2 {
		t.Errorf("chat posts = %+v, want only the two nudges", got)
	}

	// A stop with no sign ends the stall, so the next one is nudged again.
	r.closeShell(t)
	r.nextTurn(t)
	r.openShell(t)
	r.nextTurn(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 3)

	if got := r.records(t, "stall_given_up"); len(got) != 1 {
		t.Errorf("stall_given_up records = %v, want one", got)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "stall_nudged"); len(got) != 3 {
		t.Errorf("stall_nudged records = %v, want three", got)
	}
}

// The lead's own turn clears the mark, and the stall goes on without it.
func TestACrewDoneStallIsNudgedTwiceThenGivenUp(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.crewDone(t)
	r.stop(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 1)
	r.option(t, "-p", "-u", "-t", "saltpaw", sessionhost.CrewDoneOption)
	r.nextTurn(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 2)
	r.nextTurn(t)
	r.advance(stallWaitDefault)
	r.until(t, "the give-up line", func() bool { return len(r.stallLines()) > 0 })
	r.halt()

	if got := r.records(t, "stall_given_up"); len(got) != 1 {
		t.Errorf("stall_given_up records = %v, want one", got)
	}
	got := outcomeLines(t, r.home, "saltpaw", "stall_nudged")
	if len(got) != 2 || got[0]["sign"] != signCrewDone || got[1]["sign"] != signCrewDone {
		t.Errorf("stall_nudged records = %v, want two for crew_done", got)
	}
}

func TestANudgeTheMessageLimitRefusesGivesUpOnceAndSaysSo(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	log := &lockedLog{}
	r.s.Log = log
	r.openShell(t)
	r.s.msgMu.Lock()
	r.s.msgSent = map[string][]time.Time{"work/saltpaw": slices.Repeat([]time.Time{r.now}, messageLimit)}
	r.s.msgMu.Unlock()
	r.stop(t)
	r.advance(stallWaitDefault)
	r.passes()
	// The hour is over, and the stall is the one already given up.
	r.advance(messageWindow)
	r.passes()
	r.untouched(t)
	if got := strings.Count(log.String(), "not nudged"); got != 1 {
		t.Errorf("log = %q, want the refusal said once", log.String())
	}
	if got := r.stallLines(); len(got) != 1 || got[0].fleet != "work" || !strings.Contains(got[0].line.Text, "could not nudge") {
		t.Errorf("stall lines = %+v, want one saying Admiral could not nudge it", got)
	}

	r.nextTurn(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 1)
	if got := r.records(t, "stall_given_up"); len(got) != 1 {
		t.Errorf("stall_given_up records = %v, want one", got)
	}
}

// A ship in no fleet is refused its nudge, and has no chat for the line either.
func TestANudgeRefusedForWantOfAFleetIsRecordedAsGivenUp(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.openShell(t)
	r.option(t, "-u", "-t", "=saltpaw:", "@admiral-fleet")
	r.stop(t)
	r.advance(stallWaitDefault)
	r.passes()
	r.advance(stallWaitDefault)
	r.passes()

	r.untouched(t)
	if got := r.stallLines(); len(got) != 0 {
		t.Errorf("stall lines = %+v, want none with no chat to show them", got)
	}
	if got := r.records(t, "stall_given_up"); len(got) != 1 {
		t.Errorf("stall_given_up records = %v, want one", got)
	}
}

// postedAndHeld stalls the ship and posts its nudge with typing held off, and gives the stop it is for.
func (r *stallRig) postedAndHeld(t *testing.T) string {
	t.Helper()
	r.openShell(t)
	// As a delivery already running does, this keeps the pass from starting another.
	r.s.delivering.Store("saltpaw", true)
	id := r.endTurn(t)
	r.passes()
	r.advance(stallWaitDefault)
	r.passes()
	if got := r.nudges(); len(got) != 1 || got[0].Status != state.MessageWaiting || got[0].Stop != id {
		t.Fatalf("nudges = %+v, want one waiting for stop %s", got, id)
	}
	r.s.delivering.Delete("saltpaw")
	return id
}

// neverTyped checks that the held nudge was dropped and nothing says it was typed.
func (r *stallRig) neverTyped(t *testing.T) {
	t.Helper()
	if got := r.nudges(); len(got) != 1 || got[0].Status != state.MessageUndelivered {
		t.Errorf("nudges = %+v, want the one dropped as undelivered", got)
	}
	if got := r.screen(t); strings.Contains(got, messageLead) {
		t.Errorf("pane = %q, want nothing typed", got)
	}
	if got := r.records(t, "stall_nudged"); len(got) != 0 {
		t.Errorf("stall_nudged records = %v, want none", got)
	}
}

func TestANudgeForAStopTheEngineerAnsweredIsNeverTypedAtALaterOne(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.postedAndHeld(t)
	r.closeShell(t)
	r.endTurn(t)
	r.passes()
	r.advance(stallWaitDefault)
	r.passes()
	r.neverTyped(t)
}

func TestANudgeForAStopSomeoneElseAnsweredIsDropped(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	id := r.postedAndHeld(t)
	r.option(t, "-p", "-t", "saltpaw", "@admiral-"+sessionhost.OptStopAnswered, id+" engineer")
	r.passes()
	r.neverTyped(t)
}

func TestNoNudgeIsTypedIntoAPromptThatCameAfterThePoll(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.postedAndHeld(t)
	// Set with no Sync, so the cache can still show the plain stop.
	if out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "set-option", "-p", "-t", "saltpaw", "@admiral-reason", "permission:Bash").CombinedOutput(); err != nil {
		t.Fatalf("set the reason: %v: %s", err, out)
	}
	r.s.deliverMessage("saltpaw")

	if got := r.screen(t); strings.Contains(got, messageLead) {
		t.Errorf("pane = %q, want nothing typed into a permission prompt", got)
	}
	if got := r.nudges(); len(got) != 1 || got[0].Status == state.MessageDelivered {
		t.Errorf("nudges = %+v, want the one not delivered", got)
	}
}

// The rig's pane never leaves its stop, as when Enter is swallowed: the nudge counts as ignored.
func TestANudgeThatLeavesTheShipAtItsStopIsFollowedByAnotherThenGivenUp(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.openShell(t)
	r.stop(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 1)
	r.advance(stallWaitDefault)
	r.nudged(t, 2)
	r.advance(stallWaitDefault)
	r.until(t, "the give-up line", func() bool { return len(r.stallLines()) > 0 })
	r.halt()

	if got := r.records(t, "stall_given_up"); len(got) != 1 {
		t.Errorf("stall_given_up records = %v, want one", got)
	}
}

func TestAStallNudgedBeforeARestartIsStillNudgedAtTheStopItsNudgeAnswered(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.openShell(t)
	r.stop(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 1)

	r.s.stalls = nil // what a restart forgets
	r.passes()
	r.advance(stallWaitDefault)
	r.nudged(t, 2)
}

func TestAStalledStopSomeoneElseAnsweredIsNotAskedAboutAgain(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.openShell(t)
	id := r.endTurn(t)
	r.option(t, "-p", "-t", "saltpaw", "@admiral-"+sessionhost.OptStopAnswered, id+" engineer")
	r.passes()
	r.advance(stallWaitDefault)
	r.passes()

	r.untouched(t)
	if st := r.s.stalls["saltpaw"]; st == nil || !st.spent {
		t.Errorf("stall = %+v, want its stop marked as getting no nudge", st)
	}
}

// A mark set for the whole server is inherited by every pane and session, and says nothing about this ship.
func TestNoStallComesFromAMarkSetForTheWholeServer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, option, key string
		own               func(*stallRig, *testing.T)
	}{
		{"autopilot", "@admiral-autopilot", sessionhost.OptAutopilot, (*stallRig).autopilot},
		{"crew done", sessionhost.CrewDoneOption, sessionhost.OptCrewDone, (*stallRig).crewDone},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newStallRig(t)
			// A ship with no value of its own, which is what lets the server's one show through.
			r.option(t, "-u", "-t", "=saltpaw:", "@admiral-autopilot")
			r.option(t, "-g", c.option, "1")
			if sess, ok := r.s.find("saltpaw"); !ok || sess.Options[c.key] != "1" {
				t.Fatalf("options = %v, want the server's mark inherited", sess.Options)
			}
			r.stop(t)
			r.advance(stallWaitDefault)
			r.passes()
			r.untouched(t)

			c.own(r, t)
			r.stop(t)
			r.advance(stallWaitDefault)
			r.nudged(t, 1)
		})
	}
}

func TestAShipHoldingAWaitingMessageIsLeftToIt(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.openShell(t)
	// Held back as one still being put in the chat is, so it waits through the stall wait.
	r.s.unposted.Store("botmsg:one", true)
	if err := r.s.State.AddAdmiralBotMessage("saltpaw", "work", "botmsg:one", "alpha", r.now); err != nil {
		t.Fatal(err)
	}
	r.stop(t)
	r.advance(stallWaitDefault)
	r.passes()
	if got, want := r.statuses(), "alpha="+state.MessageWaiting; got != want {
		t.Fatalf("messages = %q, want %q", got, want)
	}

	r.s.unposted.Delete("botmsg:one")
	r.delivered(t, "alpha")
	r.halt()
	r.advance(stallWaitDefault)
	r.passes()

	if got := r.nudges(); len(got) != 0 {
		t.Errorf("nudges = %+v, want none at the stop the message answered", got)
	}
	if got := r.records(t, "stall_nudged"); len(got) != 0 {
		t.Errorf("stall_nudged records = %v, want none", got)
	}
}

// The engineer prompting a stop no nudge answered ends the stall, so both nudges are owed again.
func TestANewStopAfterOneNoNudgeAnsweredStartsTheCountOver(t *testing.T) {
	t.Parallel()
	r := newStallRig(t)
	r.openShell(t)
	r.stop(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 1)
	r.nextTurn(t) // not nudged: the engineer prompts it before the wait runs out
	r.nextTurn(t)
	r.advance(stallWaitDefault)
	r.nudged(t, 2)
	r.nextTurn(t)
	r.advance(stallWaitDefault)

	r.nudged(t, 3)

	if got := r.stallLines(); len(got) != 0 {
		t.Errorf("stall lines = %+v, want none", got)
	}
}

func TestTheStallWaitIsSetByItsEnvVariable(t *testing.T) {
	t.Setenv("ADMIRAL_STALL_WAIT", "3m")
	r := newStallRig(t)
	r.openShell(t)
	r.stop(t)
	r.advance(3*time.Minute - time.Second)
	r.passes()
	r.untouched(t)

	// The nudge is posted within the pass, so there is nothing to wait for.
	r.advance(time.Second)
	r.passes()
	if got := r.nudges(); len(got) != 1 {
		t.Errorf("nudges = %+v, want one at the wait the variable sets", got)
	}
}
