// The pipe client's handshake, requests and errors, against a scripted host.
package sessionhost

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"unicode"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

type wireMsg = map[string]any

// The scripted host spells frames out itself, so a fault in the codec cannot agree with itself.
func readMsg(c io.Reader) (wireMsg, error) {
	var head [5]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		return nil, err
	}
	if head[4] != 'J' {
		return nil, errors.New("not a J frame")
	}
	body := make([]byte, binary.BigEndian.Uint32(head[:4]))
	if _, err := io.ReadFull(c, body); err != nil {
		return nil, err
	}
	var m wireMsg
	return m, json.Unmarshal(body, &m)
}

func writeMsg(c net.Conn, m wireMsg) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	_, err = c.Write(append(append(frame, 'J'), body...))
	return err
}

// scripted gives the client's end of a pipe whose other end script holds; cleanup closes both and waits for script.
func scripted(t *testing.T, script func(host net.Conn)) net.Conn {
	t.Helper()
	client, host := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		script(host)
		// Reads on until the test ends, so a client is never left blocked writing.
		_, _ = io.Copy(io.Discard, host)
	}()
	t.Cleanup(func() {
		_ = client.Close()
		_ = host.Close()
		<-done
	})
	return client
}

func hello(protocol int) wireMsg {
	return wireMsg{"op": "hello", "protocol": protocol, "version": "host-version", "pid": 4242}
}

// readRequest is the next message that is not a cancel notice.
func readRequest(c io.Reader) (wireMsg, error) {
	for {
		m, err := readMsg(c)
		if err != nil || m["op"] != "cancel" {
			return m, err
		}
	}
}

// connected is a client past the handshake, with serve playing the host after it.
func connected(t *testing.T, serve func(host net.Conn)) *pipeClient {
	t.Helper()
	conn := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err != nil || writeMsg(host, hello(minHostProtocol)) != nil {
			return
		}
		serve(host)
	})
	c, err := newPipeClient(t.Context(), conn, "1.2.3")
	if err != nil {
		t.Fatalf("newPipeClient: %v", err)
	}
	t.Cleanup(c.close)
	return c
}

func TestPipeClientSaysHelloFirst(t *testing.T) {
	got := make(chan wireMsg, 1)
	conn := scripted(t, func(host net.Conn) {
		m, err := readMsg(host)
		got <- m
		if err == nil {
			_ = writeMsg(host, hello(minHostProtocol))
		}
	})
	c, err := newPipeClient(t.Context(), conn, "1.2.3")
	if err != nil {
		t.Fatalf("newPipeClient: %v", err)
	}
	defer c.close()
	m := <-got
	if m["op"] != "hello" || m["protocol"] != float64(2) || m["version"] != "1.2.3" {
		t.Errorf("first message = %v, want hello with protocol 2 and version 1.2.3", m)
	}
}

func TestPipeClientRefusesOnlyAHostBelowMinHostProtocol(t *testing.T) {
	for name, c := range map[string]struct {
		protocol int
		want     error
	}{
		"below the minimum": {minHostProtocol - 1, ErrHostOutdated},
		// It cannot compare and write, so a gone prompt would never settle.
		"without set_options_if": {pipeproto.ProtocolSetOptionsIf - 1, ErrHostOutdated},
		"the minimum":            {minHostProtocol, nil},
		"newer":                  {minHostProtocol + 5, nil},
	} {
		t.Run(name, func(t *testing.T) {
			conn := scripted(t, func(host net.Conn) {
				reply := hello(c.protocol)
				reply["added_later"] = true
				if _, err := readMsg(host); err == nil {
					_ = writeMsg(host, reply)
				}
			})
			client, err := newPipeClient(t.Context(), conn, "1.2.3")
			if !errors.Is(err, c.want) {
				t.Errorf("newPipeClient against protocol %d = %v, want %v", c.protocol, err, c.want)
			}
			if err == nil {
				client.close()
			}
		})
	}
}

func TestPipeClientHandshakeOnALostConnectionIsErrHostUnavailable(t *testing.T) {
	conn := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err == nil {
			_ = host.Close()
		}
	})
	if _, err := newPipeClient(t.Context(), conn, "1.2.3"); !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("newPipeClient against a host that hangs up = %v, want ErrHostUnavailable", err)
	}
}

func TestPipeClientHandshakeEndsWithItsContext(t *testing.T) {
	asked := make(chan struct{})
	conn := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err == nil {
			close(asked)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := newPipeClient(ctx, conn, "1.2.3")
		result <- err
	}()
	select {
	case <-asked:
		cancel()
	case err := <-result:
		t.Fatalf("newPipeClient returned %v before the host was asked", err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("newPipeClient against a silent host = %v, want context.Canceled", err)
	}
}

type testParams struct {
	Pane string `json:"pane"`
}

type testReply struct {
	Value string `json:"value"`
}

type outcome struct {
	value string
	err   error
}

func callInBackground(ctx context.Context, c *pipeClient, pane string) <-chan outcome {
	out := make(chan outcome, 1)
	go func() {
		var r testReply
		err := c.call(ctx, "op_under_test", testParams{pane}, &r)
		out <- outcome{r.Value, err}
	}()
	return out
}

func TestPipeClientRequestsInFlightEachGetTheirOwnReply(t *testing.T) {
	c := connected(t, func(host net.Conn) {
		var asked []wireMsg
		for range 2 {
			m, err := readMsg(host)
			if err != nil {
				return
			}
			asked = append(asked, m)
		}
		// Answered last first, each with what its own request carried.
		for i := len(asked) - 1; i >= 0; i-- {
			m := asked[i]
			value, _ := m["op"].(string)
			pane, _ := m["pane"].(string)
			if writeMsg(host, wireMsg{"id": m["id"], "value": value + " " + pane, "added_later": 1}) != nil {
				return
			}
		}
	})
	first, second := callInBackground(t.Context(), c, "a"), callInBackground(t.Context(), c, "b")
	for want, out := range map[string]<-chan outcome{"op_under_test a": first, "op_under_test b": second} {
		if got := <-out; got.err != nil || got.value != want {
			t.Errorf("call = %q, %v; want %q", got.value, got.err, want)
		}
	}
}

func TestPipeClientCanceledRequestLeavesTheConnectionWorking(t *testing.T) {
	asked := make(chan struct{}, 1)
	c := connected(t, func(host net.Conn) {
		first, err := readMsg(host)
		if err != nil {
			return
		}
		asked <- struct{}{}
		second, err := readRequest(host)
		if err != nil {
			return
		}
		if writeMsg(host, wireMsg{"id": first["id"], "value": "late"}) != nil {
			return
		}
		_ = writeMsg(host, wireMsg{"id": second["id"], "value": "second"})
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := callInBackground(ctx, c, "a")
	select {
	case <-asked:
		cancel()
	case got := <-first:
		t.Fatalf("call returned %v before the host had the request", got.err)
	}
	if got := <-first; !errors.Is(got.err, context.Canceled) {
		t.Errorf("the canceled call = %v, want context.Canceled", got.err)
	}
	if got := <-callInBackground(t.Context(), c, "b"); got.err != nil || got.value != "second" {
		t.Errorf("the next call = %q, %v; want second", got.value, got.err)
	}
}

func TestPipeClientRequestCanceledMidWriteDoesNotCutItsFrame(t *testing.T) {
	writing, resume := make(chan struct{}), make(chan struct{})
	c := connected(t, func(host net.Conn) {
		// One byte taken and no more: the client is now stuck inside its write.
		first := make([]byte, 1)
		if _, err := io.ReadFull(host, first); err != nil {
			return
		}
		close(writing)
		select {
		case <-resume:
		case <-t.Context().Done():
			return
		}
		rest := io.MultiReader(bytes.NewReader(first), host)
		if m, err := readMsg(rest); err != nil || m["pane"] != "a" {
			// Hangs up, so a cut frame fails the next call rather than leaving it waiting.
			_ = host.Close()
			return
		}
		if m, err := readRequest(host); err == nil {
			_ = writeMsg(host, wireMsg{"id": m["id"], "value": "second"})
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := callInBackground(ctx, c, "a")
	select {
	case <-writing:
		cancel()
	case got := <-first:
		t.Fatalf("call returned %v before writing", got.err)
	}
	if got := <-first; !errors.Is(got.err, context.Canceled) {
		t.Errorf("the canceled call = %v, want context.Canceled", got.err)
	}
	second := callInBackground(t.Context(), c, "b")
	close(resume)
	if got := <-second; got.err != nil || got.value != "second" {
		t.Errorf("the next call = %q, %v; want second", got.value, got.err)
	}
}

func TestPipeClientNeverSendsACallGivenUpBeforeItLeft(t *testing.T) {
	first := make(chan wireMsg, 1)
	c := connected(t, func(host net.Conn) {
		if m, err := readMsg(host); err == nil {
			first <- m
		}
	})
	frame, err := pipeproto.Frame(pipeproto.KindJSON, []byte(`{"id":1000,"op":"op_under_test","pane":"given up"}`))
	if err != nil {
		t.Fatal(err)
	}
	// The writer takes the frame and then needs the lock, so the call is given up before it can leave.
	c.mu.Lock()
	c.frames <- outgoing{1000, frame}
	c.abandoned = append(c.abandoned, 1000)
	c.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	out := callInBackground(ctx, c, "next")
	if m := <-first; m["pane"] != "next" {
		t.Errorf("the host heard %v first, want only the next call", m)
	}
	cancel()
	<-out
}

func TestPipeClientRefusesARequestFieldNamedLikeTheEnvelope(t *testing.T) {
	c := connected(t, func(host net.Conn) {
		if m, err := readMsg(host); err == nil {
			_ = writeMsg(host, wireMsg{"id": m["id"], "value": m["op"]})
		}
	})
	for _, name := range []string{"id", "op", "error"} {
		if err := c.call(t.Context(), "refused", map[string]any{name: 1}, nil); err == nil {
			t.Errorf("a request with a field named %q was sent", name)
		}
	}
	if got := <-callInBackground(t.Context(), c, "a"); got.value != "op_under_test" {
		t.Errorf("the host's first request = %q, %v; want op_under_test", got.value, got.err)
	}
}

func TestPipeClientLostConnectionIsErrHostUnavailable(t *testing.T) {
	c := connected(t, func(host net.Conn) {
		if _, err := readMsg(host); err == nil {
			_ = host.Close()
		}
	})
	if got := <-callInBackground(t.Context(), c, "a"); !errors.Is(got.err, ErrHostUnavailable) {
		t.Errorf("the call in flight = %v, want ErrHostUnavailable", got.err)
	}
	if got := <-callInBackground(t.Context(), c, "b"); !errors.Is(got.err, ErrHostUnavailable) {
		t.Errorf("a later call = %v, want ErrHostUnavailable", got.err)
	}
}

func TestPipeClientErrorCodes(t *testing.T) {
	sentinels := []error{ErrNoSession, ErrSessionExists, ErrPaneGone, ErrPaneDead, ErrHostOutdated, ErrHostUnavailable}
	for code, want := range map[string]struct {
		is    error // nil for a code that matches no sentinel
		limit bool
	}{
		"no_session":     {is: ErrNoSession},
		"session_exists": {is: ErrSessionExists},
		"pane_gone":      {is: ErrPaneGone},
		"pane_dead":      {is: ErrPaneDead},
		"unknown_op":     {is: ErrHostOutdated},
		"limit":          {limit: true},
		"bad_request":    {},
		"added_later":    {},
	} {
		t.Run(code, func(t *testing.T) {
			c := connected(t, func(host net.Conn) {
				m, err := readMsg(host)
				if err != nil {
					return
				}
				_ = writeMsg(host, wireMsg{"id": m["id"], "error": wireMsg{"code": code, "message": "the host's words"}})
			})
			err := (<-callInBackground(t.Context(), c, "a")).err
			if err == nil {
				t.Fatal("call succeeded on an error reply")
			}
			for _, s := range sentinels {
				if errors.Is(err, s) != (s == want.is) {
					t.Errorf("errors.Is(%q, %q) = %v", err, s, errors.Is(err, s))
				}
			}
			var limit *LimitError
			if errors.As(err, &limit) != want.limit {
				t.Errorf("%q is a *LimitError: %v, want %v", err, !want.limit, want.limit)
			}
			if want.is == nil && !strings.Contains(err.Error(), "the host's words") {
				t.Errorf("error = %q, want the host's message in it", err)
			}
		})
	}
}

func TestPipeClientCleansAndCapsTheHostsMessage(t *testing.T) {
	// An escape, a carriage return, a newline, a null, a bidi override and a zero-width space, then far too much.
	message := "the host's words\x1b[31m\r\n\x00\u202e\u200b" + strings.Repeat("x", 100_000)
	for _, code := range []string{"bad_request", "limit", "no_session"} {
		t.Run(code, func(t *testing.T) {
			c := connected(t, func(host net.Conn) {
				if m, err := readMsg(host); err == nil {
					_ = writeMsg(host, wireMsg{"id": m["id"], "error": wireMsg{"code": code, "message": message}})
				}
			})
			err := (<-callInBackground(t.Context(), c, "a")).err
			if err == nil {
				t.Fatal("call succeeded on an error reply")
			}
			got := err.Error()
			if i := strings.IndexFunc(got, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }); i >= 0 {
				t.Errorf("the error keeps a control or format character at byte %d", i)
			}
			if !strings.Contains(got, "the host's words") {
				t.Errorf("the error lost the host's words: %.80q", got)
			}
			if len(got) > 8<<10 {
				t.Errorf("the error is %d bytes long, want it capped", len(got))
			}
		})
	}
}

func TestPipeClientCloseHangsUp(t *testing.T) {
	hosts := make(chan net.Conn, 1)
	c := connected(t, func(host net.Conn) { hosts <- host })
	host := <-hosts
	c.close()
	if _, err := host.Write([]byte{0}); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("writing to a closed client = %v, want io.ErrClosedPipe", err)
	}
}

func TestPipeClientHelloReplyWithNoProtocolIsAnOutdatedHost(t *testing.T) {
	conn := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err == nil {
			_ = writeMsg(host, wireMsg{"op": "hello", "version": "host-version", "pid": 4242})
		}
	})
	if _, err := newPipeClient(t.Context(), conn, "1.2.3"); !errors.Is(err, ErrHostOutdated) {
		t.Errorf("newPipeClient = %v, want ErrHostOutdated", err)
	}
}

func TestPipeClientReportsAnErrorReplyToHello(t *testing.T) {
	conn := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err == nil {
			_ = writeMsg(host, wireMsg{"error": wireMsg{"code": "bad_request", "message": "the host's words"}})
		}
	})
	_, err := newPipeClient(t.Context(), conn, "1.2.3")
	if err == nil || !strings.Contains(err.Error(), "the host's words") || errors.Is(err, ErrHostOutdated) || errors.Is(err, ErrHostUnavailable) {
		t.Errorf("newPipeClient = %v, want the host's error", err)
	}
}

func TestPipeClientIgnoresAMessageWithNoID(t *testing.T) {
	c := connected(t, func(host net.Conn) {
		m, err := readMsg(host)
		if err != nil || writeMsg(host, wireMsg{"value": "stray"}) != nil {
			return
		}
		_ = writeMsg(host, wireMsg{"id": m["id"], "value": "ours"})
	})
	if got := <-callInBackground(t.Context(), c, "a"); got.err != nil || got.value != "ours" {
		t.Errorf("call = %q, %v; want ours", got.value, got.err)
	}
}
