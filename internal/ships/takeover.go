package ships

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/takeover"
)

// groupView is what the paired stations tell, read once per poll so the drop and the held rounds judge the same state.
type groupView struct {
	peers     []takeover.Peer
	unsettled []string // names of the stations with no list yet, past none of the outage window
}

func (v groupView) settled() bool { return len(v.unsettled) == 0 }

func (s *Service) groupView() groupView {
	return groupView{peers: s.peerShips(), unsettled: s.unsettledStations()}
}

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
		out = append(out, takeoverPeer(sh, cmp.Or(names[sh.Station], "another station"), sh.Station))
	}
	return out
}

// takeoverPeer is sh as the takeover rule reads it. A PR a ship only reviews is not one it carries.
func takeoverPeer(sh Ship, station, stationID string) takeover.Peer {
	p := takeover.Peer{Session: sh.Session, Name: sh.Name, Station: station, StationID: stationID,
		FirstLaunched: sh.FirstLaunched, Launched: sh.Launched, URL: sh.URL}
	reviewed := map[string]bool{}
	for _, pr := range sh.PRs {
		if pr.Reviewing {
			if k, ok := PRKey(pr.URL); ok {
				reviewed[k] = true
			}
			continue
		}
		p.PRs = append(p.PRs, pr.URL)
	}
	if k, ok := PRKey(p.URL); ok && reviewed[k] {
		p.URL = ""
	}
	return p
}

// sentShips is this station's ships that a paired station's request launched: to an older moored ship here, each is
// as good as a ship on that station. It stays out of groupView, which is what the paired stations tell.
func (s *Service) sentShips() []takeover.Peer {
	name := "this station"
	if s.StationName != nil {
		name = cmp.Or(s.StationName(), name)
	}
	var out []takeover.Peer
	for _, sh := range s.List() {
		if sh.SentByStation != "" {
			out = append(out, takeoverPeer(sh, name, s.StationID))
		}
	}
	return out
}

// mooredCarrier is this station's moored ship that carries one of the pull requests among urls.
func (s *Service) mooredCarrier(urls []string) (Ship, bool) {
	wanted := map[string]bool{}
	for _, u := range urls {
		if k, ok := PRKey(u); ok {
			wanted[k] = true
		}
	}
	if len(wanted) == 0 {
		return Ship{}, false
	}
	for _, sh := range s.List() {
		if sh.Status != StatusMoored {
			continue
		}
		for _, u := range takeoverPeer(sh, "", "").PRs {
			if k, ok := PRKey(u); ok && wanted[k] {
				return sh, true
			}
		}
	}
	return Ship{}, false
}

// dropTakenOver lets each moored ship give up the PRs that a later ship carries, on another station or sent here by one, and returns the records as they
// stand; changed is whether one only lost some of its PRs, which the caller broadcasts (a ship that sails off broadcasts itself).
func (s *Service) dropTakenOver(recs []moor.Record, peers []takeover.Peer) (out []moor.Record, changed bool) {
	if len(peers) == 0 {
		return recs, false
	}
	out = slices.Clone(recs)
	for i, r := range recs {
		taken := takeover.Dropped(takeover.Mine{Session: r.Session, StationID: s.StationID, FirstLaunched: r.FirstLaunched, Launched: r.Launched, PRs: r.PRs}, peers, PRKey)
		if len(taken) == 0 {
			continue
		}
		gone := make([]string, 0, len(taken))
		for _, t := range taken {
			gone = append(gone, t.PR)
		}
		rest, empty, ok := s.rewriteWithout(r.Session, gone)
		if empty {
			if ended, _ := s.endMoored(r.Session, "taken_over"); ended {
				s.noteTakeover(r, taken)
				out[i].PRs = nil
			}
			continue
		}
		if ok {
			s.noteTakeover(r, taken)
			out[i], changed = rest, true
		}
	}
	return slices.DeleteFunc(out, func(r moor.Record) bool { return len(r.PRs) == 0 }), changed
}

// rewriteWithout drops PRs from a moored record, unless a wake is making the session or the record is gone. A record the drop would
// leave with no PRs is left as it is and reported empty, for the caller to end; that is judged on the record as it stands now.
func (s *Service) rewriteWithout(session string, gone []string) (rest moor.Record, empty, ok bool) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	for i, r := range s.moored {
		if r.Session != session || s.committed[session] {
			continue
		}
		r.PRs, r.Reviewing = without(r.PRs, gone), without(r.Reviewing, gone)
		if len(r.PRs) == 0 {
			return moor.Record{}, true, false
		}
		if err := moor.Write(s.Launcher.Home, r); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its moored record cannot be rewritten: %v\n", r.Name, err)
			return moor.Record{}, false, false
		}
		s.moored[i] = r
		return r, false, true
	}
	return moor.Record{}, false, false
}

// noteTakeover leaves one Inbox notice for each ship that took any of the PRs, in the order each one's first PR appears.
func (s *Service) noteTakeover(r moor.Record, taken []takeover.Taken) {
	type ship struct{ station, session string }
	var order []ship
	by, prs := map[ship]takeover.Peer{}, map[ship][]string{}
	for _, t := range taken {
		k := ship{t.By.StationID, t.By.Session}
		if _, seen := by[k]; !seen {
			order, by[k] = append(order, k), t.By
		}
		prs[k] = append(prs[k], t.PR)
	}
	for _, k := range order {
		old := mdEscape(cmp.Or(r.Name, r.Session))
		name, station := mdEscape(cmp.Or(by[k].Name, by[k].Session)), mdEscape(by[k].Station)
		title := "A ship took over a pull request"
		body := fmt.Sprintf("%s let go of %s because %s on %s carries it now.", old, prs[k][0], name, station)
		if len(prs[k]) > 1 {
			title = "A ship took over several pull requests"
			body = fmt.Sprintf("%s let go of these pull requests because %s on %s carries them now:\n\n- %s",
				old, name, station, strings.Join(prs[k], "\n- "))
		}
		if _, err := inbox.WriteNotice(s.Launcher.Home, title, body); err != nil {
			fmt.Fprintf(s.log(), "admiral: ship %s: its takeover notice cannot be written: %v\n", r.Name, err)
		}
	}
}

const asciiPunct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// mdEscape keeps a peer's text from rendering as markdown: every ASCII punctuation mark is escaped, and a line break
// becomes a space so the text cannot start a paragraph.
func mdEscape(v string) string {
	var b strings.Builder
	for _, c := range v {
		switch {
		case c == '\r' || c == '\n' || c == '\u2028' || c == '\u2029' || c == '\u0085':
			b.WriteByte(' ')
		case strings.ContainsRune(asciiPunct, c):
			b.WriteByte('\\')
			b.WriteRune(c)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// unsettledStations names the paired stations that have neither listed their ships on the current connection nor been counted
// offline. One that has stayed unlisted for a whole outage window counts as settled even if it still answers the version probe.
func (s *Service) unsettledStations() []string {
	if s.PairedStations == nil || s.StationListing == nil {
		return nil
	}
	var offline map[string]server.OfflineStation
	if s.StationOffline != nil {
		offline = s.StationOffline()
	}
	var out []string
	for id, name := range s.PairedStations() {
		if _, off := offline[id]; off {
			continue
		}
		if _, listed := s.StationListing(id); listed {
			continue
		}
		if s.StationUnlisted != nil && s.OfflineWindow != nil {
			if since, ok := s.StationUnlisted(id); ok && time.Since(since) >= s.OfflineWindow() {
				continue
			}
		}
		out = append(out, cmp.Or(name, id))
	}
	slices.Sort(out)
	return out
}

// peerState is what a moored ship's drop and held rounds depend on: whether the stations have settled and the PRs their ships carry.
func (s *Service) peerState(v groupView) string {
	var keys []string
	for _, p := range v.peers {
		for _, u := range append([]string{p.URL}, p.PRs...) {
			if k, ok := PRKey(u); ok {
				keys = append(keys, p.StationID+" "+k)
			}
		}
	}
	slices.Sort(keys)
	return fmt.Sprint(v.settled(), slices.Compact(keys))
}

// kickOnPeerChange asks for a moored poll when the peers' state differs from the last one seen; an identical list kicks nothing,
// or two stations would poll each other in a loop.
func (s *Service) kickOnPeerChange() {
	state := s.peerState(s.groupView())
	s.peerStateMu.Lock()
	same := s.peerSeen == state
	s.peerSeen = state
	s.peerStateMu.Unlock()
	if !same {
		s.RefreshMoored()
	}
}

// holdRound logs that a feedback round waits for stations to list, once per held round, and forgets the last peers' state so the
// next change a station reports (it listing again, or going offline) kicks the poll even when it looks like the one before.
func (s *Service) holdRound(r moor.Record, unsettled []string) {
	fmt.Fprintf(s.log(), "admiral: ship %s: its feedback round waits for %s to list its ships\n", r.Name, strings.Join(unsettled, ", "))
	s.peerStateMu.Lock()
	s.peerSeen = ""
	s.peerStateMu.Unlock()
}
