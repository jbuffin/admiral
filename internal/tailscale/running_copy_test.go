// The running check says what a person on each platform does to get Tailscale running.
package tailscale

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

// The tray app is running when nobody is logged in, so the check must not say it isn't.
func TestRunningCheckStillSaysLoggedOutOnWindows(t *testing.T) {
	t.Cleanup(computer.SetGOOS("windows"))
	status := []byte(strings.Replace(okStatus, `"Running"`, `"NeedsLogin"`, 1))
	c, _ := Evaluate(status, nil, []byte(`{`+web("443", "http://127.0.0.1:7420")+`}`), nil, "7420").Check(CheckRunning)
	if c.OK || !strings.Contains(c.Detail, "logged out") {
		t.Errorf("running check = %+v, want logged out", c)
	}
}

func TestRunningCheckNamesTheTrayAppAndRunUnattendedOnWindows(t *testing.T) {
	const want = "Tailscale isn't running: open the Tailscale app, or turn on Run Unattended in Tailscale so remote access survives quitting it."
	serve := []byte(`{` + web("443", "http://127.0.0.1:7420") + `}`)
	for _, state := range []string{"Stopped", "NoState", ""} {
		status := []byte(strings.Replace(okStatus, `"Running"`, `"`+state+`"`, 1))
		t.Run("windows "+state, func(t *testing.T) {
			t.Cleanup(computer.SetGOOS("windows"))
			c, _ := Evaluate(status, nil, serve, nil, "7420").Check(CheckRunning)
			if c.OK || c.Detail != want {
				t.Errorf("running check = %+v, want the detail %q", c, want)
			}
		})
		for _, goos := range []string{"darwin", "linux"} {
			t.Run(goos+" "+state, func(t *testing.T) {
				t.Cleanup(computer.SetGOOS(goos))
				c, _ := Evaluate(status, nil, serve, nil, "7420").Check(CheckRunning)
				if c.OK || !strings.HasSuffix(c.Detail, "; start it and log in") {
					t.Errorf("running check = %+v, want the start and log in advice", c)
				}
			})
		}
	}
}
