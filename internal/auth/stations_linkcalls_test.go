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

func TestALaunchAddsAStationsFleetToTheLinkThatAHandMadeLinkCannot(t *testing.T) {
	g := namedGroup(t)
	id := g.link("a", ref("a", "work"), ref("b", "work"))
	byHand := g.local("a", "POST", linksPath, linkBody(t, []fleetRef{ref("a", "work"), ref("c", "work")}))
	wantRefused(t, byHand, 409)
	g.wantLinks("after the hand-made link was refused", []string{"a"}, []fleetRef{ref("a", "work"), ref("b", "work")})

	fleets := []auth.FleetRef{authRef("a", "work"), authRef("c", "work")}
	if status, why := g.auth("a").CheckLink(fleets); why != "" {
		t.Fatalf("CheckLink refused the addition: %d %s", status, why)
	}
	got, status, why := g.auth("a").MakeLink(fleets)
	if why != "" || got != id {
		t.Fatalf("MakeLink = %q, %d, %q, want the held link's id %q", got, status, why, id)
	}
	for _, k := range everyone {
		g.deliver(k)
	}
	g.wantLinks("after the addition", everyone, []fleetRef{ref("a", "work"), ref("b", "work"), ref("c", "work")})
}

func TestAddingAFleetTheLinkAlreadyHoldsChangesNothing(t *testing.T) {
	g := namedGroup(t)
	id := g.link("a", ref("a", "work"), ref("b", "work"))
	for _, k := range everyone {
		g.deliver(k)
	}
	sent := len(g.received("b"))

	got, status, why := g.auth("a").MakeLink([]auth.FleetRef{authRef("a", "work"), authRef("b", "work")})
	if why != "" || got != id {
		t.Errorf("MakeLink = %q, %d, %q, want the held link's id %q", got, status, why, id)
	}
	g.deliver("a")
	if n := len(g.received("b")); n != sent {
		t.Errorf("b was sent %d more changes, want none", n-sent)
	}
}

// The link may have changed between the check before the launch and the ship starting.
func TestAFleetIsAddedOnlyWhereTheLinkStillHasRoomForIt(t *testing.T) {
	held := []fleetRef{ref("a", "work"), ref("b", "work")}
	for name, c := range map[string]struct {
		links [][]fleetRef
		add   string
		why   string // empty for any reason
	}{
		"another fleet of that station got there first": {[][]fleetRef{append(slices.Clone(held), ref("c", "home"))}, "work", ""},
		"the fleet joined a different link":             {[][]fleetRef{held, {ref("b", "home"), ref("c", "home")}}, "home", "fleet home is already in another link"},
	} {
		t.Run(name, func(t *testing.T) {
			g := namedGroup(t)
			for _, l := range c.links {
				g.link("a", l...)
			}
			fleets := []auth.FleetRef{authRef("a", "work"), authRef("c", c.add)}
			_, status, why := g.auth("a").MakeLink(fleets)
			if status != 409 || why == "" || c.why != "" && why != c.why {
				t.Errorf("MakeLink = %d %q, want 409 %q", status, why, c.why)
			}
			g.wantLinks("after the refusal", []string{"a"}, c.links...)
		})
	}
}

func TestALinkDeletedSinceItsCheckIsMadeAfresh(t *testing.T) {
	g := namedGroup(t)
	id := g.link("a", ref("a", "work"), ref("b", "work"))
	g.unlink("a", id)
	if _, status, why := g.auth("a").MakeLink([]auth.FleetRef{authRef("a", "work"), authRef("c", "work")}); why != "" {
		t.Fatalf("MakeLink refused: %d %s", status, why)
	}
	g.wantLinks("after the launch's link", []string{"a"}, []fleetRef{ref("a", "work"), ref("c", "work")})
}

func TestAMembersDeletedFleetDoesNotBlockAddingAnother(t *testing.T) {
	g := namedGroup(t)
	id := g.link("b", ref("b", "home"), ref("a", "work"))
	g.set("b", func(m *member) {
		m.extra = []auth.Option{auth.WithSummary(func() auth.Summary {
			return auth.Summary{Fleets: []auth.FleetSummary{{Key: "work", Name: "Work"}}}
		})}
	})
	g.open("b")

	got, status, why := g.auth("b").MakeLink([]auth.FleetRef{authRef("a", "work"), authRef("c", "work")})
	if why != "" || got != id {
		t.Fatalf("MakeLink = %q, %d, %q, want the held link's id %q", got, status, why, id)
	}
	g.wantLinks("after the addition", []string{"b"}, []fleetRef{ref("a", "work"), ref("b", "home"), ref("c", "work")})
}
