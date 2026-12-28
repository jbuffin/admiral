// Tests of when the supervisor restarts the server, on a clock the test moves.
package winservice

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type run struct {
	lasts time.Duration
	code  int
	err   error
}

// supervise plays the runs in order, then one that exits 0, and answers the delays and log lines.
func supervise(t *testing.T, runs ...run) (starts int, delays []time.Duration, log []string) {
	t.Helper()
	now := time.Unix(0, 0)
	Supervisor{
		Start: func() (func() int, error) {
			r := run{}
			if starts < len(runs) {
				r = runs[starts]
			}
			if starts++; starts > len(runs)+1 {
				t.Fatal("started again after the server exited 0")
			}
			if r.err != nil {
				return nil, r.err
			}
			return func() int { now = now.Add(r.lasts); return r.code }, nil
		},
		Now:   func() time.Time { return now },
		Sleep: func(d time.Duration) { delays = append(delays, d); now = now.Add(d) },
		Logf:  func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) },
	}.Run()
	return starts, delays, log
}

func seconds(n ...int) (d []time.Duration) {
	for _, s := range n {
		d = append(d, time.Duration(s)*time.Second)
	}
	return d
}

func TestAServerThatExitsCleanlyIsNotRestarted(t *testing.T) {
	starts, delays, log := supervise(t)
	if starts != 1 || len(delays) != 0 || len(log) != 0 {
		t.Errorf("starts %d, delays %v, log %v", starts, delays, log)
	}
}

func TestACrashingServerIsRestartedLaterEachTimeWithoutGivingUp(t *testing.T) {
	var runs []run
	for range 9 {
		runs = append(runs, run{code: 3})
	}
	starts, delays, log := supervise(t, runs...)
	if want := seconds(1, 2, 4, 8, 16, 32, 60, 60, 60); starts != 10 || !slices.Equal(delays, want) {
		t.Errorf("starts %d, delays %v, want 10 and %v", starts, delays, want)
	}
	if len(log) != 9 || !strings.Contains(log[2], "code 3") || !strings.Contains(log[2], "4s") {
		t.Errorf("one line per restart with the code and the delay, got %q", log)
	}
}

func TestAMinuteOfRunningStartsTheDelaysOver(t *testing.T) {
	_, delays, _ := supervise(t, run{code: 1}, run{code: 1}, run{code: 1, lasts: 59 * time.Second}, run{code: 1, lasts: time.Minute}, run{code: 1})
	if want := seconds(1, 2, 4, 1, 2); !slices.Equal(delays, want) {
		t.Errorf("delays %v, want %v", delays, want)
	}
}

func TestAServerThatCannotStartIsTriedAgain(t *testing.T) {
	starts, delays, log := supervise(t, run{err: errors.New("in use")})
	if starts != 2 || !slices.Equal(delays, seconds(1)) || len(log) != 1 || !strings.Contains(log[0], "in use") {
		t.Errorf("starts %d, delays %v, log %q", starts, delays, log)
	}
}
