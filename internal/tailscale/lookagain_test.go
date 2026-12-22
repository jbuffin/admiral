// Admiral looks at Tailscale again for a couple of minutes when it wasn't running at startup.
package tailscale

import (
	"context"
	"strings"
	"testing"
	"time"
)

// lookClock moves only when waited on, so the function under test runs synchronously; it takes one wait at a time.
type lookClock struct {
	start, now time.Time
	waits      []time.Duration
	// onWait, when set, replaces the wait with one that never fires.
	onWait func()
	giveUp context.CancelFunc
}

func (c *lookClock) Now() time.Time { return c.now }

func (c *lookClock) After(d time.Duration) <-chan time.Time {
	c.waits = append(c.waits, d)
	if c.onWait != nil {
		c.onWait()
		return nil
	}
	c.now = c.now.Add(d)
	// A function that never gives up is stopped well past the window, so the test fails rather than hangs.
	if c.now.Sub(c.start) > 10*time.Minute || len(c.waits) > 1000 {
		c.giveUp()
	}
	fired := make(chan time.Time, 1)
	fired <- c.now
	return fired
}

func (c *lookClock) elapsed() time.Duration { return c.now.Sub(c.start) }

func newLookClock(t *testing.T) (context.Context, *lookClock) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return ctx, &lookClock{start: start, now: start, giveUp: cancel}
}

func seen(status, serve string) Report {
	return Evaluate([]byte(status), nil, []byte(serve), nil, "7420")
}

var (
	served  = `{` + web("443", "http://127.0.0.1:7420") + `}`
	stopped = strings.Replace(okStatus, `"Running"`, `"Stopped"`, 1)
)

// comesUp is an inspector that sees Tailscale stopped until it has been up for `after`, then `then`.
func comesUp(clock *lookClock, after time.Duration, then Report, looks *[]time.Duration) func(context.Context) Report {
	return func(context.Context) Report {
		*looks = append(*looks, clock.elapsed())
		if clock.elapsed() < after {
			return seen(stopped, served)
		}
		return then
	}
}

func TestLookAgainPicksUpATailscaleThatConnectsAMinuteLate(t *testing.T) {
	ctx, clock := newLookClock(t)
	var looks []time.Duration
	got := LookAgain(ctx, clock, seen(stopped, served), comesUp(clock, time.Minute, seen(okStatus, served), &looks))

	if c, bad := got.Failed(); bad || got.URL != "https://"+host+"/" {
		t.Fatalf("report after Tailscale came up a minute late: URL %q, failed check %+v; want the ts.net URL and every check green", got.URL, c)
	}
	green := 0
	for _, at := range looks {
		if at >= time.Minute {
			green++
		}
	}
	if green != 1 {
		t.Errorf("looks at %v: want exactly one that sees Tailscale up, then no more", looks)
	}
	if last := looks[len(looks)-1]; last > 2*time.Minute {
		t.Errorf("picked up %v after startup, want within 2m", last)
	}
}

func TestLookAgainGivesUpAfterACoupleOfMinutes(t *testing.T) {
	ctx, clock := newLookClock(t)
	var looks []time.Duration
	got := LookAgain(ctx, clock, seen(stopped, served), comesUp(clock, time.Hour, Report{}, &looks))

	if len(looks) == 0 {
		t.Fatal("never looked again, want looks on a backoff for the first couple of minutes")
	}
	// "About two minutes": the last look falls past one minute and no later than two and a half.
	if last := looks[len(looks)-1]; last <= time.Minute || last > 150*time.Second {
		t.Errorf("last look %v after startup, want it after 1m and by 2m30s (looks at %v)", last, looks)
	}
	if ctx.Err() != nil {
		t.Errorf("still looking %v after startup", clock.elapsed())
	}
	backedOff := false
	for _, w := range clock.waits {
		backedOff = backedOff || w > clock.waits[0]
	}
	if !backedOff {
		t.Errorf("waits %v: want a backoff, with a later wait longer than the first", clock.waits)
	}
	if c, ok := got.Check(CheckRunning); !ok || c.OK {
		t.Errorf("running check %+v, want it still failing", c)
	}
}

func TestLookAgainReportsALateFunnelAsAFailingCheck(t *testing.T) {
	ctx, clock := newLookClock(t)
	funnel := seen(okStatus, `{`+web("443", "http://127.0.0.1:7420")+`,"AllowFunnel":{"`+host+`:443":true}}`)
	var looks []time.Duration
	got := LookAgain(ctx, clock, seen(stopped, served), comesUp(clock, 10*time.Second, funnel, &looks))

	c, ok := got.Check(CheckFunnel)
	if !ok || c.OK || !strings.Contains(c.Detail, "tailscale funnel --https=443 off") {
		t.Fatalf("funnel check %+v (found %t), want it failing with the command that turns Funnel off", c, ok)
	}
}

func TestLookAgainStopsWhenAdmiralShutsDown(t *testing.T) {
	ctx, clock := newLookClock(t)
	ctx, shutDown := context.WithCancel(ctx)
	clock.onWait = shutDown
	var looks []time.Duration
	LookAgain(ctx, clock, seen(stopped, served), comesUp(clock, time.Minute, seen(okStatus, served), &looks))

	if len(clock.waits) != 1 {
		t.Fatalf("waited %d times, want the one wait that shutdown interrupts", len(clock.waits))
	}
	if len(looks) != 0 {
		t.Errorf("looked at %v after shutdown", looks)
	}
}

func TestLookAgainOnlyWhenTailscaleWasNotRunning(t *testing.T) {
	ctx, clock := newLookClock(t)
	var looks []time.Duration
	LookAgain(ctx, clock, seen(okStatus, `{}`), comesUp(clock, 0, seen(okStatus, served), &looks))

	if len(looks) != 0 {
		t.Errorf("looked at %v with Tailscale running and serve missing, want no more looks", looks)
	}
}
