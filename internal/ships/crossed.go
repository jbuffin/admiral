package ships

import (
	"encoding/json"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// OwnerFleet is the fleet whose automation (ship cards, need cards, the brief, commitments, routines, report turns)
// owns sh as seen from the station with this ID; it takes this station's own listing, not another station's. A ship another station's fleet launched across a link belongs to that
// fleet, on that station only; on the station it runs on its own fleet stands back, so the answer is "". Any other ship
// belongs to its own fleet.
func (sh Ship) OwnerFleet(station string) string {
	switch sh.LaunchingStation {
	case "":
		return sh.Fleet
	case station:
		return sh.LaunchingFleet
	}
	return ""
}

// Crossed says another station's fleet launched sh across a link.
func (sh Ship) Crossed() bool { return sh.LaunchingStation != "" }

// LaunchedBy says fleet on station launched sh across a link, so it is that fleet's to drive and list.
func (sh Ship) LaunchedBy(station, fleet string) bool {
	return sh.LaunchingStation != "" && sh.LaunchingStation == station && sh.LaunchingFleet == fleet
}

// LaunchedFrom is the ships among raw, another station's list, that fleet on this station launched across a link.
func LaunchedFrom(raw []json.RawMessage, station, fleet string) []Ship {
	var out []Ship
	for _, sh := range Decode(raw) {
		if sh.LaunchedBy(station, fleet) {
			out = append(out, sh)
		}
	}
	return out
}

// Decode is the ships another station listed; a line that isn't a ship is skipped.
func Decode(raw []json.RawMessage) []Ship {
	var out []Ship
	for _, r := range raw {
		var sh Ship
		if json.Unmarshal(r, &sh) == nil {
			// An older station sends neither field, and this list is encoded again.
			for i := range sh.Crew {
				sh.Crew[i].Access = sessionhost.CrewAccessValue(sh.Crew[i].Access)
				// A peer may be older or changed, so its args are redacted here too.
				sh.Crew[i].LaunchArgs = launcher.RedactLaunchArgs(sh.Crew[i].Harness, sh.Crew[i].LaunchArgs)
			}
			out = append(out, sh)
		}
	}
	return out
}
