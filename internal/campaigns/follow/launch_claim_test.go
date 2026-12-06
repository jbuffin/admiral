package follow

// A child launch refused for a held issue says who holds it.

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestACampaignChildRefusedForAnotherStationsClaimSaysWhoHoldsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	// Decoded rather than written as a literal so that a field Error lacks fails this test, not the package's build.
	refusal := &launcher.Error{}
	if err := json.Unmarshal([]byte(`{"Status":409,"Msg":"this issue already has a ship (dory on Studio Mac)","Cause":"issue_held",`+
		`"HeldBy":"dory","HeldStation":"Studio Mac","HeldStationID":"22222222222222222222222222222222"}`), refusal); err != nil {
		t.Fatal(err)
	}
	r.svc.Launch = func(context.Context, launcher.Request) (ships.Ship, *launcher.Error) { return ships.Ship{}, refusal }
	c := r.follow(rootURL)
	code, body := r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/tmp/widgets"})
	var got map[string]string
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != http.StatusConflict {
		t.Fatalf("launch = %d %s, want a 409 JSON body", code, body)
	}
	want := map[string]string{"error": "this issue already has a ship (dory on Studio Mac)", "cause": "issue_held", "held_by": "dory",
		"held_station": "Studio Mac", "held_station_id": "22222222222222222222222222222222"}
	if !maps.Equal(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
}
