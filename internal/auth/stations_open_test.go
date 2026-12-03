package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// What opens to a caller with no token for station pairing, and what stays shut.

const (
	stationBID        = "0123456789abcdef0123456789abcdef"
	fakeTokenStationB = "fake-token-station-b"
)

// stationPair sends the other station's redeem from r's route.
func (g *rig) stationPair(r req, code, peerToken string) *httptest.ResponseRecorder {
	g.t.Helper()
	body, _ := json.Marshal(map[string]any{"code": code, "station": map[string]string{"id": stationBID, "name": "Station B"}, "token": peerToken})
	r.method, r.target, r.body = "POST", "/api/v1/stations/pair", string(body)
	hdr := map[string]string{"Content-Type": "application/json"}
	for k, v := range r.hdr {
		hdr[k] = v
	}
	r.hdr = hdr
	return g.do(r)
}

func errorText(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct{ Error string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Errorf("not a JSON error: %d %s", rec.Code, rec.Body)
	}
	return out.Error
}

func TestVersionNeedsNoTokenFromAnAllowedTailnetLoginOnly(t *testing.T) {
	g := newRig(t)
	g.allow(alice)
	at := func(r req, method, target, token string) int {
		r.method, r.target = method, target
		if token != "" {
			if r.hdr == nil {
				r.hdr = map[string]string{}
			}
			r.hdr["Authorization"] = "Bearer " + token
		}
		return g.do(r).Code
	}
	revoked := g.pairTail(alice)
	if rec := g.local("DELETE", "/api/devices", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("sign out all devices: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/version", "/api/v1/version"} {
		if c := at(tailReq(alice), "GET", path, ""); c != 200 {
			t.Errorf("GET %s, allowed login, no token: %d, want 200", path, c)
		}
		for name, token := range map[string]string{"an unknown token": "fake-token-unknown", "a revoked token": revoked} {
			if c := at(tailReq(alice), "GET", path, token); c != 401 {
				t.Errorf("GET %s with %s: %d, want 401", path, name, c)
			}
		}
		noLogin := proxiedNoLogin("")
		delete(noLogin.hdr, "Authorization")
		for name, r := range map[string]req{"the LAN": lanReq(nil), "a login not on the list": tailReq(bob), "a proxy with no login": noLogin} {
			if c := at(r, "GET", path, ""); c != 401 {
				t.Errorf("GET %s from %s, no token: %d, want 401", path, name, c)
			}
		}
	}
	for _, other := range [][2]string{{"POST", "/api/version"}, {"GET", "/api/versions"}, {"GET", "/api/version/x"}, {"GET", "/api/v1/ships"}, {"GET", "/api/stations"}, {"GET", "/api/v1/stations"}} {
		if c := at(tailReq(alice), other[0], other[1], ""); c != 401 {
			t.Errorf("%s %s, allowed login, no token: %d, want 401", other[0], other[1], c)
		}
	}
	g.setMode(false)
	if c := at(tailReq(alice), "GET", "/api/version", ""); c != 401 {
		t.Errorf("GET /api/version with the mode off: %d, want 401", c)
	}
}

func TestStationPairWithoutTailscaleSaysWhyAndKeepsTheCode(t *testing.T) {
	cases := []struct {
		name string
		mode bool
		from req
	}{
		{"a LAN-mode Admiral, asked over the LAN", false, lanReq(nil)},
		{"asked over the LAN with the mode on", true, lanReq(nil)},
		{"a LAN-mode Admiral, asked through a serve", false, tailReq(alice)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newRig(t)
			g.allow(alice)
			g.setMode(c.mode)
			code := g.mint()
			rec := g.stationPair(c.from, code, fakeTokenStationB)
			if rec.Code < 400 || rec.Code > 499 || rec.Code == 404 {
				t.Errorf("status %d %s, want a 4xx that carries the reason", rec.Code, rec.Body)
			}
			if why := errorText(t, rec); !strings.Contains(strings.ToLower(why), "only over tailscale") {
				t.Errorf("reason %q, want it to say stations pair only over Tailscale", why)
			}
			if rec, _ := g.redeem(lanReq(nil), code, ""); rec.Code != 200 {
				t.Errorf("the refusal spent the code: redeeming it answered %d %s", rec.Code, rec.Body)
			}
			// Only the versioned path opens.
			unversioned := c.from
			unversioned.method, unversioned.target = "POST", "/api/stations/pair"
			if rec := g.do(unversioned); rec.Code != 401 {
				t.Errorf("unversioned station pair: %d, want 401", rec.Code)
			}
		})
	}
}
