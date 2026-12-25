// The commands that read the ships themselves when no server answers, on a session host.
package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestShipsAreReadFromTheSessionHostWithTheServerDown(t *testing.T) {
	dir := t.TempDir()
	newPipeRig(t)
	t.Setenv("ADMIRAL_SESSION_HOST", "")
	t.Setenv("ADMIRAL_HOME", dir)
	old := pipeHosted
	pipeHosted = true
	t.Cleanup(func() { pipeHosted = old })
	list := func() string {
		t.Helper()
		var out, errOut bytes.Buffer
		if err := Ships([]string{"--port", "1"}, IO{Out: &out, Err: &errOut}); err != nil {
			t.Fatalf("ships = %v\n%s", err, errOut.String())
		}
		return out.String()
	}

	if got := list(); !strings.Contains(got, "alpha") || strings.Contains(got, "tmux") {
		t.Errorf("ships =\n%s\nwant alpha, with no mention of tmux", got)
	}
	if fleet, err := shipFleetKey(dir, "alpha"); fleet != "harbor" || err != nil {
		t.Errorf("shipFleetKey = %q, %v", fleet, err)
	}

	dialWith(t, func(context.Context, string) (net.Conn, error) { return nil, sessionhost.ErrNoHost })
	if got := list(); strings.Contains(got, "alpha") {
		t.Errorf("ships with no host =\n%s", got)
	}

	dialWith(t, func(context.Context, string) (net.Conn, error) { return nil, errors.New("the pipe is busy") })
	err := Ships([]string{"--port", "1"}, IO{Out: io.Discard, Err: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "session host") || strings.Contains(err.Error(), "tmux") {
		t.Errorf("ships with an unreachable host = %v", err)
	}
}
