package cli

import (
	"errors"
	"fmt"
	"github.com/jbuffin/admiral/internal/computer"

	"github.com/jbuffin/admiral/internal/config"
)

// offerJoin ends setup by offering a code that joins this Mac to a group of stations.
func (s *session) offerJoin() error {
	if s.answers {
		return nil
	}
	data, err := config.ReadConfig(s.dir)
	if err != nil {
		return err
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return err
	}
	if !cfg.Remote.Tailscale {
		return nil
	}
	w := s.io.Out
	base, _, err := serverFor(defaultPort(), s.dir)
	if errors.Is(err, errRefused) {
		fmt.Fprintf(w, "\nCould not offer to join a group of stations: %s\n", err)
		return nil
	}
	if err != nil {
		fmt.Fprintln(w, "\nTo join a group of stations, run `admiral pair` once Admiral is running, and enter its code, not the link, on a station already in the group.")
		return nil
	}
	list, _, err := listStations(base)
	if err != nil {
		fmt.Fprintf(w, "\nCould not offer to join a group of stations: %s\n", printable(err.Error()))
		return nil
	}
	if len(list.Stations) > 0 {
		return nil
	}
	fmt.Fprintln(w)
	ok, err := confirm(s.reader(), w, "Join a group of stations (show a code to enter on a station already in it)?")
	if err != nil || !ok {
		return err
	}
	c, err := mintCode(base)
	if err != nil {
		fmt.Fprintf(w, "No code was made: %s\n", printable(err.Error()))
		return nil
	}
	fmt.Fprintf(w, "Code:\n%s\n%s\n", printable(c.Code), c.expiryLine())
	fmt.Fprintln(w, "Enter it on a station already in the group: Settings → Stations → Add a station, or admiral stations add with "+computer.Here()+"'s tailnet name.")
	return nil
}
