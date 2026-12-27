// `admiral crew` in a session host's pane, against the host core over an in-memory pipe.
package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

func TestCrewLaunchListSendAndCloseInASessionHostsPane(t *testing.T) {
	newPipeRig(t)
	home := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	cfg, err := json.Marshal(map[string]any{"version": 1, "fleets": map[string]any{"harbor": map[string]any{"name": "Harbor",
		"claude": map[string]any{"executable": exe, "env": map[string]string{paneStandIn: "1", paneStandInReport: ln.Addr().String()}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, config.FileName), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", home)
	t.Setenv("ADMIRAL_SESSION_HOST", sessionhost.PipeLocator(hostpipe.PipeName(home)))
	t.Setenv("ADMIRAL_SHIP", "alpha")

	crew := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if err := Crew(args, IO{Out: &out, Err: &errOut}); err != nil {
			t.Fatalf("crew %v = %v\n%s", args, err, errOut.String())
		}
		return out.String()
	}
	names := func() (got []string) {
		t.Helper()
		var rows []crewRow
		if err := json.Unmarshal([]byte(crew("list", "--json")), &rows); err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			got = append(got, r.Name)
		}
		return got
	}
	// typed is what each boat's program is given, by the prompt it was launched with.
	typed := map[string]*bufio.Reader{}
	launch := func(name string) {
		t.Helper()
		crew("launch", "--name", name, "--dir", home, "--", "i am "+name)
		conn, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		r := bufio.NewReader(conn)
		prompt, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		typed[strings.TrimSpace(prompt)] = r
	}
	entered := func(name string) string {
		t.Helper()
		line, err := typed["i am "+name].ReadString('\r')
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	launch("mate")
	launch("other")
	if got := names(); len(got) != 2 {
		t.Fatalf("crew = %v, want mate and other", got)
	}
	crew("send", "mate", "over here")
	if got := entered("mate"); got != "\x1b[200~over here\x1b[201~\r" {
		t.Errorf("mate was typed %q", got)
	}
	// What other is typed first is its own message, so nothing of mate's went to it.
	crew("send", "other", "and you")
	if got := entered("other"); got != "\x1b[200~and you\x1b[201~\r" {
		t.Errorf("other was typed %q", got)
	}
	crew("close", "other")

	// A terminal of the engineer's own has no locator, and reaches the home's host by name.
	t.Setenv("ADMIRAL_SESSION_HOST", "")
	t.Setenv("ADMIRAL_PANE", "")
	old := pipeHosted
	pipeHosted = true
	t.Cleanup(func() { pipeHosted = old })
	if out := crew("list", "--ship", "alpha"); !strings.Contains(out, "mate") {
		t.Errorf("list outside a pane = %q", out)
	}
	crew("close", "mate")
	if got := names(); len(got) != 0 {
		t.Errorf("crew after close = %v", got)
	}
}

func TestCrewLaunchOnAnOutdatedHostSaysToRestartIt(t *testing.T) {
	newPipeRig(t)
	home := t.TempDir()
	t.Setenv("ADMIRAL_HOME", home)
	t.Setenv("ADMIRAL_SESSION_HOST", sessionhost.PipeLocator(hostpipe.PipeName(home)))
	dialWith(t, func(context.Context, string) (net.Conn, error) {
		return refusing(t, map[string]any{"op": pipeproto.OpHello, "protocol": 0}), nil
	})

	err := Crew([]string{"launch", "--ship", "alpha", "--name", "scribe", "--dir", t.TempDir(), "--", "hello"}, IO{Out: io.Discard, Err: io.Discard})

	if err == nil || !strings.Contains(err.Error(), "restart the session host") {
		t.Errorf("crew launch = %v, want it to say to restart the session host", err)
	}
}
