// The stall's life on plain values: when one starts and ends, what its nudges count for and when the engineer is told.
package ships

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

// stallDrive shows one stall a run of passes.
type stallDrive struct {
	t     *testing.T
	st    stall
	now   time.Time
	sight stallSight
}

// newStallDrive is a ship with an open task, seen once at its first stop.
func newStallDrive(t *testing.T) *stallDrive {
	d := &stallDrive{t: t, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	d.sight = stallSight{ready: true, sess: sessionhost.Session{Name: "saltpaw", State: "needs_you", Reason: "stop",
		Options:   map[string]string{sessionhost.OptStopID: "one"},
		Subagents: []sessionhost.Subagent{{ID: "b1", Kind: sessionhost.KindShell}}}}
	d.see("first sight", 0, stallNone)
	return d
}

func (d *stallDrive) see(step string, after time.Duration, want stallAct) {
	d.t.Helper()
	d.now = d.now.Add(after)
	if got, _ := d.st.observe(d.sight, d.now, stallWaitDefault); got != want {
		d.t.Fatalf("%s: act = %d, want %d (stall %+v)", step, got, want, d.st)
	}
}

func (d *stallDrive) stop(id string) { d.sight.sess.Options[sessionhost.OptStopID] = id }

// post is the shell having posted the nudge that was due.
func (d *stallDrive) post() { d.st.msg, d.sight.nudge = "botmsg:one", state.MessageWaiting }

// typed posts a nudge and sees it typed.
func (d *stallDrive) typed() {
	d.t.Helper()
	d.post()
	d.sight.nudge = state.MessageDelivered
	d.see("the nudge typed", time.Second, stallNone)
}

func (d *stallDrive) noSign() { d.sight.sess.Subagents = nil }

func TestStallStep(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		run  func(*stallDrive)
	}{
		{"due only once the stop has been held for the wait", func(d *stallDrive) {
			d.see("just short", stallWaitDefault-time.Nanosecond, stallNone)
			d.see("at the wait", time.Nanosecond, stallNudge)
		}},
		{"a posted nudge counts for nothing until it is typed", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.post()
			d.see("still waiting", time.Hour, stallNone)
			if d.st.nudges != 0 {
				d.t.Errorf("nudges = %d, want none counted", d.st.nudges)
			}
		}},
		{"a nudge the ship never leaves its stop after is ignored, then given up", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.typed()
			d.see("inside the wait after it", stallWaitDefault-time.Nanosecond, stallNone)
			d.see("a whole wait after it", time.Nanosecond, stallNudge)
			d.typed()
			d.see("after the second", stallWaitDefault, stallGiveUp)
			d.st.gaveUp = true
			d.see("told once", time.Hour, stallNone)
		}},
		{"the count goes on over the stops that follow typed nudges", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.typed()
			d.stop("two")
			d.see("the next stop", time.Second, stallNone)
			d.see("due again", stallWaitDefault, stallNudge)
			d.typed()
			d.stop("three")
			d.see("the next stop", time.Second, stallNone)
			d.see("the cap", stallWaitDefault, stallGiveUp)
		}},
		{"a nudge typed and answered by a new stop between two passes still counts", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.post()
			d.sight.nudge = state.MessageDelivered
			d.stop("two")
			d.see("typed and stopped again", time.Second, stallNone)
			if d.st.nudges != 1 {
				d.t.Errorf("nudges = %d, want 1", d.st.nudges)
			}
		}},
		{"a new stop before the nudge was typed starts over, and may be nudged itself", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.typed()
			d.see("ignored", stallWaitDefault, stallNudge)
			d.post()
			d.stop("two")
			d.see("a stop of its own", time.Second, stallNone)
			d.stop("three")
			d.see("a stop no nudge came before", time.Second, stallNone)
			if d.st.nudges != 0 {
				d.t.Errorf("nudges = %d, want the count over", d.st.nudges)
			}
			d.sight.nudge = state.MessageUndelivered
			d.see("due", stallWaitDefault, stallNudge)
		}},
		{"a dropped nudge is not posted again at its stop", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.post()
			d.sight.nudge = state.MessageUndelivered
			d.see("dropped", time.Second, stallNone)
			d.see("later", time.Hour, stallNone)
			d.stop("two")
			d.see("the next stop", time.Second, stallNone)
			d.see("due there", stallWaitDefault, stallNudge)
		}},
		{"a nudge refused for good gives the stall up once", func(d *stallDrive) {
			for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
				d.see("due", stallWaitDefault, stallNudge)
				if got := d.st.answer(code); got != stallGiveUp {
					d.t.Fatalf("%d: act = %d, want the give-up", code, got)
				}
				d.see("told once", time.Hour, stallNone)
				// No nudge was typed, so the next stop is a stall of its own.
				d.stop(strconv.Itoa(code))
				d.see("the next stop", time.Second, stallNone)
			}
		}},
		{"a stop that moved on gets no nudge and no give-up", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			if got := d.st.answer(http.StatusConflict); got != stallNone || d.st.gaveUp {
				d.t.Fatalf("act = %d, gaveUp = %t, want neither", got, d.st.gaveUp)
			}
			d.see("later", time.Hour, stallNone)
			d.stop("two")
			d.see("the next stop", time.Second, stallNone)
			d.see("due there", stallWaitDefault, stallNudge)
		}},
		{"a nudge that could not be stored yet is asked for again", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.st.answer(0)
			d.see("the next pass", time.Second, stallNudge)
		}},
		{"a sign that was not the ship's own leaves its stop alone", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.st.disown()
			d.see("later", time.Hour, stallNone)
			d.stop("two")
			d.see("the next stop", time.Second, stallNone)
			d.see("due there", stallWaitDefault, stallNudge)
		}},
		{"a waiting message is left to reach the ship", func(d *stallDrive) {
			d.sight.holds = true
			d.see("holding one", time.Hour, stallNone)
		}},
		{"a ship that takes no message keeps its stall", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.typed()
			d.sight.ready = false
			d.noSign()
			d.see("not ready", time.Hour, stallNone)
			if d.st.nudges != 1 {
				d.t.Errorf("nudges = %d, want 1 kept", d.st.nudges)
			}
		}},
		{"a prompt for the engineer ends the stall", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.typed()
			d.sight.sess.Reason = "permission:Bash"
			d.see("asking", time.Second, stallNone)
			if d.st.nudges != 0 {
				d.t.Errorf("nudges = %d, want the stall ended", d.st.nudges)
			}
		}},
		{"a stop with no sign ends the stall, give-up and all", func(d *stallDrive) {
			d.see("due", stallWaitDefault, stallNudge)
			d.st.gaveUp = true
			d.noSign()
			d.see("no sign", time.Second, stallNone)
			if d.st.gaveUp {
				d.t.Error("gaveUp, want the stall ended")
			}
		}},
		{"the crew-done mark is carried once the hook drops it", func(d *stallDrive) {
			d.noSign()
			d.sight.sess.Options[sessionhost.OptCrewDone] = "1"
			d.stop("two")
			d.see("the mark", time.Second, stallNone)
			d.see("due", stallWaitDefault, stallNudge)
			d.typed()
			delete(d.sight.sess.Options, sessionhost.OptCrewDone)
			d.stop("three")
			d.see("the lead's next stop", time.Second, stallNone)
			d.see("due with no mark", stallWaitDefault, stallNudge)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(newStallDrive(t))
		})
	}
}

// A nudge is typed at a prompt, so it is made of Admiral's words and the sign alone.
func TestNudgeTexts(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, sign := range []string{signNoReport, signCrewDone, signOpenTask} {
		got := nudgeText(sign)
		if !strings.Contains(got, "stalled: ") || strings.Contains(got, "stalled: .") {
			t.Errorf("%s: nudge = %q, want it to say why the ship is stalled", sign, got)
		}
		seen[got] = true
	}
	if len(seen) != 3 {
		t.Errorf("nudges = %v, want one text for each sign", seen)
	}
}
