package ships

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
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

	if err := f.s.setSessionOptions(f.ctx, "alpha", map[string]string{"routed": "yes"}); err != nil {
		t.Fatal(err)
	}

	waitUntil(t, "the option to land on the fleet's server", func() bool {
		v, _ := sessionhost.NewServer(f.tmux, a).ShipOption("alpha", "routed")
		return v == "yes"
	})
}

func TestAShipNameOnTwoServersGetsNoInput(t *testing.T) {
	t.Parallel()
	f := newFleetFixture(t)
	a := f.fleetSock("a")
	f.ship(t, a, "twin")
	f.ship(t, f.stationSock, "twin")
	waitUntil(t, "twin to be a ship on both servers", func() bool {
		ships := 0
		for _, row := range f.s.sessions() {
			if row.Name == "twin" && row.IsShip() {
				ships++
			}
		}
		return ships == 2
	})

	for path, body := range map[string]string{
		"messages":  `{"text":"which one"}`,
		"interrupt": `{}`,
		"answer":    `{"card":"permission","reason":"permission","choice":"allow"}`,
	} {
		rec := f.postJSON("/api/ships/twin/"+path, body)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), a) || !strings.Contains(rec.Body.String(), f.stationSock) {
			t.Errorf("%s to a name on two servers = %d %s, want 409 naming both sockets", path, rec.Code, rec.Body)
		}
	}
	// AdmiralBot's and the chat card's answers take this route, not the HTTP ones.
	var refused *StopRefused
	err := f.s.AnswerStop(f.ctx, "twin", StopAnswer{StopID: "x", Reason: "stop", Text: "which one"})
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), f.stationSock) {
		t.Errorf("AnswerStop on a name on two servers = %v, want a refusal naming both sockets", err)
	}
	for _, sock := range []string{a, f.stationSock} {
		if f.screenHas(t, sock, "twin", "which one") {
			t.Errorf("the message was pasted on %s", sock)
		}
	}
}

func TestASocketThatIsNoMembersHasNoHost(t *testing.T) {
	t.Parallel()
	shared := filepath.FromSlash("/h/tmux.sock")
	host, station := sessionhost.StartAt("tmux", shared)
	s := &Service{Host: host}

	if h, err := s.hostOn("/h/tmux/gone.sock"); err == nil {
		t.Errorf("hostOn of no member = %s, want an error: a pane id from there would name a station pane", h.Socket())
	}
	for _, sock := range []string{"", shared} {
		if h, err := s.hostOn(sock); err != nil || h != station {
			t.Errorf("hostOn(%q) = %v, %v; want the station's", sock, h, err)
		}
	}
}
