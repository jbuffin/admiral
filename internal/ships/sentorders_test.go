package ships

// An order sent to another station stays held here until that station's ship for it has ended.

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/state"
)

const (
	hereID  = "11111111111111111111111111111111"
	thereID = "22222222222222222222222222222222"
)

type sourceOrders struct {
	mu       sync.Mutex
	launched []string
}

func (o *sourceOrders) Order(source, id string) (text, title, repo, url, panel string, err *launcher.Error) {
	if id == "gone" {
		return "", "", "", "", "", &launcher.Error{Status: http.StatusNotFound, Msg: "no such order"}
	}
	return "Mend the mainsail", "Torn sail", "https://github.com/acme/widgets", "", "Rigging", nil
}

func (o *sourceOrders) Stack(source, id string) (int, string, bool) {
	return 3, "https://github.com/acme/widgets/stacks/3", true
}
func (*sourceOrders) StackPRs(source, id string) []string { return nil }

func (o *sourceOrders) Launched(source, id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.launched = append(o.launched, source+"/"+id)
}

// fakePeer is what this station's feed of the other one says, and the clock.
type fakePeer struct {
	mu     sync.Mutex
	ships  []json.RawMessage
	listed bool
	now    time.Time
}

func (p *fakePeer) listing(station string) ([]json.RawMessage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if station != thereID {
		return nil, false
	}
	return p.ships, p.listed
}

func (p *fakePeer) group() []json.RawMessage {
	ships, _ := p.listing(thereID)
	return ships
}

func (p *fakePeer) clock() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now
}

func (p *fakePeer) pass(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = p.now.Add(d)
}

type sender struct {
	*mooredFixture
	orders *sourceOrders
	there  *fakePeer
}

func (r *sender) wire() {
	r.s.StationID, r.s.Orders = hereID, r.orders
	r.s.StationListing, r.s.StationShips, r.s.sentNow = r.there.listing, r.there.group, r.there.clock
}

func newSender(t *testing.T) *sender {
	t.Helper()
	r := &sender{mooredFixture: sliceService(t), orders: &sourceOrders{}, there: &fakePeer{now: time.Now()}}
	r.wire()
	return r
}

// restarted is the same station over what its state holds on disk.
func (r *sender) restarted(t *testing.T) *sender {
	t.Helper()
	st, err := state.Open(r.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	again := &sender{mooredFixture: &mooredFixture{home: r.home, s: &Service{RiskAccepted: acceptAll, Host: r.s.Host, Launcher: r.s.Launcher,
		State: st, Hub: r.s.Hub, Outcomes: r.s.Outcomes, MergeGuard: r.s.MergeGuard, GitHub: r.s.GitHub}}, orders: r.orders, there: r.there}
	again.wire()
	return again
}

// feed is a change in what the other station's feed says.
func (r *sender) feed(listed bool, ships ...map[string]any) {
	var raw []json.RawMessage
	for _, sh := range ships {
		b, _ := json.Marshal(sh)
		raw = append(raw, b)
	}
	r.there.mu.Lock()
	r.there.ships, r.there.listed = raw, listed
	r.there.mu.Unlock()
	r.s.StationShipsChanged()
}

func theirShip(orderStation string) map[string]any {
	return map[string]any{"station": thereID, "session": "saltpaw", "name": "Saltpaw", "source": "s", "order_id": "o1", "order_station": orderStation}
}

var askO1 = launcher.OrderAsk{Source: "s", OrderID: "o1", Station: thereID, StationName: "Barnacle"}

func (r *sender) claim(t *testing.T) launcher.OrderClaim {
	t.Helper()
	got, lerr := r.s.ClaimOrder(askO1)
	if lerr != nil {
		t.Fatalf("ClaimOrder = %d %s, want the order claimed", lerr.Status, lerr.Msg)
	}
	return got
}

// wantHeld checks a second launch is refused, relayed or local, and answers the relayed refusal.
func (r *sender) wantHeld(t *testing.T, when string) string {
	t.Helper()
	_, lerr := r.s.ClaimOrder(askO1)
	if lerr == nil || lerr.Status != http.StatusConflict {
		t.Fatalf("%s: ClaimOrder = %v, want a 409", when, lerr)
	}
	// Dir is empty, so a launch that gets past the hold still starts nothing.
	if _, local := r.s.LaunchOrder(launcher.Request{Source: "s", OrderID: "o1"}); local == nil || local.Status != http.StatusConflict {
		t.Fatalf("%s: LaunchOrder = %v, want a 409", when, local)
	}
	return lerr.Msg
}

// wantFree claims the order and lets it go again.
func (r *sender) wantFree(t *testing.T, when string) {
	t.Helper()
	got, lerr := r.s.ClaimOrder(askO1)
	if lerr != nil {
		t.Fatalf("%s: ClaimOrder = %d %s, want the order free", when, lerr.Status, lerr.Msg)
	}
	got.Refused()
}

func TestAnOrderIsResolvedFromThisStationsSources(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	want := launcher.SentOrder{Text: "Mend the mainsail", Title: "Torn sail", Repo: "https://github.com/acme/widgets", View: "Rigging"}
	if got, lerr := r.s.ResolveOrder("s", "o1"); lerr != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveOrder = %+v, %v, want %+v", got, lerr, want)
	}
	if got := r.claim(t); !reflect.DeepEqual(got.Order, want) || got.OrderID != "o1" {
		t.Errorf("claim after a resolve = %q %+v, want o1 %+v", got.OrderID, got.Order, want)
	}
	if _, lerr := r.s.ResolveOrder("s", "gone"); lerr == nil || lerr.Status != http.StatusNotFound {
		t.Errorf("ResolveOrder of a missing order = %v, want the source's 404", lerr)
	}
}

func TestAClaimedStackIsTheStacksURLAndNeverTellsTheSourceItLaunched(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	ask := askO1
	ask.Stack = true
	got, lerr := r.s.ClaimOrder(ask)
	if lerr != nil {
		t.Fatal(lerr.Msg)
	}
	const url = "https://github.com/acme/widgets/stacks/3"
	if got.OrderID != url || got.Order.Text != url || got.Order.URL != url || got.Order.Title != "Stack #3" || got.Order.View != "Rigging" {
		t.Errorf("claim = %q %+v, want the stack as a local launch resolves it", got.OrderID, got.Order)
	}
	got.Sent("saltpaw")
	if len(r.orders.launched) != 0 {
		t.Errorf("orders told launched = %q, want none for a stack", r.orders.launched)
	}
}

func TestASentOrderIsToldLaunchedOnce(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	r.claim(t).Refused()
	if len(r.orders.launched) != 0 {
		t.Fatalf("a refused launch told the source %q", r.orders.launched)
	}
	r.claim(t).Sent("saltpaw")
	if len(r.orders.launched) != 1 || r.orders.launched[0] != "s/o1" {
		t.Errorf("orders told launched = %q, want s/o1 once", r.orders.launched)
	}
}

func TestASecondLaunchWhileOneIsInFlightIsRefusedEvenAnyway(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	r.claim(t)
	r.wantHeld(t, "in flight")
	ask := askO1
	ask.Anyway = true
	if _, lerr := r.s.ClaimOrder(ask); lerr == nil || lerr.Status != http.StatusConflict {
		t.Errorf("ClaimOrder anyway in flight = %v, want a 409", lerr)
	}
	if _, lerr := r.s.LaunchOrder(launcher.Request{Source: "s", OrderID: "o1", Anyway: true}); lerr == nil || lerr.Status != http.StatusConflict {
		t.Errorf("LaunchOrder anyway in flight = %v, want a 409", lerr)
	}
}

func TestAnOrderSentToAStationIsHeldNamingItAndTheShip(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	r.claim(t).Sent("saltpaw")
	if msg := r.wantHeld(t, "after the 201"); !strings.Contains(msg, "Barnacle") || !strings.Contains(msg, "saltpaw") {
		t.Errorf("refusal %q, want it to name Barnacle and saltpaw", msg)
	}
	ask := askO1
	ask.Anyway = true
	if _, lerr := r.s.ClaimOrder(ask); lerr != nil {
		t.Errorf("ClaimOrder anyway after the 201 = %d %s, want it to go ahead", lerr.Status, lerr.Msg)
	}
}

func TestARefusedLaunchFreesTheOrder(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	r.claim(t).Refused()
	r.wantFree(t, "after the refusal")
}

func TestAnUnansweredLaunchHoldsTheOrderUntilTheShipItStartedIsGone(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	got := r.claim(t)
	r.there.pass(time.Minute) // the bound counts from the call's end, not the claim
	got.Unanswered()
	r.feed(true)
	if msg := r.wantHeld(t, "just after the call"); !strings.Contains(msg, "Barnacle") || strings.Contains(msg, "saltpaw") {
		t.Errorf("refusal %q, want it to name Barnacle alone", msg)
	}
	r.feed(true, theirShip(hereID))
	r.there.pass(time.Hour)
	r.wantHeld(t, "while the ship is listed")
	r.feed(true)
	r.wantFree(t, "once the listed ship is gone")
}

func TestASentOrderStaysHeldThroughAFeedBlipUntilItsShipEnds(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	r.claim(t).Sent("saltpaw")
	r.feed(true, theirShip(hereID))
	r.feed(false)
	r.there.pass(time.Hour)
	r.wantHeld(t, "during the blip")
	r.feed(true)
	r.wantFree(t, "once a connected listing lacks the seen ship")
}

func TestASentOrderIsStillHeldAfterARestart(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ answered bool }{"before any answer": {false}, "after the 201 and a sighting": {true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newSender(t)
			got := r.claim(t)
			if c.answered {
				got.Sent("saltpaw")
				r.feed(true, theirShip(hereID))
				r.feed(false)
				if err := r.s.State.Close(); err != nil {
					t.Fatal(err)
				}
			}
			// Without the close, only what the claim itself flushed is on disk.
			again := r.restarted(t)
			msg := again.wantHeld(t, "after the restart")
			if !strings.Contains(msg, "Barnacle") {
				t.Errorf("refusal %q, want it to name Barnacle", msg)
			}
			if c.answered {
				again.feed(true)
				again.wantFree(t, "once the ship seen before the restart is gone")
			}
		})
	}
}

func TestAnUnansweredLaunchTellsTheSourceWhenItsShipIsFirstSeen(t *testing.T) {
	t.Parallel()
	for name, seenDuringTheCall := range map[string]bool{"seen after the call": false, "listed during the call": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newSender(t)
			got := r.claim(t)
			if seenDuringTheCall {
				r.feed(true, theirShip(hereID))
				got.Unanswered()
			} else {
				got.Unanswered()
				if len(r.orders.launched) != 0 {
					t.Fatalf("orders told launched = %q before any sighting", r.orders.launched)
				}
				r.feed(true, theirShip(hereID))
			}
			r.feed(true, theirShip(hereID))
			if len(r.orders.launched) != 1 || r.orders.launched[0] != "s/o1" {
				t.Errorf("orders told launched = %q, want s/o1 once", r.orders.launched)
			}
			again := r.restarted(t)
			again.feed(true, theirShip(hereID))
			if len(r.orders.launched) != 1 {
				t.Errorf("orders told launched = %q after a restart, want no second call", r.orders.launched)
			}
		})
	}
}

func TestASightingTellsTheSourceNothingForAStackOrAnAnsweredLaunch(t *testing.T) {
	t.Parallel()
	t.Run("stack", func(t *testing.T) {
		t.Parallel()
		r := newSender(t)
		ask := askO1
		ask.Stack = true
		got, lerr := r.s.ClaimOrder(ask)
		if lerr != nil {
			t.Fatal(lerr.Msg)
		}
		got.Unanswered()
		ship := theirShip(hereID)
		ship["order_id"] = got.OrderID
		r.feed(true, ship)
		r.feed(true)
		if len(r.orders.launched) != 0 {
			t.Errorf("orders told launched = %q, want none for a stack", r.orders.launched)
		}
		// The record went with the ship, so the sighting did match it.
		if left := r.s.State.SentOrders(); len(left) != 0 {
			t.Errorf("sent orders left = %+v, want none", left)
		}
	})
	t.Run("answered", func(t *testing.T) {
		t.Parallel()
		r := newSender(t)
		r.claim(t).Sent("saltpaw")
		again := r.restarted(t)
		again.feed(true, theirShip(hereID))
		if len(r.orders.launched) != 1 {
			t.Errorf("orders told launched = %q, want the 201's call alone", r.orders.launched)
		}
	})
}

func TestUnpairingAStationFreesTheOrdersSentToIt(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	paired := map[string]string{thereID: "Barnacle"}
	r.s.PairedStations = func() map[string]string { return paired }
	r.claim(t).Sent("saltpaw")
	r.feed(false)
	r.wantHeld(t, "while paired")
	paired = map[string]string{}
	r.s.StationShipsChanged()
	if left := r.s.State.SentOrders(); len(left) != 0 {
		t.Errorf("sent orders after unpairing = %+v, want none", left)
	}
	r.wantFree(t, "once unpaired")
}

func TestAShipThatEndsBeforeItIsEverListedFreesTheOrderAfterTheListingBound(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	r.claim(t).Sent("saltpaw")
	r.feed(true)
	r.there.pass(listedWithin - time.Second)
	r.feed(true)
	r.wantHeld(t, "inside the bound")
	r.there.pass(2 * time.Second)
	r.feed(true)
	r.wantFree(t, "past the bound")
}

func TestAGroupShipOfThisStationsOrderHoldsIt(t *testing.T) {
	t.Parallel()
	r := newSender(t)
	r.feed(true, theirShip(thereID))
	r.wantFree(t, "with a ship of the other station's own order")
	r.s.PairedStations = func() map[string]string { return map[string]string{thereID: "Barnacle"} }
	r.feed(true, theirShip(hereID))
	msg := r.wantHeld(t, "with a ship of this station's order and no record")
	if !strings.Contains(msg, "Barnacle") {
		t.Errorf("refusal %q, want it to name Barnacle", msg)
	}
}

const otherSpelling = "https://github.com/Acme/Widgets/issues/41"

func wantClaimRefused(t *testing.T, f *mooredFixture, issues []string, anyway bool, byFleet string) *launcher.Error {
	t.Helper()
	release, lerr := f.s.ClaimIssues(issues, anyway, byFleet)
	if lerr == nil {
		release()
		t.Fatalf("ClaimIssues(%v, %v, %q) held them, want a refusal", issues, anyway, byFleet)
	}
	if lerr.Status != http.StatusConflict || lerr.Cause != launcher.CauseIssueHeld || lerr.HeldStation != "" {
		t.Errorf("refusal = %+v, want a 409 %s naming no station", lerr, launcher.CauseIssueHeld)
	}
	return lerr
}

func mustClaim(t *testing.T, f *mooredFixture, anyway bool, issues ...string) (release func()) {
	t.Helper()
	release, lerr := f.s.ClaimIssues(issues, anyway, "")
	if lerr != nil {
		t.Fatalf("ClaimIssues(%v, %v) = %v, want them held", issues, anyway, lerr)
	}
	return release
}

func TestIssuesSentToAnotherStationAreHeldHereUntilReleased(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	release := mustClaim(t, f, false, keyIssueA)
	for _, anyway := range []bool{false, true} {
		lerr := wantClaimRefused(t, f, []string{otherSpelling}, anyway, "")
		if !strings.Contains(lerr.Msg, "a launch in flight") || lerr.HeldBy != "" {
			t.Errorf("refusal = %+v, want a launch in flight with no ship", lerr)
		}
	}
	rec := launchPost(t, f.s, `{"fleet":"work","harness":"claude","anyway":true,"issues":["`+keyIssueA+`"]}`)
	wantRefusalBody(t, rec, map[string]string{"error": "this issue already has a ship (a launch in flight)", "held_by": ""})
	release()
	mustClaim(t, f, false, keyIssueA)()
}

func TestAClaimOnSeveralIssuesHoldsAllOrNone(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	release := mustClaim(t, f, false, keyIssueA, keyIssueA+"#note") // one issue named twice holds nothing against itself
	wantClaimRefused(t, f, []string{keyIssueB, keyIssueA}, false, "")
	mustClaim(t, f, false, keyIssueB)()
	release()
}

func TestAnIssueAShipHereHoldsIsSentElsewhereOnlyWithAnyway(t *testing.T) {
	t.Parallel()
	f := claimRig(t)
	ownClaim(t, f, keyIssueA)
	if lerr := wantClaimRefused(t, f, []string{keyIssueA}, false, ""); lerr.Msg != "this issue already has a ship (Saltpaw)" || lerr.HeldBy != "saltpaw" {
		t.Errorf("refusal = %+v, want Saltpaw named", lerr)
	}
	for _, anyway := range []bool{false, true} {
		lerr := wantClaimRefused(t, f, []string{keyIssueA}, anyway, "home")
		if !strings.Contains(lerr.Msg, "a ship in fleet ") || strings.Contains(lerr.Msg, "Saltpaw") || lerr.HeldBy != "" {
			t.Errorf("AdmiralBot's refusal, anyway %v = %+v, want only the fleet", anyway, lerr)
		}
	}
	mustClaim(t, f, true, keyIssueA)()
}

func TestNoIssueIsHeldBeforeTheTerminalHostHasAnswered(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	f.s.Host = newTestHost("tmux", filepath.Join(t.TempDir(), "tmux.sock")) // never run
	_, lerr := f.s.ClaimIssues([]string{keyIssueA}, false, "")
	if lerr == nil || lerr.Status != http.StatusServiceUnavailable || lerr.Cause != launcher.CauseHost {
		t.Errorf("ClaimIssues = %v, want the 503 an order's claim gets", lerr)
	}
}
