// The stall rule on plain session values: its signs, what excludes a ship and when the wait is over.
package ships

import (
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

const stallWaitDefault = 10 * time.Minute

// crewDoneKey is the crew-done marker's name in Session.Options.
var crewDoneKey = strings.TrimPrefix(sessionhost.CrewDoneOption, sessionhost.Prefix)

type stallInput struct {
	sess     sessionhost.Session
	reported bool
	held     time.Duration // since Admiral first saw the stop id
}

func TestStallSign(t *testing.T) {
	t.Parallel()
	seen := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	shell := sessionhost.Subagent{ID: "b1", Start: "2026-12-01T08:59:00Z", Kind: sessionhost.KindShell}
	autopilot := func(in *stallInput) { in.sess.Options["autopilot"] = "1" }
	crewDone := func(in *stallInput) { in.sess.Options[crewDoneKey] = "1" }
	openShell := func(in *stallInput) { in.sess.Subagents = []sessionhost.Subagent{shell} }
	signs := []struct {
		name, want string
		add        func(*stallInput)
	}{
		{"autopilot with no report", signNoReport, autopilot},
		{"last crew boat went idle", signCrewDone, crewDone},
		{"shell task left open", signOpenShell, openShell},
	}
	sign := func(add func(*stallInput), change func(*stallInput)) string {
		in := stallInput{held: stallWaitDefault, sess: sessionhost.Session{Name: "saltpaw", State: "needs_you", Reason: "stop",
			Options: map[string]string{}}}
		add(&in)
		if change != nil {
			change(&in)
		}
		return stallSign(in.sess, in.reported, seen, seen.Add(in.held), stallWaitDefault)
	}

	for _, s := range signs {
		t.Run(s.name, func(t *testing.T) {
			if got := sign(s.add, nil); got != s.want {
				t.Errorf("held for the wait: sign = %q, want %q", got, s.want)
			}
			if got := sign(s.add, func(in *stallInput) { in.held = stallWaitDefault - time.Nanosecond }); got != "" {
				t.Errorf("just short of the wait: sign = %q, want none", got)
			}
			if got := sign(s.add, func(in *stallInput) { in.held = 24 * time.Hour }); got != s.want {
				t.Errorf("long past the wait: sign = %q, want %q", got, s.want)
			}
		})
	}

	// Each row takes a stalled ship and changes the one thing that makes it not stalled.
	for _, c := range []struct {
		name, want string
		add        func(*stallInput)
		change     func(*stallInput)
	}{
		{"a dead pane", signOpenShell, openShell, func(in *stallInput) { in.sess.PaneDead = true }},
		{"a working ship", signOpenShell, openShell, func(in *stallInput) { in.sess.State, in.sess.Reason = "working", "" }},
		{"a question", signOpenShell, openShell, func(in *stallInput) { in.sess.Reason = "question" }},
		{"a permission prompt", signCrewDone, crewDone, func(in *stallInput) { in.sess.Reason = "permission:Bash" }},
		{"a notification", signNoReport, autopilot, func(in *stallInput) { in.sess.Reason = "notification" }},
		{"a scout", signNoReport, autopilot, func(in *stallInput) { in.sess.Options["scout"] = "1" }},
		{"a ship returning to port", signOpenShell, openShell, func(in *stallInput) { in.sess.Options[sessionhost.OptReturning] = "sent" }},
		{"a ship being handed", signOpenShell, openShell, func(in *stallInput) { in.sess.Options[sessionhost.OptHanding] = "1" }},
		{"autopilot that filed its report", signNoReport, autopilot, func(in *stallInput) { in.reported = true }},
		{"an engineer's ship at a plain stop", signNoReport, autopilot, func(in *stallInput) { delete(in.sess.Options, "autopilot") }},
		{"a shell task that ended", signOpenShell, openShell, func(in *stallInput) { in.sess.Subagents[0].End = "2026-12-01T08:59:30Z" }},
		{"an open subagent, not a shell", signOpenShell, openShell, func(in *stallInput) { in.sess.Subagents[0].Kind = sessionhost.KindSubagent }},
	} {
		t.Run(c.name, func(t *testing.T) {
			// openShell shares one entry between rows, so each call gets its own copy.
			add := func(in *stallInput) {
				c.add(in)
				in.sess.Subagents = append([]sessionhost.Subagent(nil), in.sess.Subagents...)
			}
			if got := sign(add, nil); got != c.want {
				t.Errorf("the stalled ship: sign = %q, want %q", got, c.want)
			}
			if got := sign(add, c.change); got != "" {
				t.Errorf("%s: sign = %q, want none", c.name, got)
			}
		})
	}
}
