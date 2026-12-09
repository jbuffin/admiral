package relay_test

// The relay tells the Inbox once when a station goes offline and once when it returns, and a real writer turns that into one line.

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
)

type lineCall struct {
	kind, id, name string
	at             time.Time
}

// lineRig is an offline rig whose relay tells a real inbox service and records what it told.
type lineRig struct {
	*offlineRig
	svc *inbox.Service

	mu    sync.Mutex
	calls []lineCall
}

// lineHooks wires the relay's offline and return calls to the service and the record.
func (lr *lineRig) lineHooks() func(*relay.Relay) {
	return func(r *relay.Relay) {
		r.WentOffline = func(id, name string, at time.Time) {
			lr.mu.Lock()
			lr.calls = append(lr.calls, lineCall{"offline", id, name, at})
			lr.mu.Unlock()
			if err := lr.svc.StationWentOffline(id, name, at); err != nil {
				lr.t.Errorf("writing the offline line: %v", err)
			}
		}
		r.CameBack = func(id string, at time.Time) {
			lr.mu.Lock()
			lr.calls = append(lr.calls, lineCall{"back", id, "", at})
			lr.mu.Unlock()
			if err := lr.svc.StationCameBack(id, at); err != nil {
				lr.t.Errorf("updating the offline line: %v", err)
			}
		}
	}
}

func newLineRig(t *testing.T, prepare func(*mac), edit ...func(*relay.Relay)) *lineRig {
	t.Helper()
	lr := &lineRig{svc: &inbox.Service{Home: t.TempDir(), Hub: server.NewHub()}}
	lr.offlineRig = newOfflineRig(t, prepare, append([]func(*relay.Relay){lr.lineHooks()}, edit...)...)
	return lr
}

func (lr *lineRig) told() []lineCall {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return slices.Clone(lr.calls)
}

func (lr *lineRig) wantTold(when string, want ...string) {
	lr.t.Helper()
	var got []string
	for _, c := range lr.told() {
		got = append(got, c.kind)
	}
	if !slices.Equal(got, want) {
		lr.t.Fatalf("%s: the inbox was told %q, want %q", when, got, want)
	}
}

func (lr *lineRig) lines() []inbox.Item {
	var out []inbox.Item
	for _, it := range lr.svc.List() {
		if strings.HasPrefix(it.ID, "offline-") {
			out = append(out, it)
		}
	}
	return out
}

func TestTheInboxIsToldOnceWhenAStationTurnsOfflineAndOnceWhenItReturns(t *testing.T) {
	t.Parallel()
	lr := newLineRig(t, nil)
	lr.waitHeld(aID + "/saltpaw")

	lr.mac.goDark()
	lr.at(29 * time.Second)
	lr.wantTold("29 s unreachable, still in its grace")

	lr.at(30 * time.Second)
	lr.eventually("the offline call", func() bool { return len(lr.told()) == 1 })
	if got := lr.told()[0]; got != (lineCall{"offline", aID, "Mac Studio", epoch.Add(30 * time.Second)}) {
		t.Errorf("offline call = %+v, want the station's ID and name at the moment it turned offline", got)
	}
	// Each retry in the long outage is no new drop.
	lr.at(10 * time.Minute)
	lr.wantTold("a long outage", "offline")

	lr.mac.comeBack(shipsFrame(aID + "/saltpaw"))
	lr.at(11 * time.Minute)
	lr.eventually("the return call", func() bool { return len(lr.told()) == 2 })
	if got := lr.told()[1]; got.kind != "back" || got.id != aID || got.at.Before(epoch.Add(10*time.Minute)) {
		t.Errorf("return call = %+v, want the station's ID and the time it returned", got)
	}

	// Every later ships message is no return.
	for range 3 {
		lr.send(shipsFrame(aID + "/saltpaw"))
	}
	lr.settle()
	lr.wantTold("later ships messages", "offline", "back")
}

func TestAStationThatNeverWentOfflineIsNeverToldAsReturning(t *testing.T) {
	t.Parallel()
	lr := newLineRig(t, nil)
	lr.waitHeld(aID + "/saltpaw")
	lr.mac.goDark()
	lr.at(10 * time.Second)
	lr.mac.comeBack(shipsFrame(aID + "/saltpaw"))
	lr.at(time.Minute)
	lr.send(shipsFrame(aID + "/saltpaw"))
	lr.settle()
	lr.wantTold("a blip inside the grace")
	if got := lr.lines(); len(got) != 0 {
		t.Errorf("a blip made %d offline lines, want none", len(got))
	}
	// A real outage after the blip is told as the first one.
	lr.mac.goDark()
	lr.at(2 * time.Minute)
	lr.eventually("the offline call", func() bool { return len(lr.told()) == 1 })
}

func TestAnotherAPIVersionIsOneOutageHoweverItsReasonChanges(t *testing.T) {
	t.Parallel()
	lr := newLineRig(t, nil)
	lr.waitHeld(aID + "/saltpaw")

	lr.mac.set(func(m *mac) { m.versions = []int{2} })
	lr.mac.cut()
	lr.at(time.Second)
	lr.eventually("the station offline within the first retry", lr.isOffline)
	lr.eventually("the offline call", func() bool { return len(lr.told()) == 1 })

	lr.mac.set(func(m *mac) { m.versions = []int{3} })
	lr.mac.cut()
	lr.at(10 * time.Minute)
	lr.wantTold("a new reason on an offline station", "offline")
}

func TestAVersionMismatchOnAStationAlreadyOfflineIsNoNewDrop(t *testing.T) {
	t.Parallel()
	lr := newLineRig(t, nil)
	lr.waitHeld(aID + "/saltpaw")
	lr.mac.goDark()
	lr.at(30 * time.Second)
	lr.eventually("the offline call", func() bool { return len(lr.told()) == 1 })

	lr.mac.set(func(m *mac) { m.refuse, m.silent, m.versions = false, false, []int{2} })
	lr.at(10 * time.Minute)
	lr.eventually("the mismatch reason", func() bool { return lr.r.Offline()[aID].Reason != "" })
	lr.wantTold("a mismatch after the 30 s rule", "offline")
}

func TestAStationOnAnotherAPIVersionGetsALineWithoutWaiting30Seconds(t *testing.T) {
	t.Parallel()
	lr := newLineRig(t, nil)
	lr.waitHeld(aID + "/saltpaw")
	lr.mac.set(func(m *mac) { m.versions = []int{2} })
	lr.mac.cut()
	lr.at(time.Second)
	lr.eventually("the offline call", func() bool { return len(lr.told()) == 1 })
	lr.wantTold("another API version", "offline")
}

func TestADropAndAReturnBecomeOneLineThatIsUpdatedInPlace(t *testing.T) {
	t.Parallel()
	lr := newLineRig(t, nil)
	lr.waitHeld(aID + "/saltpaw")

	lr.mac.goDark()
	lr.at(30 * time.Second)
	lr.eventually("the line", func() bool { return len(lr.lines()) == 1 })
	line := lr.lines()[0]
	if got, _ := line.OfflineLine(); got.Station != aID || got.Drops != 1 || !got.Since.Equal(epoch.Add(30*time.Second)) || !got.Back.IsZero() {
		t.Errorf("facts = %+v, want one drop of %s since %s, not back", got, aID, epoch.Add(30*time.Second))
	}

	lr.mac.comeBack(shipsFrame(aID + "/saltpaw"))
	lr.at(5 * time.Minute)
	lr.eventually("the line marked back", func() bool {
		l := lr.lines()
		if len(l) != 1 {
			return false
		}
		got, _ := l[0].OfflineLine()
		return !got.Back.IsZero()
	})
	if got := lr.lines()[0]; got.ID != line.ID {
		t.Errorf("the return wrote line %q, want the same line %q", got.ID, line.ID)
	}

	// A second outage while the line stands updates it, with 2 drops since the first.
	lr.mac.goDark()
	lr.at(10 * time.Minute)
	lr.eventually("the line counting 2 drops", func() bool {
		l := lr.lines()
		if len(l) != 1 {
			return false
		}
		got, _ := l[0].OfflineLine()
		return got.Drops == 2 && got.Back.IsZero() && got.Since.Equal(epoch.Add(30*time.Second))
	})
	if got := lr.lines()[0]; got.ID != line.ID {
		t.Errorf("the second drop wrote line %q, want the same line %q", got.ID, line.ID)
	}
}

func TestARestartedStoredStationMakesNoLineWhenItReturnsOrStaysDown(t *testing.T) {
	t.Parallel()
	for name, whileDown := range map[string]func(*mac){"it answers": func(*mac) {}, "it stays down": (*mac).goDark} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := storePath(t)
			lr := newLineRig(t, nil, storedAt(path))
			lr.waitHeld(aID + "/saltpaw")
			lr.stop()
			whileDown(lr.mac)
			lr.clock = &fakeClock{now: epoch.Add(time.Hour)}
			lr.run(storedAt(path), lr.lineHooks())
			lr.waitHeld(aID + "/saltpaw")
			lr.at(time.Hour + 5*time.Minute)
			lr.settle()
			if got := lr.lines(); len(got) != 0 {
				t.Errorf("a restart made %d offline lines, want none: no drop was seen", len(got))
			}
			for _, c := range lr.told() {
				if c.kind == "offline" {
					t.Errorf("the inbox was told %+v after a restart, want no offline call", c)
				}
			}
			// A drop this Admiral sees after the restart is a real one, once the station is back to drop from.
			lr.mac.comeBack(shipsFrame(aID + "/saltpaw"))
			lr.at(time.Hour + 10*time.Minute)
			lr.eventually("the station back", func() bool { return !lr.isOffline() })
			lr.mac.goDark()
			lr.at(time.Hour + 20*time.Minute)
			lr.eventually("a line for a drop this Admiral saw", func() bool { return len(lr.lines()) == 1 })
		})
	}
}
