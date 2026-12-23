package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

// The server launches one ship after another before it answers.
const shipActTimeout = 15 * time.Minute

var shipActs = map[string]string{"resume": "resumed", "relaunch": "relaunched", "dismiss": "dismissed"}

// shipAct resumes, relaunches or dismisses the ship called name on the running Admiral.
func shipAct(port, dir, verb, name string, std IO) error {
	base, body, err := serverFor(port, dir)
	if err != nil {
		return err
	}
	ship, err := shipNamed(body.Ships, name)
	if err != nil {
		return err
	}
	if _, err := sendJSONWithin(shipActTimeout, http.MethodPost, base, "/api/ships/"+url.PathEscape(ship.Session)+"/"+verb, nil); err != nil {
		return errors.New(printable(err.Error())) // a refusal can carry an order source's text
	}
	fmt.Fprintf(std.Out, "%s: %s\n", printable(ship.Name), shipActs[verb])
	return nil
}

// shipNamed is the one ship with that display name, else that session; a name two ships share is a guess.
func shipNamed(list []ships.Ship, name string) (ships.Ship, error) {
	var found []ships.Ship
	for _, s := range list {
		if s.Name == name {
			found = append(found, s)
		}
	}
	if len(found) == 0 {
		for _, s := range list {
			if s.Session == name {
				found = append(found, s)
			}
		}
	}
	switch len(found) {
	case 0:
		return ships.Ship{}, fmt.Errorf("no ship called %q (admiral ships lists them)", name)
	case 1:
		return found[0], nil
	}
	return ships.Ship{}, fmt.Errorf("%q names ships in more than one fleet: use the session from admiral ships, such as %s", name, printable(found[0].Session))
}

func resumeAll(port, dir string, std IO) error {
	base, _, err := serverFor(port, dir)
	if err != nil {
		return err
	}
	b, err := sendJSONWithin(shipActTimeout, http.MethodPost, base, "/api/lost/resume", nil)
	if err != nil {
		return err
	}
	var answer struct {
		Ships []struct {
			Name  string `json:"name"`
			Error string `json:"error"`
		} `json:"ships"`
	}
	if err := json.Unmarshal(b, &answer); err != nil {
		return err
	}
	if len(answer.Ships) == 0 {
		fmt.Fprintln(std.Out, "No lost ship can be resumed.")
		return nil
	}
	failed := false
	for _, s := range answer.Ships {
		if s.Error != "" {
			failed = true
			fmt.Fprintf(std.Out, "%s: not resumed: %s\n", printable(s.Name), printable(s.Error))
			continue
		}
		fmt.Fprintf(std.Out, "%s: resumed\n", printable(s.Name))
	}
	if failed {
		return errors.New("some ships were not resumed")
	}
	return nil
}
