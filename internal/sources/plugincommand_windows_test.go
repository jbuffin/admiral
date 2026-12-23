// A plugin's Windows command, started for real.
package sources

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

const helperPluginEnv = "ADMIRAL_TEST_HELPER_PLUGIN"

// Not a test: the test binary re-run as the plugin, answering one request.
func TestPluginCommandHelperProcess(t *testing.T) {
	if os.Getenv(helperPluginEnv) != "1" {
		return
	}
	in := bufio.NewReader(os.Stdin)
	if _, err := in.ReadString('\n'); err != nil {
		os.Exit(1)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":"from foo.exe"}`)
	_, _ = io.Copy(io.Discard, in)
	os.Exit(0)
}

func TestPluginCommandFromTheWindowsBlockRunsThroughPATHEXT(t *testing.T) {
	t.Cleanup(computer.SetGOOS("windows"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "foo.exe"), binary, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("PATHEXT", ".COM;.EXE")

	m, dir := loadPlugin(t, map[string]any{
		"name":    "board",
		"command": "absent-tool",
		"windows": map[string]any{"command": "foo", "args": []string{"-test.run=^TestPluginCommandHelperProcess$"}},
	})
	p, err := startProc("work", m, dir, append(os.Environ(), helperPluginEnv+"=1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.stop)
	got, err := p.call(context.Background(), "ping", nil, callTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `"from foo.exe"` {
		t.Errorf("reply = %s", got)
	}
}
