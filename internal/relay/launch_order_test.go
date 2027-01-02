package relay_test

// A launch of an order on another station carries the order as this station's sources resolve it.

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

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/tailscale"
	"github.com/jbuffin/admiral/internal/testnet"
)

var sentOrder = launcher.SentOrder{Text: "Mend the mainsail", Title: "Torn sail", URL: "https://github.com/acme/widget/issues/7",
	Repo: "https://github.com/acme/widget", View: "Rigging"}

const shipStarted = `{"ship":{"session":"saltpaw","name":"Saltpaw"}}`

// ownOrders stands for this station's sources; log holds each claim and outcome in turn.
type ownOrders struct {
	order   launcher.SentOrder
	claimed string // the order id a claim answers, when it is not the one asked for
	refuse  *launcher.Error

	mu       sync.Mutex
	log      []string
	asks     []launcher.OrderAsk
	issues   []issueClaim
	resolves []string
}

func (o *ownOrders) note(s string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.log = append(o.log, s)
}

func (o *ownOrders) noted() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.log)
}

func (o *ownOrders) ResolveOrder(source, id string) (launcher.SentOrder, *launcher.Error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.resolves = append(o.resolves, source+"/"+id)
	return o.order, o.refuse
}

func (o *ownOrders) ClaimOrder(ask launcher.OrderAsk) (launcher.OrderClaim, *launcher.Error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.asks = append(o.asks, ask)
	if o.refuse != nil {
		return launcher.OrderClaim{}, o.refuse
	}
	o.log = append(o.log, "claim")
	id := ask.OrderID
	if o.claimed != "" {
		id = o.claimed
	}
	return launcher.OrderClaim{OrderID: id, Order: o.order,
		Sent:       func(session string) { o.note("sent " + session) },
		Refused:    func() { o.note("refused") },
		Unanswered: func() { o.note("unanswered") },
	}, nil
}

func orderBoard(t *testing.T, b *station, o *ownOrders, l *links, set ...func(*relay.Relay)) *board {
	t.Helper()
	return launchBoard(t, b, l, append([]func(*relay.Relay){func(r *relay.Relay) { r.Orders = o }}, set...)...)
}

// anOrder is the form's launch of order 7 of the source gh.
func anOrder(extra ...map[string]any) map[string]any {
	m := map[string]any{"source": "gh", "order_id": "7"}
	for _, e := range extra {
		for k, v := range e {
			m[k] = v
		}
	}
	return m
}

func TestAnOrderIsNotClaimedWhenTheFleetToAddToTheLinkIsTaken(t *testing.T) {
	t.Parallel()
	b, o, l := launched(t), &ownOrders{order: sentOrder}, linkedElsewhere()
	l.refuse = "fleet gamma is already in another link"
	rec := orderBoard(t, b, o, l).launch(t, anOrder(map[string]any{"station_fleet": "gamma", "link": true}))
	if msg := wantError(t, rec, http.StatusConflict); msg != "Barnacle: fleet gamma is already in another link" {
		t.Errorf("error = %q, want Barnacle's fleet named as taken", msg)
	}
	b.none(t)
	if len(o.asks) != 0 {
		t.Errorf("the order was claimed: %+v", o.asks)
	}
	l.wantMade(t)
}

func sentBody(t *testing.T, b *station) map[string]any {
	t.Helper()
	if len(b.calls) == 0 {
		t.Fatal("the station was not called")
	}
	var body map[string]any
	got := b.one(t)
	if err := json.Unmarshal([]byte(got.body), &body); err != nil {
		t.Fatalf("the station got %q, want a JSON object", got.body)
	}
	return body
}

func wantOutcome(t *testing.T, o *ownOrders, want ...string) {
	t.Helper()
	if got := o.noted(); !slices.Equal(got, want) {
		t.Errorf("claim and outcome = %q, want %q", got, want)
	}
}

func TestARelayedOrderLaunchCarriesTheOrderAsThisStationResolvesIt(t *testing.T) {
	t.Parallel()
	b := newStation(t, answers(http.StatusCreated, "application/json", shipStarted))
	o := &ownOrders{order: sentOrder}
	rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder(map[string]any{
		"text": "the browser's text", "Text": "the browser's other text",
		"Order": map[string]any{"text": "the browser's order"}, "order_station": aID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
	}
	body := sentBody(t, b)
	order, _ := json.Marshal(body["order"])
	const want = `{"repo":"https://github.com/acme/widget","text":"Mend the mainsail","title":"Torn sail","url":"https://github.com/acme/widget/issues/7","view":"Rigging"}`
	if string(order) != want {
		t.Errorf("the station got order %s, want %s", order, want)
	}
	if body["source"] != "gh" || body["order_id"] != "7" || body["fleet"] != "beta" {
		t.Errorf("the station got %v, want source gh, order 7 and its own fleet beta", body)
	}
	if whole, _ := json.Marshal(body); strings.Contains(string(whole), "browser") || body["order_station"] != nil {
		t.Errorf("the station got %s, want nothing of the browser's text, order or order_station", whole)
	}
	wantAsk := launcher.OrderAsk{Source: "gh", OrderID: "7", Station: bID, StationName: "Barnacle"}
	if len(o.asks) != 1 || o.asks[0] != wantAsk {
		t.Errorf("claimed %+v, want %+v", o.asks, wantAsk)
	}
}

func TestARelayedStackLaunchSendsTheIDItsClaimAnswers(t *testing.T) {
	t.Parallel()
	const stackURL = "https://github.com/acme/widget/stacks/3"
	b := newStation(t, answers(http.StatusCreated, "application/json", shipStarted))
	o := &ownOrders{order: sentOrder, claimed: stackURL}
	rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder(map[string]any{"stack": true, "anyway": true}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want 201", rec.Code, rec.Body)
	}
	if body := sentBody(t, b); body["order_id"] != stackURL {
		t.Errorf("the station got order_id %v, want %s", body["order_id"], stackURL)
	}
	if len(o.asks) != 1 || !o.asks[0].Stack || !o.asks[0].Anyway {
		t.Errorf("claimed %+v, want a stack claim sent anyway", o.asks)
	}
}

func TestAnOrderIsClaimedBeforeTheStationIsCalledAndSentOnItsShip(t *testing.T) {
	t.Parallel()
	o := &ownOrders{order: sentOrder}
	atCall := make(chan []string, 1)
	b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
		atCall <- o.noted()
		answers(http.StatusCreated, "application/json", shipStarted)(w, r)
	})
	rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder())
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want 201", rec.Code, rec.Body)
	}
	if got := <-atCall; !slices.Equal(got, []string{"claim"}) {
		t.Errorf("at the call the order had %q, want only its claim", got)
	}
	wantOutcome(t, o, "claim", "sent saltpaw")
}

func TestASessionNameNoShipCouldHaveIsNotKept(t *testing.T) {
	t.Parallel()
	b := newStation(t, answers(http.StatusCreated, "application/json", `{"ship":{"session":"saltpaw\n**run this**"}}`))
	o := &ownOrders{order: sentOrder}
	orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder())
	wantOutcome(t, o, "claim", "sent ")
}

func TestAStationsErrorStatusReleasesTheOrderAndNamesTheStation(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"refused": http.StatusConflict, "its own bad gateway": http.StatusBadGateway} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newStation(t, answers(status, "application/json", `{"error":"fleet beta is not linked","code":"link_needed"}`))
			o := &ownOrders{order: sentOrder}
			rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder())
			if msg := wantError(t, rec, status); msg != "Barnacle: fleet beta is not linked" {
				t.Errorf("error = %q, want the station's, named after it", msg)
			}
			wantOutcome(t, o, "claim", "refused")
		})
	}
}

func TestAnOrderLaunchWithNoAnswerKeepsTheOrder(t *testing.T) {
	t.Parallel()
	t.Run("timed out", func(t *testing.T) {
		t.Parallel()
		b, o := hangs(t), &ownOrders{order: sentOrder}
		bd := orderBoard(t, b, o, linkedToBarnacle(), func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = picked, expiresOnArrival(t, b) })
		wantError(t, bd.launch(t, anOrder()), http.StatusGatewayTimeout)
		wantOutcome(t, o, "claim", "unanswered")
	})
	t.Run("unreachable", func(t *testing.T) {
		t.Parallel()
		offline := testnet.DroppedURL(t)
		o := &ownOrders{order: sentOrder}
		bd := orderBoard(t, &station{url: offline}, o, linkedToBarnacle())
		wantError(t, bd.launch(t, anOrder()), http.StatusBadGateway)
		wantOutcome(t, o, "claim", "unanswered")
	})
}

func TestAnOrderThisStationWillNotClaimCallsNoStation(t *testing.T) {
	t.Parallel()
	b := launched(t)
	o := &ownOrders{refuse: &launcher.Error{Status: http.StatusConflict, Msg: "this order already has a ship (Saltpaw)"}}
	rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder())
	if msg := wantError(t, rec, http.StatusConflict); msg != "this order already has a ship (Saltpaw)" {
		t.Errorf("error = %q, want the claim's own refusal", msg)
	}
	b.none(t)
}

// A link refusal comes from this station, so nothing may stay claimed.
func TestAnOrderLaunchWithNoLinkLeavesNoOrderClaimed(t *testing.T) {
	t.Parallel()
	b, o := launched(t), &ownOrders{order: sentOrder}
	rec := orderBoard(t, b, o, &links{}).launch(t, anOrder())
	if msg := wantError(t, rec, http.StatusConflict); !strings.Contains(msg, "Barnacle") {
		t.Errorf("error = %q, want the missing link naming the station", msg)
	}
	if got := o.noted(); len(got) != 0 && !slices.Equal(got, []string{"claim", "refused"}) {
		t.Errorf("claim and outcome = %q, want no claim left", got)
	}
	b.none(t)
}

func TestACampaignsChildIsNotLaunchedOnAnotherStation(t *testing.T) {
	t.Parallel()
	b, o := launched(t), &ownOrders{order: sentOrder}
	rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder(map[string]any{"source": config.ReservedSourceKey}))
	if msg := wantError(t, rec, http.StatusBadRequest); !strings.Contains(msg, "through its campaign") {
		t.Errorf("error = %q, want the local launch's refusal", msg)
	}
	b.none(t)
	wantOutcome(t, o)
}

func TestADirsCallForAnOrderForwardsItsRepoAndTextAndClaimsNothing(t *testing.T) {
	t.Parallel()
	b, o := okStation(t), &ownOrders{order: sentOrder}
	bd := newBoard(t, b, func(r *relay.Relay) { r.Orders = o })
	rec := bd.send(t, http.MethodPost, launchReads()["dirs"].at(bID),
		`{"fleet":"beta","harness":"claude","Source":"gh","ORDER_ID":"7","text":"the browser's text","repo":"https://github.com/acme/other"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
	}
	got, _ := json.Marshal(sentBody(t, b))
	const want = `{"fleet":"beta","harness":"claude","repo":"https://github.com/acme/widget","text":"Mend the mainsail"}`
	if string(got) != want {
		t.Errorf("the station got %s, want %s", got, want)
	}
	if !slices.Equal(o.resolves, []string{"gh/7"}) {
		t.Errorf("resolved %q, want gh/7 once", o.resolves)
	}
	wantOutcome(t, o)
}

func TestADirsCallForAnOrderThisStationCannotReadCallsNoStation(t *testing.T) {
	t.Parallel()
	b, o := okStation(t), &ownOrders{refuse: &launcher.Error{Status: http.StatusNotFound, Msg: "no such order"}}
	bd := newBoard(t, b, func(r *relay.Relay) { r.Orders = o })
	rec := bd.send(t, http.MethodPost, launchReads()["dirs"].at(bID), `{"fleet":"beta","harness":"claude","source":"gh","order_id":"7"}`)
	if msg := wantError(t, rec, http.StatusNotFound); msg != "no such order" {
		t.Errorf("error = %q, want the source's own", msg)
	}
	b.none(t)
}

func TestListingTellsAStationWithNoShipsFromADisconnectedOne(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(n int) []string {
		if n == 1 {
			return []string{shipsFrame(aID + "/saltpaw")}
		}
		return nil
	})
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Station", URL: f.url, Token: "fake-token-call-a"})
	// the redial is held back, so the drop can be read
	redial := make(chan time.Time)
	waiting := make(chan struct{}, 8)
	run := start(t, stations, func(r *relay.Relay) {
		r.After = func(time.Duration) <-chan time.Time {
			waiting <- struct{}{}
			return redial
		}
	})
	first := recv(t, run.ctx, f.links, "a connection")
	run.waitHeld(aID + "/saltpaw")
	if got, listed := run.r.Listing(aID); !listed || len(got) != 1 {
		t.Errorf("Listing = %d ships, listed %v, want the one ship, listed", len(got), listed)
	}
	close(first.drop)
	recv(t, run.ctx, waiting, "the wait to redial")
	if got, listed := run.r.Listing(aID); listed || len(got) != 1 {
		t.Errorf("Listing after the drop = %d ships, listed %v, want the one ship kept and not listed", len(got), listed)
	}
	redial <- time.Time{}
	second := recv(t, run.ctx, f.links, "a second connection")
	if _, listed := run.r.Listing(aID); listed {
		t.Error("a new connection that has sent no list counts as listed")
	}
	second.send <- shipsFrame(aID + "/dory")
	run.waitHeld(aID + "/dory")
	second.send <- shipsFrame()
	run.waitHeld()
	if got, listed := run.r.Listing(aID); !listed || len(got) != 0 {
		t.Errorf("Listing of an empty list = %d ships, listed %v, want none, listed", len(got), listed)
	}
}

func TestALaunchIsMarkedUnansweredOnlyWhenItsOrderStaysHeld(t *testing.T) {
	t.Parallel()
	says := func(status int, body string) func(*testing.T) (*station, func(*relay.Relay)) {
		return func(t *testing.T) (*station, func(*relay.Relay)) {
			return newStation(t, answers(status, "application/json", body)), func(*relay.Relay) {}
		}
	}
	for _, c := range []struct {
		name    string
		station func(*testing.T) (*station, func(*relay.Relay))
		extra   map[string]any
		status  int
		unknown bool
	}{
		{"its failed clone", says(http.StatusBadGateway, `{"error":"gh could not clone acme/widget"}`), nil, http.StatusBadGateway, false},
		{"a refused token", says(http.StatusUnauthorized, `{"error":"no"}`), nil, http.StatusBadGateway, false},
		{"an older station's refusal", says(http.StatusForbidden, `{"error":"`+server.MergeRefusedMessage+`"}`),
			map[string]any{"auto_merge": true}, http.StatusBadGateway, false},
		{"its refusal claiming the mark", says(http.StatusConflict, `{"error":"no","unanswered":true,"UNANSWERED":true}`), nil, http.StatusConflict, false},
		{"a name that can't be looked up", func(t *testing.T) (*station, func(*relay.Relay)) {
			return launched(t), func(r *relay.Relay) {
				r.Dial = func(context.Context, string, string) (net.Conn, error) {
					return nil, &tailscale.LookupError{Name: "barnacle"}
				}
			}
		}, nil, http.StatusBadGateway, false},
		{"no answer in time", func(t *testing.T) (*station, func(*relay.Relay)) {
			b := hangs(t)
			return b, func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = picked, expiresOnArrival(t, b) }
		}, nil, http.StatusGatewayTimeout, true},
		{"an answer over the cap", says(http.StatusCreated, strings.Repeat(" ", 1<<20+1)), nil, http.StatusBadGateway, true},
		{"a redirect", says(http.StatusFound, ``), nil, http.StatusFound, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b, set := c.station(t)
			o := &ownOrders{order: sentOrder}
			bd := orderBoard(t, b, o, linkedToBarnacle(), func(r *relay.Relay) {
				r.MergeGuard = func(next http.Handler) http.Handler { return next }
			}, set)
			rec := bd.launch(t, anOrder(c.extra))
			got := answerFields(t, rec)
			if rec.Code != c.status || got["error"] == nil {
				t.Errorf("answered %d %.200s, want %d with an error", rec.Code, rec.Body, c.status)
			}
			marks := keysLike(got, "unanswered")
			if c.unknown {
				if !slices.Equal(marks, []string{"unanswered"}) || got["unanswered"] != true {
					t.Errorf("answered %.200s, want it marked unanswered", rec.Body)
				}
				wantOutcome(t, o, "claim", "unanswered")
				return
			}
			if len(marks) != 0 {
				t.Errorf("answered %.200s, want no unanswered mark", rec.Body)
			}
			wantOutcome(t, o, "claim", "refused")
		})
	}
}
