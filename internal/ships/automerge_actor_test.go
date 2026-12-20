// AdmiralBot's own request sets a ship's auto-merge without the merge token, at launch and on a running ship.
package ships

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/launcher"
)

// asAdmiralBot is a request that carries the actor token's fleet and no merge token.
func asAdmiralBot(mux *http.ServeMux, fleet, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(actor.WithFleet(context.Background(), fleet))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestAdmiralBotTurnsAShipsAutoMergeOnAndOffWithoutTheMergeToken(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work", prSeven)
	mux := guardedMux(f.s)

	wantToggled(t, asAdmiralBot(mux, "work", "PUT", "/api/ships/"+session+"/auto-merge", `{"on":true}`), true)
	if !listedAutoMerge(t, mux)[session] || !f.records(t)[0].AutoMerge {
		t.Errorf("after AdmiralBot turned it on: listed %v, record %+v; want both on", listedAutoMerge(t, mux)[session], f.records(t)[0])
	}

	wantToggled(t, asAdmiralBot(mux, "work", "PUT", "/api/ships/"+session+"/auto-merge", `{"on":false}`), false)
	if listedAutoMerge(t, mux)[session] || f.records(t)[0].AutoMerge {
		t.Errorf("after AdmiralBot turned it off the flag is still on")
	}
}

func TestAdmiralBotsSwitchKeepsTheSwitchsRefusals(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	reviewing := f.moorReviewing(t, "Drake", "work", []string{prNine}, prNine)
	mux := guardedMux(f.s)

	rec := asAdmiralBot(mux, "work", "PUT", "/api/ships/"+reviewing+"/auto-merge", `{"on":true}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("AdmiralBot turning on a review-only ship = %d %s, want 409 from the switch", rec.Code, rec.Body)
	}
	if listedAutoMerge(t, mux)[reviewing] {
		t.Errorf("a refused request turned the review ship on")
	}
}

func TestOnlyAdmiralBotsRequestSkipsTheMergeTokenOnTheSwitch(t *testing.T) {
	t.Parallel()
	f := mooredService(t, nil)
	session := f.moor(t, "Nelson", "work", prSeven)
	mux := guardedMux(f.s)

	if rec := serveWithToken(mux, "PUT", "/api/ships/"+session+"/auto-merge", `{"on":true}`, ""); rec.Code != http.StatusForbidden {
		t.Errorf("a request with neither the actor token nor the merge token = %d %s, want 403", rec.Code, rec.Body)
	}
	if listedAutoMerge(t, mux)[session] {
		t.Errorf("the refused request turned the ship on")
	}
}

// launchBody is a launch that would start without auto_merge; the extra fields are spliced in.
func launchBody(t *testing.T, r *wakeRig, extra map[string]any) string {
	t.Helper()
	b := map[string]any{"fleet": "work", "harness": "claude", "dir": r.checkout, "model": "opus",
		"skill": map[string]any{"kind": "none"}, "text": "go", "autopilot": true, "auto_merge": true}
	for k, v := range extra {
		b[k] = v
	}
	out, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestAdmiralBotsLaunchWithAutoMergeNeedsNoMergeToken(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	mux := guardedMux(r.s)

	rec := asAdmiralBot(mux, "work", "POST", "/api/ships", launchBody(t, r, nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("AdmiralBot's launch with auto_merge = %d %s, want 201 without the merge token", rec.Code, rec.Body)
	}
	waitUntil(t, "the launched ship listed with auto_merge true", func() bool {
		_ = r.s.Host.Sync(context.Background())
		for _, on := range listedAutoMerge(t, mux) {
			return on
		}
		return false
	})
}

func TestAutoMergeLaunchRefusesDraftingAndScoutForEveryCaller(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	r.s.StationOf = func(req *http.Request) string { return req.Header.Get("X-Test-Station") }
	mux := guardedMux(r.s)
	for _, k := range []struct {
		kind  string
		extra map[string]any
	}{
		{"drafting", map[string]any{"drafting": true, "skill": map[string]any{"kind": "skill", "name": "wayfinder"}}},
		{"scout", map[string]any{"scout": true}},
	} {
		body := launchBody(t, r, k.extra)
		for name, send := range map[string]func() *httptest.ResponseRecorder{
			"AdmiralBot": func() *httptest.ResponseRecorder { return asAdmiralBot(mux, "work", "POST", "/api/ships", body) },
			"the engineer": func() *httptest.ResponseRecorder {
				return serveWithToken(mux, "POST", "/api/ships", body, "fake-token-merge")
			},
			// marked, so the station branch would admit it were drafting and scout not refused first
			"a station's checked launch": func() *httptest.ResponseRecorder {
				return serveAs(mux, "station-b", "POST", "/api/ships?"+launcher.MergeCheckedQuery+"=1", body, "")
			},
			"a station's fleet launch": func() *httptest.ResponseRecorder {
				return serveAs(mux, "station-b", "POST", "/api/ships?"+launcher.FleetLaunchQuery+"=1", body, "")
			},
		} {
			rec := send()
			// the message names auto_merge, so an unrelated 400 of the drafting or scout rules can't pass
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "auto_merge") || !strings.Contains(rec.Body.String(), k.kind) {
				t.Errorf("%s launching a %s ship with auto_merge = %d %s, want 400 saying auto_merge does not go with a %s ship", name, k.kind, rec.Code, rec.Body, k.kind)
			}
		}
	}
	if got := listedAutoMerge(t, mux); len(got) != 0 {
		t.Errorf("ships after the refused launches = %v, want none", got)
	}
}
