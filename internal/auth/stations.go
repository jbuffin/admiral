package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/station"
)

// Stations are kept apart from devices, so signing devices out and the idle prune never touch them.
const stationsFile = "stations.json"

const onlyTailscale = "stations pair only over Tailscale"

// TailnetNode is what tailscale says about the machine behind a tailnet address.
type TailnetNode struct {
	StableID string
	Name     string
	Login    string
	Tags     []string
}

type stationRecord struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Login    string `json:"login"`
	NodeID   string `json:"nodeId"`
	NodeName string `json:"nodeName"`
	// TokenHash is of the token minted here; PeerToken is the one the other station minted, kept to call it.
	TokenHash string    `json:"tokenHash"`
	PeerToken string    `json:"peerToken"`
	PairedAt  time.Time `json:"pairedAt"`
	// Joined is the station's pairing id, which a removal names; 0 for a record made before pairings had one.
	Joined   int64     `json:"joined,omitempty"`
	LastSeen time.Time `json:"lastSeen"`
	// The last of what the station said about itself, shown while it is offline.
	Version string         `json:"version,omitempty"`
	Ships   int            `json:"ships,omitempty"`
	Fleets  []FleetSummary `json:"fleets,omitempty"`
}

// NewStation is a pairing to record. Token is the one this Admiral minted for the station.
type NewStation struct {
	Station   station.Identity
	Node      TailnetNode
	Token     string
	PeerToken string
	Joined    int64
}

type stationKey struct{}

// WithStation gives this Mac's own station identity.
func WithStation(self station.Identity) Option { return func(a *Auth) { a.self = self } }

// WithWhois gives the tailnet lookup for an address; without it no station gets in.
func WithWhois(whois func(context.Context, string) (TailnetNode, error)) Option {
	return func(a *Auth) { a.whois = whois }
}

// StationID is the paired station that made the request; such a request has no DeviceID.
func StationID(r *http.Request) (string, bool) {
	id, ok := r.Context().Value(stationKey{}).(string)
	return id, ok && id != ""
}

func (a *Auth) loadStations() error {
	b, err := savefile.ReadFile(filepath.Join(a.home, stationsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var f stationsStore
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	a.stations, a.joined, a.gone = f.Stations, f.Joined, f.Gone
	return nil
}

type stationsStore struct {
	Stations []*stationRecord `json:"stations"`
	// Joined is this station's own pairing id.
	Joined int64       `json:"joined,omitempty"`
	Gone   []tombstone `json:"gone,omitempty"`
}

// setStations keeps the new list only when it reached the disk. Callers hold mu.
func (a *Auth) setStations(list []*stationRecord) error {
	return a.saveStations(list, a.joined, a.gone)
}

// saveStations writes all three at once, so a record never goes without its tombstone. Callers hold mu.
func (a *Auth) saveStations(list []*stationRecord, joined int64, gone []tombstone) error {
	if err := a.writeStore(stationsFile, stationsStore{list, joined, gone}); err != nil {
		return err
	}
	a.stations, a.joined, a.gone = list, joined, gone
	return nil
}

func (a *Auth) setOwnPairing(joined int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveStations(a.stations, joined, a.gone)
}

// Callers hold mu.
func (a *Auth) stationsWithout(id string) []*stationRecord {
	return slices.DeleteFunc(slices.Clone(a.stations), func(s *stationRecord) bool { return s.ID == id })
}

// AddStation records a paired station, replacing any record of the same station.
func (a *Auth) AddStation(n NewStation) error {
	if n.Token == "" || n.PeerToken == "" {
		return errors.New("a station pairing needs a token each way")
	}
	now := a.now()
	rec := &stationRecord{
		ID: n.Station.ID, Name: n.Station.Name, Login: n.Node.Login, NodeID: n.Node.StableID, NodeName: n.Node.Name,
		TokenHash: hashToken(n.Token), PeerToken: n.PeerToken, PairedAt: now, LastSeen: now, Joined: n.Joined,
	}
	a.mu.Lock()
	err := errLeaving
	if !a.leaving && a.removed == nil {
		err = a.replaceStation(rec.ID, append(a.stationsWithout(rec.ID), rec))
	}
	a.mu.Unlock()
	if err == nil {
		a.stationsChanged()
	}
	return err
}

// replaceStation writes a list that changes or drops station id and closes the sockets its old token
// opened. Callers hold mu, and call stationsChanged once they have released it.
func (a *Auth) replaceStation(id string, list []*stationRecord) error {
	if err := a.setStations(list); err != nil {
		return err
	}
	a.closeStationSockets(map[string]bool{id: true})
	return nil
}

// Callers hold mu.
func (a *Auth) closeStationSockets(ids map[string]bool) {
	for s := range a.socks {
		if ids[s.station] {
			s.cancel()
		}
	}
}

// tailnetNode looks up the machine tailscale serve says it forwarded for; a tagged one is nobody's.
func (a *Auth) tailnetNode(r *http.Request) (TailnetNode, bool) {
	// A second address could be one the caller wrote, so only a lone one is believed.
	forwarded := r.Header.Values("X-Forwarded-For")
	if a.whois == nil || len(forwarded) != 1 {
		return TailnetNode{}, false
	}
	ip := strings.TrimSpace(forwarded[0])
	if net.ParseIP(ip) == nil {
		return TailnetNode{}, false
	}
	node, err := a.whois(r.Context(), ip)
	if err != nil || node.StableID == "" || len(node.Tags) > 0 {
		return TailnetNode{}, false
	}
	return node, true
}

// Callers hold mu.
func (a *Auth) findStationToken(token string) *stationRecord {
	sum := hashToken(token)
	var found *stationRecord
	for _, s := range a.stations {
		if subtle.ConstantTimeCompare([]byte(sum), []byte(s.TokenHash)) == 1 {
			found = s
		}
	}
	return found
}

// authenticateStation returns the station id when the token is a paired station's, sent under its login from its own tailnet node.
func (a *Auth) authenticateStation(r *http.Request, token string, rt route) (string, bool) {
	if rt.kind != pathTailnet {
		return "", false
	}
	a.mu.Lock()
	s := a.findStationToken(token)
	known := s != nil && s.Login == rt.login
	var nodeID string
	if known {
		nodeID = s.NodeID
	}
	a.mu.Unlock()
	if !known {
		return "", false
	}
	// Not under mu: whois runs a command that can take seconds.
	node, ok := a.tailnetNode(r)
	if !ok || node.StableID != nodeID {
		return "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s = a.findStationToken(token); s == nil { // removed since it was checked
		return "", false
	}
	if now := a.now(); now.Sub(s.LastSeen) > touchEvery {
		s.LastSeen = now
		_ = a.setStations(a.stations)
	}
	a.heardFrom(s.ID)
	return s.ID, true
}

// serveStationPair trades a pairing code and the caller's token for this station's identity and a token.
// Everything that needs no code is checked first, so a refusal never spends one.
func (a *Auth) serveStationPair(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	// Not a.route, which can't tell the mode being off from a stranger.
	rt := classify(r)
	on, logins := a.remote()
	if !on || rt.kind != pathTailnet {
		fail(http.StatusForbidden, onlyTailscale)
		return
	}
	if !slices.Contains(logins, rt.login) {
		fail(http.StatusForbidden, "this Tailscale login is not allowed")
		return
	}
	node, ok := a.tailnetNode(r)
	if !ok {
		fail(http.StatusForbidden, "could not confirm an untagged tailnet node for this request")
		return
	}
	if node.Login != rt.login {
		fail(http.StatusForbidden, "this tailnet node does not belong to the Tailscale login on the request")
		return
	}
	var body struct {
		Code, Token string
		Station     station.Identity
		Members     []groupMember
		// Joined is the pairing id the sponsor gave this station.
		Joined int64
		// Listed is that the sponsor already has a record of this station's computer.
		Listed bool
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body)
	peer := station.Identity{ID: body.Station.ID, Name: cleanName(body.Station.Name)}
	if err != nil || !station.ValidID(peer.ID) || peer.Name == "" || body.Token == "" {
		fail(http.StatusBadRequest, `expected {"code": "…", "station": {"id": "…", "name": "…"}, "token": "…"}`)
		return
	}
	if peer.ID == a.Self().ID {
		fail(http.StatusBadRequest, "a station can't pair with itself")
		return
	}
	members, ok := a.checkMembers(body.Members, peer.ID)
	if !ok {
		fail(http.StatusBadRequest, "the list of the group's stations is incomplete or too long")
		return
	}
	if why := a.refuseJoin(members, peer.ID, logins); why != "" {
		fail(http.StatusConflict, why)
		return
	}
	if why := a.refuseName(members, peer, body.Listed); why != "" {
		fail(http.StatusConflict, why)
		return
	}
	// Asked before the code is spent, and again under the lock a leave starts in.
	if a.isLeaving() {
		fail(http.StatusConflict, errLeaving.Error())
		return
	}
	if !a.redeemOrFail(w, body.Code, fail) {
		return
	}
	a.removeMu.Lock()
	defer a.removeMu.Unlock()
	if a.isLeaving() {
		fail(http.StatusConflict, errLeaving.Error())
		return
	}
	if err := a.finishClearing(body.Joined != 0 && !body.Listed); err != nil {
		logRemoval("clear the previous group", err)
		fail(http.StatusInternalServerError, "could not clear the previous group")
		return
	}
	token, err := newToken()
	// A station added again is still in its group, and its shared sets may be newer than the sponsor's.
	a.mu.Lock()
	alone := len(a.stations) == 0
	a.mu.Unlock()
	if err == nil && alone {
		err = a.forgetLinks()
	}
	if err == nil && alone {
		err = a.forgetRecents()
	}
	if err == nil && alone {
		err = a.forgetHome()
	}
	if err == nil && body.Joined != 0 {
		if err == nil {
			err = a.setOwnPairing(body.Joined)
		}
	}
	if err == nil {
		err = a.AddStation(NewStation{Station: peer, Node: node, Token: token, PeerToken: body.Token})
	}
	var tokens map[string]string
	if err == nil {
		tokens, err = a.recordMembers(members)
	}
	if err != nil {
		fail(http.StatusInternalServerError, "could not save the station")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"station": a.Self(), "token": token, "tokens": tokens})
}

type stationView struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Login    string    `json:"login"`
	Node     string    `json:"node"`
	PairedAt time.Time `json:"pairedAt"`
	LastSeen time.Time `json:"lastSeen"`
	stationStatus
}

type selfView struct {
	station.Identity
	stationStatus
	Removed *removalLine `json:"removed,omitempty"`
}

func (a *Auth) serveStations(w http.ResponseWriter, r *http.Request) {
	answers, reasons := a.askStations(r.Context())
	own := a.Self().ID
	a.mu.Lock()
	out := make([]stationView, 0, len(a.stations))
	for _, s := range a.stations {
		p, online := answers[s.ID]
		status := stationStatus{Online: online, Summary: Summary{s.Version, s.Ships, s.Fleets}, Missing: []string{}, Reason: reasons[s.ID]}
		// From the answer itself, which a failed save never reached the record with.
		if online {
			status.Version, status.Missing = p.version, p.missing
			if p.summary != nil {
				status.Ships, status.Fleets = p.summary.Ships, p.summary.Fleets
			} else {
				// Stored flags are old news from a station that is online and did not say.
				status.Fleets = slices.Clone(status.Fleets)
				for i := range status.Fleets {
					status.Fleets[i].CanLaunch = nil
				}
			}
		}
		if status.Fleets == nil {
			status.Fleets = []FleetSummary{}
		}
		out = append(out, stationView{s.ID, s.Name, s.Login, s.NodeName, s.PairedAt, s.LastSeen, status})
	}
	links := append([]fleetLink{}, a.links.Links...)
	recent := a.listedRecents(own)
	a.mu.Unlock()
	self := selfView{a.Self(), stationStatus{Online: true, Summary: a.ownSummary(), Missing: []string{}}, a.removalShown()}
	writeJSON(w, http.StatusOK, map[string]any{"self": self, "stations": out, "links": links, "recent": recent})
}
