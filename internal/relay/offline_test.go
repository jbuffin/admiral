package relay_test

// How this Admiral notices a station that stops answering, and starts over once it answers again.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/server"
)

func TestAStationThatStopsAnsweringIsNoticedAndItsShipsKept(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(shipsFrame(aID+"/saltpaw")))
		// Never reading, so no ping is answered: a Mac gone to sleep.
		<-release
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, URL: srv.URL, Token: "fake-token-call-a"})
	d := newDelays()
	run := start(t, stations, func(r *relay.Relay) { r.After, r.PingEvery = d.after, 50*time.Millisecond })

	recv(t, run.ctx, d.asked, "a reconnect delay")
	// The relay asks for the delay only once it is done with the dropped connection.
	if got, want := held(t, run.r), []string{aID + "/saltpaw"}; !slices.Equal(got, want) {
		t.Errorf("holding %q after the drop, want %q kept", got, want)
	}
}

func TestTheBackoffStartsOverAfterAStationGivesAList(t *testing.T) {
	t.Parallel()
	var dials atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			http.NotFound(w, r)
			return
		}
		if dials.Add(1) != 3 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(shipsFrame(aID+"/saltpaw")))
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}))
	t.Cleanup(srv.Close)
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, URL: srv.URL, Token: "fake-token-call-a"})
	d := newDelays()
	run := start(t, stations, func(r *relay.Relay) { r.After = d.after })

	var got []time.Duration
	for len(got) < 3 {
		got = append(got, recv(t, run.ctx, d.asked, "a reconnect delay"))
		select {
		case d.fire <- time.Time{}:
		case <-run.ctx.Done():
			t.Fatal("nothing waited on the delay")
		}
	}
	if got[1] != 2*got[0] || got[2] != got[0] {
		t.Errorf("delays %v, want the third to start over", got)
	}
}

func TestAShipCannotPassItselfOffWithADifferentlyCasedStationKey(t *testing.T) {
	t.Parallel()
	forged := `{"station":"` + selfID + `","Station":"` + aID + `","session":"forged"}`
	f := newFakeStation(t, func(int) []string {
		return []string{`{"type":"ships","ships":[` + forged + `,{"station":"` + aID + `","session":"saltpaw"}]}`}
	})
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(aID + "/saltpaw")
}

func TestAShipCannotNameALaunchingFleetWithADifferentlyCasedKey(t *testing.T) {
	t.Parallel()
	const crossed = `{"station":"` + aID + `","session":"saltpaw","launching_station":"` + selfID + `","launching_fleet":"alpha","Launching_Fleet":"forged","LAUNCHING_STATION":"` + aID + `"}`
	f := newFakeStation(t, func(int) []string { return []string{`{"type":"ships","ships":[` + crossed + `]}`} })
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(aID + "/saltpaw")
	var got map[string]any
	if err := json.Unmarshal(run.r.Ships()[0], &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Launching_Fleet", "LAUNCHING_STATION"} {
		if _, ok := got[key]; ok {
			t.Errorf("the relayed ship kept %q, want only the exact launching keys", key)
		}
	}
	if got["launching_fleet"] != "alpha" || got["launching_station"] != selfID {
		t.Errorf("launching = %v / %v, want alpha / %s", got["launching_station"], got["launching_fleet"], selfID)
	}
}

func TestAForwardToASilentStationTimesOut(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, URL: srv.URL, Token: "fake-token-call-a"})
	h := (&server.Server{Hub: server.NewHub(), Modules: []server.Module{
		&relay.Relay{Self: selfID, Stations: stations, Timeout: 50 * time.Millisecond}}}).Handler()
	rec := httptest.NewRecorder()
	// The request has no deadline of its own, so only the relay's Timeout can end it.
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, positionPath(aID), strings.NewReader(position)))
	}()
	select {
	case <-answered:
	case <-testCtx(t).Done():
		t.Fatal("the forward never gave up")
	}
	if rec.Code != http.StatusGatewayTimeout {
		t.Errorf("answered %d %s, want 504", rec.Code, rec.Body)
	}
}

func TestAKeptShipIsNotGrownByEscapingIt(t *testing.T) {
	t.Parallel()
	ship := `{"session":"saltpaw","station":"` + aID + `","title":"<>&"}`
	f := newFakeStation(t, func(int) []string { return []string{`{"type":"ships","ships":[` + ship + `]}`} })
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	run := start(t, stations, nil)
	run.waitHeld(aID + "/saltpaw")
	if got := string(run.r.Ships()[0]); got != ship {
		t.Errorf("kept %s, want %s", got, ship)
	}
}
