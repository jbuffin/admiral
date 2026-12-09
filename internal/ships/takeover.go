package ships

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/takeover"
)

// peerShips is the ships the paired stations list, with their station's name.
func (s *Service) peerShips() []takeover.Peer {
	if s.StationShips == nil {
		return nil
	}
	var names map[string]string
	if s.PairedStations != nil {
		names = s.PairedStations()
	}
	var out []takeover.Peer
	for _, raw := range s.StationShips() {
		var sh Ship
		if json.Unmarshal(raw, &sh) != nil {
			continue
		}
		p := takeover.Peer{Session: sh.Session, Name: sh.Name, Station: cmp.Or(names[sh.Station], "another station"), StationID: sh.Station,
			FirstLaunched: sh.FirstLaunched, Launched: sh.Launched, URL: sh.URL}
		for _, pr := range sh.PRs {
			p.PRs = append(p.PRs, pr.URL)
		}
		out = append(out, p)
	}
	return out
}

// dropTakenOver lets each moored ship give up the PRs a later ship on another station carries, and returns the records as they stand.
func (s *Service) dropTakenOver(recs []moor.Record) []moor.Record {
	peers := s.peerShips()
	if len(peers) == 0 {
		return recs
	}
	out := slices.Clone(recs)
	for i, r := range recs {
		taken := takeover.Dropped(takeover.Mine{Session: r.Session, StationID: s.StationID, FirstLaunched: r.FirstLaunched, Launched: r.Launched, PRs: r.PRs}, peers, PRKey)
		if len(taken) == 0 {
			continue
		}
		gone := make([]string, 0, len(taken))
		for _, t := range taken {
			gone = append(gone, t.PR)
		}
		if len(gone) == len(r.PRs) {
			if ended, _ := s.endMoored(r.Session, "taken_over"); ended {
				s.noteTakeover(r, taken)
				out[i].PRs = nil
			}
			continue
		}
		if rest, ok := s.rewriteWithout(r.Session, gone); ok {
			s.noteTakeover(r, taken)
			out[i] = rest
		}
	}
	return slices.DeleteFunc(out, func(r moor.Record) bool { return len(r.PRs) == 0 })
}

// rewriteWithout drops PRs from a moored record, unless a wake is making the session or the record is gone.
func (s *Service) rewriteWithout(session string, gone []string) (moor.Record, bool) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	for i, r := range s.moored {
		if r.Session != session || s.committed[session] {
			continue
		}
		r.PRs, r.Reviewing = without(r.PRs, gone), without(r.Reviewing, gone)
		if err := moor.Write(s.Launcher.Home, r); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its moored record cannot be rewritten: %v\n", r.Name, err)
			return moor.Record{}, false
		}
		s.moored[i] = r
		return r, true
	}
	return moor.Record{}, false
}

// noteTakeover leaves one Inbox line per PR, naming the ship that took it.
func (s *Service) noteTakeover(r moor.Record, taken []takeover.Taken) {
	for _, t := range taken {
		body := fmt.Sprintf("%s let go of %s: %s on %s carries it now.", mdEscape(cmp.Or(r.Name, r.Session)), t.PR,
			mdEscape(cmp.Or(t.By.Name, t.By.Session)), mdEscape(t.By.Station))
		if _, err := inbox.WriteNotice(s.Launcher.Home, "A ship took over a pull request", body); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its takeover notice cannot be written: %v\n", r.Name, err)
		}
	}
}

// mdEscape keeps a peer's text from rendering as markdown.
func mdEscape(v string) string {
	var b strings.Builder
	for _, c := range v {
		if strings.ContainsRune("\\`*_{}[]()<>#+-.!|~&", c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// stationsSettled says whether every paired station has listed its ships on its current connection or is counted offline.
func (s *Service) stationsSettled() bool {
	if s.PairedStations == nil || s.StationListing == nil {
		return true
	}
	var offline map[string]struct{}
	if s.StationOffline != nil {
		offline = map[string]struct{}{}
		for id := range s.StationOffline() {
			offline[id] = struct{}{}
		}
	}
	for id := range s.PairedStations() {
		if _, off := offline[id]; off {
			continue
		}
		if _, listed := s.StationListing(id); !listed {
			return false
		}
	}
	return true
}

// peerState is what a moored ship's drop and held rounds depend on: whether the stations have settled and the PRs their ships carry.
func (s *Service) peerState() string {
	var keys []string
	for _, p := range s.peerShips() {
		for _, u := range append([]string{p.URL}, p.PRs...) {
			if k, ok := PRKey(u); ok {
				keys = append(keys, p.StationID+" "+k)
			}
		}
	}
	slices.Sort(keys)
	return fmt.Sprint(s.stationsSettled(), slices.Compact(keys))
}

// kickOnPeerChange asks for a moored poll when the peers' state differs from the last one seen; an identical list kicks nothing,
// or two stations would poll each other in a loop.
func (s *Service) kickOnPeerChange() {
	state := s.peerState()
	s.peerStateMu.Lock()
	same := s.peerSeen == state
	s.peerSeen = state
	s.peerStateMu.Unlock()
	if !same {
		s.RefreshMoored()
	}
}
