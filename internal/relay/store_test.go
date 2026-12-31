package relay_test

// What of each paired station's ships outlasts a restart of this Admiral.

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
)

func storePath(t *testing.T) string {
	return filepath.Join(t.TempDir(), "station-ships.json")
}

func storedAt(path string) func(*relay.Relay) {
	return func(r *relay.Relay) { r.Store = &relay.FileStore{Path: path} }
}

// startStored runs a relay over the store whose lost subscriptions are never redialled.
func startStored(t *testing.T, path string, stations *paired, edit ...func(*relay.Relay)) *running {
	t.Helper()
	return start(t, stations, func(r *relay.Relay) {
		r.After = func(time.Duration) <-chan time.Time { return nil }
		r.Store = &relay.FileStore{Path: path}
		for _, e := range edit {
			e(r)
		}
	})
}

// restart stops the rig's relay and starts another over the same store, with the clock moved on to epoch+d.
func (rig *offlineRig) restart(path string, d time.Duration) {
	rig.t.Helper()
	rig.stop()
	rig.clock = &fakeClock{now: epoch.Add(d)}
	rig.snapMu.Lock()
	rig.snaps = nil
	rig.snapMu.Unlock()
	rig.run(storedAt(path))
}

func (rig *offlineRig) send(frame string) {
	rig.t.Helper()
	rig.eventually("a subscription", rig.mac.subscribed)
	rig.mac.mu.Lock()
	conn := rig.mac.conns[len(rig.mac.conns)-1]
	rig.mac.mu.Unlock()
	if err := conn.Write(rig.ctx, websocket.MessageText, []byte(frame)); err != nil {
		rig.t.Fatal(err)
	}
}

// twoMacs is stations A and B, each listing the given ships.
func twoMacs(t *testing.T, onA, onB string) (a, b *mac, pa, pb auth.PairedStation) {
	t.Helper()
	a, b = newMac(t, onA), newMac(t, onB)
	return a, b, auth.PairedStation{ID: aID, URL: a.url, Token: "fake-token-call-a"},
		auth.PairedStation{ID: bID, URL: b.url, Token: "fake-token-call-b"}
}

func heldOf(t *testing.T, r *relay.Relay, id string) []string {
	return slices.DeleteFunc(held(t, r), func(s string) bool { return !strings.HasPrefix(s, id+"/") })
}

// storedThenRestarted is a rig whose relay stored one ship, last seen at epoch, and starts again an hour later.
func storedThenRestarted(t *testing.T, whileDown func(*mac)) *offlineRig {
	t.Helper()
	path := storePath(t)
	rig := newOfflineRig(t, nil, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	rig.stop()
	whileDown(rig.mac)
	rig.restart(path, time.Hour)
	rig.waitHeld(aID + "/saltpaw")
	return rig
}

// wantOfflineWhenListed checks every list a browser was told of that held the stored ship.
func (rig *offlineRig) wantOfflineWhenListed() {
	rig.t.Helper()
	rig.eventually("Changed telling of the stored ship", func() bool {
		return slices.ContainsFunc(rig.history(), func(s snapshot) bool { return len(s.ships) == 1 })
	})
	for _, s := range rig.history() {
		if off, is := s.offline[aID]; len(s.ships) > 0 && (!is || !off.Seen.Equal(epoch)) {
			rig.t.Fatalf("told of %q with offline %+v, want it offline and seen %s", s.ships, s.offline, epoch)
		}
	}
}

func TestAStoredStationIsOfflineFromARestartUntilItListsItsShips(t *testing.T) {
	t.Parallel()
	rig := storedThenRestarted(t, (*mac).goDark)
	rig.wantOfflineWhenListed()
	if !rig.r.ShipSessions()["saltpaw"] {
		t.Errorf("sessions %v, want the stored ship's name taken", rig.r.ShipSessions())
	}

	// It answers, and has sent no ships yet.
	rig.mac.comeBack()
	rig.at(time.Hour + time.Minute)
	rig.eventually("a subscription", rig.mac.subscribed)
	rig.wantOffline("answering with no ships list")

	rig.send(shipsFrame(aID + "/saltpaw"))
	rig.eventually("the station back", func() bool { return !rig.isOffline() })
}

func TestAStoredStationOnAnotherVersionIsOfflineWithItsReasonAfterARestart(t *testing.T) {
	t.Parallel()
	rig := storedThenRestarted(t, func(m *mac) { m.set(func(m *mac) { m.versions = []int{2} }) })
	rig.eventually("the reason", func() bool { return rig.r.Offline()[aID].Reason != "" })
	rig.wantOfflineWhenListed()
}

func TestTheStoreKeepsWhenAnOfflineStationWasLastSeen(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(*offlineRig){
		"unreachable": func(rig *offlineRig) {
			rig.mac.goDark()
			rig.at(time.Minute)
		},
		"another API version": func(rig *offlineRig) {
			rig.mac.set(func(m *mac) { m.versions = []int{2} })
			rig.mac.cut()
			rig.at(time.Minute)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := storePath(t)
			rig := newOfflineRig(t, nil, storedAt(path))
			rig.waitHeld(aID + "/saltpaw")
			// A message that is no ships list, after the last one that is.
			rig.at(5 * time.Second)
			rig.send(inboxFrame("q1"))
			rig.eventually("the inbox message read", func() bool { return len(rig.r.Items()) == 1 })
			lose(rig)
			rig.wantOffline("before the restart")
			rig.stop()

			rig.mac.goDark()
			rig.restart(path, time.Hour)
			rig.waitHeld(aID + "/saltpaw")
			rig.at(time.Hour + 30*time.Second)
			rig.wantOffline("after the restart")
			if got, want := rig.r.Offline()[aID].Seen, epoch.Add(5*time.Second); !got.Equal(want) {
				t.Errorf("seen %s, want %s", got, want)
			}
		})
	}
}

func TestAShutdownStoresWhenAnOnlineStationWasLastSeen(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	rig := newOfflineRig(t, nil, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	rig.at(5 * time.Second)
	rig.send(inboxFrame("q1"))
	rig.eventually("the inbox message read", func() bool { return len(rig.r.Items()) == 1 })
	rig.stop()

	rig.mac.goDark()
	rig.restart(path, time.Hour)
	rig.waitHeld(aID + "/saltpaw")
	rig.at(time.Hour + 30*time.Second)
	rig.wantOffline("after the restart")
	if got, want := rig.r.Offline()[aID].Seen, epoch.Add(5*time.Second); !got.Equal(want) {
		t.Errorf("seen %s, want %s", got, want)
	}
}

func TestAReturningStationsShipsReplaceTheStoredOnes(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	rig := newOfflineRig(t, nil, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	rig.stop()

	rig.mac.goDark()
	rig.restart(path, time.Hour)
	rig.waitHeld(aID + "/saltpaw")
	rig.mac.comeBack(shipsFrame(aID + "/dory"))
	rig.at(time.Hour + 10*time.Second)
	rig.waitHeld(aID + "/dory")
	rig.stop()

	rig.mac.goDark()
	rig.restart(path, 2*time.Hour)
	rig.waitHeld(aID + "/dory")
}

func TestTheStoreEndsOnTheLastListOfABurst(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	rig := newOfflineRig(t, nil, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	for i := range 50 {
		rig.send(shipsFrame(aID + "/burst-" + strconv.Itoa(i)))
	}
	rig.waitHeld(aID + "/burst-49")
	rig.stop()

	rig.mac.goDark()
	rig.restart(path, time.Hour)
	rig.waitHeld(aID + "/burst-49")
}

func TestAnUnchangedListDoesNotRewriteTheStore(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	rig := newOfflineRig(t, nil, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	var first os.FileInfo
	rig.eventually("the store written", func() bool {
		info, err := os.Stat(path)
		first = info
		return err == nil
	})
	rig.send(shipsFrame(aID + "/saltpaw"))
	rig.send(inboxFrame("q1"))
	rig.eventually("both messages read", func() bool { return len(rig.r.Items()) == 1 })
	rig.stop()
	// A replaced file is another file.
	if now, err := os.Stat(path); err != nil || !os.SameFile(first, now) {
		t.Errorf("the store was rewritten for the same ships (%v)", err)
	}
}

func TestTheStoreIsOnePrivateFileHoldingShipsAsTheyWereSent(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	ship := `{"session":"saltpaw","station":"` + aID + `","title":"<>&"}`
	rig := newOfflineRig(t, func(m *mac) { m.greet = []string{`{"type":"ships","ships":[` + ship + `]}`} }, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	rig.stop()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); testexe.ModeBits() && got != 0o600 {
		t.Errorf("mode %o, want 600", got)
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Errorf("files beside the store: %v (%v)", files, err)
	}
	rig.mac.goDark()
	rig.restart(path, time.Hour)
	rig.waitHeld(aID + "/saltpaw")
	if got := string(rig.r.Ships()[0]); got != ship {
		t.Errorf("loaded %s, want %s", got, ship)
	}
}

func TestAMalformedStoreIsReadAsEmptyAndReplaced(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	if err := os.WriteFile(path, []byte("not json{"), 0o600); err != nil {
		t.Fatal(err)
	}
	rig := newOfflineRig(t, nil, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	rig.stop()

	rig.mac.goDark()
	rig.restart(path, time.Hour)
	rig.waitHeld(aID + "/saltpaw")
}

func TestAStoreThatCannotBeWrittenDoesNotStopTheRelay(t *testing.T) {
	t.Parallel()
	// A file where the store's directory should be.
	dir := filepath.Join(t.TempDir(), "home")
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "station-ships.json")
	rig := newOfflineRig(t, nil, storedAt(path))
	rig.waitHeld(aID + "/saltpaw")
	rig.send(shipsFrame(aID + "/dory"))
	rig.waitHeld(aID + "/dory")

	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rig.send(shipsFrame(aID + "/marlin"))
	rig.waitHeld(aID + "/marlin")
	rig.stop()

	rig.mac.goDark()
	rig.restart(path, time.Hour)
	rig.waitHeld(aID + "/marlin")
}

func TestUnpairingDropsOnlyThatStationsStoredShips(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	a, b, pa, pb := twoMacs(t, shipsFrame(aID+"/saltpaw"), shipsFrame(bID+"/dory"))
	stations := &paired{}
	stations.set(pa, pb)
	run := startStored(t, path, stations)
	run.waitHeld(aID+"/saltpaw", bID+"/dory")
	stations.set(pb)
	run.waitHeld(bID + "/dory")
	run.stop()

	a.goDark()
	b.goDark()
	stations.set(pa, pb)
	run = startStored(t, path, stations)
	run.waitHeld(bID + "/dory")
}

func TestAStationUnpairedWhileThisOneWasDownIsDroppedFromTheStore(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	a, b, pa, pb := twoMacs(t, shipsFrame(aID+"/saltpaw"), shipsFrame(bID+"/dory"))
	stations := &paired{}
	stations.set(pa, pb)
	run := startStored(t, path, stations)
	run.waitHeld(aID+"/saltpaw", bID+"/dory")
	run.stop()

	a.goDark()
	b.goDark()
	stations.set(pb)
	run = startStored(t, path, stations)
	run.waitHeld(bID + "/dory")
	run.stop()

	// Pairing it again brings nothing back.
	stations.set(pa, pb)
	run = startStored(t, path, stations)
	run.waitHeld(bID + "/dory")
}

func TestARepairedStationKeepsItsStoredShips(t *testing.T) {
	t.Parallel()
	for name, newURL := range map[string]bool{"a new token": false, "a new URL": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := storePath(t)
			rig := newOfflineRig(t, nil, storedAt(path))
			rig.waitHeld(aID + "/saltpaw")
			rig.at(5 * time.Second)
			rig.send(inboxFrame("q1"))
			rig.eventually("the inbox message read", func() bool { return len(rig.r.Items()) == 1 })

			// The new connection is accepted and lists nothing yet.
			next := rig.mac
			if newURL {
				next = newMac(t)
			} else {
				next.set(func(m *mac) { m.greet = nil })
				next.mu.Lock()
				next.read = false
				next.mu.Unlock()
			}
			rig.mac = next
			rig.stations.set(auth.PairedStation{ID: aID, Name: "Mac Studio", URL: next.url, Token: "fake-token-call-a-2"})
			rig.eventually("the new subscription", next.subscribed)
			rig.wantShips("re-paired", aID+"/saltpaw")
			rig.wantOnline("re-paired")
			rig.stop()

			next.goDark()
			rig.restart(path, time.Hour)
			rig.waitHeld(aID + "/saltpaw")
			rig.at(time.Hour + 30*time.Second)
			rig.wantOffline("after the restart")
			if got, want := rig.r.Offline()[aID].Seen, epoch.Add(5*time.Second); !got.Equal(want) {
				t.Errorf("seen %s, want %s", got, want)
			}
		})
	}
}

func TestAStoredStationOverTheCapsIsDroppedAtLoad(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		onA   string
		tight func(*relay.Relay)
	}{
		"too many ships": {shipsFrame(aID+"/1", aID+"/2", aID+"/3", aID+"/4", aID+"/5"),
			func(r *relay.Relay) { r.MaxShips = 3 }},
		"too large": {shipsFrame(aID + "/big" + strings.Repeat("g", 4096)),
			func(r *relay.Relay) { r.MaxMessage = 1024 }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := storePath(t)
			a, b, pa, pb := twoMacs(t, c.onA, shipsFrame(bID+"/dory"))
			stations := &paired{}
			stations.set(pa, pb)
			run := startStored(t, path, stations)
			for len(heldOf(t, run.r, aID)) == 0 || len(heldOf(t, run.r, bID)) == 0 {
				recv(t, run.ctx, run.changed, "both stations' ships")
			}
			run.stop()

			a.goDark()
			b.goDark()
			run = startStored(t, path, stations, c.tight)
			for len(heldOf(t, run.r, bID)) == 0 {
				recv(t, run.ctx, run.changed, "station B's stored ship")
			}
			if got := heldOf(t, run.r, aID); len(got) != 0 {
				t.Errorf("loaded %d of A's ships, want none", len(got))
			}
		})
	}
}

func TestAStoredShipOfAnotherStationIsLeftOutAtLoad(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	entry := `{"` + aID + `":{"seen":"` + epoch.Format(time.RFC3339) + `","ships":[` +
		`{"session":"saltpaw","station":"` + aID + `"},{"session":"dory","station":"` + bID + `"}]}}`
	if err := os.WriteFile(path, []byte(entry), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newMac(t)
	a.goDark()
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, URL: a.url, Token: "fake-token-call-a"})
	run := startStored(t, path, stations)
	run.waitHeld(aID + "/saltpaw")
	if run.r.ShipSessions()["dory"] {
		t.Error("another station's ship takes its name")
	}
}

func TestStationGroupStoredShipsAreListedBeforeTheRelayRuns(t *testing.T) {
	path := storePath(t)
	stored := `{"` + aID + `":{"seen":"2026-01-02T03:04:05Z","ships":[{"station":"` + aID + `","session":"ada","status":"moored"}]}}`
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &relay.Relay{Store: &relay.FileStore{Path: path}}

	r.Load()

	if got := held(t, r); !slices.Equal(got, []string{aID + "/ada"}) {
		t.Errorf("before Run the relay lists %v, want the stored ship", got)
	}
	if off, is := r.Offline()[aID]; !is || !off.Seen.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("before Run the relay has offline %+v, want the station seen when it was stored", r.Offline())
	}
}

func TestDroppingAnUnpairedStationsStoredShipsIsToldToOpenPages(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	stored := `{"` + aID + `":{"seen":"2026-01-02T03:04:05Z","ships":[{"station":"` + aID + `","session":"ada"}]}}`
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}

	run := startStored(t, path, &paired{})

	recv(t, run.ctx, run.changed, "Changed telling that the stored ship is gone")
	run.waitHeld()
}
