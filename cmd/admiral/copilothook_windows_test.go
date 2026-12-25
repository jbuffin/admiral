// Tests that the program Admiral's Windows Copilot hooks name runs.
package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Copilot starts exec with args and no shell. A hook that fails there denies the tool call it runs before.
func TestTheWindowsCopilotHookFileRunsAdmiralWithNoSessionHost(t *testing.T) {
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A copy: a link to this running binary could not be removed with the temporary directory.
	exe := filepath.Join(dir, "built.exe")
	copyExe(t, self, exe)
	home := filepath.Join(dir, "admiral home")
	if err := launcher.WriteBundle(home); err != nil {
		t.Fatal(err)
	}
	if err := launcher.LinkBinary(home, exe); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(launcher.CopilotPluginDir(home), "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Hooks map[string][]struct {
			Exec string   `json:"exec"`
			Args []string `json:"args"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	hook := file.Hooks["preToolUse"]
	if len(hook) != 1 || hook[0].Exec == "" {
		t.Fatalf("preToolUse hooks = %+v, want one exec entry", hook)
	}

	cmd := exec.Command(hook[0].Exec, hook[0].Args...)
	cmd.Stdin = strings.NewReader(`{"sessionId":"s1","toolName":"ask_user","toolArgs":{"question":"which?"}}`)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	// ADMIRAL_PANE and a pipe nobody serves: without a pane the hook returns before it reads stdin.
	cmd.Env = []string{
		plainMain + "=1",
		"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + t.TempDir(),
		"HOME=" + dir, "USERPROFILE=" + dir, "ADMIRAL_HOME=" + home,
		"ADMIRAL_PANE=%1",
		"ADMIRAL_SESSION_HOST=" + sessionhost.PipeLocator(`\\.\pipe\admiral-00000000000000ee`),
	}
	if err := cmd.Run(); err != nil {
		t.Fatalf("the hook did not exit 0: %v\n%s", err, stderr.String())
	}
	if got := stderr.String(); !strings.HasPrefix(got, "admiral: session host: ") || strings.Count(got, "\n") != 1 {
		t.Errorf("stderr = %q, want the one line saying the session host was not reached", got)
	}
}

func copyExe(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
