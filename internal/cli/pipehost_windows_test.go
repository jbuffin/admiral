// A hook over a real pipe, with the owner check its dial makes.
package cli

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func dialing(dir string) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) { return hostpipe.Dial(ctx, dir) }
}

func TestAHookWritesItsStateOverARealPipe(t *testing.T) {
	dir := t.TempDir()
	listener, err := hostpipe.Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	host := conptyhost.NewPlain("v")
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- hostpipe.Serve(ctx, listener, host, time.After) }()
	t.Cleanup(func() {
		stop()
		<-served
		host.Close()
	})
	client, err := sessionhost.NewPipeHost(dialing(dir), "v")
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pane, err := client.StartSession(t.Context(), sessionhost.SessionSpec{Name: "alpha", Dir: t.TempDir(), Argv: []string{exe},
		Env: map[string]string{paneStandIn: "1", "PATH": os.Getenv("PATH"), "SystemRoot": os.Getenv("SystemRoot")}})
	if err != nil {
		t.Fatal(err)
	}
	number, _, _ := strings.Cut(string(pane), "@")
	inPane(t, sessionhost.PipeLocator(hostpipe.PipeName(dir)), number)

	_, stderr := hook(t, "PreToolUse", `{"agent_id":"a1","tool_name":"Read"}`)

	state, err := client.ReadOwnOption(t.Context(), pane, bare(sessionhost.StateOption))
	if err != nil || state != "working" || stderr != "" {
		t.Errorf("state = %q, %v, stderr %q; want working", state, err, stderr)
	}
}

func TestAHookSucceedsWithNoHostOnItsPipe(t *testing.T) {
	inPane(t, sessionhost.PipeLocator(hostpipe.PipeName(t.TempDir())), "%1")

	stdout, stderr := hook(t, "PreToolUse", `{"tool_name":"Read"}`)

	if stdout != "" || !strings.Contains(stderr, sessionhost.ErrNoHost.Error()) {
		t.Errorf("stdout %q, stderr %q; want only the missing host named", stdout, stderr)
	}
}
