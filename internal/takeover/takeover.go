// Package takeover decides which of a moored ship's PRs a later ship has taken over.
package takeover

import (
	"cmp"
	"time"
)

// Mine is the moored ship; StationID is this station's.
type Mine struct {
	Session, StationID, FirstLaunched, Launched string
	PRs                                         []string
}

// Peer is a ship another station lists, or one a paired station sent to this one; Station is the name of the station it is on.
type Peer struct {
	Session, Name, Station, StationID, FirstLaunched, Launched, URL string
	PRs                                                             []string
}

// Taken is a PR as the moored record spells it, and the ship that carries it now.
type Taken struct {
	PR string
	By Peer
}

// Dropped is each of m's PRs that a peer launched later carries, in m's order. The older ship yields, and the tie
// goes to the session name, then the station ID, so exactly one of two ships gives way whichever station checks.
func Dropped(m Mine, peers []Peer, key func(string) (string, bool)) []Taken {
	carried := map[string]Peer{}
	for _, p := range peers {
		if p.Session == m.Session && p.StationID == m.StationID || !later(p, m) {
			continue
		}
		for _, u := range append([]string{p.URL}, p.PRs...) {
			if k, ok := key(u); ok {
				if _, seen := carried[k]; !seen {
					carried[k] = p
				}
			}
		}
	}
	var out []Taken
	for _, u := range m.PRs {
		if k, ok := key(u); ok {
			if p, taken := carried[k]; taken {
				out = append(out, Taken{PR: u, By: p})
			}
		}
	}
	return out
}

// later says whether p was launched after m. A stamp that is not RFC 3339 is the oldest, so a peer's garbage never takes a PR.
func later(p Peer, m Mine) bool {
	pt, pok := stamp(cmp.Or(p.FirstLaunched, p.Launched))
	mt, mok := stamp(cmp.Or(m.FirstLaunched, m.Launched))
	byTime := 0
	if pok && mok {
		byTime = pt.Compare(mt)
	} else if pok != mok {
		byTime = 1
		if mok {
			byTime = -1
		}
	}
	return cmp.Or(byTime, cmp.Compare(p.Session, m.Session), cmp.Compare(p.StationID, m.StationID)) > 0
}

func stamp(v string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, v)
	return t, err == nil
}
