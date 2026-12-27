package relay_test

// A station whose tailnet name this computer cannot look up: reached by its address, or offline saying why.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/tailscale"
	"github.com/jbuffin/admiral/internal/testnet"
)

const (
	lookupName   = "station-a.tailnet.ts.net"
	lookupReason = "can't look up " + lookupName + " · check Tailscale on this computer"
)

// names is the relay's Dial: it connects to addr, or fails as for a name that cannot be looked up and has no address.
type names struct {
	mu      sync.Mutex
	addr    string
	failing bool
	refused int
	made    int
	conns   []net.Conn
}

func (n *names) dial(ctx context.Context, network, _ string) (net.Conn, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.failing {
		n.refused++
		return nil, &tailscale.LookupError{Name: lookupName}
	}
	c, err := (&net.Dialer{}).DialContext(ctx, network, n.addr)
	if err == nil {
		n.conns = append(n.conns, c)
		n.made++
	}
	return c, err
}

// fail makes later dials fail and closes the open ones, so no pooled connection outlives the lookup.
func (n *names) fail() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.failing = true
	for _, c := range n.conns {
		_ = c.Close()
	}
	n.conns = nil
}

func (n *names) work() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.failing = false
}

func (n *names) failures() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.refused
}

func (n *names) successes() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.made
}

func (n *names) over(r *relay.Relay) { r.Dial = n.dial }

func namesOf(m *mac) *names { return &names{addr: strings.TrimPrefix(m.url, "http://")} }

// newLookupRig is a line rig dialing through names; an empty pairedURL means the mac's own.
func newLookupRig(t *testing.T, pairedURL string, failing bool, prepare func(*mac), edit ...func(*relay.Relay)) (*lineRig, *names) {
	t.Helper()
	var n *names
	lr := newLineRig(t, func(m *mac) {
		n = namesOf(m)
		n.failing = failing
		if prepare != nil {
			prepare(m)
		}
		if pairedURL != "" {
			m.url = pairedURL
		}
	}, append([]func(*relay.Relay){func(r *relay.Relay) { n.over(r) }}, edit...)...)
	return lr, n
}

func (lr *lineRig) wantReason(when, want string) {
	lr.t.Helper()
	got, offline := lr.r.Offline()[aID]
	if !offline || got.Reason != want {
		lr.t.Fatalf("%s: offline %t with reason %q, want offline with %q", when, offline, got.Reason, want)
	}
}

func (lr *lineRig) wantNoLine(when string) {
	lr.t.Helper()
	for _, c := range lr.told() {
		if c.kind == "offline" {
			lr.t.Fatalf("%s: the inbox was told %+v, want no went offline", when, c)
		}
	}
	if got := lr.lines(); len(got) != 0 {
		lr.t.Fatalf("%s: %d offline lines, want none", when, len(got))
	}
}

func TestAStationReachedByAddressListsItsShipsAndStaysOnline(t *testing.T) {
	t.Parallel()
	// The paired URL drops every connection, so only Dial can reach the station.
	lr, _ := newLookupRig(t, testnet.DroppedURL(t), false, nil)
	lr.at(time.Minute)
	lr.wantShips("after a minute", aID+"/saltpaw")
	lr.wantOnline("after a minute")
}

func TestAStationNeverReachedForLackOfLookupIsOfflineWithTheReasonAndNoLine(t *testing.T) {
	t.Parallel()
	lr, _ := newLookupRig(t, "", true, nil)
	lr.at(29 * time.Second)
	lr.wantOnline("29 s without a lookup")
	lr.at(30 * time.Second)
	lr.wantReason("30 s without a lookup", lookupReason)
	lr.at(10 * time.Minute)
	lr.wantReason("10 minutes without a lookup", lookupReason)
	lr.wantNoLine("10 minutes without a lookup")
}

func TestAStationComesBackWithoutARestartOnceLookupWorks(t *testing.T) {
	t.Parallel()
	lr, n := newLookupRig(t, "", true, nil)
	lr.at(time.Minute)
	lr.wantReason("without a lookup", lookupReason)
	n.work()
	lr.at(3 * time.Minute)
	lr.wantOnline("lookup working again")
	lr.wantShips("lookup working again", aID+"/saltpaw")
	lr.wantNoLine("lookup working again")
}

func TestAStationWhoseLookupStopsWorkingIsOfflineWithTheReasonAndNoLine(t *testing.T) {
	t.Parallel()
	lr, n := newLookupRig(t, "", false, nil)
	lr.waitHeld(aID + "/saltpaw")
	n.fail()
	lr.mac.cut()
	lr.at(29 * time.Second)
	lr.wantOnline("29 s without a lookup")
	lr.at(30 * time.Second)
	lr.wantReason("30 s without a lookup", lookupReason)
	lr.wantShips("30 s without a lookup", aID+"/saltpaw")
	lr.wantNoLine("30 s without a lookup")
}

func TestAStoredStationSaysWhyItIsOfflineAfterARestartWithoutALookup(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	lr, n := newLookupRig(t, "", false, nil, storedAt(path))
	lr.waitHeld(aID + "/saltpaw")
	lr.stop()
	n.fail()
	lr.mac.cut()
	lr.clock = &fakeClock{now: epoch.Add(time.Hour)}
	lr.run(storedAt(path), lr.lineHooks(), n.over)
	lr.at(time.Hour + 5*time.Minute)
	lr.wantReason("restarted without a lookup", lookupReason)
	lr.wantShips("restarted without a lookup", aID+"/saltpaw")
	lr.wantNoLine("restarted without a lookup")

	// Lookup working again, the station still down: no drop was seen, so still no line.
	lr.mac.goDark()
	n.work()
	lr.at(time.Hour + 10*time.Minute)
	lr.wantReason("lookup working, station down", "")
	lr.wantNoLine("lookup working, station down")
}

func TestAFailedLookupDoesNotReplaceAnotherAPIVersionReason(t *testing.T) {
	t.Parallel()
	lr, n := newLookupRig(t, "", false, func(m *mac) { m.versions = []int{2} })
	lr.at(time.Minute)
	got := lr.r.Offline()[aID].Reason
	if got == "" {
		t.Fatalf("offline %+v, want a version reason first", lr.r.Offline())
	}
	n.fail()
	lr.at(10 * time.Minute)
	if n.failures() == 0 {
		t.Fatal("no dial failed for lack of a lookup, so nothing was tried")
	}
	lr.wantReason("lookup failing", got)
}

func TestTheOfflineLineHeldBackForALookupIsAddedOnceWhenTheStationStillDoesNotAnswer(t *testing.T) {
	t.Parallel()
	lr, n := newLookupRig(t, "", true, nil)
	lr.at(time.Minute)
	lr.wantReason("without a lookup", lookupReason)
	lr.wantNoLine("without a lookup")

	lr.mac.goDark()
	n.work()
	// One retry at a time: the line comes with the first that gets through, with no further wait.
	for before := n.successes(); n.successes() == before; lr.settle() {
		if !lr.clock.fireNext(epoch.Add(3 * time.Minute)) {
			t.Fatal("nothing was retried once lookup worked")
		}
	}
	lr.eventually("the held-back line", func() bool { return len(lr.told()) > 0 })
	lr.wantReason("lookup working, station down", "")
	lr.wantTold("lookup working, station down", "offline")
	lr.at(20 * time.Minute)
	lr.wantTold("later retries", "offline")
	if got := lr.lines(); len(got) != 1 {
		t.Errorf("%d offline lines, want one", len(got))
	}
}

func TestADropAfterAHeldBackOutageGetsItsLineAfterTheFullWait(t *testing.T) {
	t.Parallel()
	lr, n := newLookupRig(t, "", true, nil)
	lr.at(time.Minute)
	lr.wantReason("without a lookup", lookupReason)
	n.work()
	lr.at(3 * time.Minute)
	lr.waitHeld(aID + "/saltpaw")
	lr.wantNoLine("back")

	dropped := lr.clock.Now().Sub(epoch)
	lr.mac.goDark()
	lr.at(dropped + 29*time.Second)
	lr.wantNoLine("29 s into an ordinary drop")
	lr.at(dropped + 30*time.Second)
	lr.eventually("the line", func() bool { return len(lr.lines()) == 1 })
	lr.at(dropped + 10*time.Minute)
	lr.wantTold("a long ordinary outage", "back", "offline")
}

func TestOpenPagesHearWhyAStoredStationCannotBeReached(t *testing.T) {
	t.Parallel()
	path := storePath(t)
	lr, n := newLookupRig(t, "", false, nil, storedAt(path))
	lr.waitHeld(aID + "/saltpaw")
	lr.stop()
	n.fail()
	lr.mac.cut()
	lr.run(storedAt(path), lr.lineHooks(), n.over)
	lr.eventually("Changed telling of the lookup reason", func() bool {
		return slices.ContainsFunc(lr.history(), func(s snapshot) bool { return s.offline[aID].Reason == lookupReason })
	})
}

func TestAnOutageThatHasItsLineGetsNoSecondOneForALookup(t *testing.T) {
	t.Parallel()
	lr, n := newLookupRig(t, "", false, nil)
	lr.waitHeld(aID + "/saltpaw")
	lr.mac.goDark()
	lr.at(30 * time.Second)
	lr.eventually("the offline call", func() bool { return len(lr.told()) == 1 })

	n.fail()
	lr.at(5 * time.Minute)
	lr.wantReason("the lookup failing too", lookupReason)
	n.work()
	lr.at(10 * time.Minute)
	lr.wantReason("lookup working, station still down", "")
	lr.wantTold("lookup working, station still down", "offline")
}

func TestAStationsOutcomesAreReadThroughDial(t *testing.T) {
	t.Parallel()
	p := newPeer(t, http.StatusOK, `{"outcomes":[{"ship":"far gull","event":"ended"}]}`)
	r := outcomesRelay(testnet.DroppedURL(t))
	r.Dial = (&names{addr: strings.TrimPrefix(p.url, "http://")}).dial
	if got, err := r.Outcomes(context.Background(), aID, "far gull"); err != nil || len(got) != 1 {
		t.Errorf("Outcomes = %s, %v, want the station's record", got, err)
	}
}

func TestARelayedCallToAStationThatCannotBeLookedUpSaysWhy(t *testing.T) {
	t.Parallel()
	b := okStation(t)
	bd := newBoard(t, b, (&names{failing: true}).over)
	rec := bd.send(t, http.MethodPost, shipRoute(bID, "stop"), "")
	if got := wantError(t, rec, http.StatusBadGateway); got != lookupReason {
		t.Errorf("error %q, want %q", got, lookupReason)
	}
}

func TestABridgeToAStationThatCannotBeLookedUpSaysWhy(t *testing.T) {
	t.Parallel()
	bd := newBridgeBoard(t, newBridgeStation(t, nil), (&names{failing: true}).over)
	_, res, err := bd.dial(t, bridgePath(bID, "saltpaw"))
	if err == nil || res == nil {
		t.Fatalf("dial: %v, want a refused upgrade", err)
	}
	var body struct{ Error string }
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != http.StatusBadGateway || body.Error != lookupReason {
		t.Errorf("answered %d %q (%v), want 502 %q", res.StatusCode, body.Error, err, lookupReason)
	}
}
