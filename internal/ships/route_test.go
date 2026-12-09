package ships

import (
	"testing"
)

// A track waits only on its own server; one with no server yet waits while any member is lost.
func TestATrackWaitsOnlyOnItsOwnLostServer(t *testing.T) {
	t.Parallel()
	lost := map[string]bool{"/h/tmux/a.sock": true}
	for _, c := range []struct {
		name string
		tr   *track
		want bool
	}{
		{"on the lost server", &track{sock: "/h/tmux/a.sock"}, true},
		{"on another server", &track{sock: "/h/tmux/b.sock"}, false},
		{"on no server yet", &track{}, true},
	} {
		if got := trackLost(c.tr, lost); got != c.want {
			t.Errorf("%s: trackLost = %v, want %v", c.name, got, c.want)
		}
		if trackLost(c.tr, nil) {
			t.Errorf("%s: a track with nothing lost must not wait", c.name)
		}
	}
}

// A write by name with no row in hand reaches the server holding the ship.
func TestAWriteByNameReachesTheShipsOwnServer(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	a := f.fleetSock("a")
	f.ship(t, a, "alpha")
	f.isListed(t, "alpha")

	if err := f.s.setOptions(f.ctx, "alpha", map[string]string{"routed": "yes"}); err != nil {
		t.Fatal(err)
	}

	waitUntil(t, "the option to land on the fleet's server", func() bool {
		v, _ := f.s.serverOn(a).ShipOption("alpha", "routed")
		return v == "yes"
	})
}
