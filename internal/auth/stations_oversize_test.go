package auth_test

import (
	"net/http"
	"strings"
	"testing"
)

// plant has b send a set that fits a change as sent and not once encoded again.
func (g *group) plant(token, epoch, kind, payload string) {
	g.t.Helper()
	status, out := g.as("b", "a", token, "POST", "/api/v1/stations/changes",
		`{"epoch":"`+epoch+`","seq":1,"kind":"`+kind+`","payload":`+payload+`}`)
	if status != http.StatusNoContent {
		g.t.Fatalf("b sends a %s set: %d %s, want 204", kind, status, out)
	}
}

func oversizedLinks(version string) string {
	big := strings.Repeat("<", 300_000)
	return `{"version":` + version + `,"station":"` + id("b") + `","links":[` +
		`{"id":"one","fleets":[{"station":"` + id("a") + `","fleet":"home"},{"station":"` + id("b") + `","fleet":"home"}]},` +
		`{"id":"two","fleets":[{"station":"` + id("a") + `","fleet":"` + big + `"},{"station":"` + id("c") + `","fleet":"x"}]}]}`
}

func TestStationGroupALinkSetTooLargeToPassOnIsNotStored(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")

	g.plant(g.token("b", "a"), "evil", "station-links", oversizedLinks("1000"))

	g.wantLinks("after the oversized set", []string{"a"})
}

func TestStationGroupAPlantedLinkSetCannotHoldOffARemoval(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.plant(g.token("b", "a"), "evil", "station-links", oversizedLinks("1000"))

	g.remove("a", "b")

	g.wantListed("a", "after removing b", "c")
}
