// A host too old to use is told apart from one that is down, or that only lacks an operation.
package sessionhost_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// statusIs waits for the host's status to read as want.
func statusIs(t *testing.T, h sessionhost.SessionHost, want sessionhost.HostStatus) {
	t.Helper()
	for {
		got, changed, ok := sessionhost.StatusOf(h)
		if !ok {
			t.Fatal("the pipe host says no status")
		}
		if got == want {
			return
		}
		select {
		case <-changed:
		case <-t.Context().Done():
			t.Fatalf("status = %+v, want %+v", got, want)
		}
	}
}

func TestAnOutdatedHostIsSaidSoWithItsVersionAndNoSecondOneStarts(t *testing.T) {
	pipe := hosttest.New(t)
	pipe.Outdate("0.9.0")
	h := pipe.Server(t)

	var old *sessionhost.OutdatedError
	if err := sessionhost.Outdated(t.Context(), h); !errors.As(err, &old) || old.Version != "0.9.0" {
		t.Fatalf("Outdated = %v, want the host's version 0.9.0", err)
	}
	statusIs(t, h, sessionhost.HostStatus{State: sessionhost.HostOutdated, Version: "0.9.0"})
	if err := h.EnsureFleet(t.Context(), "work"); !errors.As(err, &old) || pipe.Starts() != 0 {
		t.Errorf("EnsureFleet = %v with %d hosts started, want it outdated and none", err, pipe.Starts())
	}
	if err := h.AwaitRead(t.Context(), "work"); !errors.As(err, &old) {
		t.Errorf("AwaitRead = %v, want it outdated rather than waiting", err)
	}

	pipe.Update()
	if err := sessionhost.Outdated(t.Context(), h); err != nil {
		t.Errorf("Outdated once the host was replaced = %v", err)
	}
	statusIs(t, h, sessionhost.HostStatus{State: sessionhost.HostOK, Version: "test"})
}

func TestAnOutdatedHostStaysSaidSoWhileItCloses(t *testing.T) {
	pipe := hosttest.New(t)
	pipe.Outdate("0.9.0")
	h := pipe.Server(t)
	var old *sessionhost.OutdatedError
	if err := sessionhost.Outdated(t.Context(), h); !errors.As(err, &old) {
		t.Fatalf("Outdated = %v", err)
	}

	pipe.FailDials(sessionhost.ErrHostClosing)
	if err := sessionhost.Outdated(t.Context(), h); !errors.As(err, &old) || old.Version != "0.9.0" {
		t.Errorf("Outdated while the host closes = %v, want it outdated still", err)
	}
	if got, _, _ := sessionhost.StatusOf(h); got.State != sessionhost.HostOutdated {
		t.Errorf("status while the host closes = %+v, want outdated", got)
	}
}

func TestNoHostIsDown(t *testing.T) {
	h := hosttest.New(t).Server(t)
	if err := sessionhost.Outdated(t.Context(), h); err != nil {
		t.Errorf("Outdated with no host = %v", err)
	}
	statusIs(t, h, sessionhost.HostStatus{State: sessionhost.HostDown})
}

func TestAHostThatLacksOneOperationIsNotOutdated(t *testing.T) {
	dial := func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			for {
				msg, err := pipeproto.ReadMessage(server)
				if err != nil {
					return
				}
				reply := map[string]any{"op": pipeproto.OpHello, "protocol": pipeproto.Protocol, "version": "test"}
				if string(msg["op"]) != `"`+pipeproto.OpHello+`"` {
					reply = map[string]any{"id": msg["id"], "error": pipeproto.Error{Code: pipeproto.CodeUnknownOp}}
				}
				body, _ := json.Marshal(reply)
				if pipeproto.WriteFrame(server, pipeproto.KindJSON, body) != nil {
					return
				}
			}
		}()
		return client, nil
	}
	h, err := sessionhost.NewPipeHost(dial, "test")
	if err != nil {
		t.Fatal(err)
	}
	var old *sessionhost.OutdatedError
	if _, err := h.HasSession(t.Context(), "alpha"); !errors.Is(err, sessionhost.ErrHostOutdated) || errors.As(err, &old) {
		t.Errorf("HasSession = %v, want one missing operation", err)
	}
	if err := sessionhost.Outdated(t.Context(), h); err != nil {
		t.Errorf("Outdated = %v, want nothing refused", err)
	}
}
