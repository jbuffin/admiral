// The pipe client and the host core agree on the handshake and on an operation the host does not know.
package sessionhost_test

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestPipeClientAgainstTheHostCore(t *testing.T) {
	client, server := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		conptyhost.New("host-version").ServeConn(ctx, server)
	}()
	t.Cleanup(func() {
		_ = client.Close()
		cancel()
		<-done
	})
	call, closeClient, err := sessionhost.PipeConnect(t.Context(), client)
	if err != nil {
		t.Fatalf("the handshake: %v", err)
	}
	defer closeClient()
	if err := call(t.Context(), "no_such_op"); !errors.Is(err, sessionhost.ErrHostOutdated) {
		t.Errorf("an operation the host does not know = %v, want ErrHostOutdated", err)
	}
}
