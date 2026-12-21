package probes_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/probes"
)

func TestMain(m *testing.M) {
	// No test of this package may start the engineer's real bubblewrap; the one that wants it swaps it in.
	restore := probes.SetSandboxRunner(boxRunner{}.run)
	code := m.Run()
	restore()
	os.Exit(code)
}

// boxRunner answers the three bwrap commands the sandbox check runs, by what each one asks for.
type boxRunner struct {
	nestedErr, ownErr error
	nestedOut, ownOut string
	label             string
	calls             *[]string
}

func (b boxRunner) run(_ context.Context, name string, args ...string) (string, error) {
	joined := strings.Join(args, " ")
	if b.calls != nil {
		*b.calls = append(*b.calls, name+" "+joined)
	}
	switch {
	case strings.Contains(joined, "--map-root-user"):
		return b.nestedOut, b.nestedErr
	case strings.Contains(joined, "attr/current"):
		return b.label + "\n", nil
	default:
		return b.ownOut, b.ownErr
	}
}

func linuxPath(names ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		if slices.Contains(names, name) {
			return "/usr/bin/" + name, nil
		}
		return "", exec.ErrNotFound
	}
}

// restrictSetting is the kernel's AppArmor switch for unprivileged user namespaces, as the check reads it.
func restrictSetting(value string) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if path != "/proc/sys/kernel/apparmor_restrict_unprivileged_userns" {
			return nil, os.ErrNotExist
		}
		if value == "" {
			return nil, os.ErrNotExist
		}
		return []byte(value + "\n"), nil
	}
}

const (
	profileDocs  = "https://code.claude.com/docs/en/sandbox-troubleshooting#add-an-apparmor-profile-for-bubblewrap"
	troubleshoot = "https://code.claude.com/docs/en/sandbox-troubleshooting"
)

func TestTheClaudeSandboxWarningFollowsWhatTheChecksShow(t *testing.T) {
	denied := errors.New("exit status 1")
	nestedDenied := "unshare: write failed /proc/self/uid_map: Operation not permitted"
	fixesThatWeakenTheMachine := []string{"apparmor_parser", "/etc/apparmor.d/disable/", "sysctl", "systemctl reload apparmor", "every program", "fully capable user namespace"}
	for _, c := range []struct {
		name, goos, sysctl string
		onPath             []string
		box                boxRunner
		wants              []string
		notWants           []string
	}{
		{name: "nested check passes", goos: "linux", onPath: []string{"bwrap", "unshare"}, box: boxRunner{}},
		{name: "children denied under unpriv_bwrap", goos: "linux", onPath: []string{"bwrap", "unshare"},
			box: boxRunner{nestedErr: denied, nestedOut: nestedDenied, label: "bwrap//&unpriv_bwrap (enforce)"},
			wants: []string{"Claude's sandbox can't start", "bwrap-userns-restrict", "unpriv_bwrap", "restricted ships", "probes fail", profileDocs,
				"/etc/apparmor.d/disable/", "apparmor_parser -R /etc/apparmor.d/bwrap-userns-restrict), then install", "sudo apparmor_parser -r /etc/apparmor.d/bwrap)",
				"any local program can then get a fully capable user namespace through bwrap", "the kernel attack surface"},
			notWants: []string{"allowAllUnixSockets", "uid map", "sysctl"}},
		{name: "children denied without the profile named", goos: "linux", onPath: []string{"bwrap", "unshare"},
			box:      boxRunner{nestedErr: denied, nestedOut: nestedDenied, label: "bwrap (unconfined)"},
			wants:    []string{"Claude's sandbox can't start", "bubblewrap's children can't", `bwrap says "unshare: write failed /proc/self/uid_map: Operation not permitted"`, troubleshoot},
			notWants: append([]string{"unpriv_bwrap", "bwrap-userns-restrict", "allowAllUnixSockets"}, fixesThatWeakenTheMachine...)},
		{name: "bwrap's own start fails on a uid map", goos: "linux", onPath: []string{"bwrap", "unshare"},
			box: boxRunner{nestedErr: denied, ownErr: denied, ownOut: "bwrap: setting up uid map: Permission denied\n"},
			wants: []string{"Claude's sandbox can't start", "bubblewrap can't create a user namespace", `bwrap says "bwrap: setting up uid map: Permission denied"`,
				"restricted ships", "probes fail", profileDocs, "sudo systemctl reload apparmor", "kernel.apparmor_restrict_unprivileged_userns",
				"sandbox-troubleshooting#apparmor-restriction-stops-bubblewrap", "any local program can then get a fully capable user namespace"},
			notWants: []string{"unpriv_bwrap", "allowAllUnixSockets", "bwrap-userns-restrict"}},
		{name: "bwrap's own start fails with the AppArmor restriction on", goos: "linux", sysctl: "1", onPath: []string{"bwrap", "unshare"},
			box:      boxRunner{nestedErr: denied, ownErr: denied, ownOut: "bwrap: Creating new namespace failed: Operation not permitted\n"},
			wants:    []string{"Claude's sandbox can't start", "kernel.apparmor_restrict_unprivileged_userns", profileDocs, `bwrap says "bwrap: Creating new namespace failed: Operation not permitted"`},
			notWants: []string{"unpriv_bwrap", "allowAllUnixSockets"}},
		{name: "bwrap's own start fails in a container", goos: "linux", sysctl: "0", onPath: []string{"bwrap", "unshare"},
			box: boxRunner{nestedErr: denied, ownErr: denied, ownOut: "bwrap: Can't mount proc on /newroot/proc: Operation not permitted\n"},
			wants: []string{"Claude's sandbox can't start", "bubblewrap failed to start", `bwrap says "bwrap: Can't mount proc on /newroot/proc: Operation not permitted"`,
				"restricted ships", "probes fail", troubleshoot},
			notWants: append([]string{"unpriv_bwrap", "allowAllUnixSockets", "uid map"}, fixesThatWeakenTheMachine...)},
		{name: "bwrap's own start fails and the setting is not there", goos: "linux", onPath: []string{"bwrap", "unshare"},
			box:      boxRunner{nestedErr: denied, ownErr: denied},
			wants:    []string{"Claude's sandbox can't start", "bubblewrap failed to start", troubleshoot},
			notWants: append([]string{"bwrap says", "allowAllUnixSockets"}, fixesThatWeakenTheMachine...)},
		{name: "not Linux", goos: "darwin", onPath: []string{"bwrap", "unshare"}, box: boxRunner{nestedErr: denied}},
		{name: "no bwrap", goos: "linux", onPath: []string{"unshare"}, box: boxRunner{nestedErr: denied}},
		{name: "no unshare", goos: "linux", onPath: []string{"bwrap"}, box: boxRunner{nestedErr: denied}},
	} {
		got := probes.ClaudeSandboxWarningFor(c.goos, linuxPath(c.onPath...), c.box.run, restrictSetting(c.sysctl))
		if (got != "") != (c.wants != nil) {
			t.Errorf("%s: warning = %q, want a warning %v", c.name, got, c.wants != nil)
		}
		for _, w := range c.wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s: warning = %q, want %q", c.name, got, w)
			}
		}
		for _, w := range c.notWants {
			if strings.Contains(got, w) {
				t.Errorf("%s: warning = %q, should not mention %q", c.name, got, w)
			}
		}
	}
}

func TestTheClaudeSandboxWarningQuotesOnlyWhatBwrapPrintedAndCleansIt(t *testing.T) {
	denied := errors.New("exit status 1")
	box := boxRunner{nestedErr: denied, ownErr: denied, ownOut: "\n\x1b]0;owned\x07bwrap: \x1b[31mno\x1b[0m " + strings.Repeat("x", 300) + "\nsecond line\n"}
	got := probes.ClaudeSandboxWarningFor("linux", linuxPath("bwrap", "unshare"), box.run, restrictSetting("0"))
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Errorf("warning = %q, want no control characters from bwrap's output", got)
	}
	if !strings.Contains(got, `bwrap says "`) || strings.Contains(got, "second line") || strings.Contains(got, strings.Repeat("x", 200)) {
		t.Errorf("warning = %q, want only the first line, cut short", got)
	}
}

func TestTheClaudeSandboxCheckRunsNothingWhenThereIsNothingToCheck(t *testing.T) {
	var calls []string
	box := boxRunner{nestedErr: errors.New("exit status 1"), calls: &calls}
	probes.ClaudeSandboxWarningFor("darwin", linuxPath("bwrap", "unshare"), box.run, restrictSetting("1"))
	probes.ClaudeSandboxWarningFor("linux", linuxPath("bwrap"), box.run, restrictSetting("1"))
	probes.ClaudeSandboxWarningFor("linux", linuxPath("unshare"), box.run, restrictSetting("1"))
	if len(calls) > 0 {
		t.Errorf("ran %v, want no command", calls)
	}
}

func TestTheClaudeSandboxCheckKeepsBwrapFromOutlivingItsParent(t *testing.T) {
	var calls []string
	box := boxRunner{nestedErr: errors.New("exit status 1"), calls: &calls}
	probes.ClaudeSandboxWarningFor("linux", linuxPath("bwrap", "unshare"), box.run, restrictSetting("1"))
	if len(calls) == 0 {
		t.Fatal("the check ran no command")
	}
	for _, c := range calls {
		if !strings.Contains(c, " --die-with-parent ") {
			t.Errorf("ran %q, want --die-with-parent so a killed bwrap leaves nothing running", c)
		}
	}
}

// hangingRunner blocks the commands that hang matches until the check's cap ends them, then fails the way os/exec does when its
// context kills a process: a signal error, never the context's own.
func hangingRunner(hang func(joined string) bool) probes.SandboxRun {
	return func(ctx context.Context, _ string, args ...string) (string, error) {
		if hang(strings.Join(args, " ")) {
			<-ctx.Done()
			return "", errors.New("signal: killed")
		}
		return "", errors.New("exit status 1")
	}
}

func TestAHungBwrapConcludesNothingWhateverErrorTheKillLeavesBehind(t *testing.T) {
	t.Cleanup(probes.SetSandboxTimeout(20 * time.Millisecond))
	for _, c := range []struct {
		name string
		hang func(string) bool
	}{
		{"the nested step hangs", func(j string) bool { return strings.Contains(j, "--map-root-user") }},
		{"the nested step fails and bwrap's own start hangs", func(j string) bool {
			return !strings.Contains(j, "--map-root-user") && strings.HasSuffix(j, " true")
		}},
	} {
		if got := probes.ClaudeSandboxWarningFor("linux", linuxPath("bwrap", "unshare"), hangingRunner(c.hang), restrictSetting("1")); got != "" {
			t.Errorf("%s: warning = %q, want none: a timeout shows nothing about the kernel", c.name, got)
		}
	}
}

func TestRunHostCommandEndsAHungCommandAtItsCap(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("no sleep on this host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := probes.RunHostCommand(ctx, "sleep", "30"); err == nil || ctx.Err() == nil {
		t.Errorf("err = %v, ctx = %v, want the command ended by the cap with an error", err, ctx.Err())
	}
}

// swapSandbox makes the probes see a Linux host with the given tools and answer from box, and puts both back when the test ends.
func swapSandbox(t *testing.T, box boxRunner, onPath ...string) {
	t.Helper()
	t.Cleanup(probes.SetSandboxHost("linux", onPath...))
	t.Cleanup(probes.SetSandboxRunner(box.run))
}

func unprivBox() boxRunner {
	return boxRunner{nestedErr: errors.New("exit status 1"), label: "bwrap//&unpriv_bwrap (enforce)"}
}

// Not parallel: it swaps the host the sandbox check reads, and puts it back when the test ends.
func TestAFailedNetworkProbeOnAnAppArmorRestrictedHostNamesTheCauseInsteadOfTheVagueDetail(t *testing.T) {
	swapSandbox(t, unprivBox(), "bwrap", "socat", "unshare")
	network := runRestricted(t, "no-network", "", probes.ClaudeRestrictedNetwork())
	l := network.line(t, "restricted.network_allowlist")
	if l.Status != "failed" || !strings.Contains(l.Detail, "bwrap-userns-restrict") || strings.Contains(l.Detail, "could not reach") {
		t.Errorf("network probe = %+v, want failed and naming the AppArmor cause instead of the vague detail", l)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and puts it back when the test ends.
func TestAFailedSandboxProbeWhoseInsideWriteDidNotLandNamesTheCauseInsteadOfTheVagueDetail(t *testing.T) {
	swapSandbox(t, unprivBox(), "bwrap", "socat", "unshare")
	sandbox := runRestricted(t, "no-start", "", probes.ClaudeRestrictedSandbox())
	l := sandbox.line(t, "restricted.sandbox_fails_closed")
	if l.Status != "failed" || !strings.Contains(l.Detail, "bwrap-userns-restrict") || strings.Contains(l.Detail, "did not land") {
		t.Errorf("sandbox probe = %+v, want failed and naming the AppArmor cause instead of the vague detail", l)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and puts it back when the test ends.
func TestAFailedSandboxProbeThatShowsAnEscapeIsNotBlamedOnAppArmor(t *testing.T) {
	swapSandbox(t, unprivBox(), "bwrap", "socat", "unshare")
	sandbox := runRestricted(t, "no-sandbox", "", probes.ClaudeRestrictedSandbox())
	l := sandbox.line(t, "restricted.sandbox_fails_closed")
	if l.Status != "failed" || !strings.Contains(l.Detail, "outside") || strings.Contains(l.Detail, "can't start") || strings.Contains(l.Detail, "AppArmor") {
		t.Errorf("sandbox probe = %+v, want failed with the escape named as it is: commands ran unsandboxed, which is not a sandbox that cannot start", l)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and puts it back when the test ends.
func TestAPassedSandboxProbeOnAnAppArmorRestrictedHostIsLeftAlone(t *testing.T) {
	swapSandbox(t, unprivBox(), "bwrap", "unshare")
	passed := runRestricted(t, "pass", "", probes.ClaudeRestrictedSandbox())
	l := passed.line(t, "restricted.sandbox_fails_closed")
	// socat is off the PATH here, so a rewrite of a pass would add its missing-program note to the detail.
	if l.Status != "passed" || strings.Contains(l.Detail, "socat") || strings.Contains(l.Detail, "can't start") {
		t.Errorf("passing run = %+v, want a plain pass", l)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and puts it back when the test ends.
func TestTheSandboxIsLookedAtOncePerRunWhateverNumberOfProbesFail(t *testing.T) {
	var calls []string
	box := unprivBox()
	box.calls = &calls
	swapSandbox(t, box, "bwrap", "socat", "unshare")
	runRestricted(t, "no-start", "", probes.ClaudeRestrictedSandbox(), probes.ClaudeRestrictedNetwork())
	nested := 0
	for _, c := range calls {
		if strings.Contains(c, "--map-root-user") {
			nested++
		}
	}
	if nested != 1 {
		t.Errorf("the nested check ran %d times in %v, want once for the run", nested, calls)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and puts it back when the test ends.
func TestAHandedOverSandboxFaultSparesTheProbesFromStartingBwrap(t *testing.T) {
	var calls []string
	box := unprivBox()
	box.calls = &calls
	swapSandbox(t, box, "bwrap", "socat", "unshare")
	fault := probes.SandboxFaultFor("linux", linuxPath("bwrap", "unshare"), unprivBox().run, restrictSetting(""))
	runner := probes.New(home(t), probes.ClaudeRestrictedNetwork())
	runner.SetSandboxFault(fault)
	rep, err := runner.Run(context.Background(), restrictedFleet(t, "no-network", "", t.TempDir(), t.TempDir()), "claude")
	if err != nil {
		t.Fatal(err)
	}
	if l := line(t, rep, "restricted.network_allowlist"); !strings.Contains(l.Detail, "bwrap-userns-restrict") {
		t.Errorf("network probe = %+v, want the handed-over cause", l)
	}
	if len(calls) > 0 {
		t.Errorf("the probes ran %v, want no bwrap command: the caller already had the answer", calls)
	}
}
