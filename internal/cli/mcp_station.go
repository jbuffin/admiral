package cli

// launch_ship on a paired station the engineer named.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/textsafe"
)

// Each is longer than the relay's wait for the other station plus the closed-link check, and shorter than launcher.ChatToolTimeout.
const (
	relayedLaunchTimeout      = 4 * time.Minute
	relayedCloneLaunchTimeout = launcher.CloneTimeout + relayedLaunchTimeout
)

const (
	maxStationRefusal = 500
	noOtherStation    = "No ship started. Don't launch this on another station; tell the engineer."
	// The relay cuts neither its launch short nor its wait, so these say nothing about whether a ship started.
	mayHaveStarted = "The ship may have started on %s. Don't launch it again; check list_ships and tell the engineer."
)

// stationNamed is the paired station called name, or self for this one. Only names from the answer reach the model.
func (c *mcpClient) stationNamed(name string) (station stationRow, self bool, err error) {
	b, err := c.do("GET", "/api/stations", nil, 20*time.Second)
	if err != nil {
		return stationRow{}, false, err
	}
	var list stationList
	if err := json.Unmarshal(b, &list); err != nil {
		return stationRow{}, false, errors.New("the paired stations came back unreadable")
	}
	var found []stationRow
	var names []string
	for i, s := range append([]stationRow{list.Self}, list.Stations...) {
		names = append(names, cleanLine(s.Name))
		if strings.EqualFold(s.Name, name) {
			found, self = append(found, s), i == 0
		}
	}
	switch len(found) {
	case 0:
		return stationRow{}, false, fmt.Errorf("No paired station is named %s. Stations: %s.", name, strings.Join(names, ", "))
	case 1:
		return found[0], self, nil
	}
	var twice []string
	for _, s := range found {
		twice = append(twice, cleanLine(s.Name))
	}
	return stationRow{}, false, fmt.Errorf("More than one paired station is named %s: %s. Nothing was launched; ask the engineer to rename one.", name, strings.Join(twice, ", "))
}

// launchOnStation posts the launch to the station's relay route and returns what is safe to show of its answer.
func (c *mcpClient) launchOnStation(st stationRow, body map[string]any) (map[string]any, error) {
	name := cleanLine(st.Name)
	wait := relayedLaunchTimeout
	if body["clone"] == true {
		wait = relayedCloneLaunchTimeout
	}
	out, err := c.do("POST", "/api/stations/"+url.PathEscape(st.ID)+"/ships", body, wait)
	if err != nil {
		return nil, stationLaunchError(name, err)
	}
	var got struct {
		Ship struct {
			Session string `json:"session"`
			Name    string `json:"name"`
		} `json:"ship"`
		Unchecked []launcher.UncheckedURL `json:"unchecked_urls"`
	}
	if json.Unmarshal(out, &got) != nil || !launcher.IsSessionName(got.Ship.Session) {
		return nil, fmt.Errorf("the answer was unreadable. "+mayHaveStarted, name)
	}
	ship := map[string]string{"session": got.Ship.Session}
	if n := clip(got.Ship.Name, 100); n != "" {
		ship["name"] = n
	}
	launched := map[string]any{"ship": ship}
	var unchecked []launcher.UncheckedURL
	for _, u := range got.Unchecked[:min(len(got.Unchecked), 20)] {
		unchecked = append(unchecked, launcher.UncheckedURL{URL: clip(u.URL, 300), Reason: clip(u.Reason, 200)})
	}
	if unchecked != nil {
		launched["unchecked_urls"] = unchecked
	}
	return launched, nil
}

func stationLaunchError(station string, err error) error {
	var refused *httpError
	if !errors.As(err, &refused) {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return fmt.Errorf("%w. %s", err, noOtherStation) // nothing was sent
		}
		return fmt.Errorf("the connection was lost. "+mayHaveStarted, station)
	}
	// Another station wrote some of this text.
	why := strings.TrimSuffix(clip(refused.Msg, maxStationRefusal), ".")
	if refused.Unanswered {
		return fmt.Errorf("%s. "+mayHaveStarted, why, station)
	}
	// "on" keeps a refusal by this station from reading as the other one's.
	if !strings.Contains(why, station) {
		why = "launching on " + station + ": " + why
	}
	return fmt.Errorf("%s. %s", why, noOtherStation)
}

// cleanLine is text from elsewhere without line breaks or characters that hide.
func cleanLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if textsafe.Hidden(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func clip(s string, max int) string {
	s = cleanLine(s)
	if runes := []rune(s); len(runes) > max {
		return string(runes[:max-1]) + "…"
	}
	return s
}
