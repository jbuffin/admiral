package chat

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ships"
)

// CrossedStation is what a paired station last said of its ships. Every field but ID is that station's word.
type CrossedStation struct {
	ID    string
	Name  string
	Whole bool // a ship not among Ships is gone
	Ships []ships.Ship
	// Items is the station's Inbox items as it sent them; while ItemsWhole, an item not among them is gone.
	Items      []json.RawMessage
	ItemsWhole bool
	// Records is each ship's outcome records by session; no key means they have not been read.
	Records map[string][]ShipRecord
}

// The other station chose these, and the chat stores and shows them.
const (
	maxFarName  = 100
	maxFarTitle = 200
	maxFarPRs   = 20
)

// LaunchingStation makes the detector card the ships s's fleets launched on paired stations.
func (d *ShipCards) LaunchingStation(s *Service) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.far = s
}

// Crossed says whether the ship a paired station lists is one this station cards.
func (d *ShipCards) Crossed(sh ships.Ship) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.far == nil {
		return false
	}
	_, ok := d.far.farFleet(sh)
	return ok
}

// OpenCrossed is the sessions, by station, of the crossed voyages whose records can still post a card. An anchored or
// lost ship can be resumed, so neither card is its last.
func (d *ShipCards) OpenCrossed() map[string][]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string][]string{}
	for _, v := range d.st.Voyages {
		// A Stop ends a ship with no card, and a scout's Stop after its card posts no second one.
		stopped := !v.StoppedAt.IsZero() && !v.EndSeen.IsZero() && v.EndedAt.Before(v.StoppedAt) && (!v.Scout || v.endCarded())
		closed := v.Done[ShipSailedOff] || v.Done[ShipFailed] || v.Done[ShipDone] || v.Done[ShipReturned] || stopped
		if v.Station != "" && !closed && !slices.Contains(out[v.Station], v.Ship) {
			out[v.Station] = append(out[v.Station], v.Ship)
		}
	}
	return out
}

// farFleet is the fleet here that launched s, and whether it is one this station cards.
func (s *Service) farFleet(sh ships.Ship) (string, bool) {
	if s.StationID == "" || sh.LaunchingStation != s.StationID || !launcher.IsSessionName(sh.Session) {
		return "", false
	}
	_, ok := s.Config().Fleet(sh.LaunchingFleet)
	return sh.LaunchingFleet, ok
}

func farText(s string, n int) string { return oneLine(cleanShipText(s), n) }

// cleanFarShip is another station's ship with its text cleaned and cut, in the fleet here that launched it.
func cleanFarShip(sh ships.Ship, fleet string) ships.Ship {
	sh.Fleet = fleet
	sh.Name = farText(sh.Name, maxFarName)
	sh.Titled = !sh.Titling // Titled is not on the wire
	sh.Title = farText(sh.Title, maxFarTitle)
	sh.Branch = farText(sh.Branch, maxFarName)
	if sh.Skill != nil {
		skill := farText(*sh.Skill, maxFarName)
		sh.Skill = &skill
	}
	switch sh.SkillKind {
	case "commodore", "skill", "none":
	default:
		sh.SkillKind = ""
	}
	prs := sh.PRs[:0:0]
	for _, p := range sh.PRs {
		if len(prs) < maxFarPRs && safeFarLink(p.URL) {
			prs = append(prs, p)
		}
	}
	sh.PRs = prs
	return sh
}

func safeFarLink(url string) bool {
	return len(url) <= 300 && strings.HasPrefix(url, "https://") && !strings.ContainsFunc(url, func(r rune) bool { return r <= ' ' || r > '~' })
}

// observeCrossed posts what each paired station's ships make due. A station whose list isn't whole is left as it was.
func (d *ShipCards) observeCrossed(local []ships.Ship, crossed []CrossedStation, now time.Time) error {
	d.dropRemovedStations(crossed)
	if d.far == nil {
		return nil
	}
	var errs []error
	whole, mooredNow, inSnap := map[string]bool{}, map[*voyage]bool{}, map[*voyage]bool{}
	d.localShips = map[string]bool{}
	for _, s := range local {
		d.localShips[s.Session+"|"+s.FirstLaunched] = true
		d.localShips[s.Session+"|"+s.Launched] = true
	}
	for _, st := range crossed {
		if !st.Whole {
			for _, v := range d.st.Voyages {
				if v.Station == st.ID {
					v.LastSeen = now
				}
			}
			continue
		}
		seeding := !d.st.Stations[st.ID]
		whole[st.ID] = !seeding
		d.st.Stations[st.ID] = true
		// Every listed ship has its voyage before any record is routed, so a new one takes its own.
		type listedShip struct {
			v  *voyage
			sh ships.Ship
		}
		var listed []listedShip
		for _, sh := range st.Ships {
			fleet, ok := d.far.farFleet(sh)
			if !ok {
				continue
			}
			v := d.voyageKeyed(st.ID, cleanFarShip(sh, fleet), now)
			if v == nil {
				continue
			}
			inSnap[v], v.EndSeen, v.StationName = true, time.Time{}, farText(st.Name, maxFarName)
			listed = append(listed, listedShip{v, sh})
		}
		d.applyFar(st)
		for _, l := range listed {
			// A card posted before the records would miss the report's result.
			if _, read := st.Records[l.sh.Session]; read || seeding {
				errs = append(errs, d.observeStatus(l.v, l.sh, seeding, mooredNow))
			}
		}
	}
	for _, st := range crossed {
		if !st.Whole {
			continue
		}
		for _, v := range d.st.Voyages {
			if v.Station != st.ID || inSnap[v] {
				continue
			}
			if v.EndSeen.IsZero() && (!v.EndedAt.IsZero() || !v.StoppedAt.IsZero() || !v.ScoutEndedAt.IsZero()) {
				v.EndSeen = now
			}
		}
	}
	for _, v := range d.voyagesInEndOrder() {
		if !whole[v.Station] {
			continue
		}
		if _, ok := d.far.Config().Fleet(v.Fleet); ok {
			errs = append(errs, d.settle(v, mooredNow[v], inSnap[v], now))
		}
	}
	return errors.Join(errs...)
}

// applyFar applies each of the station's records to the one voyage it belongs to, since a name is reused.
func (d *ShipCards) applyFar(st CrossedStation) {
	var recs []ShipRecord
	for session, rs := range st.Records {
		for _, r := range rs {
			if r.Ship == session {
				recs = append(recs, r)
			}
		}
	}
	slices.SortStableFunc(recs, func(a, b ShipRecord) int { return a.At.Compare(b.At) })
	for _, r := range recs {
		v := d.voyageAt(st.ID, r.Ship, r.At)
		if v == nil {
			continue
		}
		if r.Event == "ended" && r.ReportResult != "" {
			v.ReportResult = farText(r.ReportResult, 40)
		}
		v.apply(r)
	}
}

// dropRemovedStations forgets a station that is no longer paired, posting nothing.
func (d *ShipCards) dropRemovedStations(crossed []CrossedStation) {
	paired := map[string]bool{}
	for _, st := range crossed {
		paired[st.ID] = true
	}
	for k, v := range d.st.Voyages {
		if v.Station != "" && !paired[v.Station] {
			delete(d.st.Voyages, k)
		}
	}
	for id := range d.st.Stations {
		if !paired[id] {
			delete(d.st.Stations, id)
		}
	}
}

// crossedCard completes a crossed ship's card from this station's launch line, and says whether it gets a report turn.
// Only that line shows AdmiralBot launched the ship: the other station's word on who did is not evidence.
func (d *ShipCards) crossedCard(v *voyage, card *ShipCard) (reports bool) {
	unnamed := !d.localShips[v.Ship+"|"+v.FirstLaunched] && d.st.Voyages[v.Ship+"|"+v.FirstLaunched] == nil
	line, bot := d.far.launchLineOf(v.Fleet, v.Station, v.Ship, v.FirstLaunched, unnamed)
	via, scout := "", v.Scout
	if bot {
		via, scout = "admiralbot", v.Scout || line.Kind == "scout"
	}
	card.Station, card.StationName, card.LaunchText = v.Station, v.StationName, line.Text
	card.SkillKind = v.cardKind(via, scout)
	if t := farText(line.Title, maxFarTitle); t != "" {
		card.Title = t
	}
	if !bot {
		return false
	}
	// A crossed scout is in no group: it reports alone, on its end.
	if line.Kind == "scout" {
		return !v.Reported && v.Commitment == "" && v.Routine == "" && v.Round == 0 && endResult(card.Result)
	}
	return v.reportsOn(card.Result, via, scout)
}
