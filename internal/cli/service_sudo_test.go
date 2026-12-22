// Tests of the service commands run with sudo on a Mac, and of an uninstall launchctl refuses.
package cli

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
)

// underSudo runs the service commands as root on a Mac, with the fake launchctl holding the
// job in the domain of the engineer who typed sudo. HOME stays theirs, as macOS sudo keeps it.
func underSudo(t *testing.T, sudoUID string) *launchdService {
	t.Helper()
	s := newLaunchdService(t, "darwin")
	// Root must not look launchctl up on the engineer's PATH.
	t.Setenv("PATH", t.TempDir())
	prev := serviceEUID
	serviceEUID = func() int { return 0 }
	t.Cleanup(func() { serviceEUID = prev })
	t.Setenv("SUDO_UID", sudoUID)
	engineer, prevHome := os.Getenv("HOME"), serviceHomeOf
	serviceHomeOf = func(uid string) (string, error) {
		if uid != sudoUID {
			return "", errors.New("unknown user " + uid)
		}
		return engineer, nil
	}
	t.Cleanup(func() { serviceHomeOf = prevHome })
	return s
}

func wantNoAdmiralHome(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(os.Getenv("ADMIRAL_HOME")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("root created the engineer's Admiral home: stat = %v", err)
	}
}

func TestServiceUnderSudoActsOnTheEngineersAgent(t *testing.T) {
	// Not the test's own uid, which the process still has here.
	uid := strconv.Itoa(os.Getuid() + 1000)
	for _, c := range []struct {
		verb string
		arm  func(*launchdService)
		did  func(*launchdService) bool
	}{
		{"start", (*launchdService).install, func(s *launchdService) bool { return s.has("running") }},
		{"stop", (*launchdService).running, func(s *launchdService) bool { return !s.has("loaded") }},
		{"restart", (*launchdService).running, func(s *launchdService) bool { return s.starts() == "2" }},
	} {
		// `sudo -H` and `sudo -i` swap HOME for root's.
		for _, sudo := range []string{"sudo", "sudo -H"} {
			t.Run(sudo+" "+c.verb, func(t *testing.T) {
				s := underSudo(t, uid)
				s.domain = "gui/" + uid
				s.target = s.domain + "/" + ServiceLabel
				t.Setenv("DOMAIN", s.domain)
				t.Setenv("TARGET", s.target)
				c.arm(s)
				if sudo == "sudo -H" {
					t.Setenv("HOME", t.TempDir())
				}
				s.mustRun(c.verb)
				wantNoAdmiralHome(t)
				if !c.did(s) {
					t.Errorf("%s reported success without doing it: calls = %q", c.verb, s.changes())
				}
				for _, call := range s.changes() {
					if !strings.Contains(call, s.domain) {
						t.Errorf("%s acted outside the engineer's domain: %q", c.verb, call)
					}
				}
			})
		}
	}
}

// A variable left in an ordinary shell must not send the commands to another user.
func TestServiceUnderSudoIsNotAssumedFromSudoUIDAlone(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	t.Setenv("SUDO_UID", strconv.Itoa(os.Getuid()+1000))
	s.running()
	s.mustRun("stop")
	s.wantChanges("bootout " + s.target)
}

func TestServiceAsRootWithNoEngineerToActForSaysWhatToRun(t *testing.T) {
	for _, sudoUID := range []string{"", "0"} {
		for _, verb := range []string{"start", "stop", "restart"} {
			t.Run(verb+" with SUDO_UID "+strconv.Quote(sudoUID), func(t *testing.T) {
				s := underSudo(t, sudoUID)
				if verb == "start" {
					s.install()
				} else {
					s.running()
				}
				err := s.run(verb)
				if err == nil || !strings.Contains(err.Error(), "admiral service "+verb) {
					t.Errorf("%s = %v, want an error saying what to run", verb, err)
				}
				if strings.Contains(s.out.String(), verb+" done") {
					t.Errorf("%s claimed success: %q", verb, s.out.String())
				}
				s.wantChanges()
				wantNoAdmiralHome(t)
			})
		}
	}
}

func TestServiceOnAMacUninstallReportsAnAgentItCannotUnload(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.set("bootout-fails", "")
	err := s.run("uninstall")
	if err == nil || !strings.Contains(err.Error(), "Operation not permitted") {
		t.Errorf("uninstall = %v, want launchctl's bootout failure", err)
	}
	if strings.Contains(s.out.String(), "no longer start") {
		t.Errorf("uninstall claimed success: %q", s.out.String())
	}
	if _, err := os.Stat(s.plist); err != nil {
		t.Errorf("uninstall removed the plist of a loaded job: %v", err)
	}

	unsure := newLaunchdService(t, "darwin")
	unsure.running()
	unsure.set("wrong-domain", "")
	if err := unsure.run("uninstall"); err == nil || !strings.Contains(err.Error(), "Boot-out failed: 125") {
		t.Errorf("uninstall = %v, want launchctl's bootout failure", err)
	}
	if _, err := os.Stat(unsure.plist); err != nil {
		t.Errorf("uninstall removed a plist it couldn't unload: %v", err)
	}

	// A job that isn't loaded makes bootout fail too, and there is nothing to report.
	newLaunchdService(t, "darwin").mustRun("uninstall")
}
