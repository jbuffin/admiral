// Tests of `admiral service start`, `stop` and `restart` against a fake launchctl.
package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
)

// The fake keeps one LaunchAgent's state in files, and fails as launchd does when a
// command doesn't fit that state. Shell builtins, /bin/rm and /bin/cp only: PATH holds nothing else.
const fakeLaunchctl = `#!/bin/sh
echo "$*" >> "$STATE/calls"
start() {
	: > "$STATE/running"
	n=0
	[ -f "$STATE/starts" ] && read n < "$STATE/starts"
	echo $((n + 1)) > "$STATE/starts"
}
missing() { echo "Could not find service" >&2; exit 113; }
# Nobody is signed in, so the login domain doesn't exist.
if [ -f "$STATE/no-domain" ]; then
	case "$1" in print|bootstrap|bootout|kickstart) echo "Could not find domain for user gui" >&2; exit 112 ;; esac
fi
case "$1" in
print)
	[ -f "$STATE/wrong-domain" ] && { echo "Could not print domain: 125: Domain does not support specified action" >&2; exit 125; }
	[ -f "$STATE/print-fails" ] && { echo "Could not print service: 5: Input/output error" >&2; exit 5; }
	[ "$2" = "$TARGET" ] && [ -f "$STATE/loaded" ] || missing
	if [ -f "$STATE/draining" ]; then
		read n < "$STATE/draining"
		if [ "$n" -gt 1 ]; then
			echo $((n - 1)) > "$STATE/draining"
		else
			/bin/rm -f "$STATE/draining" "$STATE/loaded" "$STATE/running"
		fi
	fi
	;;
bootstrap)
	busy=0
	[ -f "$STATE/busy" ] && read busy < "$STATE/busy"
	if [ "$busy" -gt 0 ] || [ -f "$STATE/loaded" ] || [ "$2" != "$DOMAIN" ] || [ ! -f "$3" ]; then
		[ "$busy" -gt 0 ] && echo $((busy - 1)) > "$STATE/busy"
		echo "Bootstrap failed: 5: Input/output error" >&2
		exit 5
	fi
	: > "$STATE/loaded"
	start
	;;
bootout)
	[ -f "$STATE/wrong-domain" ] && { echo "Boot-out failed: 125: Domain does not support specified action" >&2; exit 125; }
	[ "$2" = "$TARGET" ] && [ -f "$STATE/loaded" ] || { echo "Boot-out failed: 3: No such process" >&2; exit 3; }
	[ -f "$STATE/bootout-fails" ] && { echo "Boot-out failed: 1: Operation not permitted" >&2; exit 1; }
	if [ -f "$STATE/drain" ]; then
		/bin/cp "$STATE/drain" "$STATE/draining"
	else
		/bin/rm -f "$STATE/loaded" "$STATE/running"
	fi
	;;
kickstart)
	kill=
	[ "$2" = -k ] && { kill=1; shift; }
	[ "$2" = "$TARGET" ] && [ -f "$STATE/loaded" ] || missing
	if [ -n "$kill" ] || [ ! -f "$STATE/running" ]; then start; fi
	;;
enable) ;;
*)
	echo "Unrecognized subcommand: $1" >&2
	exit 64
	;;
esac
exit 0
`

type launchdService struct {
	t      *testing.T
	state  string
	out    bytes.Buffer
	plist  string
	domain string
	target string
}

// newLaunchdService runs the service commands as the given OS with a temp HOME and the fake
// launchctl alone on PATH, so the real one is out of reach.
func newLaunchdService(t *testing.T, goos string) *launchdService {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake launchctl is a /bin/sh script")
	}
	home, bin := t.TempDir(), t.TempDir()
	domain := "gui/" + strconv.Itoa(os.Getuid())
	s := &launchdService{
		t:      t,
		state:  t.TempDir(),
		plist:  filepath.Join(home, "Library", "LaunchAgents", "dev.jasonbuffin.admiral.plist"),
		domain: domain,
		target: domain + "/dev.jasonbuffin.admiral",
	}
	testexe.Write(t, filepath.Join(bin, "launchctl"), fakeLaunchctl)
	prevOS, prevSleep, prevRoot := serviceOS, serviceSleep, rootLaunchctl
	serviceOS, serviceSleep, rootLaunchctl = goos, func(time.Duration) {}, filepath.Join(bin, "launchctl")
	t.Cleanup(func() { serviceOS, serviceSleep, rootLaunchctl = prevOS, prevSleep, prevRoot })
	t.Setenv("HOME", home)
	t.Setenv("ADMIRAL_HOME", filepath.Join(t.TempDir(), "admiral-home"))
	t.Setenv("PATH", bin)
	t.Setenv("SHELL", "")
	t.Setenv("STATE", s.state)
	t.Setenv("DOMAIN", s.domain)
	t.Setenv("TARGET", s.target)
	return s
}

func (s *launchdService) write(path, body string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *launchdService) install() { s.write(s.plist, "<plist/>\n") }

func (s *launchdService) set(name, body string) { s.write(filepath.Join(s.state, name), body) }

// running installs the plist with its job loaded and running, as after `service install`.
func (s *launchdService) running() {
	s.install()
	s.set("loaded", "")
	s.set("running", "")
	s.set("starts", "1\n")
}

func (s *launchdService) has(name string) bool {
	_, err := os.Stat(filepath.Join(s.state, name))
	return err == nil
}

// starts counts how many times launchd has started the program.
func (s *launchdService) starts() string {
	b, _ := os.ReadFile(filepath.Join(s.state, "starts"))
	return strings.TrimSpace(string(b))
}

// changes are the launchctl calls that alter something; `print` only looks.
func (s *launchdService) changes() []string {
	b, _ := os.ReadFile(filepath.Join(s.state, "calls"))
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line != "" && !strings.HasPrefix(line, "print ") {
			out = append(out, line)
		}
	}
	return out
}

func (s *launchdService) run(verb string) error {
	s.t.Helper()
	s.out.Reset()
	return Service([]string{verb}, IO{Out: &s.out, Err: &s.out})
}

func (s *launchdService) mustRun(verb string) {
	s.t.Helper()
	if err := s.run(verb); err != nil {
		s.t.Fatalf("service %s: %v", verb, err)
	}
}

func (s *launchdService) wantChanges(want ...string) {
	s.t.Helper()
	if got := s.changes(); strings.Join(got, "|") != strings.Join(want, "|") {
		s.t.Errorf("launchctl calls = %q, want %q", got, want)
	}
}

func TestServiceOnAMacStopUnloadsTheAgentAndKeepsItsPlist(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.mustRun("stop")
	s.wantChanges("bootout " + s.target)
	if s.has("loaded") {
		t.Error("the job is still loaded, so launchd's KeepAlive still owns it")
	}
	if _, err := os.Stat(s.plist); err != nil {
		t.Errorf("stop removed the plist, so start has nothing to load: %v", err)
	}
}

func TestServiceOnAMacStartAfterStopLoadsTheAgentAgain(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.mustRun("stop")
	s.mustRun("start")
	s.wantChanges("bootout "+s.target, "bootstrap "+s.domain+" "+s.plist)
	if !s.has("running") {
		t.Error("the job is not running after start")
	}
}

func TestServiceOnAMacStartRetriesWhileTheOldJobDrains(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.install()
	s.set("busy", "2\n")
	s.mustRun("start")
	if !s.has("running") {
		t.Error("the job is not running after start")
	}
}

func TestServiceOnAMacStartReportsWhatLaunchctlSaid(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.install()
	s.set("busy", "1000\n")
	err := s.run("start")
	if err == nil || !strings.Contains(err.Error(), "Bootstrap failed: 5: Input/output error") {
		t.Errorf("start = %v, want launchctl's bootstrap failure", err)
	}
}

func TestServiceOnAMacStartLeavesARunningAgentAlone(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.mustRun("start")
	if !s.has("running") || s.starts() != "1" {
		t.Errorf("start restarted a running Admiral: starts = %s, calls = %q", s.starts(), s.changes())
	}
}

// A clean exit leaves the job loaded, since KeepAlive restarts only a failed one.
func TestServiceOnAMacStartRunsALoadedAgentThatExited(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.install()
	s.set("loaded", "")
	s.mustRun("start")
	if !s.has("running") {
		t.Errorf("start left the loaded job idle: calls = %q", s.changes())
	}
}

func TestServiceOnAMacStopOfAStoppedServiceSucceeds(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.install()
	s.mustRun("stop")
}

func TestServiceOnAMacStopFailsWhenTheAgentStaysLoaded(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.set("bootout-fails", "")
	err := s.run("stop")
	if err == nil || !strings.Contains(err.Error(), "Operation not permitted") {
		t.Errorf("stop = %v, want launchctl's bootout failure", err)
	}
}

// Exit 125 doesn't say whether the job is loaded.
func TestServiceOnAMacStopFailsWhenLaunchctlCannotLook(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.set("wrong-domain", "")
	err := s.run("stop")
	if err == nil || !strings.Contains(err.Error(), "Boot-out failed: 125") {
		t.Errorf("stop = %v, want launchctl's bootout failure", err)
	}
	if strings.Contains(s.out.String(), "stop done") {
		t.Errorf("stop claimed success: %q", s.out.String())
	}
}

func TestServiceOnAMacStopNamesTheLookThatFailedAfterTheAgentStopped(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.set("print-fails", "")
	err := s.run("stop")
	if err == nil || !strings.Contains(err.Error(), "launchctl print: ") || strings.Contains(err.Error(), "bootout") {
		t.Errorf("stop = %v, want launchctl print's failure and no blame on bootout", err)
	}
}

func TestServiceOnAMacWithNobodySignedIn(t *testing.T) {
	for _, verb := range []string{"stop", "uninstall", "start", "restart"} {
		t.Run(verb, func(t *testing.T) {
			s := newLaunchdService(t, "darwin")
			s.install()
			s.set("no-domain", "")
			err := s.run(verb)
			if verb == "start" || verb == "restart" {
				if err == nil || !strings.Contains(err.Error(), "Could not find domain") {
					t.Errorf("%s = %v, want launchctl's message", verb, err)
				}
				if strings.Contains(s.out.String(), " done") {
					t.Errorf("%s claimed success: %q", verb, s.out.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("%s: %v", verb, err)
			}
			if _, err := os.Stat(s.plist); errors.Is(err, os.ErrNotExist) != (verb == "uninstall") {
				t.Errorf("after %s: stat of the plist = %v", verb, err)
			}
		})
	}
}

func TestServiceOnAMacStopWaitsForTheAgentToDrain(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.set("drain", "3\n")
	s.mustRun("stop")
	if s.has("loaded") {
		t.Error("stop returned while the job was still draining")
	}
}

func TestServiceOnAMacStopFailsWhenTheAgentNeverDrains(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.set("drain", "1000\n")
	err := s.run("stop")
	if err == nil || !strings.Contains(err.Error(), "still loaded") {
		t.Errorf("stop = %v, want it to say the job is still loaded", err)
	}
	if strings.Contains(s.out.String(), "stop done") {
		t.Errorf("stop claimed success: %q", s.out.String())
	}
}

// As after an interrupted stop: the job is gone by the kickstart, or soon after one that succeeded.
func TestServiceOnAMacStartAndRestartLoadAnAgentThatVanishes(t *testing.T) {
	for _, verb := range []string{"start", "restart"} {
		for when, looks := range map[string]string{"before the kickstart": "1\n", "after the kickstart": "3\n"} {
			t.Run(verb+" "+when, func(t *testing.T) {
				s := newLaunchdService(t, "darwin")
				s.running()
				s.set("draining", looks)
				s.mustRun(verb)
				if !s.has("running") || s.has("draining") {
					t.Errorf("the job is not running to stay after %s: calls = %q", verb, s.changes())
				}
			})
		}
	}
}

func TestServiceOnAMacRestartKickstartsTheAgent(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.running()
	s.mustRun("restart")
	s.wantChanges("kickstart -k " + s.target)
	if s.starts() != "2" {
		t.Errorf("starts = %s, want the program started a second time", s.starts())
	}
}

func TestServiceOnAMacRestartStartsAStoppedService(t *testing.T) {
	s := newLaunchdService(t, "darwin")
	s.install()
	s.mustRun("restart")
	if !s.has("running") {
		t.Errorf("the job is not running after restart: calls = %q", s.changes())
	}
}

func TestServiceOnAMacStartAndRestartSayToInstallFirst(t *testing.T) {
	for _, verb := range []string{"start", "restart"} {
		t.Run(verb, func(t *testing.T) {
			s := newLaunchdService(t, "darwin")
			err := s.run(verb)
			if err == nil || !strings.Contains(err.Error(), "admiral service install") {
				t.Errorf("service %s with no plist = %v, want it to say admiral service install", verb, err)
			}
			s.wantChanges()
		})
	}
}

func TestServiceOnWindowsRefusesWithoutPointingAtLaunchctl(t *testing.T) {
	for _, verb := range []string{"start", "stop", "restart"} {
		t.Run(verb, func(t *testing.T) {
			s := newLaunchdService(t, "windows")
			s.running()
			err := s.run(verb)
			var usage *UsageError
			if !errors.As(err, &usage) {
				t.Fatalf("service %s on Windows = %v, want a usage error", verb, err)
			}
			if strings.Contains(err.Error(), "launchctl") {
				t.Errorf("Windows is told to use launchctl: %v", err)
			}
			s.wantChanges()
		})
	}
}
