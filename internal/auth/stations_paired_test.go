package auth_test

// The paired stations as the relay reads them: how to call each one, and when the list changes.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
)

func TestPairedStationsSayHowToCallEachStationAndWhenTheListChanges(t *testing.T) {
	var url string
	b := newAdder(t)
	changed := make(chan []auth.PairedStation, 8)
	// Reading the list from the callback is what the relay does, so it must not hold the lock.
	b.a.OnStationsChanged(func() { changed <- b.a.PairedStations() })
	next := func(why string) []auth.PairedStation {
		t.Helper()
		select {
		case got := <-changed:
			return got
		case <-time.After(5 * time.Second):
			t.Fatalf("no change notified after %s", why)
			return nil
		}
	}

	b.wantAdded(b.add(aDNS))
	got := next("pairing")
	if len(got) != 1 || got[0].ID != stationAID || got[0].Name != "Station A" || got[0].Token != fakeTokenFromA || !strings.HasPrefix(got[0].URL, "http://127.0.0.1:") {
		t.Fatalf("after pairing: %+v, want station A with the peer URL and the token it gave", got)
	}
	url = got[0].URL

	var redeemed struct{ Token string }
	if err := json.Unmarshal([]byte(b.other.requests("/api/v1/stations/pair")[0].body), &redeemed); err != nil || redeemed.Token == "" {
		t.Fatalf("the token this station minted for A: %v", err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256Of(redeemed.Token)
	for _, secret := range []string{redeemed.Token, hash.hex, hash.base64} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the list holds the inbound token or its hash: %s", raw)
		}
	}

	// A request an hour later saves the station's last-seen time, which is no change to the list.
	b.clk.advance(2 * time.Hour)
	if rec := b.asStation("GET", "/x", redeemed.Token, alice, aIP); rec.Code != 200 {
		t.Fatalf("a request from station A: %d %s", rec.Code, rec.Body)
	}
	select {
	case <-changed:
		t.Fatal("a change was notified for a last-seen time")
	case <-time.After(200 * time.Millisecond):
	}

	b.other.mu.Lock()
	b.other.pairBody = `{"station":{"id":"` + stationAID + `","name":"Studio"},"token":"fake-token-minted-by-a-again"}`
	b.other.mu.Unlock()
	if rec := b.add(aDNS); rec.Code != 200 {
		t.Fatalf("pair again: %d %s", rec.Code, rec.Body)
	}
	want := auth.PairedStation{ID: stationAID, Name: "Studio", URL: url, Token: "fake-token-minted-by-a-again"}
	if got := next("pairing again"); len(got) != 1 || got[0] != want {
		t.Errorf("after pairing again: %+v, want %+v", got, want)
	}

	if rec := b.local("DELETE", "/api/stations/"+stationAID, ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if got := next("removal"); len(got) != 0 {
		t.Errorf("after removal: %+v, want none", got)
	}
}
