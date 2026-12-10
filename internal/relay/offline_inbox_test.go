package relay_test

// An offline station's Inbox items stay held, while its attention entries leave the count until it returns.

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

// inboxRig is a relay on the offline rig whose attention changes reach a real attention service.
type inboxRig struct {
	*offlineRig
	svc   *attention.Service
	fired atomic.Int32 // AttentionChanged calls
}

// newInboxRig starts a station that greets with its ships, one item and one attention entry.
func newInboxRig(t *testing.T, edit ...func(*relay.Relay)) *inboxRig {
	t.Helper()
	ir := &inboxRig{svc: &attention.Service{
		Hub:    server.NewHub(),
		Home:   t.TempDir(),
		Ships:  func() []ships.Ship { return nil },
		Items:  func() []inbox.Item { return nil },
		Paired: func() []string { return []string{aID} },
	}}
	ir.offlineRig = newOfflineRig(t, func(m *mac) {
		m.greet = []string{shipsFrame(aID + "/saltpaw"), inboxFrame("q1"), attentionFrame(1, "item:saltpaw/q1")}
	}, append([]func(*relay.Relay){func(r *relay.Relay) {
		ir.svc.Remote = r.Attention
		r.AttentionChanged = func() {
			ir.fired.Add(1)
			ir.svc.RemoteChanged()
		}
	}}, edit...)...)
	ir.waitHeld(aID + "/saltpaw")
	ir.wantItemsEventually("the first items", aID+"/q1")
	ir.eventually("the first attention", func() bool { return len(ir.r.Attention()) == 1 })
	return ir
}

func (ir *inboxRig) wantItemsEventually(what string, want ...string) {
	ir.t.Helper()
	ir.eventually(what, func() bool { return slices.Equal(heldItems(ir.t, ir.r), want) })
}

func (ir *inboxRig) wantItems(when string, want ...string) {
	ir.t.Helper()
	if got := heldItems(ir.t, ir.r); !slices.Equal(got, want) {
		ir.t.Fatalf("%s: holding items %q, want %q", when, got, want)
	}
}

func (ir *inboxRig) wantAttention(when string, want ...attention.Remote) {
	ir.t.Helper()
	got := ir.r.Attention()
	if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
		ir.t.Fatalf("%s: counting attention %+v, want %+v", when, got, want)
	}
}

func (ir *inboxRig) wantBadge(when string, want int) {
	ir.t.Helper()
	if got := ir.svc.Badge(nil, nil); got != want {
		ir.t.Fatalf("%s: badge %d, want %d", when, got, want)
	}
}

// view marks everything counted now as viewed, as the Inbox does when it opens.
func (ir *inboxRig) view() {
	ir.t.Helper()
	mux := http.NewServeMux()
	ir.svc.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/inbox/viewed", nil))
	if rec.Code != http.StatusNoContent {
		ir.t.Fatalf("viewing answered %d", rec.Code)
	}
}

func TestAnOfflineStationsItemsStayListedAndItsEntriesLeaveTheCount(t *testing.T) {
	t.Parallel()
	ir := newInboxRig(t)
	ir.wantBadge("connected", 1)

	ir.mac.goDark()
	ir.at(29 * time.Second)
	ir.wantOnline("29 s unreachable")
	ir.wantItems("29 s unreachable", aID+"/q1")
	ir.wantAttention("29 s unreachable, still in its grace", fromA(1, "item:saltpaw/q1"))
	ir.wantBadge("29 s unreachable", 1)

	ir.at(30 * time.Second)
	ir.wantOffline("30 s unreachable")
	ir.wantItems("offline", aID+"/q1")
	ir.wantAttention("offline")
	ir.wantBadge("offline", 0)
}

func TestAStationOnAnotherAPIVersionKeepsItsItemsAndLeavesTheCount(t *testing.T) {
	t.Parallel()
	ir := newInboxRig(t)

	ir.mac.set(func(m *mac) { m.versions = []int{2} })
	ir.mac.cut()
	ir.at(time.Second)
	ir.eventually("the station offline within the first retry", ir.isOffline)
	ir.wantItems("another API version", aID+"/q1")
	ir.eventually("the entries out of the count", func() bool { return len(ir.r.Attention()) == 0 })
	ir.wantBadge("another API version", 0)
}

func TestTheCountIsToldWhenAStationGoesOfflineAndWhenItReturns(t *testing.T) {
	t.Parallel()
	ir := newInboxRig(t)
	ir.wantBadge("connected", 1)
	before := ir.fired.Load()

	ir.mac.goDark()
	ir.at(29 * time.Second)
	if got := ir.fired.Load(); got != before {
		t.Errorf("the count was told of %d changes while the station was only unreachable, want none", got-before)
	}

	ir.at(30 * time.Second)
	ir.eventually("the count told of the station going offline", func() bool { return ir.fired.Load() > before })
	ir.wantOffline("30 s unreachable")
	told := ir.fired.Load()

	// It returns with a ships message only, so the count can rise only because it was told the station is back.
	ir.mac.comeBack(shipsFrame(aID + "/saltpaw"))
	ir.at(5 * time.Minute)
	ir.eventually("the count told of the station's return", func() bool { return ir.fired.Load() > told })
	ir.wantOnline("returned")
	ir.wantAttention("returned", fromA(1, "item:saltpaw/q1"))
	ir.wantBadge("returned", 1)
}

func TestAReturningStationsFreshItemsAndAttentionReplaceTheKeptOnes(t *testing.T) {
	t.Parallel()
	ir := newInboxRig(t)
	ir.mac.goDark()
	ir.at(30 * time.Second)
	ir.wantOffline("30 s unreachable")
	ir.wantItems("offline", aID+"/q1")

	ir.mac.comeBack(shipsFrame(aID+"/saltpaw"), inboxFrame("q2"), attentionFrame(1, "item:saltpaw/q2"))
	ir.at(5 * time.Minute)
	ir.wantItemsEventually("the returned items", aID+"/q2")
	ir.eventually("the returned attention", func() bool {
		return reflect.DeepEqual(ir.r.Attention(), []attention.Remote{fromA(1, "item:saltpaw/q2")})
	})
	ir.wantOnline("returned")
}

func TestAViewedEntryStaysViewedAcrossAnOutage(t *testing.T) {
	t.Parallel()
	ir := newInboxRig(t)
	ir.view()
	ir.wantBadge("viewed", 0)

	ir.mac.goDark()
	ir.at(29 * time.Second)
	ir.wantAttention("unreachable, still in its grace", fromA(1, "item:saltpaw/q1"))
	ir.at(30 * time.Second)
	ir.wantOffline("30 s unreachable")
	ir.wantAttention("offline")

	// It comes back with the viewed entry and a new one.
	ir.mac.comeBack(shipsFrame(aID+"/saltpaw"), inboxFrame("q1", "q2"),
		`{"type":"attention","count":2,"entries":[["item:saltpaw/q1"],["item:saltpaw/q2"]],"unread":[]}`)
	ir.at(5 * time.Minute)
	ir.eventually("both entries back in the count", func() bool { return len(ir.r.Attention()) == 1 && ir.r.Attention()[0].Count == 2 })
	ir.wantBadge("returned", 1)
}

func TestUnpairingAnOfflineStationDropsItsItemsAndAttention(t *testing.T) {
	t.Parallel()
	ir := newInboxRig(t)
	ir.mac.goDark()
	ir.at(30 * time.Second)
	ir.wantOffline("30 s unreachable")
	ir.wantItems("offline", aID+"/q1")

	told := ir.fired.Load()
	ir.stations.set()
	ir.wantItemsEventually("nothing after unpairing")
	ir.eventually("the count told of the removal", func() bool { return ir.fired.Load() > told })
	ir.wantAttention("unpaired")
	ir.wantBadge("unpaired", 0)
}
