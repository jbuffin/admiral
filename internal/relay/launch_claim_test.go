package relay_test

// A held issue refuses a relayed order launch with the same body a local launch gets.

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/relay"
)

func TestARelayedOrderRefusedForAHeldIssueSaysWhoHoldsIt(t *testing.T) {
	t.Parallel()
	b := launched(t)
	o := &ownOrders{refuse: &launcher.Error{Status: http.StatusConflict, Msg: "this issue already has a ship (Saltpaw)",
		Cause: launcher.CauseIssueHeld, HeldBy: "saltpaw"}}
	rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder())
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusConflict {
		t.Fatalf("answered %d %s, want a 409 JSON body", rec.Code, rec.Body)
	}
	want := map[string]string{"error": "this issue already has a ship (Saltpaw)", "cause": "issue_held", "held_by": "saltpaw"}
	if !maps.Equal(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	b.none(t)
}

const heldIssue = "https://github.com/acme/widget/issues/7"

type issueClaim struct {
	issues  []string
	anyway  bool
	byFleet string
}

func (o *ownOrders) ClaimIssues(issues []string, anyway bool, byFleet string) (func(), *launcher.Error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.issues = append(o.issues, issueClaim{slices.Clone(issues), anyway, byFleet})
	if o.refuse != nil {
		return nil, o.refuse
	}
	o.log = append(o.log, "claim")
	return func() { o.note("released") }, nil
}

func (o *ownOrders) claimedIssues() []issueClaim {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.issues)
}

func onIssues(extra ...map[string]any) map[string]any {
	m := map[string]any{"issues": []string{heldIssue}}
	for _, e := range extra {
		maps.Copy(m, e)
	}
	return m
}

func TestARelayedLaunchClaimsItsIssuesHereAndSendsThemOn(t *testing.T) {
	t.Parallel()
	for name, anyway := range map[string]bool{"held by nobody": false, "anyway": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, o := launched(t), &ownOrders{}
			rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, onIssues(map[string]any{"anyway": anyway}))
			if rec.Code != http.StatusCreated {
				t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
			}
			body := sentBody(t, b)
			if got, _ := json.Marshal(body["issues"]); string(got) != `["`+heldIssue+`"]` {
				t.Errorf("the station got issues %s, want %q", got, heldIssue)
			}
			if sent, _ := body["anyway"].(bool); sent != anyway || body["fleet"] != "beta" {
				t.Errorf("the station got %v, want anyway %v in fleet beta", body, anyway)
			}
			claims := o.claimedIssues()
			if len(claims) != 1 || !slices.Equal(claims[0].issues, []string{heldIssue}) || claims[0].anyway != anyway || claims[0].byFleet != "" {
				t.Errorf("claimed %+v, want %q with anyway %v", claims, heldIssue, anyway)
			}
			wantOutcome(t, o, "claim", "released")
		})
	}
}

func TestARelayedLaunchThatStartsNoShipReleasesItsIssues(t *testing.T) {
	t.Parallel()
	t.Run("refused there", func(t *testing.T) {
		t.Parallel()
		b := newStation(t, answers(http.StatusConflict, "application/json", `{"error":"no dock takes it"}`))
		o := &ownOrders{}
		rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, onIssues())
		if msg := wantError(t, rec, http.StatusConflict); msg != "Barnacle: no dock takes it" {
			t.Errorf("error = %q, want the station's, named", msg)
		}
		wantOutcome(t, o, "claim", "released")
	})
	t.Run("never answered", func(t *testing.T) {
		t.Parallel()
		b, o := hangs(t), &ownOrders{}
		bd := orderBoard(t, b, o, linkedToBarnacle(), func(r *relay.Relay) { r.AnswerTimeout, r.Deadline = picked, expiresOnArrival(t, b) })
		wantError(t, bd.launch(t, onIssues()), http.StatusGatewayTimeout)
		wantOutcome(t, o, "claim", "released")
	})
}

// The sheet offers Launch anyway only for a refusal that names the holder's station.
func TestIssuesHeldHereAreRefusedNamingThisStation(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		heldBy string
		want   map[string]string
	}{
		"by a ship": {"saltpaw", map[string]string{"error": "this issue already has a ship (Saltpaw)", "cause": "issue_held",
			"held_by": "saltpaw", "held_station": "MacBook", "held_station_id": selfID}},
		"by a launch in flight": {"", map[string]string{"error": "this issue already has a ship (Saltpaw)", "cause": "issue_held"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := launched(t)
			o := &ownOrders{refuse: &launcher.Error{Status: http.StatusConflict, Msg: "this issue already has a ship (Saltpaw)",
				Cause: launcher.CauseIssueHeld, HeldBy: c.heldBy}}
			bd := orderBoard(t, b, o, linkedToBarnacle(), func(r *relay.Relay) { r.SelfName = func() string { return "MacBook" } })
			rec := bd.launch(t, onIssues())
			var got map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusConflict || !maps.Equal(got, c.want) {
				t.Errorf("answered %d %.200s, want 409 %v", rec.Code, rec.Body, c.want)
			}
			b.none(t)
		})
	}
}

func TestIssuesAreNotClaimedForALaunchRefusedHere(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		links  *links
		extra  map[string]any
		status int
		says   string
	}{
		"on an order": {linkedToBarnacle(), onIssues(anOrder()), http.StatusBadRequest, "issues go only on a launch with no source"},
		"no link":     {&links{}, onIssues(), http.StatusConflict, "Barnacle"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, o := launched(t), &ownOrders{order: sentOrder}
			rec := orderBoard(t, b, o, c.links).launch(t, c.extra)
			if msg := wantError(t, rec, c.status); !strings.Contains(msg, c.says) {
				t.Errorf("error = %q, want it to say %q", msg, c.says)
			}
			b.none(t)
			if claims, asks := o.claimedIssues(), o.noted(); len(claims) != 0 || len(asks) != 0 {
				t.Errorf("claimed %+v, %q; want nothing claimed", claims, asks)
			}
		})
	}
}

func TestAStationsHeldRefusalCarriesItsPairedNameAndID(t *testing.T) {
	t.Parallel()
	const held = `"error":"this PR already has a ship (Saltpaw)","cause":"issue_held","held_by":"saltpaw"`
	routes := map[string]func(bd *board, t *testing.T) *httptest.ResponseRecorder{
		"under this fleet": func(bd *board, t *testing.T) *httptest.ResponseRecorder { return bd.launch(t, nil) },
		"under the station's fleet": func(bd *board, t *testing.T) *httptest.ResponseRecorder {
			return bd.send(t, http.MethodPost, fleetLaunch(bID), `{"fleet":"their-work","harness":"claude","dir":"/srv/widget"}`)
		},
	}
	for route, send := range routes {
		for name, c := range map[string]struct {
			answer       string
			station, sid any
		}{
			"no station named": {`{` + held + `}`, "Barnacle", bID},
			// The third station's own claim already names it.
			"a third station named": {`{` + held + `,"held_station":"Studio","held_station_id":"` + aID + `"}`, "Studio", aID},
			"a launch in flight":    {`{"error":"this PR already has a ship (a launch in flight)","cause":"issue_held"}`, nil, nil},
			"another cause":         {`{"error":"full","cause":"max_ships","held_by":"saltpaw"}`, nil, nil},
		} {
			t.Run(route+", "+name, func(t *testing.T) {
				t.Parallel()
				b := newStation(t, answers(http.StatusConflict, "application/json", c.answer))
				rec := send(launchBoard(t, b, linkedToBarnacle()), t)
				got := answerFields(t, rec)
				if rec.Code != http.StatusConflict || got["held_station"] != c.station || got["held_station_id"] != c.sid {
					t.Errorf("answered %d %v, want the 409 with held_station %v and held_station_id %v", rec.Code, got, c.station, c.sid)
				}
			})
		}
	}
}

// listingStation lists ships on its socket and refuses every launch with refusal.
func listingStation(t *testing.T, refusal, ships string) *station {
	t.Helper()
	s := &station{calls: make(chan seen, 8), hung: make(chan struct{}, 8)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			s.calls <- seen{method: r.Method, path: r.URL.EscapedPath(), body: string(body)}
			answers(http.StatusConflict, "application/json", refusal)(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := conn.CloseRead(r.Context())
		for _, frame := range []string{`{"type":"hello","version":"1","commit":"x"}`, `{"type":"ships","ships":` + ships + `}`} {
			if conn.Write(ctx, websocket.MessageText, []byte(frame)) != nil {
				return
			}
		}
		<-ctx.Done()
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// listed runs the board's relay until it has Barnacle's ships.
func (bd *board) listed(t *testing.T, changed <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); bd.relay.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := testCtx(t)
	for {
		if _, listed := bd.relay.Listing(bID); listed {
			return
		}
		select {
		case <-changed:
		case <-deadline.Done():
			t.Fatal("Barnacle listed no ships")
		}
	}
}

func TestAdmiralBotIsToldOnlyTheFleetOfAStationsHolder(t *testing.T) {
	t.Parallel()
	const ships = `[{"station":"` + bID + `","session":"saltpaw","name":"Saltpaw","fleet":"their-work","fleet_name":"Bilge"}]`
	held := func(what, extra string) string {
		return `{"error":"this ` + what + ` already has a ship (Saltpaw)","cause":"issue_held","held_by":"saltpaw"` + extra + `}`
	}
	for name, c := range map[string]struct{ answer, ships, want string }{
		"an issue":            {held("issue", ""), ships, "this issue already has a ship (a ship in fleet Bilge on Barnacle)"},
		"a pull request":      {held("PR", ""), ships, "this PR already has a ship (a ship in fleet Bilge on Barnacle)"},
		"a ship it can't see": {held("issue", ""), `[]`, "this issue already has a ship (a ship on Barnacle)"},
		// Which station the wording names is left to the relay; the ship must not be named.
		"a third station's": {held("PR", `,"held_station":"Studio","held_station_id":"`+aID+`"`), `[]`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := make(chan struct{}, 1)
			bd := botBoard(t, listingStation(t, c.answer, c.ships), &ownOrders{}, &ownChat{}, linkedToBarnacle(), func(r *relay.Relay) {
				r.After = func(time.Duration) <-chan time.Time { return nil }
				r.Changed = func() {
					select {
					case changed <- struct{}{}:
					default:
					}
				}
			})
			bd.listed(t, changed)
			rec := bd.botLaunch(t, testCtx(t), nil)
			got := answerFields(t, rec)
			msg, _ := got["error"].(string)
			if rec.Code != http.StatusConflict || got["cause"] != "issue_held" {
				t.Errorf("answered %d %v, want the 409 with its cause", rec.Code, got)
			}
			if c.want != "" && msg != c.want {
				t.Errorf("error = %q, want %q", msg, c.want)
			}
			if strings.Contains(strings.ToLower(rec.Body.String()), "saltpaw") {
				t.Errorf("answered %.200s, want no ship name or session", rec.Body)
			}
			for _, k := range []string{"held_by", "held_station", "held_station_id"} {
				if v, ok := got[k]; ok {
					t.Errorf("answered %s=%v, want no holder fields", k, v)
				}
			}
		})
	}
}

func TestAdmiralBotIsToldTheFleetOfThisStationsOwnHolder(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ fleet, want string }{
		"a ship listed here": {"Bilge", "this issue already has a ship (a ship in fleet Bilge on MacBook)"},
		"one not listed":     {"", "this issue already has a ship (a ship on MacBook)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			answer := `{"error":"this issue already has a ship (Saltpaw)","cause":"issue_held","held_by":"saltpaw","held_station":"MacBook","held_station_id":"` + selfID + `"}`
			b := newStation(t, answers(http.StatusConflict, "application/json", answer))
			bd := botBoard(t, b, &ownOrders{}, &ownChat{}, linkedToBarnacle(), func(r *relay.Relay) {
				r.OwnFleet = func(session string) string {
					if session != "saltpaw" {
						t.Errorf("asked the fleet of %q, want saltpaw", session)
					}
					return c.fleet
				}
			})
			rec := bd.botLaunch(t, testCtx(t), nil)
			if msg := wantError(t, rec, http.StatusConflict); msg != c.want {
				t.Errorf("error = %q, want %q", msg, c.want)
			}
			if strings.Contains(strings.ToLower(rec.Body.String()), "saltpaw") {
				t.Errorf("answered %.200s, want no ship name or session", rec.Body)
			}
		})
	}
}
