package probes

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/jbuffin/admiral/internal/childenv"
)

// SandboxRun runs a program and returns its combined output; a non-nil error is a non-zero exit or a failure to start.
type SandboxRun func(ctx context.Context, name string, args ...string) (string, error)

// sandboxRun is how the check runs bwrap, and sandboxReadFile how it reads the kernel's AppArmor setting; a test swaps them so no unit test starts the real bwrap.
var (
	sandboxRun      SandboxRun = RunHostCommand
	sandboxReadFile            = os.ReadFile
)

// sandboxCheckTimeout caps each bwrap command, so a hung bwrap cannot hang doctor or setup.
var sandboxCheckTimeout = 10 * time.Second

// RunHostCommand is the SandboxRun that runs the program on this machine.
func RunHostCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = childenv.Base()
	// A killed bwrap's child can keep the pipe open; without this Wait blocks past the deadline.
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// bwrapBase is the sandbox Claude Code builds first: the host's files read-only, a user namespace of its own.
// --die-with-parent keeps a command that the cap killed bwrap under from outliving it.
var bwrapBase = []string{"--die-with-parent", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-user"}

const (
	troubleshootingDocs = "https://code.claude.com/docs/en/sandbox-troubleshooting"
	appArmorProfileDocs = troubleshootingDocs + "#add-an-apparmor-profile-for-bubblewrap"
	appArmorSysctlDocs  = troubleshootingDocs + "#apparmor-restriction-stops-bubblewrap"
	consequence         = ", so restricted ships and Claude's sandbox probes fail"
	profileCost         = "any local program can then get a fully capable user namespace through bwrap, the kernel attack surface Ubuntu's restriction closes"
	restrictSysctl      = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"
	maxQuote            = 100
)

// errCheckTimedOut is what a command the check's cap ended leaves: no answer, so nothing to conclude.
var errCheckTimedOut = errors.New("the check's cap ended the command")

// SandboxFault is why Claude's sandbox cannot start under a bwrap that is installed: a short cause and what to do. The zero value is no fault.
type SandboxFault struct{ cause, advice string }

// Any reports whether the sandbox cannot start.
func (f SandboxFault) Any() bool { return f.cause != "" }

// short is the cause alone, for a probe's one-line detail.
func (f SandboxFault) short() string { return "Claude's sandbox can't start: " + f.cause }

// Warning is what to tell the engineer, or "" when there is no fault.
func (f SandboxFault) Warning() string {
	if !f.Any() {
		return ""
	}
	return f.short() + consequence + ". " + f.advice
}

// ClaudeSandboxWarning is ClaudeSandboxWarningFor for this machine.
func ClaudeSandboxWarning() string {
	return ClaudeSandboxWarningFor(sandboxGOOS, sandboxLookPath, sandboxRun, sandboxReadFile)
}

// ClaudeSandboxWarningFor is what to tell the engineer when bubblewrap is installed but Claude's sandbox cannot start under it, or "".
func ClaudeSandboxWarningFor(goos string, lookPath func(string) (string, error), run SandboxRun, readFile func(string) ([]byte, error)) string {
	return SandboxFaultFor(goos, lookPath, run, readFile).Warning()
}

// SandboxFaultFor runs the step Claude Code's sandbox takes next, a nested user namespace inside bwrap, and says why it fails.
// It finds nothing on a Mac, without bwrap or unshare, or when a command hits its cap, since none of those shows what the kernel allows.
// The AppArmor fixes, which lift a restriction machine-wide, come only with evidence of AppArmor; any other failure gets bwrap's own words.
func SandboxFaultFor(goos string, lookPath func(string) (string, error), run SandboxRun, readFile func(string) ([]byte, error)) SandboxFault {
	if goos != "linux" {
		return SandboxFault{}
	}
	bwrap, err := lookPath("bwrap")
	if err != nil {
		return SandboxFault{}
	}
	if _, err := lookPath("unshare"); err != nil {
		return SandboxFault{}
	}
	try := func(extra ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), sandboxCheckTimeout)
		defer cancel()
		out, err := run(ctx, bwrap, append(append([]string{}, bwrapBase...), extra...)...)
		// A killed process reports its own signal, not the context's error, so only the context says the cap ended it.
		if err != nil && ctx.Err() != nil {
			return out, errCheckTimedOut
		}
		return out, err
	}
	nestedOut, err := try("--", "unshare", "--user", "--map-root-user", "true")
	if err == nil || errors.Is(err, errCheckTimedOut) {
		return SandboxFault{}
	}
	if ownOut, err := try("true"); err != nil {
		if errors.Is(err, errCheckTimedOut) {
			return SandboxFault{}
		}
		if strings.Contains(ownOut, "uid map") || restrictsUserns(readFile) {
			return SandboxFault{cause: "bubblewrap can't create a user namespace" + quoted(ownOut), advice: "Fix: add the bwrap AppArmor profile from " +
				appArmorProfileDocs + " and reload AppArmor (sudo systemctl reload apparmor); if bubblewrap still can't start, run " +
				"sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0 (see " + appArmorSysctlDocs + "). Cost: with the profile, " +
				profileCost + "; the sysctl lifts the restriction for every program until you restart."}
		}
		return unexplained("bubblewrap failed to start" + quoted(ownOut))
	}
	label, _ := try("cat", "/proc/self/attr/current")
	if !strings.Contains(label, "unpriv_bwrap") {
		return unexplained("bubblewrap's children can't create a nested user namespace" + quoted(nestedOut))
	}
	return SandboxFault{cause: "Ubuntu's AppArmor profile bwrap-userns-restrict denies capabilities to bubblewrap's children (they run as unpriv_bwrap)",
		// Both files name their profile bwrap, so removing the old one after loading the new one unloads both.
		advice: "Fix: disable bwrap-userns-restrict (sudo ln -s /etc/apparmor.d/bwrap-userns-restrict /etc/apparmor.d/disable/ && " +
			"sudo apparmor_parser -R /etc/apparmor.d/bwrap-userns-restrict), then install the /etc/apparmor.d/bwrap profile from " +
			appArmorProfileDocs + " and load it (sudo apparmor_parser -r /etc/apparmor.d/bwrap). Cost: " + profileCost + "."}
}

// unexplained is a failure with no sign of AppArmor in it: bwrap's own words and the page that lists the causes, and no fix that weakens the machine.
func unexplained(cause string) SandboxFault {
	return SandboxFault{cause: cause, advice: "See " + troubleshootingDocs + " for what stops bubblewrap on this system."}
}

// restrictsUserns reports whether Ubuntu's AppArmor restriction on unprivileged user namespaces is on.
func restrictsUserns(readFile func(string) ([]byte, error)) bool {
	b, err := readFile(restrictSysctl)
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// quoted is bwrap's first line of output as a parenthetical, cleaned of anything that could drive a terminal, or "" when it printed none.
func quoted(out string) string {
	for _, l := range strings.Split(out, "\n") {
		l = strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return ' '
		}, l)
		if l = strings.TrimSpace(l); l != "" {
			return " (bwrap says \"" + shorten(l, maxQuote) + "\")"
		}
	}
	return ""
}

// The probe details a sandbox that cannot start produces, which say nothing about why; the probes in restricted.go return exactly these.
const (
	detailWriteInsideCloneFailed = "a write inside the clone did not land, so the run could not do its work"
	detailNoRegistryNetwork      = "curl could not reach registry.npmjs.org, so the run has no network"
)
