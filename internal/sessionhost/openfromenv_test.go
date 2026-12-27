// Where OpenFromEnv looks for the server and the pane, tested against a tmux that only logs its calls.
package sessionhost

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

// A test run inside a ship must not inherit that ship's server and pane.
func init() {
	for _, name := range []string{"ADMIRAL_SESSION_HOST", "ADMIRAL_TMUX_SOCKET", "ADMIRAL_PANE"} {
		_ = os.Unsetenv(name)
	}
}

// loggingTmux puts a tmux on PATH that records each call and succeeds, and gives the record's reader.
func loggingTmux(t *testing.T) func() string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	testexe.Write(t, filepath.Join(bin, "tmux"), "#!/bin/sh\necho \"$*\" >> '"+log+"'\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
}

func writeState(ops Ops, pane PaneID) error {
	return ops.SetPaneBatches(context.Background(), []PaneBatch{{Pane: pane, Options: []Option{{Name: "state", Value: "working"}}}})
}

func TestOpenFromEnvPrefersTheAdmiralVariables(t *testing.T) {
	calls := loggingTmux(t)
	t.Setenv("ADMIRAL_TMUX_SOCKET", "/admiral/tmux.sock")
	t.Setenv("ADMIRAL_PANE", "%3")
	t.Setenv("TMUX", "/other/sock,4242,0")
	t.Setenv("TMUX_PANE", "%9")

	ops, pane, err := OpenFromEnv(nil)

	if err != nil || pane != "%3@/admiral/tmux.sock" {
		t.Fatalf("OpenFromEnv = pane %q, %v; want %%3@/admiral/tmux.sock and no error", pane, err)
	}
	if err := writeState(ops, pane); err != nil {
		t.Fatalf("SetPaneBatches: %v", err)
	}
	if got := calls(); !strings.Contains(got, " -S /admiral/tmux.sock ") || strings.Contains(got, "/other/sock") {
		t.Errorf("tmux calls = %q, want them on /admiral/tmux.sock only", got)
	}
}

// With no server named there is no default one to fall back on, so nothing may reach tmux.
func TestOpenFromEnvWithNoServerNamedNeverRunsTmux(t *testing.T) {
	calls := loggingTmux(t)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	t.Setenv("TMUX_PANE", "%99")

	ops, pane, err := OpenFromEnv(nil)

	if err == nil || ops != nil || pane != "" {
		t.Fatalf("OpenFromEnv = ops %v, pane %q, %v; want neither and an error", ops, pane, err)
	}
	if got := calls(); got != "" {
		t.Errorf("tmux ran: %q", got)
	}
}

func TestPaneEnvironment(t *testing.T) {
	type env = map[string]string
	for name, tc := range map[string]struct {
		env        env
		sock, pane string
	}{
		"nothing set":                      {env{}, "", ""},
		"everything empty":                 {env{"ADMIRAL_TMUX_SOCKET": "", "TMUX": "", "ADMIRAL_PANE": "", "TMUX_PANE": ""}, "", ""},
		"TMUX cut at its first comma":      {env{"TMUX": "/t/sock,4242,0", "TMUX_PANE": "%9"}, "/t/sock", "%9"},
		"TMUX with no comma":               {env{"TMUX": "/t/sock"}, "/t/sock", ""},
		"TMUX with no path":                {env{"TMUX": ",4242,0"}, "", ""},
		"Admiral's two alone":              {env{"ADMIRAL_TMUX_SOCKET": "/a/sock", "ADMIRAL_PANE": "%3"}, "/a/sock", "%3"},
		"Admiral's win":                    {env{"ADMIRAL_TMUX_SOCKET": "/a/sock", "ADMIRAL_PANE": "%3", "TMUX": "/t/sock,1,0", "TMUX_PANE": "%9"}, "/a/sock", "%3"},
		"Admiral's empty ones fall back":   {env{"ADMIRAL_TMUX_SOCKET": "", "ADMIRAL_PANE": "", "TMUX": "/t/sock,1,0", "TMUX_PANE": "%9"}, "/t/sock", "%9"},
		"one source for each":              {env{"ADMIRAL_TMUX_SOCKET": "/a/sock", "TMUX_PANE": "%9"}, "/a/sock", "%9"},
		"the other source for each":        {env{"TMUX": "/t/sock,1,0", "ADMIRAL_PANE": "%3"}, "/t/sock", "%3"},
		"a bad ADMIRAL_PANE is no pane":    {env{"ADMIRAL_PANE": "x", "TMUX_PANE": "%9"}, "", ""},
		"a TMUX_PANE that is not a pane":   {env{"TMUX_PANE": "=ship:"}, "", ""},
		"TMUX_TMPDIR never names a socket": {env{"TMUX_TMPDIR": "/t", "TMUX_PANE": "%9"}, "", "%9"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, k := range []string{"ADMIRAL_TMUX_SOCKET", "ADMIRAL_PANE", "TMUX", "TMUX_PANE", "TMUX_TMPDIR"} {
				t.Setenv(k, tc.env[k])
			}
			sock, pane := CurrentSocket(), CurrentPane()
			if sock != tc.sock || pane != tc.pane {
				t.Errorf("with %v: %q, %q; want %q, %q", tc.env, sock, pane, tc.sock, tc.pane)
			}
		})
	}
}
