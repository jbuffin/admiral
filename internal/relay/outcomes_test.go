package relay_test

// A fleet's promise on a crossed ship reads that ship's outcome records from the station it runs on.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
)

func outcomesRelay(stationURL string) *relay.Relay {
	stations := &paired{}
	stations.set(auth.PairedStation{ID: aID, Name: "Station", URL: stationURL, Token: "fake-token-call-a"})
	return &relay.Relay{Self: selfID, Stations: stations}
}

func TestACrossedShipsOutcomesAreAskedOfItsStationWithThisStationsToken(t *testing.T) {
	t.Parallel()
	p := newPeer(t, http.StatusOK, `{"outcomes":[{"ship":"far gull","event":"launched"},{"ship":"far gull","event":"ended"}]}`)
	got, err := outcomesRelay(p.url).Outcomes(context.Background(), aID, "far gull")
	if err != nil {
		t.Fatalf("Outcomes = %v", err)
	}
	if len(got) != 2 || !strings.Contains(string(got[1]), `"ended"`) {
		t.Errorf("Outcomes = %s, want the station's two records in order", got)
	}
	calls := p.got()
	if len(calls) != 1 {
		t.Fatalf("the station got %d calls, want 1", len(calls))
	}
	c := calls[0]
	if c.method != "GET" || c.path != "/api/outcomes" || c.query != "limit=1000&ship=far+gull" || c.authorization != "Bearer fake-token-call-a" {
		t.Errorf("the station got %s %s?%s with %q, want GET /api/v1/outcomes?limit=1000&ship=far+gull with this station's token", c.method, c.path, c.query, c.authorization)
	}
}

func TestAStationsRefusalOrAnUnknownStationGivesNoOutcomes(t *testing.T) {
	t.Parallel()
	refusing := newPeer(t, http.StatusForbidden, `{"error":"no"}`)
	if got, err := outcomesRelay(refusing.url).Outcomes(context.Background(), aID, "saltpaw"); err == nil {
		t.Errorf("a 403 answered %s and no error, want an error", got)
	}
	if got, err := outcomesRelay(refusing.url).Outcomes(context.Background(), bID, "saltpaw"); err == nil {
		t.Errorf("an unpaired station answered %s and no error, want an error", got)
	}
}
