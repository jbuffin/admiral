package relay_test

// Turning on auto-merge, linking a stack or changing a risk acceptance on another station passes this station's merge guard first.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
)

var riskActions = []route{
	{http.MethodPost, "fleets/their-work/risk-acceptance/copilot/darwin"},
	{http.MethodDelete, "fleets/their-work/risk-acceptance/copilot/darwin"},
}

var guardedFleetActions = append([]route{
	{http.MethodPut, "chat/their-work/commitments/c1/auto-merge"},
	{http.MethodPost, "sources/gh/stack"},
}, riskActions...)

func TestAMergingFleetActionPassesThisStationsMergeGuardAndForwardsNoMergeToken(t *testing.T) {
	t.Parallel()
	for _, r := range guardedFleetActions {
		t.Run(r.method+" "+r.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusAccepted, `{"from":"owner"}`)
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest), body: `{"on":true}`, token: mergeToken})
			forwarded(t, p, got, r, "", `{"on":true}`)
		})
	}
}

func TestAMergingFleetActionTheMergeGuardRefusesIsNotDone(t *testing.T) {
	t.Parallel()
	for _, r := range guardedFleetActions {
		for name, s := range map[string]sent{
			"on another station without the token": {path: under(aID, r.rest)},
			"on this station without the token":    {path: under(selfID, r.rest)},
			"asked by a station":                   {path: under(aID, r.rest), caller: bID, token: mergeToken},
		} {
			t.Run(r.rest+" "+name, func(t *testing.T) {
				t.Parallel()
				p := newPeer(t, http.StatusOK, `{}`)
				s.method, s.body = r.method, `{"on":true}`
				got := act(t, p.url, s)
				if calls := p.got(); got.code != http.StatusForbidden || len(calls) != 0 || len(got.local) != 0 {
					t.Errorf("answered %d %s (station %+v, local %+v), want 403 and nothing done", got.code, got.body, calls, got.local)
				}
			})
		}
	}
}

func TestLinkingASourcesStackOnAnotherStationDoesNotUseTheShortTimeout(t *testing.T) {
	t.Parallel()
	bd := newBoard(t, okStation(t), func(r *relay.Relay) {
		r.Timeout, r.Deadline = time.Nanosecond, pastAtOnce
		r.MergeGuard = func(next http.Handler) http.Handler { return next }
	})
	if rec := bd.send(t, http.MethodPost, fleetPath(bID, "sources/gh/stack"), `{}`); rec.Code != http.StatusOK {
		t.Errorf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
	}
}

func TestAcceptingAnotherStationsRisksDoesNotUseTheShortTimeout(t *testing.T) {
	t.Parallel()
	bd := newBoard(t, okStation(t), func(r *relay.Relay) {
		r.Timeout, r.Deadline = time.Nanosecond, pastAtOnce
		r.MergeGuard = func(next http.Handler) http.Handler { return next }
	})
	if rec := bd.send(t, http.MethodPost, fleetPath(bID, "fleets/their-work/risk-acceptance/copilot/darwin"), `{"launch_held":true}`); rec.Code != http.StatusOK {
		t.Errorf("answered %d %.200s, want the station's 200", rec.Code, rec.Body)
	}
}

// An Admiral from before a paired station could accept refuses with this exact text.
func TestAnOlderOwnersRefusedAcceptanceSaysItMayNeedAnUpdate(t *testing.T) {
	t.Parallel()
	for _, r := range riskActions {
		t.Run(r.method, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusForbidden, errorBody(t, "risks are accepted and withdrawn only in this Admiral's own page"))
			got := act(t, p.url, sent{method: r.method, path: under(aID, r.rest), body: `{}`, token: mergeToken})
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(got.body), &body); err != nil || got.code != http.StatusBadGateway ||
				!strings.HasPrefix(body.Error, "Station ") || !strings.Contains(body.Error, "may need an update") {
				t.Errorf("answered %d %.200s, want a 502 saying Station may need an update", got.code, got.body)
			}
		})
	}
}

func errorBody(t *testing.T, msg string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"error": msg})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantRelayError(t *testing.T, got reply, want string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(got.body), &body); err != nil || got.code != http.StatusBadGateway || body.Error != want {
		t.Errorf("answered %d %.200s, want 502 %q", got.code, got.body, want)
	}
}

type guardedCall struct {
	route
	body string
}

var guardedCalls = []guardedCall{
	{guardedFleetActions[0], `{"on":true}`},
	{guardedFleetActions[1], `{}`},
	{route{http.MethodPost, "ships/saltpaw/merge"}, `{}`},
	{route{http.MethodPost, "fleet-launch"}, `{"fleet":"their-work","autopilot":true,"auto_merge":true}`},
	{route{http.MethodPost, "ships"}, `{"fleet":"alpha","harness":"claude","dir":"/srv/widget","text":"ahoy","autopilot":true,"auto_merge":true}`},
}

func TestAnOwnersRefusedMergeNamesTheStationThatMayNeedAnUpdate(t *testing.T) {
	t.Parallel()
	for _, c := range guardedCalls {
		t.Run(c.method+" "+c.rest, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusForbidden, errorBody(t, server.MergeRefusedMessage))
			got := act(t, p.url, sent{method: c.method, path: under(aID, c.rest), body: c.body, token: mergeToken})
			wantRelayError(t, got, "Station refused this merge; it may need an update")
		})
	}
}

func TestAnyOtherRefusalOfAGuardedCallIsStillTheTokenRefusal(t *testing.T) {
	t.Parallel()
	for _, c := range append([]guardedCall{{updateStarts[0], ""}, {updateStarts[1], ""}}, guardedCalls...) {
		for name, a := range map[string]struct {
			status int
			msg    string
		}{
			"a 401":               {http.StatusUnauthorized, server.MergeRefusedMessage},
			"a 403 saying other":  {http.StatusForbidden, "this station is not paired"},
			"a 403 saying nearly": {http.StatusForbidden, server.MergeRefusedMessage + "."},
		} {
			t.Run(c.rest+" "+name, func(t *testing.T) {
				t.Parallel()
				p := newPeer(t, a.status, errorBody(t, a.msg))
				got := act(t, p.url, sent{method: c.method, path: under(aID, c.rest), body: c.body, token: mergeToken})
				wantRelayError(t, got, "Station refused this Admiral's token")
			})
		}
	}
}

func TestAnUnguardedCallsRefusalIsStillTheTokenRefusal(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]guardedCall{
		"stopping a ship":                   {route{http.MethodPost, "ships/saltpaw/stop"}, `{}`},
		"a fleet launch without auto-merge": {route{http.MethodPost, "fleet-launch"}, `{"fleet":"their-work"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPeer(t, http.StatusForbidden, errorBody(t, server.MergeRefusedMessage))
			got := act(t, p.url, sent{method: c.method, path: under(aID, c.rest), body: c.body, token: mergeToken})
			wantRelayError(t, got, "Station refused this Admiral's token")
		})
	}
}

// The relay rewrites the body, and the other station matches keys in any case.
var crossingAutoMerge = []string{
	`"auto_merge":true`,
	`"Auto_Merge":true`,
	`"AUTO_MERGE":true`,
	`"auto_merge":true,"Auto_Merge":false`,
	`"auto_merge":false,"Auto_Merge":true`,
}

// wantsMergeToken is this station's merge guard: it lets a call through only with the merge token.
func wantsMergeToken(r *relay.Relay) {
	r.MergeGuard = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Header.Get(server.MergeTokenHeader) != mergeToken {
				writeRefusal(w)
				return
			}
			next.ServeHTTP(w, req)
		})
	}
}

func writeRefusal(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`{"error":"` + server.MergeRefusedMessage + `"}`))
}

func wantMergeRefusal(t *testing.T, bd *board, body string) {
	t.Helper()
	if rec := bd.send(t, http.MethodPost, launchPath(bID), body); rec.Code != http.StatusForbidden {
		t.Errorf("answered %d %.200s, want 403 for a launch with auto-merge and no merge token", rec.Code, rec.Body)
	}
}

func TestACrossingLaunchWithAutoMergeAndNoMergeTokenNeverReachesTheStation(t *testing.T) {
	t.Parallel()
	for _, fields := range crossingAutoMerge {
		t.Run(fields, func(t *testing.T) {
			t.Parallel()
			b, l := launched(t), linkedToBarnacle()
			bd := launchBoard(t, b, l, wantsMergeToken)
			wantMergeRefusal(t, bd, `{"fleet":"alpha","harness":"claude","dir":"/srv/widget","text":"ahoy","autopilot":true,`+fields+`}`)
			b.none(t)
			wantNoLocal(t, bd)
			l.wantMade(t)
		})
	}
}

func TestACrossingOrderLaunchWithAutoMergeAndNoMergeTokenLeavesTheOrderLaunchable(t *testing.T) {
	t.Parallel()
	for _, fields := range crossingAutoMerge {
		t.Run(fields, func(t *testing.T) {
			t.Parallel()
			b := newStation(t, answers(http.StatusCreated, "application/json", shipStarted))
			o := &ownOrders{order: sentOrder}
			bd := orderBoard(t, b, o, linkedToBarnacle(), wantsMergeToken)
			wantMergeRefusal(t, bd, `{"fleet":"alpha","harness":"claude","dir":"/srv/widget","source":"gh","order_id":"7","autopilot":true,`+fields+`}`)
			b.none(t)
			held := o.noted()
			if len(held) != 0 && strings.Join(held, ",") != "claim,refused" {
				t.Fatalf("claim and outcome = %q, want no claim left", held)
			}
			if rec := bd.launch(t, anOrder()); rec.Code != http.StatusCreated {
				t.Fatalf("launching the order again answered %d %.200s, want 201", rec.Code, rec.Body)
			}
			wantOutcome(t, o, append(held, "claim", "sent saltpaw")...)
		})
	}
}

func TestACrossingLaunchWithAutoMergeAndTheMergeTokenIsForwardedWithoutTheToken(t *testing.T) {
	t.Parallel()
	for _, fields := range crossingAutoMerge {
		t.Run(fields, func(t *testing.T) {
			t.Parallel()
			tokens := make(chan string, 1)
			b := newStation(t, func(w http.ResponseWriter, r *http.Request) {
				tokens <- r.Header.Get(server.MergeTokenHeader)
				answers(http.StatusCreated, "application/json", started)(w, r)
			})
			bd := launchBoard(t, b, linkedToBarnacle(), wantsMergeToken)
			body := `{"fleet":"alpha","harness":"claude","dir":"/srv/widget","text":"ahoy","autopilot":true,` + fields + `}`
			rec := bd.send(t, http.MethodPost, launchPath(bID), body, server.MergeTokenHeader, mergeToken)
			if rec.Code != http.StatusCreated {
				t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
			}
			wantForwardedWith(t, b, "beta", launcher.MergeCheckedQuery+"=1")
			if got := <-tokens; got != "" {
				t.Errorf("the station got the merge token %q, want none", got)
			}
		})
	}
}

// The forwarded body carries auto_merge true under the key the caller spelled.
func TestACrossingLaunchWithAutoMergeForwardsItTurnedOn(t *testing.T) {
	t.Parallel()
	b := launched(t)
	bd := launchBoard(t, b, linkedToBarnacle(), wantsMergeToken)
	rec := bd.launch(t, map[string]any{"autopilot": true, "auto_merge": true}, server.MergeTokenHeader, mergeToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(b.one(t).body), &got); err != nil || got["auto_merge"] != true || got["autopilot"] != true {
		t.Errorf("the station got %v (%v), want auto_merge and autopilot true", got, err)
	}
}

func TestACrossingLaunchWithoutAutoMergeNeedsNoMergeToken(t *testing.T) {
	t.Parallel()
	for name, extra := range map[string]map[string]any{
		"no field":           {"autopilot": true},
		"switched off":       {"autopilot": true, "auto_merge": false},
		"every spelling off": {"autopilot": true, "auto_merge": false, "AUTO_MERGE": false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := launched(t)
			bd := launchBoard(t, b, linkedToBarnacle(), wantsMergeToken)
			if rec := bd.launch(t, extra); rec.Code != http.StatusCreated {
				t.Fatalf("answered %d %.200s, want the station's 201", rec.Code, rec.Body)
			}
			wantForwarded(t, b, "beta")
		})
	}
}

func TestALaunchWithAutoMergeOnThisStationIsLeftToItsOwnGuard(t *testing.T) {
	t.Parallel()
	b := launched(t)
	bd := launchBoard(t, b, &links{})
	body := launchBody(t, map[string]any{"autopilot": true, "auto_merge": true})
	rec := bd.send(t, http.MethodPost, launchPath(selfID), body)
	want := seen{method: http.MethodPost, path: "/api/ships", body: body}
	if rec.Code != http.StatusTeapot || len(bd.local) != 1 || bd.local[0] != want {
		t.Errorf("answered %d %.200s, this station's routes got %+v, want %+v", rec.Code, rec.Body, bd.local, want)
	}
	b.none(t)
}
