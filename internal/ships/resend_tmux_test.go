package ships

import (
	"context"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
)

// The host's own poll can record a boat's transcript while a broadcast is going out, after the page's copy was built.
func TestATranscriptRecordedDuringABroadcastSendsTheShipsAgainOnTheNextTick(t *testing.T) {
	t.Parallel()
	for name, during := range map[string]int32{"the first broadcast": 1, "a tick's broadcast": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newHostRig(t)
			tmux := func(args ...string) {
				if out, err := exec.Command(r.tmux, append([]string{"-S", r.sock}, args...)...).CombinedOutput(); err != nil {
					t.Errorf("tmux %v: %v: %s", args, err, out)
				}
			}
			tmux("new-session", "-d", "-s", "ship", "sleep", "600")
			tmux("set-option", "-t", "=ship:", "@admiral-name", "Ship")
			tmux("set-option", "-t", "=ship:", "@admiral-state", "working")
			tmux("new-window", "-d", "-t", "=ship:", "-n", "mate", "sleep", "600")
			tmux("set-option", "-w", "-t", "=ship:mate", "@admiral-crew-name", "mate")
			tmux("set-option", "-w", "-t", "=ship:mate", "@admiral-harness", "claude")
			// A stamp ahead of the clock is never due again, however late Run's first pass comes.
			tmux("set-option", "-t", "=ship:", "@admiral-seen-alive", "2100-01-01T00:00:00Z")
			r.startHost()
			<-r.s.Host.Ready()

			// The tally is written now, so that Run writes no option: the event would send the ships again by itself.
			r.s.baselineAll()
			r.s.observe(r.ctx)
			if err := r.s.Host.Sync(r.ctx); err != nil {
				t.Fatal(err)
			}
			events, unsubscribe := r.s.Host.Subscribe()
			defer unsubscribe()

			var tail atomic.Value
			tail.Store("")
			r.s.Tail = func(string) string { return tail.Load().(string) }
			var sent atomic.Int32
			broadcast := make(chan struct{}, 8)
			r.s.OnChange = func() {
				if sent.Add(1) == during {
					tmux("set-option", "-w", "-t", "=ship:mate", "@admiral-crew-transcript", "/x/projects/p/s.jsonl")
					if err := r.s.Host.Sync(r.ctx); err != nil {
						t.Error(err)
					}
					if boats := r.s.List()[0].Crew; len(boats) != 1 || !boats[0].Conversation {
						t.Errorf("boats = %+v, want mate with a conversation", boats)
					}
				}
				broadcast <- struct{}{}
			}
			ticks := make(chan time.Time)
			r.s.ticks = ticks
			ctx, stop := context.WithCancel(r.ctx)
			done := make(chan struct{})
			go func() { defer close(done); r.s.Run(ctx) }()
			defer func() { stop(); <-done }()

			<-broadcast
			if during == 2 {
				ticks <- time.Time{} // taken only once Run has noted what the first broadcast sent
				tail.Store("a new line")
				ticks <- time.Time{}
				<-broadcast
			}
			ticks <- time.Time{}
			ticks <- time.Time{} // taken only once the tick before it is done
			if got := sent.Load(); got != during+1 {
				t.Errorf("ships sent %d times, want %d: again on the tick after the transcript was recorded", got, during+1)
			}
			if len(events) != 0 {
				t.Errorf("%d host events, want none: they would send the ships again by themselves", len(events))
			}
		})
	}
}
