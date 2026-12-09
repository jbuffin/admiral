package sessionhost

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

func TestReadHomeReportsAServerItCouldNotRead(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(r.stationSock, "st")
	r.serve(a, "a1")
	fake := tmuxtest.New(t, r.home)
	fake.Fail(a, "error connecting to "+a+" (Permission denied)")

	rows, err := ReadHome(fake.Path, r.home)

	if err == nil || !strings.Contains(err.Error(), a) {
		t.Errorf("error = %v, want one naming %s: its rows were dropped", err, a)
	}
	if got := rowSocks(rows); !slices.Equal(got[r.stationSock], []string{"st"}) {
		t.Errorf("rows by socket = %v, want the station's still listed", got)
	}
}

func TestReadHomeTreatsASocketNoServerAnswersAsEmpty(t *testing.T) {
	t.Parallel()
	for name, stderr := range map[string]string{
		"no server": "no server running on SOCK",
		"no socket": "error connecting to SOCK (No such file or directory)",
		"refused":   "error connecting to SOCK (Connection refused)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFleetRig(t)
			r.mkTmuxDir()
			a := r.fleetSock("a")
			r.serve(r.stationSock, "st")
			r.serve(a, "a1")
			fake := tmuxtest.New(t, r.home)
			fake.Fail(a, strings.ReplaceAll(stderr, "SOCK", a))

			if _, err := ReadHome(fake.Path, r.home); err != nil {
				t.Errorf("ReadHome = %v, want no error for a socket no server answers", err)
			}
		})
	}
}

// A child that keeps tmux's pipe open ends the read with exec.ErrWaitDelay, which is no answer.
func TestReadOnceReportsAPipeHeldPastItsWaitDelay(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.serve(r.stationSock, "st")
	fake := tmuxtest.New(t, r.home)
	fake.Linger(r.stationSock)

	rows, err := readOnceWithin(10*time.Millisecond)(context.Background(), fake.Path, r.stationSock)

	if err == nil {
		t.Errorf("readOnce = %v, nil; want an error for a server whose pipe never closed", rows)
	}
}

func TestWithWaitDelaySetsTheServersDelay(t *testing.T) {
	t.Parallel()
	if got := NewServer("tmux", "/s").WithWaitDelay(time.Minute).waitDelay; got != time.Minute {
		t.Errorf("waitDelay = %v, want %v", got, time.Minute)
	}
}
