package sessionhost

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestReadHomeListsTheStationAndEveryFleetServer(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a, b := r.fleetSock("a"), r.fleetSock("b")
	r.serve(r.stationSock, "st")
	r.serve(a, "a1")
	r.serve(b, "b1")
	// A plain file in tmux/ is no server.
	if err := os.WriteFile(filepath.Join(r.home, "tmux", "junk.sock"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	rows, err := ReadHome(r.tmux, r.home)
	if err != nil {
		t.Fatalf("ReadHome: %v", err)
	}

	got := rowSocks(rows)
	want := map[string][]string{r.stationSock: {"st"}, a: {"a1"}, b: {"b1"}}
	if len(got) != 3 || !slices.Equal(got[r.stationSock], want[r.stationSock]) || !slices.Equal(got[a], want[a]) || !slices.Equal(got[b], want[b]) {
		t.Errorf("rows by socket = %v, want %v", got, want)
	}
}

func TestReadHomeStartsNothing(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)

	rows, err := ReadHome(r.tmux, r.home)

	if err != nil || len(rows) != 0 {
		t.Errorf("ReadHome of an empty home = %v, %v; want nothing", rows, err)
	}
	if r.answers(r.stationSock) {
		t.Error("ReadHome started a server on the station socket")
	}
}

func TestReadHomeSkipsFleetServersInAnUnsafeDirectory(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(r.stationSock, "st")
	r.serve(a, "a1")
	if err := testexe.ChmodDir(filepath.Join(r.home, "tmux"), 0o777); err != nil {
		t.Fatal(err)
	}

	rows, _ := ReadHome(r.tmux, r.home)

	if got := rowSocks(rows); len(got[a]) != 0 || !slices.Equal(got[r.stationSock], []string{"st"}) {
		t.Errorf("rows by socket = %v, want the station's alone: a directory others can write to may hold a planted server", got)
	}
}

func TestSocketOfShipFindsTheOneSocketOrNamesBothOnAClash(t *testing.T) {
	t.Parallel()
	rows := []Session{{Name: "one", Socket: "/s/a.sock"}, {Name: "twin", Socket: "/s/a.sock"}, {Name: "twin", Socket: "/s/tmux.sock"}}

	if sock, err := SocketOfShip(rows, "one"); err != nil || sock != "/s/a.sock" {
		t.Errorf("SocketOfShip(one) = %q, %v; want /s/a.sock", sock, err)
	}
	_, err := SocketOfShip(rows, "twin")
	if err == nil || !strings.Contains(err.Error(), "/s/a.sock") || !strings.Contains(err.Error(), "/s/tmux.sock") {
		t.Errorf("SocketOfShip(twin) error = %v, want one naming both sockets", err)
	}
	if _, err := SocketOfShip(rows, "nobody"); err == nil {
		t.Error("SocketOfShip(nobody) found a socket")
	}
}

// A stopped tmux server accepts a connection and never answers; the other sockets' rows must not wait on it.
func TestReadHomeDropsOnlyAHungSocketsRows(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	hung, other := r.fleetSock("a"), r.fleetSock("b") // the hung one is read first in socket order
	r.serve(r.stationSock, "st")
	r.serve(other, "b1")
	hangOn(t, hung)

	otherRead := make(chan struct{})
	read := func(ctx context.Context, tmux, sock string) ([]Session, error) {
		switch sock {
		case hung:
			// Only reads made at once reach the other socket while this one is still unanswered.
			select {
			case <-otherRead:
			case <-time.After(10 * time.Second): // a failure cap
				t.Error("the other socket is not read while one hangs")
			}
			return readOnce(ctx, tmux, sock)
		case other:
			defer close(otherRead)
		}
		return readOnce(context.Background(), tmux, sock) // no deadline here, so a loaded machine can't drop these rows
	}

	var rows []Session
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		rows, err = readHome(r.tmux, r.home, 100*time.Millisecond, read)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second): // a failure cap
		t.Fatal("ReadHome never returned: a hung socket has no deadline")
	}

	got := rowSocks(rows)
	if !slices.Equal(got[r.stationSock], []string{"st"}) || !slices.Equal(got[other], []string{"b1"}) || len(got[hung]) != 0 {
		t.Errorf("rows by socket = %v, want the station's and b's", got)
	}
	if err == nil || !strings.Contains(err.Error(), hung) {
		t.Errorf("error = %v, want one naming the hung socket %s", err, hung)
	}
}

// hangOn listens on sock, takes every connection and answers none.
func hangOn(t *testing.T, sock string) {
	t.Helper()
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
}
