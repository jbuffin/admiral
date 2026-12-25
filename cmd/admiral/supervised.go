package main

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/jbuffin/admiral/internal/winservice"
)

// drainLimit ends a supervised server whose drain hangs, since nothing else would.
const drainLimit = 10 * time.Second

// supervised answers a context that ends when the supervisor lets go of stdin. Run by hand, stdin means nothing.
func supervised(stdin io.Reader, after func(time.Duration, func()), exit func(int)) context.Context {
	if os.Getenv(winservice.SupervisedEnv) == "" {
		return context.Background()
	}
	_ = os.Unsetenv(winservice.SupervisedEnv)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, _ = io.Copy(io.Discard, stdin)
		after(drainLimit, func() { exit(1) })
		cancel()
	}()
	return ctx
}
