package auth

import (
	"context"
	"net/http"
	"runtime"
	"sync"
)

// Caller tells whether the program at the other end of a local connection may be trusted; sure is false when it couldn't tell this time.
type Caller func() (trusted, sure bool)

// Known is a Caller whose answer is already in hand.
func Known(trusted bool) Caller { return func() (bool, bool) { return trusted, true } }

// WithCaller has the local requests under ctx trusted only as far as look says. It is asked at the first request
// that needs it, and a sure answer is kept, so give each connection its own.
func WithCaller(ctx context.Context, look Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, &caller{look: look})
}

type callerKey struct{}

type pinKey struct{}

// Windows runs sandboxed programs that reach loopback, so there a connection nobody checked is not trusted.
var uncheckedTrusted = runtime.GOOS != "windows"

type caller struct {
	mu            sync.Mutex
	look          Caller
	sure, trusted bool
}

func (c *caller) ask() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.sure {
		c.trusted, c.sure = c.look()
	}
	return c.sure && c.trusted
}

type pin struct {
	once    sync.Once
	trusted bool
}

// pinCaller gives the request one answer for all who ask it, even when the lookup couldn't tell.
func pinCaller(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), pinKey{}, &pin{}))
}

func trustedCaller(ctx context.Context) bool {
	ask := func() bool {
		if c, ok := ctx.Value(callerKey{}).(*caller); ok {
			return c.ask()
		}
		return uncheckedTrusted
	}
	p, ok := ctx.Value(pinKey{}).(*pin)
	if !ok {
		return ask()
	}
	p.once.Do(func() { p.trusted = ask() })
	return p.trusted
}

func isStranger(r *http.Request) bool { return classify(r).kind == pathStranger }
