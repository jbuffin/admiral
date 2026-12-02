package sources

import (
	"context"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
)

func TestARestartWaitDoublesFromASecondToAMinuteAndStartsOverOnRestart(t *testing.T) {
	t.Parallel()
	// One unbuffered channel for both, so the test sees session starts and waits in the order the runner makes them.
	type event struct {
		state string
		wait  time.Duration
	}
	events := make(chan event)
	fire := make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	send := func(e event) {
		select {
		case events <- e:
		case <-ctx.Done():
		}
	}
	var r *runner
	ready := make(chan struct{})
	// A plugin that is not installed makes every session fail at once, with no process.
	r = newRunner(ctx, t.TempDir(), func() *config.Config { return &config.Config{} },
		config.Source{Key: "a", Plugin: "notinstalled"},
		func() {
			<-ready
			r.mu.Lock()
			state := r.state
			r.mu.Unlock()
			send(event{state: state})
		},
		nil, nil, nil, nil,
		func(d time.Duration) <-chan time.Time {
			send(event{wait: d})
			return fire
		})
	close(ready)
	t.Cleanup(func() { cancel(); <-r.done })

	failedSessionThenWait := func(want time.Duration) {
		t.Helper()
		for _, e := range []event{{state: StateStarting}, {state: StateError}, {wait: want}} {
			if got := <-events; got != e {
				t.Fatalf("runner did %+v, want %+v", got, e)
			}
		}
	}
	endWait := func() {
		t.Helper()
		select {
		case fire <- time.Time{}:
		case got := <-events:
			t.Fatalf("runner did %+v before its wait ended", got)
		}
	}
	for i, s := range []int{1, 2, 4, 8, 16, 32, 60, 60} {
		if i > 0 {
			endWait()
		}
		failedSessionThenWait(time.Duration(s) * time.Second)
	}
	r.restart()
	failedSessionThenWait(time.Second)
}
