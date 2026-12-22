// What the host answers on a connection, message by message.
package conptyhost_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost"
)

// serve gives the client's end of a connection the host is serving.
func serve(t *testing.T) net.Conn {
	t.Helper()
	client, server := net.Pipe()
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(done)
		conptyhost.New("host-version").ServeConn(ctx, server)
	}()
	t.Cleanup(func() {
		_ = client.Close()
		cancel()
		<-done
	})
	return client
}

// The test spells frames out itself, so a fault in the codec cannot agree with itself.
func exchange(t *testing.T, c net.Conn, send string) map[string]any {
	t.Helper()
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(send)))
	if _, err := c.Write(append(append(frame, 'J'), send...)); err != nil {
		t.Fatalf("sending %s: %v", send, err)
	}
	var head [5]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		t.Fatalf("no reply to %s: %v", send, err)
	}
	if head[4] != 'J' {
		t.Fatalf("reply to %s has kind %q, want J", send, head[4])
	}
	body := make([]byte, binary.BigEndian.Uint32(head[:4]))
	if _, err := io.ReadFull(c, body); err != nil {
		t.Fatalf("reply to %s is cut: %v", send, err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("reply to %s: %v: %s", send, err, body)
	}
	return m
}

func TestTheHostAnswersHello(t *testing.T) {
	for name, send := range map[string]string{
		"this protocol":  `{"op":"hello","protocol":1,"version":"server-version"}`,
		"a newer server": `{"op":"hello","protocol":99,"version":"server-version","added_later":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			got := exchange(t, serve(t), send)
			if got["op"] != "hello" || got["protocol"] != float64(1) || got["version"] != "host-version" || got["pid"] != float64(os.Getpid()) {
				t.Errorf("hello reply = %v, want protocol 1, version host-version and pid %d", got, os.Getpid())
			}
		})
	}
}

func TestTheHostAnswersAnOperationItDoesNotKnowWithUnknownOp(t *testing.T) {
	c := serve(t)
	exchange(t, c, `{"op":"hello","protocol":1,"version":"server-version"}`)
	// The second one shows the connection outlives the first.
	for _, ask := range []struct {
		send string
		id   float64
	}{{`{"id":7,"op":"no_such_op"}`, 7}, {`{"id":8,"op":"another","pane":"p"}`, 8}} {
		got := exchange(t, c, ask.send)
		failure, _ := got["error"].(map[string]any)
		if got["id"] != ask.id || failure["code"] != "unknown_op" || failure["message"] == nil || failure["message"] == "" {
			t.Errorf("reply to %s = %v, want id %v with code unknown_op and a message", ask.send, got, ask.id)
		}
	}
}
