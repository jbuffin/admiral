package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/push/pushtest"
)

func TestANeedsYouOnOneStationPushesToADeviceSubscribedOnlyAtTheOther(t *testing.T) {
	t.Parallel()
	svc := pushtest.NewService(t)
	wa := newWorld(t)
	roots := filepath.Join(wa.root, "push-roots.pem")
	if err := os.WriteFile(roots, svc.CertPEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	trust := func(*station, tailnetNode) []string { return []string{"ADMIRAL_PUSH_TEST_ROOTS=" + roots} }
	// Station B launches nothing, so it needs no world.
	if err := os.WriteFile(wa.cue, []byte("hook working\nwait go\n"+pushingCue+"\nwait never\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, b := startStations(t, stationSpec{world: wa, env: trust}, stationSpec{env: trust})
	wa.in, wa.home = &fleetInst{instance: a.instance}, a.Home
	idA, _ := pairStations(t, a, b)

	rig := &pushRig{t: t, w: wa, svc: svc, tokens: map[string]string{}, subs: map[string]*pushtest.Subscriber{}}
	subscribe := func(s *station, device string) {
		t.Helper()
		sub := pushtest.NewSubscriber(t)
		rig.subs["/"+device] = sub
		var body map[string]any
		if err := json.Unmarshal([]byte(sub.JSON(svc.Endpoint("/"+device))), &body); err != nil {
			t.Fatal(err)
		}
		if code, out := rig.put(s.LocalURL, "", http.MethodPut, "/api/v1/push/subscription", body); code/100 != 2 {
			t.Fatalf("subscribe %s: %d %s", device, code, out)
		}
	}
	subscribe(a, "on-a")
	subscribe(b, "on-b")

	ws, _, err := wsDialAt(t, b.LocalURL, "/ws/v1", "", nil, "")
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	ws.SetReadLimit(-1)
	ships := []shipJSON{wa.launchIn("w", "claude", "one"), wa.launchIn("w", "claude", "two")}
	// Pushes are not queued, so B has to be listening to A before anything needs you.
	socketShips(t, ws, "B listing A's ships", []string{idA + "/" + ships[0].Session, idA + "/" + ships[1].Session}, nil)
	// No page stays open while the pushes are made.
	if err := ws.CloseNow(); err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{}
	for _, s := range ships {
		want["/on-a "+s.Session] = true
		want["/on-b "+s.Session] = true
	}
	// One ship at a time: an echo of the first push would be among those collected for the second.
	for _, s := range ships {
		wa.release(s.Session, "go")
		for _, p := range rig.collect(2) {
			key := p.path + " " + p.payload["session"].(string)
			if !want[key] || p.payload["session"] != s.Session {
				t.Errorf("unexpected or repeated push %s: %v", key, p.payload)
			}
			delete(want, key)
			station, _ := p.payload["station"].(string)
			tag, _ := p.payload["tag"].(string)
			if p.path == "/on-b" && (station != idA || len(tag) <= len(idA) || tag[:len(idA)+1] != idA+":") {
				t.Errorf("B's push names station %q tag %q, want station A's", station, tag)
			}
			if p.path == "/on-a" && station != "" {
				t.Errorf("A's own push names station %q, want none", station)
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("pushes never made: %v", want)
	}
}
