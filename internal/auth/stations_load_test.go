// The relay of another station's load figures, and the capability it needs.
package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
)

const loadBody = `{"cpuPercent":23.4,"ramPercent":67.4,"memoryPressure":1,"ssdPercent":82.4,"load":[6.2,5.8,5.1],"cores":16}`

func (p *statusRig) relay() *httptest.ResponseRecorder {
	return p.local("GET", "/api/stations/"+stationBID+"/load", "")
}

func peerLoads(status int, body string) func(*fakePeer) {
	return func(f *fakePeer) { f.loadStatus, f.load = status, body }
}

// wantReason checks a refusal's status and that it says why.
func wantReason(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	var got struct{ Error string }
	if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Error == "" {
		t.Errorf("%d %s, want %d with a reason", rec.Code, rec.Body, status)
	}
}

func wantFigures(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	var got, wanted map[string]any
	if err := json.Unmarshal([]byte(want), &wanted); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s, want 200 %s", rec.Code, rec.Body, want)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(wanted)
	if string(a) != string(b) {
		t.Errorf("figures %s, want %s", a, b)
	}
}

func TestRelayAnswersAnotherStationsFigures(t *testing.T) {
	p := newStatusRig(t)
	p.peer.change(peerLoads(200, strings.TrimSuffix(loadBody, "}")+`,"extra":"unasked"}`))
	wantFigures(t, p.relay(), loadBody)
	got := p.peer.requests()
	if len(got) != 2 || got[0].path != "/api/version" || got[1].path != "/api/v1/station/load" {
		t.Fatalf("asked B %+v, want its version and then its load", got)
	}
	for _, r := range got {
		if r.method != "GET" || r.authorization != "Bearer "+fakeTokenStationB {
			t.Errorf("%s %s sent %q, want the token B minted", r.method, r.path, r.authorization)
		}
	}
}

func TestRelayDropsWhatAStationCannotMean(t *testing.T) {
	const rest = `"ramPercent":50,"cores":8`
	for _, c := range []struct{ name, sent, want string }{
		{"percents over 100", `{"cpuPercent":101,"ssdPercent":100.5,` + rest + `}`, `{` + rest + `}`},
		{"percents under 0", `{"cpuPercent":-1,"ssdPercent":-0.5,` + rest + `}`, `{` + rest + `}`},
		{"the ends of the range", `{"cpuPercent":0,"ssdPercent":100,` + rest + `}`, `{"cpuPercent":0,"ssdPercent":100,` + rest + `}`},
		{"a number too large to hold", `{"cpuPercent":1e999,` + rest + `}`, `{` + rest + `}`},
		{"RAM over 100", `{"ramPercent":250,"cores":8}`, `{"cores":8}`},
		{"an unknown pressure level", `{"memoryPressure":3,` + rest + `}`, `{` + rest + `}`},
		{"the highest pressure level", `{"memoryPressure":4,` + rest + `}`, `{"memoryPressure":4,` + rest + `}`},
		{"a negative load", `{"load":[1,-1,1],` + rest + `}`, `{` + rest + `}`},
		{"a load no machine has", `{"load":[1e308,0,0],` + rest + `}`, `{` + rest + `}`},
		{"two load values", `{"load":[1,1],` + rest + `}`, `{` + rest + `}`},
		{"four load values", `{"load":[1,1,1,1],` + rest + `}`, `{` + rest + `}`},
		{"no cores", `{"ramPercent":50,"cores":0}`, `{"ramPercent":50}`},
		{"too many cores", `{"ramPercent":50,"cores":4097}`, `{"ramPercent":50}`},
		{"the most cores", `{"cores":4096}`, `{"cores":4096}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newStatusRig(t)
			p.peer.change(peerLoads(200, c.sent))
			wantFigures(t, p.relay(), c.want)
		})
	}
}

func TestRelayAnswers502WhenTheStationFails(t *testing.T) {
	for name, fail := range map[string]func(*statusRig){
		"unreachable":     func(p *statusRig) { p.srv.Close() },
		"an error status": func(p *statusRig) { p.peer.change(peerLoads(500, loadBody)) },
		"garbage":         func(p *statusRig) { p.peer.change(peerLoads(200, "<html>nope")) },
		"no shared API version": func(p *statusRig) {
			p.peer.change(func(f *fakePeer) {
				f.version = map[string]any{"version": "0.50.0", "api_versions": []int{2}, "capabilities": []string{"station-load"}}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newStatusRig(t)
			p.peer.change(peerLoads(200, loadBody))
			fail(p)
			wantReason(t, p.relay(), http.StatusBadGateway)
		})
	}
}

func TestRelayGivesUpOnASilentStation(t *testing.T) {
	p := newStatusRig(t, auth.WithStatusDeadline(200*time.Millisecond))
	// Only the caller giving up ends the hold; go test -timeout guards a relay that never does.
	p.peer.change(func(f *fakePeer) {
		f.hold = func(r *http.Request) { <-r.Context().Done() }
	})
	start := time.Now()
	rec := p.relay()
	// 2.5 s is the default deadline, which the injected one replaces.
	if took := time.Since(start); took >= 2500*time.Millisecond {
		t.Errorf("relaying took %s, want the injected deadline to end it", took)
	}
	wantReason(t, rec, http.StatusBadGateway)
}

func TestRelayAnswers501ForAStationWithoutTheLoadCapability(t *testing.T) {
	p := newStatusRig(t)
	p.peer.change(func(f *fakePeer) {
		f.version = map[string]any{"version": "0.9.0", "api_versions": []int{1}, "capabilities": []string{"stations", "station-status"}}
	})
	rec := p.relay()
	wantReason(t, rec, http.StatusNotImplemented)
	var got struct{ Missing []string }
	if json.Unmarshal(rec.Body.Bytes(), &got) != nil || !slices.Equal(got.Missing, []string{"station-load"}) {
		t.Errorf("%s, want missing [station-load]", rec.Body)
	}
	if asked := p.peer.requests(); len(asked) != 1 || asked[0].path != "/api/version" {
		t.Errorf("asked it %+v, want only its version", asked)
	}
}

func TestRelayIsOnlyForAPairedStation(t *testing.T) {
	p := newStatusRig(t)
	for name, id := range map[string]string{"an unknown id": strings.Repeat("d", 32), "this Mac": stationAID} {
		t.Run(name, func(t *testing.T) {
			wantReason(t, p.local("GET", "/api/stations/"+id+"/load", ""), http.StatusNotFound)
		})
	}
	if asked := p.peer.requests(); len(asked) != 0 {
		t.Errorf("asked B %+v, want nothing", asked)
	}
}

func TestRelayAnswers503ForAStationWithNoTokenYet(t *testing.T) {
	peer := newFakePeer()
	srv := httptest.NewServer(peer)
	t.Cleanup(srv.Close)
	home := t.TempDir()
	writeIdentity(t, home, `{"id":"`+stationAID+`","name":"Station A"}`)
	// A group join records a member before the member's token arrives.
	record := `{"stations":[{"id":"` + stationBID + `","name":"Station B","login":"` + alice + `","nodeId":"` + nodeB.StableID + `","nodeName":"` + nodeB.Name + `","tokenHash":"unused","peerToken":""}]}`
	if err := os.WriteFile(filepath.Join(home, "stations.json"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	g := openStatus(t, home, &clock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}, &tailnet{}, func(string) string { return srv.URL })
	// Proves the seeded record loaded, so a 404 below cannot be the setup's fault.
	if l := listStatus(g); len(l.Stations) != 1 || l.Stations[0].ID != stationBID || l.Stations[0].Online {
		t.Fatalf("stations %+v, want B listed and offline", l.Stations)
	}
	wantReason(t, g.local("GET", "/api/stations/"+stationBID+"/load", ""), http.StatusServiceUnavailable)
	if asked := peer.requests(); len(asked) != 0 {
		t.Errorf("asked it %+v, want nothing before it has a token", asked)
	}
}

func TestStationListNamesEveryCapabilityAStationLacks(t *testing.T) {
	for _, c := range []struct {
		name    string
		mine    []string // what this station advertises
		caps    []string // what the peer's version lists
		missing []string
		ships   int
	}{
		{"the load and the fleet relay", advertised, []string{"stations", "station-status", "bridge"}, []string{"station-load", "fleet-relay"}, 3},
		{"only the fleet relay", advertised, []string{"stations", "station-status", "station-load", "bridge"}, []string{"fleet-relay"}, 3},
		{"a capability only this station's build advertises", advertised, []string{"stations", "station-status", "station-load", "fleet-relay"}, []string{"bridge"}, 3},
		{"the load, though this station does not advertise it", []string{"stations", "station-status"}, []string{"stations", "station-status"}, []string{"station-load", "fleet-relay"}, 3},
		{"nothing the peer has beyond this station's build", []string{"stations", "station-status"}, []string{"stations", "station-status", "station-load", "fleet-relay", "bridge"}, []string{}, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newStatusRig(t, auth.WithCapabilities(c.mine))
			p.peer.change(func(f *fakePeer) {
				f.version = map[string]any{"version": "0.42.0", "api_versions": []int{1}, "capabilities": c.caps}
			})
			got := p.b()
			if !got.Online || got.Ships != c.ships || !slices.Equal(got.Missing, c.missing) {
				t.Errorf("online %t ships %d missing %v; want online with %d ships missing %v", got.Online, got.Ships, got.Missing, c.ships, c.missing)
			}
		})
	}
}
