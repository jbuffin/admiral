package auth_test

// What a launch on another station asks of the links: which fleet a link names there, and making one.

import (
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
)

func authRef(k, fleet string) auth.FleetRef {
	r := ref(k, fleet)
	return auth.FleetRef{Station: r.Station, Fleet: r.Fleet}
}

func TestLinkedFleetNamesTheFleetALinkHoldsOnAnotherStation(t *testing.T) {
	g := namedGroup(t)
	g.link("a", ref("a", "work"), ref("b", "home"))
	whole := []auth.FleetRef{authRef("a", "work"), authRef("b", "home")}
	a, b, c := g.members["a"].id, g.members["b"].id, g.members["c"].id

	for name, q := range map[string]struct {
		station, fleet, other string
		member                string
		linked                bool
	}{
		"a member there":      {a, "work", b, "home", true},
		"no member there":     {a, "work", c, "", true},
		"fleet in no link":    {a, "home", b, "", false},
		"same key, elsewhere": {c, "work", b, "", false},
	} {
		member, link, linked := g.auth("a").LinkedFleet(q.station, q.fleet, q.other)
		var want []auth.FleetRef
		if q.linked {
			want = whole
		}
		if member != q.member || linked != q.linked || !slices.Equal(link, want) {
			t.Errorf("%s: LinkedFleet = %q, %v, %v, want %q, %v, %v", name, member, link, linked, q.member, want, q.linked)
		}
	}
}

func TestALinkMadeForALaunchReachesEveryMember(t *testing.T) {
	g := namedGroup(t)
	fleets := []auth.FleetRef{authRef("a", "work"), authRef("b", "work")}
	if status, why := g.auth("a").CheckLink(fleets); why != "" {
		t.Fatalf("CheckLink refused a new link: %d %s", status, why)
	}
	id, status, why := g.auth("a").MakeLink(fleets)
	if why != "" || id == "" {
		t.Fatalf("MakeLink = %q, %d, %q, want an id and no refusal", id, status, why)
	}
	for _, k := range everyone {
		g.deliver(k)
	}
	g.wantLinks("after the launch's link", everyone, []fleetRef{ref("a", "work"), ref("b", "work")})
}

func TestALinkForALaunchIsRefusedAsAHandMadeOneIs(t *testing.T) {
	g := namedGroup(t)
	g.link("a", ref("a", "work"), ref("b", "work"))
	taken := []fleetRef{ref("a", "home"), ref("b", "work")}
	byHand := g.local("a", "POST", linksPath, linkBody(t, taken))
	wantRefused(t, byHand, 409)
	fleets := []auth.FleetRef{authRef("a", "home"), authRef("b", "work")}

	if status, why := g.auth("a").CheckLink(fleets); status != byHand.Code || why != errorText(t, byHand) {
		t.Errorf("CheckLink = %d %q, want %d %q", status, why, byHand.Code, errorText(t, byHand))
	}
	if _, status, why := g.auth("a").MakeLink(fleets); status != byHand.Code || why != errorText(t, byHand) {
		t.Errorf("MakeLink = %d %q, want %d %q", status, why, byHand.Code, errorText(t, byHand))
	}
	g.wantLinks("after the refusals", []string{"a"}, []fleetRef{ref("a", "work"), ref("b", "work")})
}
