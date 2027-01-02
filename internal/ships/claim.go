package ships

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/campaigns"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// ClaimKey normalizes a GitHub issue URL for the claim; ok is false for any other URL, so a plugin
// source's non-issue link never holds a claim.
func ClaimKey(url string) (key string, ok bool) {
	u := strings.TrimSpace(url)
	if i := strings.IndexByte(u, '#'); i >= 0 {
		u = u[:i]
	}
	r, err := campaigns.ParseIssueRef(strings.TrimRight(u, "/"))
	if err != nil || r.Host == "" {
		return "", false
	}
	return strings.ToLower(fmt.Sprintf("https://%s/%s/%s/issues/%d", r.Host, r.Owner, r.Repo, r.Number)), true
}

// maxPRKeyURL is the longest URL PRKey reads: a peer's ship list is its own input, and a real PR URL is far shorter.
const maxPRKeyURL = 512

// PRKey normalizes a pull request URL, or the page of one, for the claim across the group; ok is false for any other URL.
// It agrees with urlKey on an exact PR URL.
func PRKey(url string) (key string, ok bool) {
	u := strings.TrimSpace(url)
	if len(u) > maxPRKeyURL {
		return "", false
	}
	if i := strings.IndexByte(u, '#'); i >= 0 {
		u = u[:i]
	}
	pr := conversation.FirstPRURL(u)
	if pr == "" {
		return "", false
	}
	return urlKey(pr), true
}

// groupKeyOf is the key a URL holds in the group's claims: an issue's ClaimKey, else a pull request's PRKey, else "".
func groupKeyOf(url string) string {
	if k, ok := ClaimKey(url); ok {
		return k
	}
	k, _ := PRKey(url)
	return k
}

// ClaimsOf maps each claimed issue (by ClaimKey) to the name of a listed ship holding it, of any status.
func ClaimsOf(list []Ship) map[string]string {
	out := map[string]string{}
	for k, sh := range claimingShips(list) {
		out[k] = cmpName(sh.Name, sh.Session) // a pending launch has a session but no name yet
	}
	return out
}

func claimingShips(list []Ship) map[string]Ship {
	out := map[string]Ship{}
	for _, sh := range list {
		for _, u := range sh.IssueURLs() {
			// A lost ship does not take a claim from one that is afloat.
			if k, ok := ClaimKey(u); ok && (sh.Status != StatusLost || out[k].Status == "" || out[k].Status == StatusLost) {
				out[k] = sh
			}
		}
	}
	return out
}

// holderOf names a holding ship for a refusal; to AdmiralBot, a ship of another fleet is only that fleet.
func holderOf(req launcher.Request, sh Ship) string {
	if req.ByFleet != "" && sh.Fleet != req.ByFleet {
		return "a ship in fleet " + cmpName(sh.FleetName, sh.Fleet)
	}
	return cmpName(sh.Name, sh.Session)
}

// Holder is a ship holding an issue, or a pull request its moored ship carries, in the group; Station and StationID are empty for this station's own.
type Holder struct {
	Ship               Ship
	Station, StationID string
}

// GroupClaims maps each issue claimed on any station of the group (by ClaimKey), and each pull request a paired station's
// moored ship carries (by PRKey), to its holder. This station's claim wins, none of its own is on a pull request,
// and a launch in flight here has only the holder's text as its ship's name.
func (s *Service) GroupClaims() map[string]Holder {
	out := s.peerClaims()
	for k, sh := range claimingShips(append(s.List(), s.Pending()...)) {
		out[k] = Holder{Ship: sh}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, holder := range s.issueLocks {
		if h, held := out[k]; !held || h.StationID != "" {
			out[k] = Holder{Ship: Ship{Name: holder}}
		}
	}
	return out
}

// ownHolder is this station's listed or pending ship, other than self, holding the first claimed of issues.
func (s *Service) ownHolder(issues []string, self string) (Ship, bool) {
	claims := claimingShips(append(s.List(), s.Pending()...))
	for _, u := range issues {
		if sh, held := claims[claimKeyOf(u)]; held && cmpName(sh.Name, sh.Session) != self {
			return sh, true
		}
	}
	return Ship{}, false
}

// ShipFleet is the name of the fleet of a ship this station lists or is starting, else "".
func (s *Service) ShipFleet(session string) string {
	for _, sh := range append(s.List(), s.Pending()...) {
		if sh.Session == session {
			return cmp.Or(sh.FleetName, sh.Fleet)
		}
	}
	return ""
}

// peerClaims is the issues other stations' listed ships hold and the pull requests their moored ships carry; their pending launches are not seen.
func (s *Service) peerClaims() map[string]Holder {
	out := map[string]Holder{}
	if s.StationShips == nil {
		return out
	}
	var names map[string]string
	if s.PairedStations != nil {
		names = s.PairedStations()
	}
	for _, raw := range s.StationShips() {
		var sh Ship
		if json.Unmarshal(raw, &sh) != nil {
			continue
		}
		holder := Holder{Ship: sh, Station: cmp.Or(names[sh.Station], "another station"), StationID: sh.Station}
		for k := range claimingShips([]Ship{sh}) {
			out[k] = holder
		}
		if sh.Status != StatusMoored {
			continue
		}
		for _, pr := range sh.PRs {
			if k, ok := PRKey(pr.URL); ok {
				out[k] = holder
			}
		}
	}
	return out
}

// peerHeld refuses for another station's claim. Fleet keys of two stations are unrelated, so AdmiralBot sees only the fleet's name.
// A pull request's claim reads the same, but for what it is on.
func peerHeld(req launcher.Request, h Holder, what string) *launcher.Error {
	holder := h.Ship.Session
	if req.ByFleet != "" {
		holder = "a ship in fleet " + cmpName(h.Ship.FleetName, h.Ship.Fleet)
	}
	lerr := held(what, holder+" on "+h.Station, h.Ship.Session)
	lerr.HeldStation, lerr.HeldStationID = h.Station, h.StationID
	return lerr
}

// CheckIssueURLs refuses a URL that is not an https GitHub issue on one of hosts, and returns the claim-normalized forms.
func CheckIssueURLs(urls, hosts []string) ([]string, *launcher.Error) {
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		k, ok := ClaimKey(u)
		if ok {
			host := strings.TrimPrefix(k, "https://")
			host = host[:strings.IndexByte(host, '/')]
			ok = strings.HasPrefix(strings.ToLower(strings.TrimSpace(u)), "https://") && slices.Contains(hosts, host)
		}
		if !ok {
			return nil, &launcher.Error{Status: http.StatusBadRequest, Msg: "issues must be https GitHub issue URLs on a host the fleet uses, not " + strconv.Quote(u)}
		}
		out = append(out, k)
	}
	return out, nil
}

// Claims is ClaimsOf over the listed ships, the pending launches and the launches in flight.
func (s *Service) Claims() map[string]string {
	out := ClaimsOf(append(s.List(), s.Pending()...))
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, holder := range s.issueLocks {
		if _, held := out[k]; !held {
			out[k] = holder
		}
	}
	return out
}

// lockIssue takes the in-flight claim on an issue URL for the named launch; when another holds it, ok is false and holder names it.
// A URL that is not an issue is never locked.
func (s *Service) lockIssue(url, holder string) (heldBy string, ok bool) {
	k, isIssue := ClaimKey(url)
	if !isIssue {
		return "", true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, taken := s.issueLocks[k]; taken {
		return h, false
	}
	if s.issueLocks == nil {
		s.issueLocks = map[string]string{}
	}
	s.issueLocks[k] = holder
	return "", true
}

func (s *Service) unlockIssue(url string) {
	if k, ok := ClaimKey(url); ok {
		s.mu.Lock()
		delete(s.issueLocks, k)
		s.mu.Unlock()
	}
}

// Launch is what POST /api/ships does after decoding: clone, admit, LaunchOrder, hold the reservation.
func (s *Service) Launch(ctx context.Context, req launcher.Request) (Ship, *launcher.Error) {
	// Ahead of everything, so that a launch needing no host to start still makes no checkout.
	if lerr := s.Launcher.Outdated(ctx); lerr != nil {
		return Ship{}, lerr
	}
	if f, ok := actor.FleetOf(ctx); ok {
		req.ByFleet = f
		// The server keys an actor's freeform launch on the chat prompt in force; a client-sent id is dropped.
		req.ChatMessage, req.PromptKey = "", ""
		if req.Scout && s.PromptKey != nil {
			req.PromptKey = s.PromptKey(f)
		}
		if req.Source == "" && req.OrderID == "" && len(req.Issues) == 0 && s.ChatPrompt != nil {
			req.ChatMessage = s.ChatPrompt(f)
		}
	}
	if req.Drafting {
		if req.Clone {
			return Ship{}, &launcher.Error{Status: http.StatusBadRequest, Msg: "a drafting ship needs a dir to draft in, not a clone"}
		}
		// A drafting ship always runs With you, so the autopilot gate and cap never see it.
		req.Autopilot = false
	}
	// These need no disk, so a bad request leaves no clone.
	if lerr := checkScout(req); lerr != nil {
		return Ship{}, lerr
	}
	if lerr := launcher.CheckMember(s.Launcher.GOOS, req.Skill.Kind, req.Member); lerr != nil {
		return Ship{}, lerr
	}
	if lerr := launcher.CheckPins(s.Launcher.GOOS, req.Skill.Kind, req.Crew); lerr != nil {
		return Ship{}, lerr
	}
	// The wait holds no lock and no reservation, and comes before admit so the cap counts real ships.
	if needsHost(req) {
		if lerr := s.awaitFleet(ctx, req.Fleet); lerr != nil {
			return Ship{}, lerr
		}
	}
	if req.Clone {
		if req.Dir != "" {
			return Ship{}, &launcher.Error{Status: http.StatusBadRequest, Msg: "send dir or clone, not both"}
		}
		repo, text := "", req.Text
		if req.OrderStation != "" && req.Order != nil {
			text, repo = req.Order.Text, req.Order.Repo
		} else if req.Source != "" {
			var lerr *launcher.Error
			if text, _, repo, _, _, lerr = s.Orders.Order(req.Source, req.OrderID); lerr != nil {
				return Ship{}, lerr
			}
		}
		// A commitment retries after a wait, so it neither clones before it knows there is room nor clones twice.
		if dir := s.rememberedClone(req, repo, text); dir != "" {
			req.Dir = dir
		} else {
			if req.CommitmentKey != "" {
				s.admitMu.Lock()
				release, lerr := s.admit(req)
				s.admitMu.Unlock()
				if lerr != nil {
					return Ship{}, lerr
				}
				release()
			}
			dir, err := s.Launcher.Clone(ctx, req, repo, text)
			if err != nil {
				le, ok := err.(*launcher.Error)
				if !ok {
					le = &launcher.Error{Status: http.StatusInternalServerError, Msg: err.Error()}
				}
				return Ship{}, le
			}
			s.rememberClone(req, dir)
			req.Dir = dir
		}
		req.Clone = false
	}
	if req.Autopilot {
		s.admitMu.Lock()
		defer s.admitMu.Unlock()
	}
	release, lerr := s.admit(req)
	if lerr != nil {
		return Ship{}, lerr
	}
	got, lerr := s.LaunchOrder(req)
	if lerr != nil {
		release()
		return Ship{}, lerr
	}
	if req.Drafting {
		s.markDrafting(got.Session, cmpFirst(got.FirstLaunched, got.Launched), cmpFirst(got.Fleet, req.Fleet), cmpFirst(got.Harness, req.Harness), req.OnInstruction)
	}
	s.releaseWhenListed(got.Session, release)
	return got, nil
}

func (s *Service) serveLaunch(w http.ResponseWriter, r *http.Request) {
	// The launching fleet is read from the body here, since Request keeps it out of every other decode.
	var sent struct {
		launcher.Request
		LaunchingFleet string `json:"launching_fleet"`
		// read here too, so a held launch never saves it
		KnownClosed []string `json:"known_closed"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	if err := dec.Decode(&sent); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	// the actor guard reads this same first value, so anything after it is refused rather than ignored
	if dec.Decode(&struct{}{}) != io.EOF {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: data after the request")
		return
	}
	req := sent.Request
	// a campaign's skill, text and refusals are set by its own route, not the client's
	if req.Source == config.ReservedSourceKey {
		writeError(w, http.StatusBadRequest, "launch a campaign's child through its campaign")
		return
	}
	// a source's order has its own issue; only a launch with no source names issues, and the campaign route sets a slice's itself
	if req.Source != "" && len(req.Issues) > 0 {
		writeError(w, http.StatusBadRequest, "issues go only on a launch with no source")
		return
	}
	// Only a paired station's order is taken as sent; anyone else's is read from this station's sources.
	station := ""
	if s.StationOf != nil {
		station = s.StationOf(r)
	}
	if station == "" || req.Source == "" || r.URL.Query().Has(launcher.FleetLaunchQuery) {
		req.Order = nil
	} else if req.Order == nil {
		writeError(w, http.StatusBadRequest, "a station sends the order it launches")
		return
	} else {
		req.OrderStation = station
	}
	req.SentByStation = station
	// A fleet launch is the station's own fleet's work, so only a launch across a link names the launching fleet.
	// An older relay names no fleet, and half a record would stand the running fleet back with nobody to take over.
	if station != "" && sent.LaunchingFleet != "" && !r.URL.Query().Has(launcher.FleetLaunchQuery) {
		req.LaunchingStation, req.LaunchingFleet = station, sent.LaunchingFleet
	}
	if !req.AutoMerge {
		s.launchRequest(w, r, req, sent.KnownClosed)
		return
	}
	if req.Drafting || req.Scout {
		writeError(w, http.StatusBadRequest, "auto_merge: a drafting ship or a scout opens no pull request of its own to merge")
		return
	}
	if !req.Autopilot {
		writeError(w, http.StatusBadRequest, "auto_merge needs autopilot")
		return
	}
	// A station checks its merge token before a fleet launch, and before any other launch it marks as checked; an older one doesn't.
	if station != "" && (r.URL.Query().Has(launcher.FleetLaunchQuery) || r.URL.Query().Has(launcher.MergeCheckedQuery)) {
		s.launchRequest(w, r, req, sent.KnownClosed)
		return
	}
	// AdmiralBot's request turns it on for its fleet's launch as for a campaign's; anyone else needs the merge token, as it alone merges
	if _, ok := actor.FleetOf(r.Context()); ok {
		s.launchRequest(w, r, req, sent.KnownClosed)
		return
	}
	s.mergeGuarded(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.launchRequest(w, r, req, sent.KnownClosed) })).ServeHTTP(w, r)
}

func (s *Service) launchRequest(w http.ResponseWriter, r *http.Request, req launcher.Request, knownClosed []string) {
	req.Via = viaOf(r)
	req.OnInstruction = req.Via == actor.Via
	var unchecked []launcher.UncheckedURL
	// an order launch carries its source's item, not text AdmiralBot wrote
	if req.OnInstruction && req.Source == "" {
		refused, un := s.ClosedLinks(r.Context(), req.Fleet, append([]string{req.Text}, req.Issues...), knownClosed)
		if refused != nil {
			writeRefusal(w, r, refused)
			return
		}
		unchecked = un
	}
	got, lerr := s.Launch(r.Context(), req)
	if lerr != nil {
		writeRefusal(w, r, lerr)
		return
	}
	if req.OnInstruction {
		ship := launcher.ChatShip{Session: got.Session, Name: got.Name, FirstLaunched: cmpFirst(got.FirstLaunched, got.Launched)}
		if got.Titled { // an untitled ship's title is its prompt's first line, which the line's text already shows
			ship.Title = got.Title
		}
		s.PostChatLaunch(req, ship)
	}
	writeJSON(w, http.StatusCreated, withUnchecked(map[string]any{"ship": got}, unchecked))
}

// PostChatLaunch puts a chat launch's line in its fleet's chat, for a ship started here or on another station.
func (s *Service) PostChatLaunch(req launcher.Request, ship launcher.ChatShip) {
	if s.PostLaunchLine == nil {
		return
	}
	line := LaunchLine{Ship: ship.Session, Name: ship.Name, Title: ship.Title, FirstLaunched: ship.FirstLaunched, Kind: launchKind(req), Reason: req.Reason, Text: req.Text, Station: ship.Station}
	if err := s.PostLaunchLine(req.Fleet, line); err != nil {
		log.Printf("ships: launch line for %s: %v", ship.Session, err)
	}
}

// launchKind is what a chat launch's line calls the ship: scout, quick_ship, commodore, or the skill's name.
func launchKind(req launcher.Request) string {
	switch {
	case req.Scout:
		return "scout"
	case req.Skill.Kind == "commodore":
		return "commodore"
	case req.Skill.Kind == "skill":
		return launcher.TrimSkillMark(req.Skill.Name)
	}
	return "quick_ship"
}

func claimKeyOf(url string) string { k, _ := ClaimKey(url); return k }

func issueHeld(holder, session string) *launcher.Error { return held("issue", holder, session) }

// held keeps the issue_held cause for a pull request too, so routines, campaigns and AdmiralBot hold it without change.
func held(what, holder, session string) *launcher.Error {
	return &launcher.Error{Status: http.StatusConflict, Msg: "this " + what + " already has a ship (" + holder + ")", Cause: launcher.CauseIssueHeld, HeldBy: session}
}

func (s *Service) setUnlistedIssues(key OrderKey, url string, issues []string, chat, routine, commitment, fleet string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.listing[key]; ok {
		u.url, u.issues, u.chat, u.routine, u.commitment, u.fleet = url, issues, chat, routine, commitment, fleet
		s.listing[key] = u
	}
}

func cmpName(name, session string) string {
	if name != "" {
		return name
	}
	return session
}

// IssueURLs is every issue the ship holds: Issues for a slice, else its one URL.
func (sh Ship) IssueURLs() []string {
	if len(sh.Issues) > 0 {
		return sh.Issues
	}
	if sh.URL != "" {
		return []string{sh.URL}
	}
	return nil
}

func splitIssues(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// distinctIssues drops a repeated issue, whatever its spelling, keeping the first.
func distinctIssues(urls []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, u := range urls {
		k := claimKeyOf(u)
		if k == "" {
			k = u
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, u)
		}
	}
	return out
}

// lockIssues takes every issue's in-flight claim or none, and ok is false with the holder when one is taken.
func (s *Service) lockIssues(urls []string, holder string) (heldBy string, ok bool) {
	for i, u := range urls {
		if h, ok := s.lockIssue(u, holder); !ok {
			s.unlockIssues(urls[:i])
			return h, false
		}
	}
	return "", true
}

func (s *Service) unlockIssues(urls []string) {
	for _, u := range urls {
		s.unlockIssue(u)
	}
}

// cloneMarker is the file that keeps a commitment's clone across a wait and a restart.
func cloneMarker(home, key string) string {
	return filepath.Join(home, "commitments", "clones", strings.NewReplacer(":", "-", "/", "-").Replace(key))
}

// rememberedClone is the clone an earlier try of this commitment made, when it is still the expected checkout.
func (s *Service) rememberedClone(req launcher.Request, repo, text string) string {
	if req.CommitmentKey == "" {
		return ""
	}
	b, err := os.ReadFile(cloneMarker(s.Launcher.Home, req.CommitmentKey))
	if err != nil {
		return ""
	}
	fleet, ok := s.Launcher.Config().Fleet(req.Fleet)
	if !ok {
		return ""
	}
	_, want, ok := launcher.CloneTarget(s.Launcher.Config(), fleet, repo, text)
	dir := strings.TrimSpace(string(b))
	if !ok {
		return ""
	}
	if same, err := pathid.Same(dir, want); err != nil || !same {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return ""
	}
	return dir
}

func (s *Service) rememberClone(req launcher.Request, dir string) {
	if req.CommitmentKey == "" {
		return
	}
	m := cloneMarker(s.Launcher.Home, req.CommitmentKey)
	if os.MkdirAll(filepath.Dir(m), 0o755) == nil {
		_ = os.WriteFile(m, []byte(dir), 0o644)
	}
}

// checkScout refuses what a scout never takes: it is a freeform autopilot ship in an existing checkout.
func checkScout(req launcher.Request) *launcher.Error {
	if !req.Scout {
		return nil
	}
	what := ""
	switch {
	case !req.Autopilot:
		return &launcher.Error{Status: http.StatusBadRequest, Msg: "a scout runs in autopilot: send autopilot with scout"}
	case req.Skill.Kind != "none":
		what = "skill"
	case req.Member != "":
		what = "crew member"
	case len(req.Crew) > 0:
		what = "crew pins"
	case len(req.Issues) > 0:
		what = "issues"
	case req.Source != "":
		what = "order source"
	case req.OrderID != "":
		what = "order"
	case req.Clone:
		what = "clone"
	}
	if what != "" {
		return &launcher.Error{Status: http.StatusBadRequest, Msg: "a scout takes no " + what + ": it works freeform in the fleet's existing checkout"}
	}
	return nil
}

// AwaitHost holds a request until the station has been read, and each fleet's server too or past its bound, or the
// request ends. Without tmux the host never reads, so there is nothing to wait for and the caller goes on to its own 503.
func (s *Service) AwaitHost(ctx context.Context) *launcher.Error { return s.awaitRead(ctx, "") }

func (s *Service) awaitRead(ctx context.Context, fleet string) *launcher.Error {
	if s.Launcher.Unavailable != nil {
		lerr := s.Launcher.NoHost("this cannot be done")
		lerr.Wait = WaitHost
		return lerr
	}
	if !s.Launcher.HasHost() {
		return nil
	}
	if lerr := s.Launcher.Outdated(ctx); lerr != nil {
		return lerr
	}
	if err := s.Host.AwaitRead(ctx, fleet); err != nil {
		if lerr := launcher.OutdatedRefusal(err); lerr != nil {
			return lerr
		}
		return &launcher.Error{Status: http.StatusServiceUnavailable, Msg: err.Error(), Wait: WaitHost, Cause: launcher.CauseHost}
	}
	return nil
}

// awaitFleet is AwaitHost for a launch into fleet, which also waits for that fleet's own server.
func (s *Service) awaitFleet(ctx context.Context, fleet string) *launcher.Error {
	if err := sessionhost.AwaitRetired(ctx, s.Host); err != nil {
		return &launcher.Error{Status: http.StatusServiceUnavailable, Msg: err.Error(), Wait: WaitHost, Cause: launcher.CauseHost}
	}
	// A hung server must not hold the request longer than the launch itself would wait for it.
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(s.Launcher.EnsureTimeout, 10*time.Second))
	defer cancel()
	return s.awaitRead(ctx, s.fleetKey(fleet))
}

// fleetKey is the key of the fleet whose server a launch into fleet starts on, "" when there is none to name: the launcher
// refuses such a fleet further on.
func (s *Service) fleetKey(fleet string) string {
	if s.Launcher.Fleets == nil {
		return ""
	}
	f, ok := s.Launcher.Config().Fleet(fleet)
	if !ok {
		return ""
	}
	if _, err := s.Launcher.FleetServer(f.Key); err != nil {
		return ""
	}
	return f.Key
}
