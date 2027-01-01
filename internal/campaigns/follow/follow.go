// Package follow keeps the campaigns an engineer follows: a store under $ADMIRAL_HOME, the reads that
// refresh their trees, the HTTP routes, and the campaign order source that launches a child by hand.
package follow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jbuffin/admiral/internal/campaigns"
	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/repofinder"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

// SourceKey is the order source key campaign ships carry.
const SourceKey = "campaign"

const (
	readTimeout  = 60 * time.Second // one tree read, so a refresh can't run forever
	launchFresh  = time.Minute      // a launch rereads first when the read is older than this
	tickInterval = 5 * time.Minute  // each active campaign is checked for changes this often
)

// PageFloor is how often, at most, opening a campaign's page rereads its tree from GitHub.
var PageFloor = delay.From("ADMIRAL_CAMPAIGN_PAGE_FLOOR", 30*time.Second)

// CampaignCommitment is the open work commitment of a campaign, as the campaign view shows it.
type CampaignCommitment struct {
	ID              string
	TS              time.Time
	Launched        int
	WaitingChildren int
	AutoMerge       bool
	// HeldReason is why the commitment's ready children wait for room; Children carry the reasons that belong to one child.
	HeldReason string
	Children   []CampaignChild
}

// CampaignChild is one child as the commitment's events left it, with the reason it waits or failed.
type CampaignChild struct {
	URL, State, Reason string
}

// Service follows campaigns and launches their children.
type Service struct {
	Store *Store
	// Route names the fleet that owns a repo, as github.Router.Route does.
	Route func(host, nameWithOwner string) string
	// Clients gives the fleet's GitHub client for a host, read fresh on each call.
	Clients func(fleet, host string) (*github.Client, bool)
	// FleetScope gives the GitHub host of a fleet's source and what the fleet claims there, as github.Router.Claims does; false for an unknown fleet.
	FleetScope func(fleet string) (host string, claims github.FleetClaims, ok bool)
	// Ships lists the ships now, to see which child's ship anchored or left.
	Ships func() []ships.Ship
	// Claims maps a ClaimKey to the ship holding that issue.
	Claims func() map[string]string
	// GroupClaims maps a ClaimKey to its holder on any station.
	GroupClaims func() map[string]ships.Holder
	// MaxShipsDefault gives the station's cap for a campaign that sets none.
	MaxShipsDefault func() int
	// Commitment gives the open work commitment on a campaign in a fleet's ledger; nil means none.
	Commitment func(fleet, campaignID string) (CampaignCommitment, bool)
	// Launch is ships.Service.Launch.
	Launch func(ctx context.Context, req launcher.Request) (ships.Ship, *launcher.Error)
	// Next answers every order that is not a campaign's.
	Next ships.Orders
	Now  func() time.Time
	// OnRead runs after a read stored a tree or ended the campaign, and after an unfollow.
	OnRead func()
	// readsEnded runs when a goroutine or request is through reading, so tests can wait instead of polling.
	readsEnded func()

	once   sync.Once
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.Mutex
	reads     map[string]*reader
	tried     map[string]time.Time // the last attempt at a read, good or not, for the floors
	limitedAt time.Time            // when a sweep last stopped at a rate limit
	poke      chan struct{}
	// passes counts the sweeps under way; raised before Tick returns, lowered before reads are signaled ended.
	passes atomic.Int32
}

type shipSeen struct {
	status string
	keys   []string
}

// reader serializes the reads of one campaign.
type reader struct {
	active atomic.Int32 // reads under way, for the view
	mu     sync.Mutex
	dirty  bool // a forced reread asked for while one ran
}

func (s *Service) background() context.Context {
	s.once.Do(func() {
		s.ctx, s.cancel = context.WithCancel(context.Background())
		s.poke = make(chan struct{}, 1)
		s.wg.Add(1)
		go s.watchShips(s.ctx)
	})
	return s.ctx
}

// Close stops the reads under way and waits for them.
func (s *Service) Close() {
	s.background()
	s.cancel()
	s.wg.Wait()
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) reader(id string) *reader {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reads == nil {
		s.reads = map[string]*reader{}
	}
	if s.reads[id] == nil {
		s.reads[id] = &reader{}
	}
	return s.reads[id]
}

func (s *Service) lastTried(f Followed) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := f.ReadAt
	if f.TriedAt.After(last) {
		last = f.TriedAt
	}
	if t := s.tried[f.ID]; t.After(last) {
		return t
	}
	return last
}

// startReread reads the campaign's tree on its own goroutine unless a read is under way; again asks the running
// read to be followed by another, for a change it may have missed.
func (s *Service) startReread(id string, again bool) {
	r := s.reader(id)
	if !r.mu.TryLock() {
		if again {
			s.mu.Lock()
			r.dirty = true
			s.mu.Unlock()
		}
		return
	}
	ctx := s.background()
	s.wg.Add(1)
	r.active.Add(1) // before the goroutine runs, so the answer to the request that started it says reading
	go func() {
		defer s.wg.Done()
		defer s.signalReadsEnded() // runs after active has dropped
		defer r.active.Add(-1)
		for {
			for ctx.Err() == nil {
				_ = s.read(ctx, id)
				if !s.takeDirty(r) {
					break
				}
			}
			r.mu.Unlock()
			// a request that came after the last check but before the unlock must not be lost; dirty stays set
			// until a read, which holds the lock, takes it
			if ctx.Err() != nil || !s.isDirty(r) || !r.mu.TryLock() {
				return
			}
		}
	}()
}

func (s *Service) isDirty(r *reader) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return r.dirty
}

func (s *Service) takeDirty(r *reader) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := r.dirty
	r.dirty = false
	return was
}

// rereadIfOlder reads now, waiting for a read under way, when the last good read is older than age or a
// forced reread is waiting.
func (s *Service) rereadIfOlder(ctx context.Context, id string, age time.Duration) error {
	r := s.reader(id)
	r.mu.Lock()
	err := s.rereadLocked(ctx, id, age, r)
	r.mu.Unlock()
	if s.isDirty(r) { // asked for after the check, while this read held the lock
		s.startReread(id, false)
	}
	s.signalReadsEnded() // only now, so a follow-up already counts as under way
	return err
}

func (s *Service) signalReadsEnded() {
	if s.readsEnded != nil {
		s.readsEnded()
	}
}

func (s *Service) rereadLocked(ctx context.Context, id string, age time.Duration, r *reader) error {
	forced := s.takeDirty(r)
	f, ok := s.Store.Get(id)
	if !ok || f.Ended() || (!forced && !f.ReadAt.IsZero() && s.now().Sub(f.ReadAt) <= age) {
		return nil
	}
	return s.read(ctx, id)
}

// read rereads one campaign's tree and stores the result: a failed read keeps the last good tree and records why.
func (s *Service) read(ctx context.Context, id string) error {
	f, ok := s.Store.Get(id)
	if !ok || f.Ended() {
		return nil
	}
	r := s.reader(id)
	r.active.Add(1)
	defer r.active.Add(-1)
	s.mu.Lock()
	if s.tried == nil {
		s.tried = map[string]time.Time{}
	}
	s.tried[id] = s.now()
	s.mu.Unlock()
	tree, base, err := s.readTree(ctx, f.Fleet, f.URL)
	if err != nil {
		if ctx.Err() != nil {
			return err // shutting down or the caller left: not a failed read
		}
		_ = s.Store.SetRead(id, nil, nil, s.now(), err.Error())
		return err
	}
	if err := s.Store.SetRead(id, tree, base, s.now(), ""); err != nil {
		return err
	}
	if allClosed(tree) {
		_ = s.Store.End(id, s.now())
	}
	s.changed()
	return nil
}

func (s *Service) changed() {
	if s.OnRead != nil {
		s.OnRead()
	}
}

// readTree reads the tree under the issue at url.
func (s *Service) readTree(ctx context.Context, fleet, url string) (*github.TreeNode, *github.Baseline, error) {
	client, ref, err := s.clientFor(fleet, url)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	token, err := client.Token(ctx)
	if err != nil {
		return nil, nil, err
	}
	return client.TreeBaseline(ctx, token, ref.Owner, ref.Repo, ref.Number)
}

// clientFor gives the fleet's GitHub client for the host of the issue at url.
func (s *Service) clientFor(fleet, url string) (*github.Client, campaigns.IssueRef, error) {
	ref, err := campaigns.ParseIssueRef(url)
	if err != nil {
		return nil, ref, err
	}
	host := hostOf(ref)
	client, ok := s.Clients(fleet, host)
	if !ok {
		return nil, ref, fmt.Errorf("fleet %s has no GitHub source for %s", fleet, host)
	}
	if !strings.EqualFold(client.Host(), host) {
		return nil, ref, fmt.Errorf("the GitHub source of fleet %s reads %s, not %s", fleet, client.Host(), host)
	}
	return client, ref, nil
}

// hostOf is the issue's host; owner/repo#n names none and means github.com.
func hostOf(ref campaigns.IssueRef) string {
	if ref.Host == "" {
		return github.DefaultHost
	}
	return strings.ToLower(ref.Host)
}

// allClosed is true when the parent and every issue under it, nested parents too, is closed.
func allClosed(n *github.TreeNode) bool {
	if n == nil || !n.Closed || n.Unreadable > 0 {
		return false
	}
	for _, c := range n.Children {
		if !allClosed(c) {
			return false
		}
	}
	return true
}

// Run ticks until ctx is done.
func (s *Service) Run(ctx context.Context) {
	s.Tick()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.Tick()
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) Connected(c *server.Client) {}

// ShipsChanged is the ships' OnChange hook. It only pokes the service's goroutine, which lists the ships and
// reads the store, so it never waits on either; pokes that come together are one.
func (s *Service) ShipsChanged() {
	if s.Ships == nil {
		return
	}
	s.background()
	select {
	case s.poke <- struct{}{}:
	default:
	}
}

func (s *Service) shipsNow() map[string]shipSeen {
	cur := map[string]shipSeen{}
	for _, sh := range s.Ships() {
		var keys []string
		for _, u := range sh.IssueURLs() {
			if k, ok := ships.ClaimKey(u); ok {
				keys = append(keys, k)
			}
		}
		if len(keys) > 0 {
			id := sh.Session
			if id == "" {
				id = sh.Name
			}
			cur[id] = shipSeen{sh.Status, keys}
		}
	}
	return cur
}

// watchShips diffs each snapshot with the one before: a child's ship that anchored, is sailing off or is gone
// rereads the campaign holding the child.
func (s *Service) watchShips(ctx context.Context) {
	defer s.wg.Done()
	var prev map[string]shipSeen
	for {
		select {
		case <-s.poke:
		case <-ctx.Done():
			return
		}
		cur := s.shipsNow()
		was := prev
		prev = cur
		left := map[string]bool{}
		for id, w := range was {
			now, present := cur[id]
			if !present || (leaving(now.status) && !leaving(w.status)) {
				for _, k := range w.keys {
					left[k] = true
				}
			}
		}
		if len(left) == 0 {
			continue
		}
		for _, f := range s.Store.List() {
			if !f.Ended() && hasChild(f.Tree, left) {
				s.startReread(f.ID, true)
			}
		}
	}
}

func leaving(status string) bool {
	return status == ships.StatusAnchored || status == ships.StatusSailingOff || status == ships.StatusLost
}

func hasChild(n *github.TreeNode, keys map[string]bool) bool {
	if n == nil {
		return false
	}
	if k, ok := ships.ClaimKey(n.URL); ok && keys[k] {
		return true
	}
	for _, c := range n.Children {
		if hasChild(c, keys) {
			return true
		}
	}
	return false
}

// view folds the campaign's tree with the live claims and the stored overrides.
func (s *Service) view(f Followed) campaigns.Campaign {
	return s.viewOf(f, s.takeClaims())
}

// claimMaps is both claim maps, read once for a request because reading one lists every ship.
type claimMaps struct {
	own   map[string]string
	group map[string]ships.Holder
}

func (s *Service) takeClaims() claimMaps {
	c := claimMaps{group: s.groupClaims()}
	if s.Claims != nil {
		c.own = s.Claims()
	}
	return c
}

func (s *Service) viewOf(f Followed, taken claimMaps) campaigns.Campaign {
	claims, stations, lost := map[string]string{}, map[string]campaigns.Station{}, map[string]bool{}
	held, group := taken.own, taken.group
	var walk func(n *github.TreeNode)
	walk = func(n *github.TreeNode) {
		if k, ok := ships.ClaimKey(n.URL); ok {
			if group[k].Ship.Status == ships.StatusLost {
				lost[n.URL] = true
			}
			if held[k] != "" {
				claims[n.URL] = held[k]
			} else if h := group[k]; h.Station != "" {
				claims[n.URL], stations[n.URL] = h.Ship.Name, campaigns.Station{Name: h.Station, ID: h.StationID}
				if h.Ship.Name == "" {
					claims[n.URL] = h.Ship.Session
				}
			} else if slices.Contains(f.StationPRs, k) {
				claims[n.URL] = "" // underway, with no ship to name
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	if f.Tree != nil {
		walk(f.Tree)
	}
	return campaigns.Build(campaigns.Input{Tree: f.Tree, Claims: claims, Stations: stations, Lost: lost, Overrides: f.Overrides})
}

// KeepStationPRs remembers which children's ships on station have a pull request, so removing the station doesn't
// offer them again. Run it while the station's ships are still listed.
func (s *Service) KeepStationPRs(station string) error {
	group := s.groupClaims()
	var errs []error
	for _, f := range s.Store.List() {
		var keys []string
		var walk func(n *github.TreeNode)
		walk = func(n *github.TreeNode) {
			if n == nil {
				return
			}
			if k, ok := ships.ClaimKey(n.URL); ok {
				if h := group[k]; h.StationID == station && len(h.Ship.PRs) > 0 {
					keys = append(keys, k)
				}
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(f.Tree)
		if len(keys) > 0 {
			errs = append(errs, s.Store.keepPRs(f.ID, keys))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) groupClaims() map[string]ships.Holder {
	if s.GroupClaims == nil {
		return nil
	}
	return s.GroupClaims()
}

func find(n *campaigns.Node, url string) *campaigns.Node {
	if n == nil {
		return nil
	}
	if sameIssue(n.URL, url) {
		return n
	}
	for _, c := range n.Children {
		if got := find(c, url); got != nil {
			return got
		}
	}
	return nil
}

// OrderID is the order id of a campaign child: the campaign's id, a slash and the child's issue URL, so the
// same child in two campaigns is two orders.
func OrderID(campaignID, childURL string) string { return campaignID + "/" + childURL }

// SliceOrderID is the order id of a slice: the campaign's id, a slash and the children's URLs in launch order,
// comma-separated; a child in the first one's repo is written as its issue number alone.
func SliceOrderID(campaignID string, urls []string) string {
	first := urls[0]
	prefix := first[:strings.LastIndex(first, "/")+1]
	parts := []string{first}
	for _, u := range urls[1:] {
		if rest, ok := strings.CutPrefix(u, prefix); ok && isDigits(rest) {
			u = rest
		}
		parts = append(parts, u)
	}
	return campaignID + "/" + strings.Join(parts, ",")
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// sliceURLs recovers the children's URLs from the part of a slice order id after the campaign's id.
func sliceURLs(rest string) []string {
	parts := strings.Split(rest, ",")
	first := parts[0]
	prefix := first[:strings.LastIndex(first, "/")+1]
	for i := 1; i < len(parts); i++ {
		if isDigits(parts[i]) {
			parts[i] = prefix + parts[i]
		}
	}
	return parts
}

// childrenOf finds the children an order id names in its campaign: one for a child's id, two or more for a slice's.
func (s *Service) childrenOf(orderID string) (Followed, []*campaigns.Node, *launcher.Error) {
	id, rest, ok := strings.Cut(orderID, "/")
	if !ok {
		return Followed{}, nil, orderError(http.StatusNotFound, "a campaign order id is <campaign id>/<child URL>")
	}
	f, ok := s.Store.Get(id)
	if !ok {
		return Followed{}, nil, orderError(http.StatusNotFound, "no such campaign")
	}
	if f.Ended() {
		return Followed{}, nil, orderError(http.StatusConflict, "this campaign has ended")
	}
	urls := []string{rest}
	if strings.Contains(rest, ",") {
		urls = sliceURLs(rest)
	}
	root := s.view(f).Root
	nodes := make([]*campaigns.Node, 0, len(urls))
	for _, u := range urls {
		n := find(root, u)
		if n == nil {
			return Followed{}, nil, orderError(http.StatusNotFound, "that issue is not in this campaign")
		}
		nodes = append(nodes, n)
	}
	return f, nodes, nil
}

// sliceText names every child URL, one per line, and nothing GitHub holds.
func sliceText(nodes []*campaigns.Node) string {
	urls := make([]string, 0, len(nodes))
	for _, n := range nodes {
		urls = append(urls, n.URL)
	}
	return strings.Join(urls, "\n")
}

func sliceTitle(nodes []*campaigns.Node) string {
	return nodes[0].Title + " +" + strconv.Itoa(len(nodes)-1)
}

func orderError(status int, msg string) *launcher.Error {
	return &launcher.Error{Status: status, Msg: msg}
}

// Stack hands every order to Next: a campaign child sits in no GitHub stack.
func (s *Service) Stack(source, id string) (number int, url string, ok bool) {
	if source == SourceKey || s.Next == nil {
		return 0, "", false
	}
	return s.Next.Stack(source, id)
}

// StackPRs hands every order to Next, for the same reason as Stack.
func (s *Service) StackPRs(source, id string) []string {
	if source == SourceKey || s.Next == nil {
		return nil
	}
	return s.Next.StackPRs(source, id)
}

// Order answers for a campaign child (source SourceKey, id from OrderID) and hands the rest to Next.
func (s *Service) Order(source, id string) (text, title, repo, url, panel string, err *launcher.Error) {
	if source != SourceKey {
		if s.Next == nil {
			return "", "", "", "", "", orderError(http.StatusNotFound, "unknown order source "+source)
		}
		return s.Next.Order(source, id)
	}
	f, nodes, lerr := s.childrenOf(id)
	if lerr != nil {
		return "", "", "", "", "", lerr
	}
	for _, n := range nodes {
		if n.Root && len(nodes) > 1 {
			return "", "", "", "", "", orderError(http.StatusBadRequest, rootInSlice(n.URL))
		}
		if n.Parent && !n.Root {
			return "", "", "", "", "", orderError(http.StatusBadRequest, "that issue is a parent; launch one of its children")
		}
	}
	n := nodes[0]
	if len(nodes) > 1 {
		return sliceText(nodes), sliceTitle(nodes), s.repoFor(f, n), n.URL, f.ID, nil
	}
	return launchText(n), n.Title, s.repoFor(f, n), n.URL, f.ID, nil
}

// launchText is what the launcher puts after the skill: the wayfinder map and ticket, or the ticket URL;
// with no skill the title and URL, so the ship knows what it was handed.
func launchText(n *campaigns.Node) string {
	switch {
	case n.Skill.Args != "":
		return n.Skill.Args
	case n.Skill.Kind == "none":
		return n.Title + " " + n.URL
	}
	return n.URL
}

// repoFor is the repo a child's launch preselects or clones: the work repo for a child filed in the parent's
// repo, else the child's own.
func (s *Service) repoFor(f Followed, n *campaigns.Node) string {
	if ref, err := campaigns.ParseIssueRef(f.URL); err == nil {
		if f.WorkRepo != "" && f.Tree != nil && strings.EqualFold(n.Repo, f.Tree.Repo) {
			return repoURL(f.WorkRepo)
		}
		return "https://" + hostOf(ref) + "/" + n.Repo
	}
	return ""
}

// repoURL gives a stored work repo in the https form repofinder reads; host/owner/repo gets its scheme.
func repoURL(s string) string {
	if strings.Contains(s, "://") || strings.Contains(s, "@") {
		return s
	}
	return "https://" + s
}

func validRepo(s string) bool {
	_, ok := repofinder.Identity(repoURL(s))
	return ok
}

// Launched triggers a reread of the child's campaign.
func (s *Service) Launched(source, id string) {
	if source != SourceKey {
		if s.Next != nil {
			s.Next.Launched(source, id)
		}
		return
	}
	if f, _, lerr := s.childrenOf(id); lerr == nil {
		s.startReread(f.ID, true)
	}
}
