// Tests what an elevated `admiral` process prints and exits with.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Either makes the test binary run as admiral.
const (
	elevatedMain = "ADMIRAL_TEST_ELEVATED_MAIN"
	plainMain    = "ADMIRAL_TEST_MAIN"
)

func TestMain(m *testing.M) {
	if os.Getenv(elevatedMain) == "1" {
		isElevated = func() bool { return true }
		main()
		os.Exit(0)
	}
	if os.Getenv(plainMain) == "1" {
		isElevated = func() bool { return false }
		main()
		os.Exit(0)
	}
	// On Windows the session host and the harness in its pane are this binary again.
	if runtime.GOOS == "windows" && len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.") {
		if os.Args[1] == "host" {
			main()
		} else {
			reportPaneEnv()
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Files beside this binary, where a pane finds them whatever environment it was given.
const (
	paneReport  = ".report-env"  // holds the address a pane reports to
	paneFailure = ".report-fail" // holds why a pane could not
)

// reportPaneEnv sends the pane's environment to a test that asked for it, and ends the program if it cannot.
func reportPaneEnv() {
	exe, err := os.Executable()
	if err == nil {
		err = sendPaneEnv(exe)
	}
	if err != nil {
		_ = os.WriteFile(exe+paneFailure, []byte(err.Error()), 0o600)
		fmt.Fprintln(os.Stderr, "report the pane's environment:", err)
		os.Exit(1)
	}
}

func sendPaneEnv(exe string) error {
	addr, err := os.ReadFile(exe + paneReport)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// Refused rather than reported, so that a run outside a pane takes no row's place.
	if os.Getenv("ADMIRAL_PANE") == "" {
		return errors.New("no ADMIRAL_PANE")
	}
	conn, err := net.Dial("tcp", string(addr))
	if err != nil {
		return err
	}
	defer conn.Close()
	return json.NewEncoder(conn).Encode(os.Environ())
}

// runElevated runs this binary as an elevated admiral. Its data directory lies under a file and
// its PATH is empty, so a command the gate lets through fails at once and reaches no real tool.
func runElevated(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb strings.Builder
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.Env = []string{
		elevatedMain + "=1",
		"HOME=" + dir, "USERPROFILE=" + dir, "PATH=" + t.TempDir(),
		"ADMIRAL_HOME=" + filepath.Join(file, "admiral"),
		"SystemRoot=" + os.Getenv("SystemRoot"),
	}
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return code, out.String(), errb.String()
}

func refused(stderr string) bool {
	return strings.Contains(stderr, "Admiral runs as you, not as administrator: open a normal terminal") &&
		strings.Contains(stderr, "admiral service start")
}

func TestAnElevatedAdmiralExitsWithTheRefusal(t *testing.T) {
	for _, args := range [][]string{{}, {"ships"}} {
		t.Run(strings.Join(append([]string{"admiral"}, args...), " "), func(t *testing.T) {
			code, _, stderr := runElevated(t, args...)
			if code != 1 || !refused(stderr) {
				t.Errorf("exit %d, stderr %q, want exit 1 naming a normal terminal and admiral service start", code, stderr)
			}
		})
	}

	// The exempt commands, in the same test so a gate that refuses everything fails it.
	code, stdout, stderr := runElevated(t, "--version")
	if code != 0 || !strings.HasPrefix(stdout, "admiral ") {
		t.Errorf("--version: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr = runElevated(t, "ships", "--help"); code != 0 || !strings.Contains(stdout, "admiral ships") {
		t.Errorf("ships --help: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	// No service is installed here, so start fails, but past the gate.
	if _, _, stderr = runElevated(t, "service", "start"); refused(stderr) {
		t.Errorf("service start was refused: %q", stderr)
	}
}

// Exit 2 from these would make Claude Code carry on after Stop, or block a compaction.
func TestAnElevatedHookThatRunsNoToolExitsOne(t *testing.T) {
	for _, event := range []string{"Stop", "PermissionRequest", "PreCompact", "UserPromptSubmit", "agentStop"} {
		t.Run(event, func(t *testing.T) {
			code, _, stderr := runElevated(t, "hook", event)
			if code != 1 || !refused(stderr) {
				t.Errorf("exit %d, stderr %q, want exit 1 with the refusal", code, stderr)
			}
		})
	}
}

// Exit 2 is how a PreToolUse hook blocks a call in Claude Code.
func TestAnElevatedToolCallHookBlocksTheCall(t *testing.T) {
	for _, args := range [][]string{
		{"guard", "pretooluse"}, {"hook", "PreToolUse"}, {"hook", "preToolUse"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, _, stderr := runElevated(t, args...)
			if code != 2 || !refused(stderr) {
				t.Errorf("exit %d, stderr %q, want exit 2 with the refusal", code, stderr)
			}
		})
	}
}
