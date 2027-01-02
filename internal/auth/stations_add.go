package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jbuffin/admiral/internal/computer"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/station"
	"github.com/jbuffin/admiral/internal/tailscale"
)

// The whole add, so the CLI, which waits longer, hears how it ended.
const addStationBudget = 20 * time.Second

// TailnetPeer is another machine in this Mac's tailnet status.
type TailnetPeer struct {
	DNSName  string // no trailing dot
	HostName string
	IPs      []string
	Online   bool
	// KeyExpiry is zero when key expiry is off.
	KeyExpiry time.Time
}

// WithPeers gives the tailnet's machines; without it no station can be added.
func WithPeers(peers func(context.Context) ([]TailnetPeer, error)) Option {
	return func(a *Auth) { a.peers = peers }
}

// WithOwnKeyExpiry gives when this station's Tailscale key expires; without it no add warns about it.
func WithOwnKeyExpiry(expiry func(context.Context) (time.Time, error)) Option {
	return func(a *Auth) { a.ownKeyExpiry = expiry }
}

// WithAPIVersions gives the API versions this build serves, which a station to add must share.
func WithAPIVersions(v []int) Option { return func(a *Auth) { a.apiVersions = v } }

// WithPeerURL replaces how another station's base URL follows from its DNS name; nil keeps https.
func WithPeerURL(base func(dnsName string) string) Option {
	return func(a *Auth) {
		if base != nil {
			a.peerURL = base
		}
	}
}

// WithDial gives how a connection to another station is made.
func WithDial(dial func(ctx context.Context, network, addr string) (net.Conn, error)) Option {
	return func(a *Auth) { a.dial = dial }
}

// newStationClient calls other stations through dial, nil meaning the system's own. It follows no redirect, so a code
// and a token reach only the station named.
func newStationClient(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
	return &http.Client{
		// Calls come only when a person adds or lists stations, or a change is due, so no idle connection is kept.
		// A custom dial would otherwise turn HTTP/2 off.
		Transport:     &http.Transport{DisableKeepAlives: true, DialContext: dial, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type addRefusal struct {
	status int
	reason string
	// notAdmiral is a version call that got no answer an Admiral would give.
	notAdmiral bool
}

func refuse(format string, args ...any) *addRefusal {
	return &addRefusal{status: http.StatusBadRequest, reason: fmt.Sprintf(format, args...)}
}

// mayAddStations lets this Mac and paired devices through: a station must not send this Mac to another one.
func mayAddStations(w http.ResponseWriter, r *http.Request) bool {
	if _, device := DeviceID(r); !device && !IsLocal(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "add a station from " + computer.Here() + " or a paired device"})
		return false
	}
	return true
}

// serveAddStation pairs this Mac with another station, using the code that station shows.
func (a *Auth) serveAddStation(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if !mayAddStations(w, r) {
		return
	}
	var body struct{ Name, Code string }
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	name, code := strings.TrimSuffix(strings.TrimSpace(body.Name), "."), strings.TrimSpace(body.Code)
	if err != nil || name == "" || code == "" {
		fail(http.StatusBadRequest, `expected {"name": "…", "code": "…"}`)
		return
	}
	if a.isLeaving() {
		fail(http.StatusConflict, errLeaving.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), addStationBudget)
	defer cancel()
	peer, node, no := a.checkStation(ctx, name)
	if no != nil {
		fail(no.status, no.reason)
		return
	}
	token, err := newToken()
	if err != nil {
		fail(http.StatusInternalServerError, "could not make a token")
		return
	}
	// Once the code is sent the other station may save, so a caller that gives up must not stop this side.
	deadline, _ := ctx.Deadline()
	sendCtx, sendCancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer sendCancel()
	a.removeMu.Lock()
	err = a.finishClearing(false)
	a.removeMu.Unlock()
	if err != nil {
		logRemoval("clear the previous group", err)
		fail(http.StatusInternalServerError, "could not clear the previous group")
		return
	}
	members := a.membersBesides(node.StableID)
	joined, own := a.pairingsFor()
	other, peerToken, memberTokens, no := a.redeemAt(sendCtx, peer.DNSName, code, token, members, joined, a.listsNode(node.StableID))
	if no != nil {
		fail(no.status, no.reason)
		return
	}
	// The other station chooses its ID, so it must not take over a record held for another node.
	if s, taken := a.stationOnAnotherNode(other.ID, node.StableID); taken {
		fail(http.StatusConflict, fmt.Sprintf("%s gave the station id of %s, paired from another node (%s); if they are the same "+computer.Local()+", run `admiral stations remove %s` here and add it again%s",
			peer.DNSName, s.Name, s.NodeName, s.ID, mayHavePaired))
		return
	}
	if slices.ContainsFunc(members, func(m groupMember) bool { return memberTokens[m.ID] == "" }) {
		fail(http.StatusBadGateway, unusableAnswer(peer.DNSName)+mayHavePaired)
		return
	}
	err = a.setOwnPairing(own)
	if err == nil {
		err = a.AddStation(NewStation{Station: other, Node: node, Token: token, PeerToken: peerToken, Joined: joined})
	}
	if err != nil {
		fail(http.StatusInternalServerError, fmt.Sprintf("paired on %s, but saved nothing on "+computer.Here()+"%s", other.Name, mayHavePaired))
		return
	}
	if err := a.spreadJoin(other, joined, node, members, memberTokens); err != nil {
		fail(http.StatusInternalServerError, fmt.Sprintf("paired with %s, but could not queue the news for the rest of the group; add it again", other.Name))
		return
	}
	if err := a.sendLinks(other.ID); err != nil {
		fail(http.StatusInternalServerError, fmt.Sprintf("paired with %s, but could not queue the links for it; add it again", other.Name))
		return
	}
	if err := a.sendRecents(other.ID); err != nil {
		fail(http.StatusInternalServerError, fmt.Sprintf("paired with %s, but could not queue the recent stations for it; add it again", other.Name))
		return
	}
	if err := a.sendHome(other.ID); err != nil {
		fail(http.StatusInternalServerError, fmt.Sprintf("paired with %s, but could not queue the home station for it; add it again", other.Name))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"station": other, "warnings": a.keyWarnings(ctx, peer)})
}

// keyWarnings is a line for each of the two computers whose key will expire, the added one first. It never fails an add.
func (a *Auth) keyWarnings(ctx context.Context, peer TailnetPeer) []string {
	warnings := []string{}
	if w := a.keyWarning(peer.DNSName, peer.KeyExpiry); w != "" {
		warnings = append(warnings, w)
	}
	if a.ownKeyExpiry != nil {
		if expiry, err := a.ownKeyExpiry(ctx); err == nil {
			if w := a.keyWarning(computer.Here(), expiry); w != "" {
				warnings = append(warnings, w)
			}
		}
	}
	return warnings
}

// keyWarning is "" unless the key has yet to expire.
func (a *Auth) keyWarning(name string, expiry time.Time) string {
	if !expiry.After(a.now()) {
		return ""
	}
	return fmt.Sprintf("The Tailscale key of %s expires on %s. If it stays on all the time, turn key expiry off for it in the Tailscale admin console, or it goes offline that day.",
		name, expiry.Local().Format("January 2, 2006"))
}

// pairingsFor is a new pairing id for the station being added, and this station's own.
func (a *Auth) pairingsFor() (joined, own int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	next := a.newPairing()
	if len(a.stations) == 0 {
		return next, next
	}
	return next, a.joined
}

func (a *Auth) listsNode(nodeID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.stations, func(s *stationRecord) bool { return s.NodeID == nodeID })
}

func (a *Auth) stationOnAnotherNode(id, nodeID string) (stationRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.stations {
		if s.ID == id && s.NodeID != nodeID {
			return *s, true
		}
	}
	return stationRecord{}, false
}

// Removing this station over there would tombstone it group-wide, so the advice is to pair again.
const mayHavePaired = "; it may have paired: add it again, and if that fails run `admiral stations leave` there"

// checkStation makes every check that needs no code, so a refusal never spends one.
func (a *Auth) checkStation(ctx context.Context, name string) (TailnetPeer, TailnetNode, *addRefusal) {
	no := func(format string, args ...any) (TailnetPeer, TailnetNode, *addRefusal) {
		return TailnetPeer{}, TailnetNode{}, refuse(format, args...)
	}
	peers, logins, bad := a.tailnet(ctx)
	if bad != nil {
		return TailnetPeer{}, TailnetNode{}, bad
	}
	var found []TailnetPeer
	for _, p := range peers {
		if strings.EqualFold(name, p.DNSName) {
			found = append(found, p)
		}
	}
	// Each machine chooses its host name, so only a missing or shared full name falls back to the others.
	if len(found) != 1 {
		found = nil
		for _, p := range peers {
			short, _, _ := strings.Cut(p.DNSName, ".")
			if strings.EqualFold(name, short) || strings.EqualFold(name, p.DNSName) || strings.EqualFold(name, p.HostName) {
				found = append(found, p)
			}
		}
	}
	switch {
	case len(found) == 0:
		return no("no "+computer.Local()+" named %s on your tailnet", name)
	case len(found) > 1:
		names := make([]string, len(found))
		for i, p := range found {
			names[i] = p.DNSName
		}
		slices.Sort(names)
		return no("more than one "+computer.Local()+" named %s on your tailnet; use a full name: %s", name, strings.Join(names, ", "))
	}
	peer := found[0]
	node, err := a.whoisPeer(ctx, peer)
	if bad := a.checkPeer(ctx, name, peer, node, err, logins); bad != nil {
		return TailnetPeer{}, TailnetNode{}, bad
	}
	return peer, node, nil
}

// tailnet makes the checks on This Mac and reads its peers.
func (a *Auth) tailnet(ctx context.Context) ([]TailnetPeer, []string, *addRefusal) {
	on, logins := a.remote()
	if !on {
		return nil, nil, refuse("%s; turn Tailscale mode on first", onlyTailscale)
	}
	if a.peers == nil || a.whois == nil {
		return nil, nil, refuse("this Admiral cannot ask tailscale about other %ss", computer.Local())
	}
	peers, err := a.peers(ctx)
	if err != nil {
		return nil, nil, refuse("could not read tailscale status: %v", err)
	}
	return peers, logins, nil
}

var errNoAddress = errors.New("no address")

func (a *Auth) whoisPeer(ctx context.Context, peer TailnetPeer) (TailnetNode, error) {
	if len(peer.IPs) == 0 {
		return TailnetNode{}, errNoAddress
	}
	return a.whois(ctx, peer.IPs[0])
}

// checkPeer is the one check sequence for a machine; name is what a refusal calls it.
func (a *Auth) checkPeer(ctx context.Context, name string, peer TailnetPeer, node TailnetNode, whoisErr error, logins []string) *addRefusal {
	switch {
	case peer.DNSName == "" || len(peer.IPs) == 0:
		return refuse("tailscale gives no name and address for %s", name)
	case !peer.Online:
		return refuse("Tailscale shows %s offline", peer.DNSName)
	case whoisErr != nil:
		return refuse("could not ask tailscale who %s is: %v", name, whoisErr)
	case node.StableID == "":
		return refuse("tailscale gives no node for %s", name)
	case len(node.Tags) > 0:
		return refuse("%s is a tagged node, which can't be a station", name)
	case !slices.Contains(logins, node.Login):
		return refuse("%s is logged in as %s, a Tailscale login "+computer.Here()+" does not allow", name, node.Login)
	}
	return a.checkVersion(ctx, peer.DNSName, node.StableID)
}

// No token: this Mac holds none for a station it has not paired with.
func (a *Auth) checkVersion(ctx context.Context, dns, nodeID string) *addRefusal {
	var v struct {
		APIVersions  []int            `json:"api_versions"`
		Capabilities []string         `json:"capabilities"`
		Station      station.Identity `json:"station"`
	}
	status, raw, err := a.callStation(ctx, http.MethodGet, dns, "", "/api/v1/version", nil)
	notAdmiral := func(format string, args ...any) *addRefusal {
		no := refuse(format, args...)
		no.notAdmiral = true
		return no
	}
	unreachable := func(why any) *addRefusal {
		return notAdmiral("%s is not reachable as Admiral: %v; check that Admiral is running there with Tailscale mode on", dns, why)
	}
	switch {
	case errors.As(err, new(*tailscale.LookupError)):
		return notAdmiral("%v", err)
	case err != nil:
		return unreachable(err)
	case status != http.StatusOK:
		return unreachable(fmt.Sprintf("it answered %d %s", status, http.StatusText(status)))
	case json.Unmarshal(raw, &v) != nil:
		return unreachable("its version answer is not JSON")
	case !slices.ContainsFunc(v.APIVersions, func(n int) bool { return slices.Contains(a.apiVersions, n) }):
		return refuse("%s shares no API version with "+computer.Here()+"; update Admiral on the older one", dns)
	case !slices.Contains(v.Capabilities, "stations"):
		return refuse("that "+computer.Local()+" must update Admiral: %s does not pair stations", dns)
	case !slices.Contains(v.Capabilities, "station-groups"):
		return refuse("that station must update Admiral: %s does not join a group of stations", dns)
	}
	// An answer with no usable identity is left to the pairing itself.
	name := cleanName(v.Station.Name)
	if !station.ValidID(v.Station.ID) || name == "" {
		return nil
	}
	switch held, taken, sameNode := a.pairingClash(v.Station.ID, name, nodeID); {
	case held || !taken:
		return nil
	case sameNode:
		return refuse("another station is already named %s, paired from this same computer; if it was reinstalled, remove the old station first", name)
	default:
		return refuse(nameTaken, name)
	}
}

const nameTaken = "another station is already named %s; rename one of them first"

// pairingClash is nameClash for a pairing, and also reports whether a station with the name is on the computer nodeID.
func (a *Auth) pairingClash(id, name, nodeID string) (held, taken, sameNode bool) {
	self := a.Self()
	a.mu.Lock()
	defer a.mu.Unlock()
	held = id == self.ID
	taken = id != self.ID && sameName(self.Name, name)
	// Records left by a removal are cleared before the pairing.
	if a.removed != nil {
		return held, taken, false
	}
	for _, s := range a.stations {
		if s.ID == id {
			held = true
		} else if sameName(s.Name, name) {
			taken = true
			sameNode = sameNode || s.NodeID == nodeID
		}
	}
	return held, taken, sameNode
}

func unusableAnswer(dns string) string {
	return dns + " gave an answer " + computer.Here() + " can't use"
}

// redeemAt trades the code and the token made for the other station for its identity, its token
// and the token it made for each member.
func (a *Auth) redeemAt(ctx context.Context, dns, code, token string, members []groupMember, joined int64, listed bool) (station.Identity, string, map[string]string, *addRefusal) {
	no := func(status int, reason string) (station.Identity, string, map[string]string, *addRefusal) {
		return station.Identity{}, "", nil, &addRefusal{status: status, reason: reason}
	}
	unsure := mayHavePaired
	status, raw, err := a.callStation(ctx, http.MethodPost, dns, "", "/api/v1/stations/pair", map[string]any{"code": code, "station": a.Self(), "token": token, "members": members,
		"joined": joined, "listed": listed})
	if errors.As(err, new(*tailscale.LookupError)) {
		return no(http.StatusBadGateway, err.Error())
	}
	if err != nil {
		return no(http.StatusBadGateway, fmt.Sprintf("no answer from %s: %v%s", dns, err, unsure))
	}
	var out struct {
		Station station.Identity
		Token   string
		Tokens  map[string]string
		Error   string
	}
	decoded := json.Unmarshal(raw, &out)
	switch {
	case status >= 400 && status < 500 && out.Error != "":
		return no(status, dns+" refused: "+out.Error)
	case status != http.StatusOK:
		return no(http.StatusBadGateway, strings.TrimSpace(fmt.Sprintf("%s answered %d %s", dns, status, out.Error)))
	}
	other := station.Identity{ID: out.Station.ID, Name: cleanName(out.Station.Name)}
	if decoded != nil || !station.ValidID(other.ID) || other.ID == a.Self().ID || other.Name == "" || out.Token == "" {
		return no(http.StatusBadGateway, unusableAnswer(dns)+unsure)
	}
	return other, out.Token, out.Tokens, nil
}

// callStation sends token as the bearer; empty before the two have paired.
func (a *Auth) callStation(ctx context.Context, method, dns, token, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.peerURL(dns)+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		// Its text is the whole reason, without the request around it.
		if lookup := (*tailscale.LookupError)(nil); errors.As(err, &lookup) {
			return 0, nil, lookup
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return 0, nil, errors.New("timed out")
		}
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, b, err
}
