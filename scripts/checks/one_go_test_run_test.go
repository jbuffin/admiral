package checks_test

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// On a Mac a second Go test run waits for the first, and gets its turn when the first is killed.
func TestOneGoTestRunGoesOnWhenTheRunningOneIsKilled(t *testing.T) {
	if _, err := exec.LookPath("lockf"); err != nil {
		t.Skip("needs macOS's lockf")
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GO_TEST_LOCK_HELD=") || strings.HasPrefix(kv, "HOME=")
	})
	env = append(env, "HOME="+t.TempDir())
	run := func(command ...string) *exec.Cmd {
		cmd := exec.Command("sh", append([]string{"../one-go-test-run.sh"}, command...)...)
		cmd.Env = env
		return cmd
	}
	line := func(r io.Reader) string {
		text, err := bufio.NewReader(r).ReadString('\n')
		if err != nil {
			t.Fatalf("read %q: %v", text, err)
		}
		return text
	}

	first := run("sh", "-c", "echo running; exec cat")
	stdin, err := first.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close() }() // ends the cat, which outlives its killed parent
	out, err := first.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	line(out)

	second := run("sh", "-c", "exit 3")
	waiting, err := second.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	if got := line(waiting); !strings.Contains(got, "waiting for another Go test run") {
		t.Errorf("the second run said %q, want that it waits", got)
	}
	_ = first.Process.Kill()
	_ = first.Wait()
	_ = second.Wait()
	if code := second.ProcessState.ExitCode(); code != 3 {
		t.Errorf("the second run exited %d, want its command's own 3", code)
	}
}
