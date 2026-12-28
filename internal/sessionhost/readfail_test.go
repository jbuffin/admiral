package sessionhost

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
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
			// A refusal with a server still running is not "no server".
			deadSocket(t, a)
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

// The script's child keeps the pipes after the kill, so only the wait delay ends the call. The clock starts at the
// kill, and the bound is the one-second default the injected delay replaces.
func TestAHungCallReturnsWithinTheInjectedWaitDelay(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hung, tmux := filepath.Join(dir, "hung"), filepath.Join(dir, "tmux")
	script := "#!/bin/sh\n(while [ -d '" + dir + "' ]; do sleep 0.05; done) &\n: >'" + hung + "'\nwait\n"
	testexe.Write(t, tmux, script)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := NewServer(tmux, "/s").withWaitDelay(time.Millisecond).run(call{ctx: ctx, args: []string{"ls"}})
		done <- err
	}()
	reached, deadline := time.NewTicker(time.Millisecond), time.After(10*time.Second)
	defer reached.Stop()
	for _, err := os.Stat(hung); err != nil; _, err = os.Stat(hung) {
		select {
		case <-reached.C:
		case <-deadline:
			t.Fatal("the call never reached tmux")
		}
	}
	killed := time.Now()
	cancel()
	err := <-done
	if took := time.Since(killed); err == nil || took >= time.Second {
		t.Errorf("the hung call returned %v after %v, want an error within the injected wait delay", err, took)
	}
}

// deadSocket leaves a socket file nothing listens on.
func deadSocket(t *testing.T, sock string) {
	t.Helper()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}
