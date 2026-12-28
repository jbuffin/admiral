// The commands a session host's pane runs, against the host core over an in-memory pipe.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// paneStandIn makes the test binary a pane's program, which runs until its input ends.
const paneStandIn = "ADMIRAL_PANE_STANDIN"

// paneStandInReport is where a stand-in sends its last argument, on a line, and then all it is typed.
const paneStandInReport = "PANE_STANDIN_REPORT"

func runPaneStandIn() {
	var to io.Writer = io.Discard
	if addr := os.Getenv(paneStandInReport); addr != "" {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			os.Exit(1)
		}
		defer conn.Close()
		_, _ = fmt.Fprintln(conn, os.Args[len(os.Args)-1])
		to = conn
	}
	_, _ = io.Copy(to, os.Stdin)
}

// testPipe is the pipe of a home no test uses, for a test that reads none.
const testPipe = `\\.\pipe\admiral-0123456789abcdef`

type pipeRig struct {
	host   *conptyhost.Host
	client sessionhost.SessionHost
	pane   sessionhost.PaneID
	conns  sync.WaitGroup
	// dials counts what the commands under test opened.
	dials int
}

// newPipeRig is a host with the ship alpha, whose pane this process then belongs to.
func newPipeRig(t *testing.T) *pipeRig {
	t.Helper()
	r := &pipeRig{host: conptyhost.NewPlain("v")}
	// Made before the cleanups, so it is removed after the pane's program ends: Windows keeps a live program's folder.
	dir := t.TempDir()
	t.Cleanup(r.conns.Wait)
	t.Cleanup(r.host.Close)
	client, err := sessionhost.NewPipeHost(func(context.Context) (net.Conn, error) { return r.connect(t), nil }, "v")
	if err != nil {
		t.Fatal(err)
	}
	r.client = client
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r.pane, err = client.StartSession(t.Context(), sessionhost.SessionSpec{Name: "alpha", Dir: dir, Argv: []string{exe},
		Options: [][2]string{{"name", "alpha"}, {"fleet", "harbor"}, {"harness", "claude"}},
		Env:     map[string]string{paneStandIn: "1", "PATH": os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	pane, _, _ := strings.Cut(string(r.pane), "@")
	inPane(t, sessionhost.PipeLocator(testPipe), pane)
	dialWith(t, func(context.Context, string) (net.Conn, error) {
		r.dials++
		return r.connect(t), nil
	})
	return r
}

func (r *pipeRig) connect(t *testing.T) net.Conn {
	client, server := net.Pipe()
	r.conns.Go(func() { r.host.ServeConn(context.Background(), server) })
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func (r *pipeRig) option(t *testing.T, name string) string {
	t.Helper()
	v, err := r.client.ReadOwnOption(t.Context(), r.pane, bare(name))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// inPane sets the environment of a pane whose host is locator's, outside any ship or chat of the test's own.
func inPane(t *testing.T, locator, pane string) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "ADMIRAL_") || k == "TMUX" || k == "TMUX_PANE" {
			t.Setenv(k, "")
		}
	}
	t.Setenv("ADMIRAL_SESSION_HOST", locator)
	t.Setenv("ADMIRAL_PANE", pane)
}

func dialWith(t *testing.T, dial func(context.Context, string) (net.Conn, error)) {
	old := dialPipe
	dialPipe = dial
	t.Cleanup(func() { dialPipe = old })
}

func hook(t *testing.T, event, payload string) (stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := Hook([]string{event}, IO{strings.NewReader(payload), &out, &errOut}); err != nil {
		t.Errorf("the hook failed: %v", err)
	}
	return out.String(), errOut.String()
}

// A subagent's tool call reads the pane's reason before it writes, so it takes both.
func TestAHookReadsAndWritesThroughTheSessionHostOverOneConnection(t *testing.T) {
	r := newPipeRig(t)

	stdout, stderr := hook(t, "PreToolUse", `{"agent_id":"a1","tool_name":"Read"}`)

	if got := r.option(t, sessionhost.StateOption); got != "working" {
		t.Errorf("state = %q, want working", got)
	}
	if r.dials != 1 || stdout != "" || stderr != "" {
		t.Errorf("dials = %d, stdout %q, stderr %q; want one connection and silence", r.dials, stdout, stderr)
	}
}

func TestASubagentsToolCallLeavesAQuestionReadFromTheSessionHost(t *testing.T) {
	r := newPipeRig(t)
	hook(t, "PreToolUse", `{"tool_name":"AskUserQuestion"}`)

	hook(t, "PreToolUse", `{"agent_id":"a1","tool_name":"Read"}`)

	if got := r.option(t, sessionhost.StateOption); got != "needs_you" {
		t.Errorf("state = %q, want the lead's question kept", got)
	}
}

func TestAHookGivesItselfTwoSecondsToConnectAndFiveInAll(t *testing.T) {
	newPipeRig(t)
	var bounds []time.Duration
	old := hostBound
	hostBound = func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		bounds = append(bounds, d)
		return old(parent, d)
	}
	t.Cleanup(func() { hostBound = old })

	hook(t, "PreToolUse", `{"agent_id":"a1","tool_name":"Read"}`)

	if want := []time.Duration{5 * time.Second, 2 * time.Second}; !slices.Equal(bounds, want) {
		t.Errorf("bounds = %v, want %v: the run's, then the connect's", bounds, want)
	}
}

// refusing answers hello as a host this Admiral cannot use.
func refusing(t *testing.T, reply any) net.Conn {
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		if _, err := pipeproto.ReadMessage(server); err != nil {
			return
		}
		body, _ := json.Marshal(reply)
		_ = pipeproto.WriteFrame(server, pipeproto.KindJSON, body)
	}()
	t.Cleanup(func() { _ = client.Close(); <-done })
	return client
}

func TestAHookLogsAndSucceedsWithASessionHostItCannotUse(t *testing.T) {
	for name, c := range map[string]struct {
		dial func(*testing.T) (net.Conn, error)
		says string
	}{
		"down": {func(*testing.T) (net.Conn, error) { return nil, sessionhost.ErrNoHost }, sessionhost.ErrNoHost.Error()},
		"not ours": {func(*testing.T) (net.Conn, error) {
			return nil, errors.New("the pipe belongs to another account")
		}, "another account"},
		"outdated": {func(t *testing.T) (net.Conn, error) {
			return refusing(t, map[string]any{"op": pipeproto.OpHello, "protocol": 0}), nil
		}, "protocol 0"},
	} {
		t.Run(name, func(t *testing.T) {
			inPane(t, sessionhost.PipeLocator(testPipe), "%1")
			dials := 0
			dialWith(t, func(context.Context, string) (net.Conn, error) {
				dials++
				return c.dial(t)
			})

			stdout, stderr := hook(t, "PreToolUse", `{"agent_id":"a1","tool_name":"Read"}`)

			if stdout != "" || dials != 1 {
				t.Errorf("stdout %q, dials %d; want nothing and one dial", stdout, dials)
			}
			if !strings.HasPrefix(stderr, "admiral: session host: ") || !strings.Contains(stderr, c.says) || strings.Count(stderr, "\n") != 1 {
				t.Errorf("stderr = %q, want one line saying %q", stderr, c.says)
			}
		})
	}
}

// A host that takes the connection and says nothing holds the hook only until the run's bound ends.
func TestAHookLeavesASilentSessionHostWhenItsTimeIsUp(t *testing.T) {
	inPane(t, sessionhost.PipeLocator(testPipe), "%1")
	heard := make(chan struct{})
	done := make(chan struct{})
	dialWith(t, func(context.Context, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer close(done)
			_, _ = pipeproto.ReadMessage(server)
			close(heard)
			_, _ = pipeproto.ReadMessage(server)
		}()
		t.Cleanup(func() { _ = client.Close(); <-done })
		return client, nil
	})
	var timeUp context.CancelFunc
	old := hostBound
	hostBound = func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(parent)
		if timeUp == nil {
			timeUp = cancel
		}
		return ctx, cancel
	}
	t.Cleanup(func() { hostBound = old })
	returned := make(chan string)
	go func() {
		_, stderr := hook(t, "PreToolUse", `{"tool_name":"Read"}`)
		returned <- stderr
	}()

	select {
	case <-heard:
	case stderr := <-returned:
		t.Fatalf("the hook returned before it reached the host, stderr %q", stderr)
	}
	timeUp()

	if stderr := <-returned; !strings.HasPrefix(stderr, "admiral: session host: ") {
		t.Errorf("stderr = %q, want the session host named", stderr)
	}
}

func TestTheStatusLineAndTheShipNoteWriteThroughTheSessionHost(t *testing.T) {
	r := newPipeRig(t)

	if err := writeWithin([]sessionhost.PaneBatch{{Options: set(sessionhost.StatuslineOption, "kept")}}); err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	if err := ShipNote(nil, IO{strings.NewReader(""), &bytes.Buffer{}, &errOut}); err != nil {
		t.Fatal(err)
	}

	if got := r.option(t, sessionhost.StatuslineOption); got != "kept" {
		t.Errorf("status line option = %q, want kept", got)
	}
	if r.option(t, sessionhost.ActivityOption) == "" || errOut.String() != "" {
		t.Errorf("no activity stamp, stderr %q", errOut.String())
	}
}

func TestAShipsFleetIsReadFromTheSessionHost(t *testing.T) {
	newPipeRig(t)
	dir := t.TempDir()
	cfg := `{"version":1,"fleets":{"harbor":{"name":"Harbor"}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	if fleet, ok := shipFleet(dir, "alpha"); !ok || fleet.Name != "Harbor" {
		t.Errorf("fleet = %+v, %v; want Harbor", fleet, ok)
	}
}

// On Windows there is no tmux, and a pane without a locator must not reach for the real home's pipe.
func TestAPaneWithoutALocatorDialsNoSessionHost(t *testing.T) {
	inPane(t, "", "%1")
	t.Setenv("PATH", t.TempDir())
	dialWith(t, func(_ context.Context, pipe string) (net.Conn, error) {
		t.Errorf("dialed %q", pipe)
		return nil, sessionhost.ErrNoHost
	})

	stdout, stderr := hook(t, "PreToolUse", `{"agent_id":"a1","tool_name":"Read"}`)

	if stdout != "" || stderr != "" {
		t.Errorf("stdout %q, stderr %q; want silence", stdout, stderr)
	}
}
