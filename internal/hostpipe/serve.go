package hostpipe

import (
	"context"
	"errors"
	"log"
	"net"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost"
)

// acceptPause keeps a listener that fails over and over from taking a processor to itself.
const acceptPause = time.Second

// Serve answers l's connections with h until a shutdown is agreed to or ctx ends, then stops listening and
// closes h. An accept that fails is tried again, since ending the host ends every ship: the only error is
// a listener closed by another.
func Serve(ctx context.Context, l net.Listener, h *conptyhost.Host, after func(time.Duration) <-chan time.Time) error {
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
		if errors.Is(err, net.ErrClosed) {
			failed = err
			break
		}
		if err != nil {
			log.Printf("accept a connection to the session host: %v", err)
			select {
			case <-after(acceptPause):
			case <-h.ShutdownAsked():
			case <-ctx.Done():
			}
			continue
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
