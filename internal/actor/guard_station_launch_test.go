package actor_test

// AdmiralBot may read the paired stations and launch a ship on one, for its own fleet alone.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
)

const stationLaunch = "/api/stations/s-2/ships"

func TestAnActorsOnlyStationRoutesAreTheReadAndTheLaunchForItsOwnFleet(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		for _, c := range []struct{ method, path, body string }{
			{"GET", "/stations", ""},
			{"POST", "/stations/s-2/ships", `{"fleet":"work","harness":"claude"}`},
			{"POST", "/stations/s-2/ships", `{"fleet":"work","link":false,"station_fleet":""}`},
			{"POST", "/stations/s-2/ships", `{"fleet":"work","source":"w-src","order_id":"7"}`},
		} {
			r := newRig(t)
			if rec := r.do(c.method, prefix+c.path, c.body, "tok-work", local); rec.Code != http.StatusOK || r.reached != 1 || !r.acting || r.fleet != "work" {
				t.Errorf("%s %s%s %s: code %d %s, reached %d; want AdmiralBot let through for work", c.method, prefix, c.path, c.body, rec.Code, rec.Body, r.reached)
			}
		}
		for _, c := range []struct{ method, path string }{
			{"POST", "/stations"},
			{"PATCH", "/stations/s-2"},
			{"DELETE", "/stations/s-2"},
			{"POST", "/stations/leave"},
			{"POST", "/stations/links"},
			{"PATCH", "/stations/links/l-1"},
			{"DELETE", "/stations/links/l-1"},
		} {
			r := newRig(t)
			if rec := r.do(c.method, prefix+c.path, `{"fleet":"work"}`, "tok-work", local); rec.Code != http.StatusForbidden || r.reached != 0 {
				t.Errorf("%s %s%s: code %d, reached %d; want 403 and nothing reached", c.method, prefix, c.path, rec.Code, r.reached)
			}
		}
	}
}

func TestAnActorsLaunchOnAStationIsFencedToItsFleetAndMakesNoLink(t *testing.T) {
	const noLink = "AdmiralBot can't link fleets or choose another station's fleet"
	for _, c := range []struct{ body, want string }{
		{`{"fleet":"personal"}`, "must name fleet work"},
		{`{"FLEET":"personal"}`, "must name fleet work"},
		{`{"fleet":"work","FLEET":"personal"}`, "must name fleet work"},
		{`{"fleet":"work","source":"p-src","order_id":"7"}`, "source p-src is in fleet personal, not work"},
		{`{"fleet":"work","link":false,"LINK":true}`, noLink},
		{`{"fleet":"work","link":true}`, noLink},
		{`{"fleet":"work","LINK":true}`, noLink},
		{`{"fleet":"work","Link":true}`, noLink},
		{`{"fleet":"work","station_fleet":"beta"}`, noLink},
		{`{"fleet":"work","STATION_FLEET":"beta"}`, noLink},
		{`{"fleet":"work","Station_Fleet":"beta"}`, noLink},
	} {
		r := newRig(t)
		rec := r.do("POST", stationLaunch, c.body, "tok-work", local)
		if rec.Code != http.StatusForbidden || r.reached != 0 || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("POST %s %s: code %d %s, reached %d; want 403 saying %q", stationLaunch, c.body, rec.Code, rec.Body, r.reached, c.want)
		}
	}
}

func TestAnActorCannotLaunchOnAStationWhileItsTurnCantAct(t *testing.T) {
	r := newRig(t)
	r.g.TurnCantAct = func(string) (bool, actor.ShipRef) { return true, actor.ShipRef{} }
	rec := r.do("POST", stationLaunch, `{"fleet":"work"}`, "tok-work", local)
	if rec.Code != http.StatusForbidden || r.reached != 0 || !strings.Contains(rec.Body.String(), "can only read and talk") {
		t.Errorf("code %d %s, reached %d; want 403 saying the turn can only read and talk", rec.Code, rec.Body, r.reached)
	}
}
