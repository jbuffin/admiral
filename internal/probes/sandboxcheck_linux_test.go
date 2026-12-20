package probes_test

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/probes"
)

// The check must agree with the kernel it runs on, whatever that kernel allows: it warns exactly when Claude Code's sandbox step,
// a nested user namespace inside bwrap, fails here.
func TestTheSandboxCheckAgreesWithTheRealBwrapOnThisHost(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real bwrap: skipped under -short")
	}
	bwrap, bwrapErr := exec.LookPath("bwrap")
	unshare, unshareErr := exec.LookPath("unshare")
	if bwrapErr != nil || unshareErr != nil {
		if os.Getenv("GITHUB_ACTIONS") != "" {
			t.Fatalf("the Linux job installs bubblewrap, so bwrap and unshare must be on PATH: bwrap %v, unshare %v", bwrapErr, unshareErr)
		}
		t.Skip("bwrap or unshare is not installed here")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, nestedErr := exec.CommandContext(ctx, bwrap, "--die-with-parent", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-user",
		"--", unshare, "--user", "--map-root-user", "true").CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("the nested step did not finish: %v", ctx.Err())
	}
	label, _ := exec.CommandContext(ctx, bwrap, "--die-with-parent", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-user",
		"cat", "/proc/self/attr/current").CombinedOutput()
	t.Logf("nested step: err=%v output=%q; label inside bwrap: %q", nestedErr, out, label)

	var ran []string
	record := func(ctx context.Context, name string, args ...string) (string, error) {
		ran = append(ran, strings.Join(args, " "))
		return probes.RunHostCommand(ctx, name, args...)
	}
	got := probes.ClaudeSandboxWarningFor("linux", exec.LookPath, record, os.ReadFile)
	// A check that returned early would agree with a runner where the step works, so see it run the step.
	if !slices.ContainsFunc(ran, func(a string) bool { return strings.Contains(a, "unshare --user --map-root-user") }) {
		t.Errorf("the check ran %q, want it to run the nested step", ran)
	}
	if (got != "") != (nestedErr != nil) {
		t.Errorf("warning = %q, but the nested step's error is %v: the check must warn exactly when the step fails", got, nestedErr)
	}
}
