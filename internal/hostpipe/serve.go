package hostpipe

import (
	"context"
	"net"
	"sync"

	"github.com/jbuffin/admiral/internal/conptyhost"
)

// Serve answers l's connections with h until a shutdown is agreed to or ctx ends, then stops listening and
// closes h. Its error is the listener's.
func Serve(ctx context.Context, l net.Listener, h *conptyhost.Host) error {
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-h.ShutdownAsked():
		case <-ctx.Done():
		case <-stop:
			return
		}
		// The name is given up first, so nothing connects to a host that is ending.
		_ = l.Close()
	}()
	var conns sync.WaitGroup
	var failed error
	for {
		conn, err := l.Accept()
		if err != nil {
			failed = err
			break
		}
		conns.Add(1)
		go func() {
			defer conns.Done()
			h.ServeConn(ctx, conn)
		}()
	}
	close(stop)
	<-stopped
	select {
	case <-h.ShutdownAsked():
		failed = nil
	default:
		if ctx.Err() != nil {
			failed = nil
		}
	}
	h.Close()
	conns.Wait()
	return failed
}
