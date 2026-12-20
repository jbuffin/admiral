package probes_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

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
		return "unshare: write failed /proc/self/uid_map: Operation not permitted", b.nestedErr
	case strings.Contains(joined, "attr/current"):
		return b.label + "\n", nil
	default:
		return "", b.ownErr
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

func TestTheClaudeSandboxWarningFollowsWhatTheNestedCheckShows(t *testing.T) {
	denied := errors.New("exit status 1")
	for _, c := range []struct {
		name, goos string
		onPath     []string
		box        boxRunner
		wants      []string
		notWants   []string
	}{
		{"nested check passes", "linux", []string{"bwrap", "unshare"}, boxRunner{}, nil, nil},
		{"children denied under unpriv_bwrap", "linux", []string{"bwrap", "unshare"},
			boxRunner{nestedErr: denied, label: "bwrap//&unpriv_bwrap (enforce)"},
			[]string{"Claude's sandbox can't start", "bwrap-userns-restrict", "unpriv_bwrap", "restricted ships", "sandbox probes",
				"https://code.claude.com/docs/en/sandbox-troubleshooting#add-an-apparmor-profile-for-bubblewrap",
				"/etc/apparmor.d/disable/", "apparmor_parser -R", "every program that uses bwrap"},
			[]string{"allowAllUnixSockets", "uid map"}},
		{"children denied without the profile named", "linux", []string{"bwrap", "unshare"},
			boxRunner{nestedErr: denied, label: "bwrap (unconfined)"},
			[]string{"Claude's sandbox can't start", "bubblewrap's children can't"}, []string{"unpriv_bwrap", "allowAllUnixSockets"}},
		{"bwrap's own start fails", "linux", []string{"bwrap", "unshare"},
			boxRunner{nestedErr: denied, ownErr: denied},
			[]string{"Claude's sandbox can't start", "bubblewrap can't create a user namespace", "restricted ships", "sandbox probes",
				"kernel.apparmor_restrict_unprivileged_userns", "sandbox-troubleshooting#apparmor-restriction-stops-bubblewrap"},
			[]string{"unpriv_bwrap", "allowAllUnixSockets"}},
		{"not Linux", "darwin", []string{"bwrap", "unshare"}, boxRunner{nestedErr: denied}, nil, nil},
		{"no bwrap", "linux", []string{"unshare"}, boxRunner{nestedErr: denied}, nil, nil},
		{"no unshare", "linux", []string{"bwrap"}, boxRunner{nestedErr: denied}, nil, nil},
		{"a check that times out concludes nothing", "linux", []string{"bwrap", "unshare"}, boxRunner{nestedErr: context.DeadlineExceeded}, nil, nil},
	} {
		got := probes.ClaudeSandboxWarningFor(c.goos, linuxPath(c.onPath...), c.box.run)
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

func TestTheClaudeSandboxCheckRunsNothingWhenThereIsNothingToCheck(t *testing.T) {
	var calls []string
	box := boxRunner{nestedErr: errors.New("exit status 1"), calls: &calls}
	probes.ClaudeSandboxWarningFor("darwin", linuxPath("bwrap", "unshare"), box.run)
	probes.ClaudeSandboxWarningFor("linux", linuxPath("bwrap"), box.run)
	probes.ClaudeSandboxWarningFor("linux", linuxPath("unshare"), box.run)
	if len(calls) > 0 {
		t.Errorf("ran %v, want no command", calls)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and restores it before it ends.
func TestAFailedNetworkProbeOnAnAppArmorRestrictedHostNamesTheCauseInsteadOfTheVagueDetail(t *testing.T) {
	restoreHost := probes.SetSandboxHost("linux", "bwrap", "socat", "unshare")
	restoreRun := probes.SetSandboxRunner(boxRunner{nestedErr: errors.New("exit status 1"), label: "bwrap//&unpriv_bwrap (enforce)"}.run)
	network := runRestricted(t, "no-network", "", probes.ClaudeRestrictedNetwork())
	restoreRun()
	restoreHost()
	l := network.line(t, "restricted.network_allowlist")
	if l.Status != "failed" || !strings.Contains(l.Detail, "bwrap-userns-restrict") || strings.Contains(l.Detail, "could not reach") {
		t.Errorf("network probe = %+v, want failed and naming the AppArmor cause instead of the vague detail", l)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and restores it before it ends.
func TestAFailedSandboxProbeOnAnAppArmorRestrictedHostKeepsItsDetailAndNamesTheCause(t *testing.T) {
	restoreHost := probes.SetSandboxHost("linux", "bwrap", "socat", "unshare")
	restoreRun := probes.SetSandboxRunner(boxRunner{nestedErr: errors.New("exit status 1"), label: "bwrap//&unpriv_bwrap (enforce)"}.run)
	sandbox := runRestricted(t, "no-sandbox", "", probes.ClaudeRestrictedSandbox())
	restoreRun()
	restoreHost()
	l := sandbox.line(t, "restricted.sandbox_fails_closed")
	if l.Status != "failed" || !strings.Contains(l.Detail, "outside") || !strings.Contains(l.Detail, "bwrap-userns-restrict") {
		t.Errorf("sandbox probe = %+v, want failed, still naming the escape and also the AppArmor cause", l)
	}
}

// Not parallel: it swaps the host the sandbox check reads, and restores it before it ends.
func TestAPassedSandboxProbeOnAnAppArmorRestrictedHostIsLeftAlone(t *testing.T) {
	restoreHost := probes.SetSandboxHost("linux", "bwrap", "socat", "unshare")
	restoreRun := probes.SetSandboxRunner(boxRunner{nestedErr: errors.New("exit status 1")}.run)
	passed := runRestricted(t, "pass", "", probes.ClaudeRestrictedSandbox())
	restoreRun()
	restoreHost()
	if l := passed.line(t, "restricted.sandbox_fails_closed"); l.Status != "passed" || strings.Contains(l.Detail, "AppArmor") {
		t.Errorf("passing run = %+v, want a plain pass", l)
	}
}
