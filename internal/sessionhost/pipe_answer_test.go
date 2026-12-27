// What the pipe SessionHost does with a host that is slow to speak or never does, against a scripted host.
package sessionhost

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const deadlineFarOff = time.Hour

// expiring is the host's bound as a signal: expire ends every context it has given out.
type expiring struct {
	mu      sync.Mutex
	cancels []context.CancelFunc
	asked   []time.Duration
	// asks, when set, is told of each bound given out.
	asks chan struct{}
}

func (e *expiring) bound(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancels = append(e.cancels, cancel)
	e.asked = append(e.asked, d)
	if e.asks != nil {
		e.asks <- struct{}{}
	}
	return ctx, cancel
}

func (e *expiring) expire() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, cancel := range e.cancels {
		cancel()
	}
}

// dialer hands out the connections in turn and then none.
func dialer(conns ...net.Conn) func(context.Context) (net.Conn, error) {
	var mu sync.Mutex
	return func(context.Context) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(conns) == 0 {
			return nil, errors.New("no host")
		}
		conn := conns[0]
		conns = conns[1:]
		return conn, nil
	}
}

func boundedHost(t *testing.T, e *expiring, conns ...net.Conn) SessionHost {
	t.Helper()
	h, err := NewPipeHost(dialer(conns...), "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		h.(*pipeHost).bound = e.bound
	}
	return h
}

func runHost(t *testing.T, h SessionHost) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

// greet answers hello and gives the next request.
func greet(host net.Conn) (wireMsg, error) {
	if _, err := readMsg(host); err != nil {
		return nil, err
	}
	if err := writeMsg(host, hello(minHostProtocol)); err != nil {
		return nil, err
	}
	return readMsg(host)
}

func noAnswer(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrNoAnswer) || errors.Is(err, context.Canceled) {
		t.Errorf("%s = %v, want ErrNoAnswer and no cancellation of the caller's", what, err)
	}
}

func TestSyncWorksAsSoonAsTheHostIsReady(t *testing.T) {
	conn := scripted(t, func(host net.Conn) {
		subscribe, err := greet(host)
		if err != nil || writeMsg(host, wireMsg{"event": "snapshot"}) != nil || writeMsg(host, wireMsg{"event": "ready"}) != nil {
			return
		}
		// The subscription's own reply is held back until sync has been answered.
		sync, err := readMsg(host)
		if err != nil || writeMsg(host, wireMsg{"id": sync["id"]}) != nil {
			return
		}
		_ = writeMsg(host, wireMsg{"id": subscribe["id"]})
	})
	h := boundedHost(t, nil, conn)
	runHost(t, h)
	<-h.Ready()
	if err := h.Sync(t.Context()); err != nil {
		t.Errorf("Sync once ready = %v", err)
	}
}

func TestAHostThatNeverSaysHelloFailsTheCallAndIsDialedAgain(t *testing.T) {
	e := &expiring{}
	hung := make(chan struct{})
	mute := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err != nil {
			return
		}
		e.expire()
		_, _ = io.Copy(io.Discard, host)
		close(hung)
	})
	answering := scripted(t, func(host net.Conn) {
		if m, err := greet(host); err == nil {
			_ = writeMsg(host, wireMsg{"id": m["id"]})
		}
	})
	h := boundedHost(t, e, mute, answering)
	// The caller's own deadline is far off, and the handshake is bounded all the same.
	ctx, cancel := context.WithTimeout(t.Context(), deadlineFarOff)
	defer cancel()
	err := h.KillSession(ctx, "a")
	noAnswer(t, "a call to a host that never says hello", err)
	if !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("error = %v, want ErrHostUnavailable", err)
	}
	<-hung // the client closed the connection it gave up on
	if err := h.KillSession(t.Context(), "a"); err != nil {
		t.Errorf("the next call = %v, want it dialed again", err)
	}
}

func TestAHostThatNeverSaysHelloIsUnavailableToACallWithNoDeadline(t *testing.T) {
	e := &expiring{}
	mute := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err == nil {
			e.expire()
		}
	})
	err := boundedHost(t, e, mute).KillSession(t.Context(), "a")
	noAnswer(t, "a call with no deadline to a host that never says hello", err)
	if !errors.Is(err, ErrHostUnavailable) {
		t.Errorf("error = %v, want ErrHostUnavailable", err)
	}
}

func TestACallTheHostNeverAnswersGivesUp(t *testing.T) {
	e := &expiring{}
	conn := scripted(t, func(host net.Conn) {
		if _, err := greet(host); err == nil {
			e.expire()
		}
	})
	noAnswer(t, "an unanswered call", boundedHost(t, e, conn).KillSession(t.Context(), "a"))
}

func TestASubscriptionTheHostNeverAnswersIsDialedAgain(t *testing.T) {
	e := &expiring{}
	dropped, again := make(chan struct{}), make(chan struct{})
	mute := scripted(t, func(host net.Conn) {
		if _, err := greet(host); err != nil {
			return
		}
		e.expire()
		_, _ = io.Copy(io.Discard, host)
		close(dropped)
	})
	next := scripted(t, func(host net.Conn) {
		if _, err := greet(host); err == nil {
			close(again)
		}
	})
	runHost(t, boundedHost(t, e, mute, next))
	<-dropped
	<-again
}

func TestALostHostIsDialedAgainAfterLongerWaitsUpToFiveSeconds(t *testing.T) {
	dials := make(chan struct{}, 64)
	h, err := NewPipeHost(func(context.Context) (net.Conn, error) {
		dials <- struct{}{}
		return nil, errors.New("no host")
	}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	asked, fire := make(chan time.Duration), make(chan time.Time)
	h.(*pipeHost).after = func(d time.Duration) <-chan time.Time {
		select {
		case asked <- d:
		case <-t.Context().Done():
		}
		return fire
	}
	runHost(t, h)
	<-dials
	for _, ms := range []time.Duration{50, 100, 200, 400, 800, 1600, 3200, 5000, 5000} {
		select {
		case got := <-asked:
			if got != ms*time.Millisecond {
				t.Fatalf("the wait before the next dial is %v, want %v", got, ms*time.Millisecond)
			}
		case <-dials:
			t.Fatal("dialed again without waiting on the host's clock")
		}
		fire <- time.Time{}
		<-dials
	}
}

// closing tells whether its connection was closed.
type closing struct {
	net.Conn
	closed atomic.Bool
}

func (c *closing) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

func TestNoConnectionIsLeftOpenByACallAfterRunHasEnded(t *testing.T) {
	answering := func(subscribes bool) *closing {
		return &closing{Conn: scripted(t, func(host net.Conn) {
			m, err := greet(host)
			if err != nil || subscribes && (writeMsg(host, wireMsg{"event": "snapshot"}) != nil || writeMsg(host, wireMsg{"event": "ready"}) != nil) {
				return
			}
			if writeMsg(host, wireMsg{"id": m["id"]}) == nil {
				_, _ = io.Copy(io.Discard, host)
			}
		})}
	}
	conns := []*closing{answering(true), answering(false)}
	var dialed atomic.Int32
	h, err := NewPipeHost(func(context.Context) (net.Conn, error) {
		n := int(dialed.Add(1))
		if n > len(conns) {
			return nil, errors.New("no host")
		}
		return conns[n-1], nil
	}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.Run(ctx) }()
	<-h.Ready()
	cancel()
	<-done
	// Refusing the call and closing what it dialed are both right.
	_ = h.KillSession(t.Context(), "a")
	for i, c := range conns[:min(int(dialed.Load()), len(conns))] {
		if !c.closed.Load() {
			t.Errorf("connection %d was left open", i+1)
		}
	}
}

func TestACallWaitingBehindADialGivesUpWithItsOwnContext(t *testing.T) {
	e := &expiring{}
	reached := make(chan struct{})
	conn := scripted(t, func(host net.Conn) {
		if _, err := readMsg(host); err == nil {
			close(reached)
		}
	})
	h := boundedHost(t, e, conn)
	first := make(chan error, 1)
	go func() { first <- h.KillSession(t.Context(), "a") }()
	<-reached
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := h.KillSession(ctx, "b"); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled call behind a dial = %v, want context.Canceled", err)
	}
	e.expire()
	noAnswer(t, "the call that was dialing", <-first)
}

func TestCallersBehindAMuteHostAllEndWithTheirOneBound(t *testing.T) {
	const callers = 5
	e := &expiring{asks: make(chan struct{}, 4*callers)}
	mute := scripted(t, func(host net.Conn) { _, _ = io.Copy(io.Discard, host) })
	h := boundedHost(t, e, mute)
	ended := make(chan error, callers)
	for range callers {
		go func() { ended <- h.KillSession(t.Context(), "a") }()
	}
	guard := time.After(30 * time.Second)
	// One bound each, and one for the handshake of the caller that is dialing.
	for range callers + 1 {
		select {
		case <-e.asks:
		case <-guard:
			t.Fatal("not every caller has its bound while it waits for the dial")
		}
	}
	e.expire()
	for range callers {
		select {
		case err := <-ended:
			noAnswer(t, "a call behind a mute host", err)
			if !errors.Is(err, ErrHostUnavailable) {
				t.Errorf("error = %v, want ErrHostUnavailable", err)
			}
		case <-guard:
			t.Fatal("a call outlived its bound")
		}
	}
}

func TestACallTheCallerGivesUpOnIsCanceledAtTheHost(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	told := make(chan [2]wireMsg, 1)
	c := connected(t, func(host net.Conn) {
		request, err := readMsg(host)
		if err != nil {
			return
		}
		cancel()
		notice, err := readMsg(host)
		if err != nil {
			return
		}
		told <- [2]wireMsg{request, notice}
	})
	if err := c.call(ctx, "op_under_test", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("call = %v, want context.Canceled", err)
	}
	got := <-told
	if got[1]["op"] != "cancel" || got[1]["request"] != got[0]["id"] {
		t.Errorf("after giving up the client sent %v, want cancel of request %v", got[1], got[0]["id"])
	}
}

func TestEndingAHarnessIsGivenItsGraceBeforeTheHostCountsAsSilent(t *testing.T) {
	e := &expiring{}
	conn := scripted(t, func(host net.Conn) {
		if request, err := greet(host); err == nil {
			_ = writeMsg(host, wireMsg{"id": request["id"]})
		}
	})
	h := boundedHost(t, e, conn)
	if err := h.EndHarness(t.Context(), "ship", "stop", deadlineFarOff); err != nil {
		t.Fatalf("EndHarness: %v", err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if longest := slices.Max(e.asked); longest <= deadlineFarOff {
		t.Errorf("the call was bounded by %v, no longer than its grace of %v", longest, deadlineFarOff)
	}
}

func TestARetireThatNeverReturnsHoldsNoCallerPastItsBound(t *testing.T) {
	e := &expiring{asks: make(chan struct{}, 8)}
	stuck := make(chan struct{})
	defer close(stuck)
	h, err := NewPipeHost(dialer(), "1.2.3", RetiresFirst(func(context.Context) { <-stuck }))
	if err != nil {
		t.Fatal(err)
	}
	h.(*pipeHost).bound = e.bound
	runHost(t, h)
	<-e.asks
	e.expire()
	if err := AwaitRetired(t.Context(), h); err != nil {
		t.Fatalf("AwaitRetired = %v", err)
	}
}
