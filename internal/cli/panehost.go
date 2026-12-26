// What the commands a pane runs keep of its session host: one connection and one deadline for one run.
package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Version is the Admiral version a command says hello to a session host with.
var Version = "dev"

const (
	hostConnect = 2 * time.Second
	hostTotal   = 5 * time.Second
)

// hostBound ends the waits for a session host; a test ends them on a signal.
var hostBound = context.WithTimeout

// paneHost is one run's hold on a session host. In a pane of a tmux it stays empty, and each call is bounded as before.
type paneHost struct {
	ctx    context.Context
	cancel context.CancelFunc
	ops    sessionhost.Ops
	conn   net.Conn
	dialed bool
	// failed is the first error, said once as the run ends.
	failed error
}

// running is this process's run. It reads and writes the host from one goroutine.
var running = &paneHost{}

// startPaneRun gives one command its hold on the host; end it before the command returns.
func startPaneRun() *paneHost {
	running = &paneHost{}
	return running
}

// open is a sessionhost.PipeOpener. It connects at the first call that needs the host, never twice, and starts none.
func (r *paneHost) open(pipe string) (sessionhost.Ops, error) {
	if r.ops != nil {
		return r.ops, nil
	}
	r.ctx, r.cancel = hostBound(context.Background(), hostTotal)
	host, err := sessionhost.NewPipeHost(func(ctx context.Context) (net.Conn, error) {
		if r.dialed {
			return nil, cmp.Or(r.failed, errors.New("the connection to the session host was lost"))
		}
		r.dialed = true
		connect, cancel := hostBound(ctx, hostConnect)
		defer cancel()
		conn, err := dialPipe(connect, pipe)
		r.conn = conn
		return conn, err
	}, Version)
	if err != nil {
		return nil, err
	}
	r.ops = host
	return r.ops, nil
}

// bound is the run's one deadline on a session host; on a tmux it is within, or none when within is 0.
func (r *paneHost) bound(within time.Duration) (context.Context, context.CancelFunc) {
	switch {
	case r.ctx != nil:
		return r.ctx, func() {}
	case within == 0:
		return context.Background(), func() {}
	}
	return context.WithTimeout(context.Background(), within)
}

// note keeps a session host's failure; a tmux's failures stay unsaid, as they always were.
func (r *paneHost) note(err error) {
	if r.ctx != nil && r.failed == nil {
		r.failed = err
	}
}

// end hangs up, and says what failed on stderr: stdout and the exit status are the harness's.
func (r *paneHost) end(stderr io.Writer) {
	if r.ctx == nil {
		return
	}
	if r.conn != nil {
		_ = r.conn.Close()
	}
	r.cancel()
	if r.failed != nil {
		_, _ = fmt.Fprintln(stderr, "admiral: session host:", r.failed)
	}
}
