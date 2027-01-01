package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/station"
)

const (
	// Sent by the station that added one, to each other member.
	kindJoin = "station-join"
	// Sent by a member to the station that joined.
	kindJoinToken = "station-join-token"

	maxGroup = 64
)

// groupMember is a station of the group, as the station adding another recorded it.
type groupMember struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Login    string `json:"login"`
	NodeID   string `json:"nodeId"`
	NodeName string `json:"nodeName"`
	Joined   int64  `json:"joined,omitempty"`
}

// joinChange tells a member who joined and gives it the token that station minted for it.
type joinChange struct {
	Station station.Identity `json:"station"`
	Node    struct {
		Login    string `json:"login"`
		NodeID   string `json:"nodeId"`
		NodeName string `json:"nodeName"`
	} `json:"node"`
	Token  string `json:"token"`
	Joined int64  `json:"joined,omitempty"`
}

type joinTokenChange struct {
	Token string `json:"token"`
}

// membersBesides lists the recorded stations except the one on nodeID, which is the one being added.
func (a *Auth) membersBesides(nodeID string) []groupMember {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []groupMember{}
	for _, s := range a.stations {
		if s.NodeID != nodeID {
			out = append(out, groupMember{s.ID, s.Name, s.Login, s.NodeID, s.NodeName, s.Joined})
		}
	}
	return out
}

// checkMembers cleans the group a sponsor sent, leaving out this station and the sponsor.
func (a *Auth) checkMembers(sent []groupMember, sponsor string) ([]groupMember, bool) {
	if len(sent) > maxGroup {
		return nil, false
	}
	var out []groupMember
	seen := map[string]bool{a.Self().ID: true, sponsor: true}
	for _, m := range sent {
		m.Name = cleanName(m.Name)
		if !station.ValidID(m.ID) || m.Name == "" || m.Login == "" || m.NodeID == "" || m.NodeName == "" {
			return nil, false
		}
		if !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	return out, true
}

// refuseJoin says why this station can't join the sponsor's group, or "" when it can.
func (a *Auth) refuseJoin(members []groupMember, sponsor string, logins []string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.stations {
		// Records left by a removal are cleared before the join.
		if a.removed == nil && s.ID != sponsor && !slices.ContainsFunc(members, func(m groupMember) bool { return m.ID == s.ID && m.NodeID == s.NodeID }) {
			return "this station is in another group; leave that group first (`admiral stations` there lists it)"
		}
	}
	for _, m := range members {
		if !slices.Contains(logins, m.Login) {
			return fmt.Sprintf("%s is logged in as %s, a Tailscale login this station does not allow", m.Name, m.Login)
		}
	}
	return ""
}

// refuseName says why this station's own name keeps it out of the sponsor's group; empty when it doesn't.
// A station the sponsor or this one already holds is in the group, where a clash is renamed away.
func (a *Auth) refuseName(members []groupMember, sponsor station.Identity, listed bool) string {
	self := a.Self()
	a.mu.Lock()
	held := a.removed == nil && a.station(sponsor.ID) != nil
	a.mu.Unlock()
	if held || listed {
		return ""
	}
	if strings.EqualFold(sponsor.Name, self.Name) || slices.ContainsFunc(members, func(m groupMember) bool {
		return strings.EqualFold(m.Name, self.Name)
	}) {
		return fmt.Sprintf(nameTaken, self.Name)
	}
	return ""
}

// recordMembers saves the group with a token for each member.
func (a *Auth) recordMembers(members []groupMember) (map[string]string, error) {
	tokens := map[string]string{}
	if len(members) == 0 {
		return tokens, nil
	}
	err := a.saveMembers(members, tokens)
	if err != nil {
		return nil, err
	}
	a.stationsChanged()
	return tokens, nil
}

// saveMembers fills tokens and closes the sockets of each station it gives a new one.
func (a *Auth) saveMembers(members []groupMember, tokens map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	list := slices.Clone(a.stations)
	retokened := map[string]bool{}
	now := a.now()
	for _, m := range members {
		token, err := newToken()
		if err != nil {
			return err
		}
		tokens[m.ID] = token
		rec := stationRecord{ID: m.ID, Name: m.Name, Login: m.Login, NodeID: m.NodeID, NodeName: m.NodeName, PairedAt: now, LastSeen: now}
		i := slices.IndexFunc(list, func(s *stationRecord) bool { return s.ID == m.ID })
		if i >= 0 {
			// Its PeerToken still works until the member's new one arrives.
			rec = *list[i]
		}
		rec.TokenHash = hashToken(token)
		rec.Joined = max(rec.Joined, m.Joined)
		if i >= 0 {
			list[i] = &rec
			retokened[m.ID] = true
		} else {
			list = append(list, &rec)
		}
	}
	if err := a.setStations(list); err != nil {
		return err
	}
	a.closeStationSockets(retokened)
	return nil
}

// spreadJoin queues, for each member, the news of the station just added.
func (a *Auth) spreadJoin(joined station.Identity, pairing int64, node TailnetNode, members []groupMember, tokens map[string]string) error {
	for _, m := range members {
		c := joinChange{Station: joined, Token: tokens[m.ID], Joined: pairing}
		c.Node.Login, c.Node.NodeID, c.Node.NodeName = node.Login, node.StableID, node.Name
		if err := a.SendChange(m.ID, kindJoin, c); err != nil {
			return err
		}
	}
	return nil
}

// applyJoin records the station that joined and sends it a token. A payload it can't use is dropped,
// since an error would hold up every later change from the sender.
func (a *Auth) applyJoin(_ context.Context, from string, payload json.RawMessage) error {
	var c joinChange
	if json.Unmarshal(payload, &c) != nil {
		return nil
	}
	id, name := c.Station.ID, cleanName(c.Station.Name)
	if !station.ValidID(id) || id == a.Self().ID || id == from || name == "" || c.Token == "" || c.Node.Login == "" || c.Node.NodeID == "" || c.Node.NodeName == "" {
		return nil
	}
	token, err := newToken()
	if err != nil {
		return err
	}
	saved, err := a.recordJoined(stationRecord{ID: id, Name: name, Login: c.Node.Login, NodeID: c.Node.NodeID,
		NodeName: c.Node.NodeName, TokenHash: hashToken(token), PeerToken: c.Token, Joined: c.Joined})
	if err != nil || !saved {
		return err
	}
	a.stationsChanged()
	return a.SendChange(id, kindJoinToken, joinTokenChange{token})
}

// recordJoined never moves a record to another node, so a station can't take over another's id.
func (a *Auth) recordJoined(rec stationRecord) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec.PairedAt = a.now()
	rec.LastSeen = rec.PairedAt
	if a.removedSince(rec.ID, rec.Joined) {
		return false, nil
	}
	if old := a.station(rec.ID); old != nil {
		if old.NodeID != rec.NodeID || old.Joined > rec.Joined && rec.Joined != 0 {
			return false, nil
		}
		// A later pairing starts afresh.
		if old.Joined == rec.Joined || old.Joined == 0 || rec.Joined == 0 {
			rec.PairedAt, rec.LastSeen = old.PairedAt, old.LastSeen
			rec.Version, rec.Ships, rec.Fleets = old.Version, old.Ships, old.Fleets
			rec.Joined = max(old.Joined, rec.Joined)
		}
	}
	if err := a.replaceStation(rec.ID, append(a.stationsWithout(rec.ID), &rec)); err != nil {
		return false, err
	}
	// A new token makes what is queued for the station due at once.
	a.heardFrom(rec.ID)
	return true, nil
}

// applyJoinToken completes the sender's record with the token it minted for this station.
func (a *Auth) applyJoinToken(_ context.Context, from string, payload json.RawMessage) error {
	var c joinTokenChange
	if json.Unmarshal(payload, &c) != nil || c.Token == "" {
		return nil
	}
	changed, err := a.recordPeerToken(from, c.Token)
	if changed {
		a.stationsChanged()
	}
	return err
}

// recordPeerToken leaves the station's sockets open: the token it calls with is unchanged.
func (a *Auth) recordPeerToken(id, token string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.station(id)
	if old == nil {
		return false, nil
	}
	changed := old.PeerToken != token
	if changed {
		rec := *old
		rec.PeerToken = token
		list := slices.Clone(a.stations)
		list[slices.Index(list, old)] = &rec
		if err := a.setStations(list); err != nil {
			return false, err
		}
	}
	// The queue waited for this token, and nothing else would wake the spreader for it.
	a.heardFrom(id)
	return changed, nil
}
