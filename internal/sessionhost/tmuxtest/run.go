package tmuxtest

import (
	"context"
	"sync"
	"testing"
)

// Go runs each of runs in a goroutine under one context that ends when the test ends, and waits for them to return
// before the cleanups registered earlier run. Register it after Dir: a Host whose Run is still going can start its
// server again after Dir's cleanup has killed it.
func Go(t testing.TB, runs ...func(ctx context.Context)) context.Context {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, run := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run(ctx)
		}()
	}
	t.Cleanup(func() {
		stop()
		wg.Wait()
	})
	return ctx
}
