package probes

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// SandboxRun runs a program and returns its combined output; a non-nil error is a non-zero exit or a failure to start.
type SandboxRun func(ctx context.Context, name string, args ...string) (string, error)

// sandboxRun is how the check runs bwrap; a test swaps it so no unit test starts the real one.
var sandboxRun SandboxRun = RunHostCommand

// sandboxCheckTimeout caps each bwrap command, so a hung bwrap cannot hang doctor or setup.
const sandboxCheckTimeout = 10 * time.Second

// RunHostCommand is the SandboxRun that runs the program on this machine.
func RunHostCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	// A killed bwrap's child can keep the pipe open; without this Wait blocks past the deadline.
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// bwrapBase is the sandbox Claude Code builds first: the host's files read-only, a user namespace of its own.
var bwrapBase = []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-user"}

const (
	appArmorProfileDocs = "https://code.claude.com/docs/en/sandbox-troubleshooting#add-an-apparmor-profile-for-bubblewrap"
	appArmorSysctlDocs  = "https://code.claude.com/docs/en/sandbox-troubleshooting#apparmor-restriction-stops-bubblewrap"
	consequence         = ", so restricted ships and Claude's sandbox probes fail"
)

// sandboxFault is why Claude's sandbox cannot start under a bwrap that is installed: a short cause and the fix.
type sandboxFault struct{ cause, fix string }

// short is the cause alone, for a probe's one-line detail.
func (f sandboxFault) short() string { return "Claude's sandbox can't start: " + f.cause }

func (f sandboxFault) text() string { return f.short() + consequence + ". Fix: " + f.fix }

// ClaudeSandboxWarning is ClaudeSandboxWarningFor for this machine.
func ClaudeSandboxWarning() string {
	return ClaudeSandboxWarningFor(sandboxGOOS, sandboxLookPath, sandboxRun)
}

// ClaudeSandboxWarningFor is what to tell the engineer when bubblewrap is installed but Claude's sandbox cannot start under it, or "".
// It runs the step Claude Code's sandbox takes next: a nested user namespace inside bwrap. It says nothing on a Mac, without bwrap or
// unshare, or when a command times out, since none of those shows what the kernel allows.
func ClaudeSandboxWarningFor(goos string, lookPath func(string) (string, error), run SandboxRun) string {
	f, ok := sandboxFaultFor(goos, lookPath, run)
	if !ok {
		return ""
	}
	return f.text()
}

func sandboxFaultFor(goos string, lookPath func(string) (string, error), run SandboxRun) (sandboxFault, bool) {
	if goos != "linux" {
		return sandboxFault{}, false
	}
	bwrap, err := lookPath("bwrap")
	if err != nil {
		return sandboxFault{}, false
	}
	if _, err := lookPath("unshare"); err != nil {
		return sandboxFault{}, false
	}
	try := func(extra ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), sandboxCheckTimeout)
		defer cancel()
		return run(ctx, bwrap, append(append([]string{}, bwrapBase...), extra...)...)
	}
	_, err = try("--", "unshare", "--user", "--map-root-user", "true")
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		return sandboxFault{}, false
	}
	if _, err := try("true"); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return sandboxFault{}, false
		}
		return sandboxFault{
			cause: "bubblewrap can't create a user namespace (setting up uid map: Permission denied)",
			fix: "add the bwrap AppArmor profile from " + appArmorProfileDocs + "; if bubblewrap still can't start, run " +
				"sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0 (see " + appArmorSysctlDocs + "); " +
				"that lifts the restriction for every program until you restart",
		}, true
	}
	label, _ := try("cat", "/proc/self/attr/current")
	cause := "bubblewrap's children can't create a nested user namespace"
	if strings.Contains(label, "unpriv_bwrap") {
		cause = "Ubuntu's AppArmor profile bwrap-userns-restrict denies capabilities to bubblewrap's children (they run as unpriv_bwrap)"
	}
	return sandboxFault{cause: cause, fix: "install the /etc/apparmor.d/bwrap profile from " + appArmorProfileDocs +
		" and disable bwrap-userns-restrict (sudo ln -s /etc/apparmor.d/bwrap-userns-restrict /etc/apparmor.d/disable/ && " +
		"sudo apparmor_parser -R /etc/apparmor.d/bwrap-userns-restrict); this lifts the restriction for every program that uses bwrap."}, true
}

// vagueSandboxDetails are the probe details a sandbox that cannot start produces, which say nothing about why.
var vagueSandboxDetails = []string{"did not land", "could not reach"}
