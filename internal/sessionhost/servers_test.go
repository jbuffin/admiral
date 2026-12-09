package sessionhost

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func rowSocks(rows []Session) map[string][]string {
	out := map[string][]string{}
	for _, s := range rows {
		out[s.Socket] = append(out[s.Socket], s.Name)
	}
	for _, n := range out {
		slices.Sort(n)
	}
	return out
}

func TestSnapshotListsEveryMembersRowsWithTheirSocket(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(r.stationSock, "st")
	r.serve(a, "a1")
	r.start("a")

	rows, lost := r.set.Snapshot()

	got := rowSocks(rows)
	if !slices.Equal(got[r.stationSock], []string{"st"}) || !slices.Equal(got[a], []string{"a1"}) || len(got) != 2 {
		t.Errorf("Snapshot rows by socket = %v, want st on the station and a1 on %s", got, a)
	}
	if len(lost) != 0 {
		t.Errorf("lost = %v, want none while every member is up", lost)
	}
}

func TestSnapshotLeavesAGoneMemberOutOfRowsAndLost(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(r.stationSock, "st")
	r.serve(a, "a1")
	r.start("a")
	events, cancel := r.set.Subscribe()
	defer cancel()
	r.killAndAwaitGone(events, a)

	rows, lost := r.set.Snapshot()

	// The gone member's own Host still says lost; the view must not.
	if got := rowSocks(rows); len(got[a]) != 0 || !slices.Equal(got[r.stationSock], []string{"st"}) {
		t.Errorf("rows by socket = %v, want the station's alone", got)
	}
	if lost[a] {
		t.Errorf("lost = %v: a gone member is neither lost nor listed", lost)
	}
}

func TestALostMemberKeepsItsRowsAndItsUnreadableNames(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "a1", "u1")
	// A value with a newline can't be read, so the session is alive but unreadable.
	r.run(a, "set-option", "-t", "=u1:", "@admiral-name", "x\ny")
	var hung atomic.Bool
	real := r.set.probe
	r.set.probe = func(ctx context.Context, sock string) (probeResult, error) {
		if hung.Load() {
			return probeUnclear, errors.New("hung")
		}
		return real(ctx, sock)
	}
	r.start("a")
	if !slices.Contains(r.set.Unreadable(), "u1") {
		t.Fatalf("Unreadable() = %v before the member is lost, want u1", r.set.Unreadable())
	}

	hung.Store(true)
	r.kill(a)
	within(t, "the member to be lost", func() bool { return r.set.State(a) == MemberLost })

	rows, lost := r.set.Snapshot()
	if !lost[a] {
		t.Errorf("lost = %v, want %s lost", lost, a)
	}
	if got := rowSocks(rows); !slices.Equal(got[a], []string{"a1"}) {
		t.Errorf("rows of the lost member = %v, want the a1 it held", got[a])
	}
	if got := r.set.Unreadable(); !slices.Contains(got, "u1") {
		t.Errorf("Unreadable() = %v, want u1 kept while its member is lost", got)
	}
}

func TestSyncReadsEveryMemberAtOnce(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "a1")
	// Slow polls would hide a Sync that reads only the station.
	r.set.pollEvery, r.station.pollEvery = time.Hour, time.Hour
	r.start("a")
	r.run(a, "new-session", "-d", "-s", "a2", "sleep", "600")
	r.run(r.stationSock, "new-session", "-d", "-s", "st2", "sleep", "600")

	if err := r.set.Sync(r.ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	got := rowSocks(r.set.Sessions())
	if !slices.Equal(got[a], []string{"a1", "a2"}) || !slices.Equal(got[r.stationSock], []string{"st2"}) {
		t.Errorf("after Sync rows = %v, want a2 and st2 listed", got)
	}
}

func TestRefreshAsksEveryMemberToRead(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(a, "a1")
	r.start("a")
	r.run(a, "new-session", "-d", "-s", "a2", "sleep", "600")

	r.set.Refresh()

	within(t, "a2 to be listed on the fleet's socket", func() bool { return slices.Contains(rowSocks(r.set.Sessions())[a], "a2") })
}

func TestSocketsOfNamesEveryMemberHoldingTheName(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(r.stationSock, "twin", "st")
	r.serve(a, "twin", "a1")
	r.start("a")

	got := r.set.SocketsOf("twin")
	slices.Sort(got)
	want := []string{a, r.stationSock}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("SocketsOf(twin) = %v, want both %v", got, want)
	}
	if got := r.set.SocketsOf("a1"); !slices.Equal(got, []string{a}) {
		t.Errorf("SocketsOf(a1) = %v, want %s", got, a)
	}
	if got := r.set.SocketsOf("nobody"); len(got) != 0 {
		t.Errorf("SocketsOf(nobody) = %v, want none", got)
	}
}

func TestStationOnlyIsTheViewOverOneHostAndCallsNoNewSet(t *testing.T) {
	t.Parallel()
	h, ctx := testHost(t)
	srv := NewServer(h.tmux, h.sock)
	if err := srv.StartSession(SessionSpec{Name: "st", Dir: t.TempDir(), Argv: []string{"sleep", "600"}}); err != nil {
		t.Fatal(err)
	}
	var view Servers = StationOnly(h)

	if err := view.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	rows, lost := view.Snapshot()
	if got := rowSocks(rows); !slices.Equal(got[h.sock], []string{"st"}) || lost[h.sock] {
		t.Errorf("Snapshot = %v, lost %v; want st on %s, not lost", got, lost, h.sock)
	}
	select {
	case <-view.Ready():
	default:
		t.Error("Ready is not closed though the host read: the adapter must reuse the host's own gate")
	}
	if !view.Known() || !view.MemberKnown(h.sock) {
		t.Errorf("Known = %v, MemberKnown = %v; want both true", view.Known(), view.MemberKnown(h.sock))
	}
	if got, ok := view.Host(h.sock); !ok || got != h {
		t.Errorf("Host(station) = %p, %v; want the host itself", got, ok)
	}
	if _, ok := view.Host(h.sock + "x"); ok {
		t.Error("Host of another socket is found")
	}
	if got := view.SocketsOf("st"); !slices.Equal(got, []string{h.sock}) {
		t.Errorf("SocketsOf(st) = %v, want the station", got)
	}
	// NewSet takes over the host's one forward func: the adapter must leave it alone.
	h.mu.Lock()
	forwarded := h.forward != nil
	h.mu.Unlock()
	if forwarded {
		t.Error("the adapter set the host's forward func, as NewSet does")
	}
}

func TestResolverFindsAShipOnItsOwnServer(t *testing.T) {
	t.Parallel()
	r := newFleetRig(t)
	r.mkTmuxDir()
	a := r.fleetSock("a")
	r.serve(r.stationSock, "st", "twin")
	r.serve(a, "a1", "twin")
	r.start("a")
	resolve := NewResolver(r.set, r.tmux)

	sock, srv, h, err := resolve("a1")
	if err != nil || sock != a || srv != NewServer(r.tmux, a) {
		t.Errorf("resolve(a1) = %q, %+v, %v; want %s and its Server", sock, srv, err, a)
	}
	if want, _ := r.set.Host(a); h != want {
		t.Errorf("resolve(a1) host = %p, want the member's %p", h, want)
	}
	if sock, _, h, err := resolve("st"); err != nil || sock != r.stationSock || h != r.station {
		t.Errorf("resolve(st) = %q, %v; want the station", sock, err)
	}
	_, _, _, err = resolve("twin")
	if err == nil || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), r.stationSock) {
		t.Errorf("resolve(twin) error = %v, want one naming both %s and %s", err, a, r.stationSock)
	}
	if _, _, _, err := resolve("nobody"); err == nil {
		t.Error("resolve(nobody) found a ship")
	}

	// A session made since the last read is found after the one Sync the resolver runs.
	r.run(a, "new-session", "-d", "-s", "fresh", "sleep", "600")
	if sock, _, _, err := resolve("fresh"); err != nil || sock != a {
		t.Errorf("resolve(fresh) = %q, %v; want %s", sock, err, a)
	}
}
