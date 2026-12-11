package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// How an in-pane command picks its tmux server and pane: ADMIRAL_* first, $TMUX/$TMUX_PANE for old ships, else nothing.
type paneTargetRig struct{ log string }

// newPaneTargetRig puts a tmux on PATH that logs each call's argv, one call per line, and clears every variable that names a server.
func newPaneTargetRig(t *testing.T) *paneTargetRig {
	t.Helper()
	bin := t.TempDir()
	r := &paneTargetRig{log: filepath.Join(t.TempDir(), "tmux.log")}
	script := "#!/bin/sh\necho \"$@\" >> '" + r.log + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, k := range []string{"TMUX", "TMUX_PANE", "ADMIRAL_SESSION_HOST", "ADMIRAL_TMUX_SOCKET", "ADMIRAL_PANE", "ADMIRAL_CHAT_HARNESS", "ADMIRAL_CHAT_FLEET"} {
		t.Setenv(k, "")
	}
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	return r
}

func (r *paneTargetRig) calls(t *testing.T) []string {
	t.Helper()
	b, _ := os.ReadFile(r.log)
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (r *paneTargetRig) hook(t *testing.T) {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := Hook([]string{"UserPromptSubmit"}, IO{In: strings.NewReader(`{"prompt":"go"}`), Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("Hook = %v, want nil", err)
	}
}

func (r *paneTargetRig) shipNote(t *testing.T) {
	t.Helper()
	t.Setenv("ADMIRAL_SHIP", "")
	var out, errOut bytes.Buffer
	if err := ShipNote(nil, IO{In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("ShipNote = %v, want nil", err)
	}
}

const (
	paneSock = "/ship/admiral.sock"
	oldSock  = "/old/admiral.sock"
)

func TestInPaneCommandsReachTheServerAndPaneAdmiralNames(t *testing.T) {
	for name, run := range map[string]func(*paneTargetRig, *testing.T){
		"hook":      (*paneTargetRig).hook,
		"ship-note": (*paneTargetRig).shipNote,
	} {
		t.Run(name+" uses ADMIRAL_TMUX_SOCKET and ADMIRAL_PANE", func(t *testing.T) {
			r := newPaneTargetRig(t)
			t.Setenv("ADMIRAL_TMUX_SOCKET", paneSock)
			t.Setenv("ADMIRAL_PANE", "%4")
			run(r, t)
			wantCalls(t, r.calls(t), []string{"-S", paneSock}, []string{"-t", "%4"}, nil)
		})
		t.Run(name+" prefers ADMIRAL_* over TMUX and TMUX_PANE", func(t *testing.T) {
			r := newPaneTargetRig(t)
			t.Setenv("ADMIRAL_TMUX_SOCKET", paneSock)
			t.Setenv("ADMIRAL_PANE", "%4")
			t.Setenv("TMUX", oldSock+",1,0")
			t.Setenv("TMUX_PANE", "%9")
			run(r, t)
			wantCalls(t, r.calls(t), []string{"-S", paneSock}, []string{"-t", "%4"}, []string{oldSock, "%9"})
		})
		t.Run(name+" falls back to TMUX_PANE for a ship launched before ADMIRAL_PANE", func(t *testing.T) {
			r := newPaneTargetRig(t)
			t.Setenv("TMUX", oldSock+",1,0")
			t.Setenv("TMUX_PANE", "%9")
			run(r, t)
			wantCalls(t, r.calls(t), nil, []string{"-t", "%9"}, nil)
		})
		t.Run(name+" reaches no server with neither set", func(t *testing.T) {
			r := newPaneTargetRig(t)
			run(r, t)
			if got := r.calls(t); len(got) != 0 {
				t.Errorf("tmux was called with %q, want no call", got)
			}
		})
		t.Run(name+" ignores an ADMIRAL_PANE that is not a pane id", func(t *testing.T) {
			r := newPaneTargetRig(t)
			t.Setenv("ADMIRAL_TMUX_SOCKET", paneSock)
			t.Setenv("ADMIRAL_PANE", "%4; kill-server")
			run(r, t)
			for _, c := range r.calls(t) {
				if strings.Contains(c, "kill-server") {
					t.Errorf("tmux was called with %q, want the bad pane id refused", c)
				}
			}
		})
	}
}

// wantCalls fails unless some call holds each of want (as consecutive words) and no call holds any of banned.
func wantCalls(t *testing.T, calls []string, socket, pane, banned []string) {
	t.Helper()
	if len(calls) == 0 {
		t.Fatal("tmux was never called, want a call naming the pane")
	}
	for _, c := range calls {
		if len(socket) > 0 && !strings.Contains(c, strings.Join(socket, " ")) {
			t.Errorf("tmux call %q lacks %q", c, strings.Join(socket, " "))
		}
		if !strings.Contains(c, strings.Join(pane, " ")) {
			t.Errorf("tmux call %q lacks %q", c, strings.Join(pane, " "))
		}
		for _, b := range banned {
			if strings.Contains(c, b) {
				t.Errorf("tmux call %q holds %q, want the ADMIRAL_* value used instead", c, b)
			}
		}
	}
}
