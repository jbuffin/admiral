// What shutdown ends, what only_if_empty keeps, and when the host is told to go.
package conptyhost

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func shutDown(t *testing.T, h *Host, onlyIfEmpty bool) error {
	t.Helper()
	client, server := net.Pipe()
	served := make(chan struct{})
	go func() { defer close(served); h.ServeConn(context.Background(), server) }()
	t.Cleanup(func() {
		_ = client.Close()
		<-served
	})
	return sessionhost.ShutdownHost(t.Context(), client, "1.2.3", onlyIfEmpty)
}

func mayGo(h *Host) bool {
	select {
	case <-h.ShutdownAsked():
		return true
	default:
		return false
	}
}

func hostOfStubs(t *testing.T) (*Host, *wire) {
	t.Helper()
	h := New("v")
	h.spawn = func(Command) (Process, error) { return newStub(), nil }
	t.Cleanup(h.Close)
	return h, attach(t, h)
}

func TestAnEmptyHostShutsDownAndStartsNothingAfter(t *testing.T) {
	h, w := hostOfStubs(t)
	if err := shutDown(t, h, true); err != nil {
		t.Fatalf("shutdown = %v", err)
	}
	<-h.ShutdownAsked()
	w.send(`{"id":1,"op":"start_session","spec":{"name":"late","argv":["stub"]}}`)
	if a := w.next(); a.Error == nil {
		t.Error("a session started on a host that had agreed to shut down")
	}
}

func TestOnlyIfEmptyKeepsAHostWithASession(t *testing.T) {
	h, w := hostOfStubs(t)
	w.start(1, "ship")
	if err := shutDown(t, h, true); !errors.Is(err, sessionhost.ErrHostNotEmpty) {
		t.Fatalf("shutdown = %v, want ErrHostNotEmpty", err)
	}
	if mayGo(h) {
		t.Error("the host that stayed says it may go")
	}
	w.start(2, "another")
}

func TestShutdownWithoutTheConditionEndsAHostWithASession(t *testing.T) {
	h, w := hostOfStubs(t)
	w.start(1, "ship")
	if err := shutDown(t, h, false); err != nil {
		t.Fatalf("shutdown = %v", err)
	}
	<-h.ShutdownAsked()
}

func TestOnlyIfEmptyCountsAProgramStillStarting(t *testing.T) {
	p := newSticking()
	h := New("v")
	h.spawn = func(Command) (Process, error) {
		p.wait()
		return p, nil
	}
	released := false
	t.Cleanup(h.Close)
	t.Cleanup(func() {
		if !released {
			close(p.release)
		}
	})
	w := attach(t, h)
	w.send(`{"id":1,"op":"start_session","spec":{"name":"a","argv":["slow"],"anchor":true}}`)
	<-p.entered
	if err := shutDown(t, h, true); !errors.Is(err, sessionhost.ErrHostNotEmpty) {
		t.Errorf("shutdown while a program starts = %v, want ErrHostNotEmpty", err)
	}
	close(p.release)
	released = true
	if a := w.next(); a.Error != nil {
		t.Errorf("the start that was in flight: %s", a.Error.Message)
	}
}

func TestOnlyIfEmptyCountsAKillStillEndingItsProgram(t *testing.T) {
	p := newSticking()
	p.kill = true
	h := New("v")
	h.spawn = func(Command) (Process, error) { return p, nil }
	released := false
	t.Cleanup(h.Close)
	t.Cleanup(func() {
		if !released {
			close(p.release)
		}
	})
	w := attach(t, h)
	w.start(1, "a")
	w.send(`{"id":2,"op":"kill_session","session":"a"}`)
	<-p.entered
	if err := shutDown(t, h, true); !errors.Is(err, sessionhost.ErrHostNotEmpty) {
		t.Errorf("shutdown while a kill is under way = %v, want ErrHostNotEmpty", err)
	}
	close(p.release)
	released = true
	w.until(2)
}

func TestTheHostGoesOnlyOnceItsAnswerIsOut(t *testing.T) {
	for name, then := range map[string]func(t *testing.T, client net.Conn){
		"the caller reads it": func(t *testing.T, client net.Conn) {
			if _, err := io.ReadFull(client, make([]byte, len(`J{"id":1}`))); err != nil {
				t.Fatalf("reading the rest of the answer: %v", err)
			}
		},
		"the caller leaves": func(_ *testing.T, client net.Conn) { _ = client.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			h, w := hostOfStubs(t)
			w.send(`{"id":1,"op":"shutdown"}`)
			// Part of the answer: the host is still writing the rest.
			if _, err := io.ReadFull(w.conn, make([]byte, 4)); err != nil {
				t.Fatalf("reading the answer's length: %v", err)
			}
			if mayGo(h) {
				t.Fatal("the host said it may go before its answer was out")
			}
			then(t, w.conn)
			<-h.ShutdownAsked()
		})
	}
}

func TestAPaneIsToldWhichHostItRunsOn(t *testing.T) {
	envs := make(chan map[string]string, 1)
	h := New("v")
	h.SetPipe(`\\.\pipe\admiral-100%:x`)
	h.spawn = func(c Command) (Process, error) {
		envs <- c.Env
		return newStub(), nil
	}
	t.Cleanup(h.Close)
	w := attach(t, h)
	w.send(`{"id":1,"op":"start_session","spec":{"name":"a","argv":["stub"],"anchor":true,"env":{"Admiral_Session_Host":"tmux:/x:/y"}}}`)
	if a := w.next(); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	env := <-envs
	var named []string
	for k, v := range env {
		if strings.EqualFold(k, sessionhost.SessionHostEnv) {
			named = append(named, v)
		}
	}
	if want := []string{`pipe:\\.\pipe\admiral-100%25%3Ax`}; !slices.Equal(named, want) {
		t.Errorf("the pane's locators = %q, want %q", named, want)
	}
}
