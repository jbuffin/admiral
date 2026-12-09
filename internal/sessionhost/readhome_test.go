package sessionhost

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	if err := os.Chmod(filepath.Join(r.home, "tmux"), 0o777); err != nil {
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
