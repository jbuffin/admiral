package ships

import (
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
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
