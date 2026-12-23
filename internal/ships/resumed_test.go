package ships

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/state"
)

func TestTheRunALaunchResumesIsReadFromItsFirstLine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, kind, text, want string }{
		{"a bare resume line with a briefing after it", "commodore", "\nresume windows-port-1150\n\nThis continues a build.", "windows-port-1150"},
		{"the Commodore command", "commodore", "/commodore resume run_7.2", "run_7.2"},
		{"another skill's command", "commodore", "/review resume run-7", ""},
		{"prose that mentions a resume", "commodore", "Please resume run-7 when you can.", ""},
		{"words after the run", "commodore", "resume run-7 and then stop", ""},
		{"a run name that climbs out of a directory", "commodore", "resume run..7", ""},
		{"a run name that starts like a flag", "commodore", "resume -run-7", ""},
		{"a launch without Commodore", "none", "resume run-7", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := resumedRun(launcher.Request{Skill: launcher.Skill{Kind: c.kind}, Text: c.text})
			if got != c.want || ok != (c.want != "") {
				t.Errorf("resumedRun(%q) = %q, %v; want %q, %v", c.text, got, ok, c.want, c.want != "")
			}
		})
	}
}

func TestTheRunALaunchResumesIsNotReadFromASourcesOrder(t *testing.T) {
	t.Parallel()
	req := launcher.Request{Skill: launcher.Skill{Kind: "commodore"}, Source: "tracker", Text: "resume run-7"}
	if got, ok := resumedRun(req); ok {
		t.Errorf("resumedRun of an order's text = %q, want none", got)
	}
}

func TestAResumedShipContinuesOnlyItsOwnBuild(t *testing.T) {
	t.Parallel()
	const (
		issueA = "github.com/acme/widgets/issues/1"
		issueB = "github.com/acme/widgets/issues/2"
		other  = "github.com/acme/gadgets/issues/1"
	)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name   string
		change func(next, earlier *state.LaunchRecord)
		want   bool
	}{
		{"the same run and issues", func(_, _ *state.LaunchRecord) {}, true},
		{"the same run, another issue of the repository", func(n, _ *state.LaunchRecord) { n.Issues = []string{issueB} }, true},
		{"the same run, the resume naming no issues", func(n, _ *state.LaunchRecord) { n.Issues = nil }, true},
		{"the same run, issues of another repository", func(n, _ *state.LaunchRecord) { n.Issues = []string{other} }, false},
		{"another fleet", func(n, _ *state.LaunchRecord) { n.Fleet = "home" }, false},
		{"launched at the same time", func(n, e *state.LaunchRecord) { e.Launched = n.Launched }, false},
		{"launched later", func(n, e *state.LaunchRecord) { e.Launched = n.Launched.Add(time.Second) }, false},
		{"another run on the same issues", func(_, e *state.LaunchRecord) { e.Run = "run-8" }, false},
		{"an earlier ship of no run, the same issues", func(_, e *state.LaunchRecord) { e.Run = "" }, true},
		{"an earlier ship of no run, more issues", func(_, e *state.LaunchRecord) { e.Run, e.Issues = "", []string{issueA, issueB} }, false},
		{"neither ship of a run nor issues", func(n, e *state.LaunchRecord) { e.Run, e.Issues, n.Issues = "", nil, nil }, false},
		{"the next ship resumes nothing", func(n, e *state.LaunchRecord) { n.Run, e.Run = "", "" }, false},
		{"the earlier ship without Commodore", func(_, e *state.LaunchRecord) { e.SkillKind = "none" }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			next := state.LaunchRecord{Fleet: "work", SkillKind: "commodore", Run: "run-7", Issues: []string{issueA}, Launched: at}
			earlier := next
			earlier.Launched = at.Add(-time.Hour)
			c.change(&next, &earlier)
			if got := sameBuild(next, earlier); got != c.want {
				t.Errorf("sameBuild(%+v, %+v) = %v, want %v", next, earlier, got, c.want)
			}
		})
	}
}
