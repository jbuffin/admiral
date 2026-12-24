package follow

import (
	"encoding/json"
	"github.com/jbuffin/admiral/internal/github"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestFollowRoutesToAFleetReadsTheTreeAndLaunchesNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	if c.ID == "" || c.URL != rootURL || c.Fleet != "work" || c.Ended {
		t.Errorf("followed campaign = %+v, want id, the parent's URL, fleet work, not ended", c)
	}
	if len(r.routed) != 1 || r.routed[0] != "github.com acme/widgets" {
		t.Errorf("Route calls = %v, want one for github.com acme/widgets", r.routed)
	}
	if c.Root == nil || c.Root.Number != 20 || !c.Root.Parent {
		t.Fatalf("root = %+v, want the parent read", c.Root)
	}
	if c.Progress.Closed != 1 || c.Progress.Total != 7 {
		t.Errorf("progress = %+v, want 1 of 7 launchable children closed", c.Progress)
	}
	for num, want := range map[int]string{21: "ready", 22: "blocked", 23: "done", 25: "claimed-no-ship"} {
		if got := c.Root.find(num); got == nil || got.Status != want {
			t.Errorf("child %d = %+v, want status %s", num, got, want)
		}
	}
	if n := c.Root.find(26); n == nil || !n.Parent || n.Status != "" || n.find(27) == nil {
		t.Errorf("nested parent 26 = %+v, want a parent with no status holding 27", n)
	}
	if c.Root.find(21).Mode != "without-you" || c.Root.find(21).Skill.Kind != "commodore" {
		t.Errorf("child 21 mode/skill = %+v, want without-you + commodore from ready-for-agent", c.Root.find(21))
	}
	if got := r.launches(); len(got) != 0 {
		t.Errorf("following launched %v; following only reads", got)
	}
}

func TestFollowingTheSameCampaignTwiceReturnsTheFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	first := r.follow(rootURL)
	code, body := r.do("POST", "/api/campaigns", map[string]string{"reference": "acme/widgets#20"})
	var again campaignJSON
	_ = json.Unmarshal(body, &again)
	if code != http.StatusOK || again.ID != first.ID {
		t.Errorf("second follow = %d %s, want 200 with campaign %s", code, body, first.ID)
	}
	_, list := r.do("GET", "/api/campaigns", nil)
	if n := strings.Count(string(list), `"`+first.ID+`"`); n != 1 {
		t.Errorf("campaign list names %s %d times, want once: %s", first.ID, n, list)
	}
}

func TestFollowRefusesAReferenceWhoseHostTheFleetDoesNotHave(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	r.hasHost = func(h string) bool { return h == "github.com" }
	for _, ref := range []string{"https://ghe.example.com/acme/widgets/issues/20"} {
		code, body := r.do("POST", "/api/campaigns", map[string]string{"reference": ref})
		if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Errorf("follow %q = %d %s, want a 400 or 422 refusal", ref, code, body)
		}
	}
	if n := r.gh.rootReads(); n != 0 {
		t.Errorf("a refused follow still read the tree %d times", n)
	}
	if _, list := r.do("GET", "/api/campaigns", nil); strings.Contains(string(list), "acme/widgets") {
		t.Errorf("a refused follow was stored: %s", list)
	}
}

func TestFollowComparesTheHostIgnoringCase(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow("https://GitHub.com/acme/widgets/issues/20")
	if c.Root == nil || c.Root.Number != 20 {
		t.Errorf("a differently cased host was not accepted: %+v", c)
	}
}

func TestShortReferenceMeansGitHubDotCom(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	r.hasHost = func(h string) bool { return false }
	code, body := r.do("POST", "/api/campaigns", map[string]string{"reference": "acme/widgets#20"})
	if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
		t.Errorf("owner/repo#n with no github.com source = %d %s, want a 400 or 422 refusal", code, body)
	}
	r.hasHost = func(h string) bool { return h == "github.com" }
	r.follow("acme/widgets#20")
	if len(r.hostSeen) == 0 || r.hostSeen[len(r.hostSeen)-1] != "github.com" {
		t.Errorf("hosts asked of Clients = %v, want github.com for owner/repo#n", r.hostSeen)
	}
}

func TestUnfollowEndsTheCampaignAndKeepsItReadable(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	if code, body := r.do("POST", "/api/campaigns/"+c.ID+"/unfollow", nil); code != http.StatusOK {
		t.Fatalf("unfollow = %d %s", code, body)
	}
	if got := r.get(c.ID); !got.Ended || got.Root == nil {
		t.Errorf("after unfollow: %+v, want ended and still readable", got)
	}
	_, active := r.do("GET", "/api/campaigns?ended=false", nil)
	_, ended := r.do("GET", "/api/campaigns?ended=true", nil)
	if strings.Contains(string(active), c.ID) || !strings.Contains(string(ended), c.ID) {
		t.Errorf("ended=false lists %s, ended=true lists %s; want the campaign only under ended", active, ended)
	}
	r.clock.Advance(31 * time.Minute)
	reads := r.gh.rootReads()
	r.svc.Tick()
	r.holds("an ended campaign was reread", func() bool { return r.gh.rootReads() > reads })
}

func TestOverrideAndWorkRepoRoutesChangeWhatTheCampaignShows(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	body := map[string]any{"child_url": issURL(21), "mode": "with-you"}
	if code, b := r.do("PUT", "/api/campaigns/"+c.ID+"/override", body); code != http.StatusOK {
		t.Fatalf("override = %d %s", code, b)
	}
	if code, b := r.do("PUT", "/api/campaigns/"+c.ID+"/work-repo", map[string]string{"repo": "https://github.com/acme/work"}); code != http.StatusOK {
		t.Fatalf("work-repo = %d %s", code, b)
	}
	got := r.get(c.ID)
	if n := got.Root.find(21); n.Mode != "with-you" || n.Skill.Kind != "commodore" {
		t.Errorf("child 21 after override = %+v, want with-you on its label skill, Commodore", n)
	}
	if got.WorkRepo != "https://github.com/acme/work" {
		t.Errorf("work repo = %q, want the one set", got.WorkRepo)
	}
}

func TestOrderAnswersACampaignChildAndPassesOthersOn(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	next := &recordingOrders{}
	r.svc.Next = next
	c := r.follow(rootURL)
	r.do("PUT", "/api/campaigns/"+c.ID+"/work-repo", map[string]string{"repo": "https://github.com/acme/work"})

	cases := []struct {
		child            int
		text, title, url string
		repo             string
	}{
		{24, rootURL + " " + issURL(24), "Issue 24", issURL(24), "https://github.com/acme/work"},
		{27, issURL(27), "Issue 27", issURL(27), "https://github.com/acme/work"},
		{28, "Issue 28 https://github.com/acme/other/issues/28", "Issue 28", "https://github.com/acme/other/issues/28", "https://github.com/acme/other"},
	}
	for _, tc := range cases {
		text, title, repo, url, panel, err := r.svc.Order(SourceKey, OrderID(c.ID, tc.url))
		if err != nil || text != tc.text || title != tc.title || url != tc.url || repo != tc.repo || panel != c.ID {
			t.Errorf("Order(campaign, %d) = text %q title %q repo %q url %q panel %q err %v\nwant text %q title %q repo %q url %q panel %q",
				tc.child, text, title, repo, url, panel, err, tc.text, tc.title, tc.repo, tc.url, c.ID)
		}
	}
	if _, _, _, _, _, err := r.svc.Order("jira", "PROJ-1"); err != nil || next.last != "jira PROJ-1" {
		t.Errorf("an order of another source did not reach Next: last %q err %v", next.last, err)
	}
}

type recordingOrders struct{ last string }

func (o *recordingOrders) Order(source, id string) (text, title, repo, url, panel string, err *launcher.Error) {
	o.last = source + " " + id
	return "", "", "", "", "", nil
}
func (*recordingOrders) Stack(source, id string) (int, string, bool) { return 0, "", false }
func (*recordingOrders) StackPRs(source, id string) []string         { return nil }

func (o *recordingOrders) Launched(source, id string) {}

func TestOrderPrefersTheWorkRepoThenTheChildsOwn(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.do("PUT", "/api/campaigns/"+c.ID+"/work-repo", map[string]string{"repo": "https://github.com/acme/work"})
	_, _, repo, _, _, err := r.svc.Order(SourceKey, OrderID(c.ID, issURL(21)))
	if err != nil || repo != "https://github.com/acme/work" {
		t.Errorf("repo = %q err %v, want the work repo first", repo, err)
	}
}

func TestLaunchedAnOrderRereadsTheCampaign(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	before := r.gh.rootReads()
	r.svc.Launched(SourceKey, OrderID(c.ID, issURL(21)))
	r.reaches("a reread after Launched", func() bool { return r.gh.rootReads() > before })
}

func TestLaunchHandsTheLauncherAClaimedSourceOrderWithAutopilotOff(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	code, body := r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/widgets", "autopilot": true})
	if code != http.StatusCreated {
		t.Fatalf("launch = %d %s, want 201", code, body)
	}
	got := r.launches()
	if len(got) != 1 {
		t.Fatalf("Launch called %d times, want once", len(got))
	}
	q := got[0]
	if q.Source != SourceKey || q.OrderID != OrderID(c.ID, issURL(21)) || q.Fleet != "work" || q.Harness != "claude" {
		t.Errorf("request = %+v, want source campaign, order id campaign/child URL, fleet work, harness claude", q)
	}
	if q.Skill.Kind != "commodore" || q.Autopilot {
		t.Errorf("skill %+v autopilot %v, want commodore with Autopilot false even though the body asked for it", q.Skill, q.Autopilot)
	}
}

func TestLaunchUsesTheModeRowsSkill(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	for _, tc := range []struct {
		child int
		kind  string
		name  string
	}{{24, "skill", "wayfinder"}, {27, "skill", "wayfinder"}, {28, "none", ""}} {
		if code, body := r.launch(c.ID, map[string]any{"child_url": r.get(c.ID).Root.find(tc.child).URL, "harness": "claude", "dir": "/work/x"}); code != http.StatusCreated {
			t.Fatalf("launch %d = %d %s", tc.child, code, body)
		}
	}
	got := r.launches()
	if len(got) != 3 {
		t.Fatalf("Launch called %d times, want 3", len(got))
	}
	for i, want := range []struct{ kind, name string }{{"skill", "wayfinder"}, {"skill", "wayfinder"}, {"none", ""}} {
		if got[i].Skill.Kind != want.kind || got[i].Skill.Name != want.name {
			t.Errorf("launch %d skill = %+v, want %+v", i, got[i].Skill, want)
		}
	}
}

func TestLaunchRefusesWhatIsNotLaunchable(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.mu.Lock()
	r.claims[issURL(21)] = "bold-heron"
	r.mu.Unlock()
	for _, tc := range []struct {
		name  string
		child int
		extra map[string]any
		code  int
		want  string
	}{
		{"done", 23, nil, http.StatusConflict, ""},
		{"nested parent", 26, nil, http.StatusBadRequest, ""},
		{"held by a ship", 21, nil, http.StatusConflict, "bold-heron"},
		{"blocked", 22, nil, http.StatusConflict, issURL(21)},
		{"claimed with no ship", 25, nil, http.StatusConflict, ""},
		{"not in the campaign", 99, nil, http.StatusNotFound, ""},
	} {
		body := map[string]any{"child_url": issURL(tc.child), "harness": "claude", "dir": "/work/x"}
		code, msg := r.launch(c.ID, body)
		if code != tc.code || !strings.Contains(msg, tc.want) {
			t.Errorf("%s: launch = %d %s, want %d naming %q", tc.name, code, msg, tc.code, tc.want)
		}
	}
	if got := r.launches(); len(got) != 0 {
		t.Errorf("a refused launch still reached Launch: %v", got)
	}
	code, msg := r.launch(c.ID, map[string]any{"child_url": issURL(25), "harness": "claude", "dir": "/work/x", "start_anyway": true})
	if code != http.StatusCreated {
		t.Errorf("claimed-no-ship with start_anyway = %d %s, want 201", code, msg)
	}
}

func TestLaunchAnywayOnAChildWithAShipPassesAnywayOn(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.mu.Lock()
	r.claims[issURL(21)] = "bold-heron"
	r.mu.Unlock()
	body := map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"}
	if code, msg := r.launch(c.ID, body); code != http.StatusConflict || !strings.Contains(msg, "already has a ship") {
		t.Errorf("launch without anyway = %d %s, want 409 already has a ship", code, msg)
	}
	if got := r.launches(); len(got) != 0 {
		t.Fatalf("the refused launch reached Launch: %v", got)
	}
	body["anyway"] = true
	if code, msg := r.launch(c.ID, body); code != http.StatusCreated {
		t.Fatalf("launch with anyway = %d %s, want 201", code, msg)
	}
	got := r.launches()
	if len(got) != 1 || !got[0].Anyway {
		t.Errorf("Launch got %+v, want one request with Anyway true", got)
	}
}

func TestOrdinaryLaunchOfAReadyChildRecordsAnywayFalse(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	if code, msg := r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"}); code != http.StatusCreated {
		t.Fatalf("launch = %d %s, want 201", code, msg)
	}
	got := r.launches()
	if len(got) != 1 || got[0].Anyway {
		t.Errorf("Launch got %+v, want one request with Anyway false", got)
	}
}

func TestLaunchRereadsWhenTheLastReadIsOverAMinuteOld(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	closed := fixtureTree()
	closed.kids[0].closed = true
	r.gh.set(closed)
	r.clock.Advance(30 * time.Second)
	reads := r.gh.rootReads()
	if code, _ := r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"}); code != http.StatusCreated || r.gh.rootReads() != reads {
		t.Errorf("a 30 s old read was reread (reads %d to %d) or the launch refused (%d)", reads, r.gh.rootReads(), code)
	}
	r.clock.Advance(2 * time.Minute)
	if code, msg := r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"}); code != http.StatusConflict || r.gh.rootReads() <= reads {
		t.Errorf("after 2 min the launch = %d %s with %d reads, want it to reread, see the child closed and refuse with 409", code, msg, r.gh.rootReads())
	}
}

func TestOpeningTheCampaignRereadsNoMoreOftenThanEvery30Seconds(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	reads := r.gh.rootReads()
	r.clock.Advance(10 * time.Second)
	r.get(c.ID)
	r.holds("opening the page within 30 s reread the tree", func() bool { return r.gh.rootReads() > reads })
	r.clock.Advance(25 * time.Second)
	r.get(c.ID)
	r.reaches("a reread once 30 s passed", func() bool { return r.gh.rootReads() > reads })
}

func TestOnlyOneRereadRunsAtATime(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	g := r.gh.hold(rootKey)
	reads := r.gh.rootReads()
	r.clock.Advance(time.Minute)
	for i := 0; i < 5; i++ {
		r.get(c.ID)
	}
	g.release()
	r.idle()
	if got := r.gh.rootReads() - reads; got > 1 {
		t.Errorf("%d rereads started while one was in flight, want at most 1", got)
	}
}

func TestAChildShipAnchoringOrLeavingRereadsTheCampaign(t *testing.T) {
	t.Parallel()
	child := func(status string) ships.Ship {
		return ships.Ship{Name: "calm-otter", Status: status, URL: issURL(21), Source: SourceKey}
	}
	// its first issue is elsewhere: only a later one is a child of the campaign
	slice := func(status string) ships.Ship {
		other := "https://github.com/other/repo/issues/1"
		return ships.Ship{Name: "slice", Status: status, URL: other, Issues: []string{other, issURL(21)}}
	}
	for _, tc := range []struct {
		name         string
		before       []ships.Ship
		after        []ships.Ship
		wantRereread bool
	}{
		{"child ship anchors", []ships.Ship{child("underway")}, []ships.Ship{child("anchored")}, true},
		{"child ship is gone", []ships.Ship{child("underway")}, nil, true},
		{"child ship is lost", []ships.Ship{child("underway")}, []ships.Ship{child("lost")}, true},
		{"child ship stays lost", []ships.Ship{child("lost")}, []ships.Ship{child("lost")}, false},
		{"child ship needs you", []ships.Ship{child("underway")}, []ships.Ship{child("needs_you")}, false},
		{"slice ship anchors", []ships.Ship{slice("underway")}, []ships.Ship{slice("anchored")}, true},
		{"slice ship is gone", []ships.Ship{slice("underway")}, nil, true},
		{"unrelated ship anchors", []ships.Ship{{Name: "x", Status: "underway", URL: "https://github.com/other/repo/issues/1"}}, []ships.Ship{{Name: "x", Status: "anchored", URL: "https://github.com/other/repo/issues/1"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, fixtureTree())
			r.follow(rootURL)
			r.setShips(tc.before...)
			r.shipsChanged()
			r.holds("the baseline snapshot caused a reread", func() bool { return r.gh.rootReads() > 1 })
			r.setShips(tc.after...)
			if tc.wantRereread {
				r.shipsChanged()
				r.reaches("a reread after the child's ship changed", func() bool { return r.gh.rootReads() > 1 })
			} else {
				r.shipsChanged()
				r.holds("an unrelated change caused a reread", func() bool { return r.gh.rootReads() > 1 })
			}
		})
	}
}

func TestShipsChangedDoesNotBlockOnTheReread(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	var holding atomic.Bool
	release, entered := make(chan struct{}), make(chan struct{})
	enter := sync.OnceFunc(func() { close(entered) })
	clients := r.svc.Clients
	r.svc.Clients = func(fleet, host string) (*github.Client, bool) {
		if holding.Load() {
			enter()
			<-release
		}
		return clients(fleet, host)
	}
	unblock := sync.OnceFunc(func() { close(release) })
	// Registered after the rig's Close, so a failure lets the held read go before Close waits for it.
	t.Cleanup(unblock)
	r.follow(rootURL)
	r.setShips(ships.Ship{Name: "calm-otter", Status: "underway", URL: issURL(21)})
	r.shipsChanged()
	r.idle()
	holding.Store(true)
	r.setShips()
	// Nothing times the held read out, so a ShipsChanged that waits for it never returns.
	r.svc.ShipsChanged()
	await(t, "the reread to start", entered)
	if !r.reading() {
		t.Error("the reread is held but the campaign does not say it is reading")
	}
	unblock()
	r.idle()
}

func TestTickChecksEveryFiveMinutesByTheInjectedClock(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	r.follow(rootURL)
	if n := r.sent(func() { r.sweep(4 * time.Minute) }); n != 0 {
		t.Errorf("a tick before 5 min made %d requests", n)
	}
	if n := r.sent(func() { r.sweep(time.Minute) }); n == 0 {
		t.Error("the tick at 5 min asked nothing")
	}
}

func TestAFailedRereadKeepsTheLastTreeAndShowsTheError(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	if err := writeFail(r.gh, "acme_widgets_20", "gh: HTTP 502"); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(31 * time.Minute)
	r.svc.Tick()
	r.reaches("the read error showing", func() bool { return r.get(c.ID).ReadErr != "" })
	if got := r.get(c.ID); got.Root == nil || got.Root.find(21) == nil {
		t.Errorf("after a failed read the tree is %+v, want the last good tree kept", got.Root)
	}
}

func TestACampaignEndsWhenEveryNodeIsClosed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		tree func() iss
		ends bool
	}{
		{"every node closed", func() iss { return closeAll(fixtureTree(), true, true) }, true},
		{"root closed, children open", func() iss { t := fixtureTree(); t.closed = true; return t }, false},
		{"leaves closed under an open root", func() iss { return closeAll(fixtureTree(), false, true) }, false},
		{"root and leaves closed, nested parent open", func() iss {
			t := closeAll(fixtureTree(), true, true)
			t.kids[5].closed = false
			return t
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, fixtureTree())
			c := r.follow(rootURL)
			r.gh.set(tc.tree())
			r.clock.Advance(31 * time.Minute)
			r.svc.Tick()
			if tc.ends {
				r.reaches("the campaign ending", func() bool { return r.get(c.ID).Ended })
			} else {
				r.holds("the campaign ended while work is open", func() bool { return r.get(c.ID).Ended })
			}
		})
	}
}

func closeAll(i iss, root, leaves bool) iss {
	if len(i.kids) == 0 {
		i.closed = leaves
		return i
	}
	i.closed = root
	kids := make([]iss, len(i.kids))
	for k, c := range i.kids {
		kids[k] = closeAll(c, root, leaves)
	}
	i.kids = kids
	return i
}

func writeFail(g *fakeGH, key, msg string) error {
	return writeFile(g.dir+"/resp/"+key+".fail", msg)
}

func TestCloneLaunchCarriesTheRepoInTheLaunchersIdentityForm(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.do("PUT", "/api/campaigns/"+c.ID+"/work-repo", map[string]string{"repo": "https://github.com/Acme/Work"})
	if code, body := r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "clone": true}); code != http.StatusCreated {
		t.Fatalf("clone launch = %d %s, want 201", code, body)
	}
	if code, body := r.launch(c.ID, map[string]any{"child_url": issURL(24), "harness": "claude", "clone": true, "clone_repo": "github.com/acme/shown"}); code != http.StatusCreated {
		t.Fatalf("clone launch with clone_repo = %d %s, want 201", code, body)
	}
	got := r.launches()
	if len(got) != 2 || !got[0].Clone || got[0].CloneRepo != "github.com/acme/work" || got[1].CloneRepo != "github.com/acme/shown" {
		t.Errorf("launches = %+v, want clone with host/owner/repo %q, and the form's clone_repo passed through", got, "github.com/acme/work")
	}
}

func TestTheWorkRepoIsKeptAsItsIdentityWithoutUserinfo(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	code, body := r.do("PUT", "/api/campaigns/"+c.ID+"/work-repo", map[string]string{"repo": "https://user:fake-secret-1@github.com/acme/work?x=1"})
	if code != http.StatusOK || strings.Contains(string(body), "fake-secret-1") {
		t.Fatalf("work-repo = %d %s, want 200 with no userinfo in the answer", code, body)
	}
	if got := r.get(c.ID).WorkRepo; got != "https://github.com/acme/work" {
		t.Errorf("work repo = %q, want https://github.com/acme/work", got)
	}
}

func TestTheSameChildInTwoCampaignsLaunchesWithEachCampaignsOwnChoices(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	a := r.follow(rootURL)
	other := iss{num: 30, labels: []string{"wayfinder:map"}, kids: []iss{{num: 21, labels: []string{"ready-for-agent"}}}}
	r.gh.set(other)
	b := r.follow(issURL(30))
	r.do("PUT", "/api/campaigns/"+a.ID+"/work-repo", map[string]string{"repo": "https://github.com/acme/worka"})
	r.do("PUT", "/api/campaigns/"+b.ID+"/work-repo", map[string]string{"repo": "https://github.com/acme/workb"})
	r.do("PUT", "/api/campaigns/"+b.ID+"/override", map[string]any{"child_url": issURL(21), "mode": "with-you"})
	if a21, b21 := r.get(a.ID).Root.find(21), r.get(b.ID).Root.find(21); a21.Mode != "without-you" || b21.Mode != "with-you" {
		t.Errorf("child 21 modes = %q in A and %q in B, want without-you and with-you", a21.Mode, b21.Mode)
	}

	for id, want := range map[string]struct{ kind, repo string }{a.ID: {"commodore", "https://github.com/acme/worka"}, b.ID: {"commodore", "https://github.com/acme/workb"}} {
		text, _, repo, _, panel, err := r.svc.Order(SourceKey, OrderID(id, issURL(21)))
		if err != nil || repo != want.repo || panel != id {
			t.Errorf("Order in campaign %s = repo %q panel %q err %v, want repo %q and its own panel", id, repo, panel, err, want.repo)
		}
		if strings.HasPrefix(text, "Issue 21 ") {
			t.Errorf("Order in campaign %s text = %q, want no title and URL when the label default has a skill", id, text)
		}
	}
	if code, body := r.launch(a.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"}); code != http.StatusCreated {
		t.Fatalf("launch from A = %d %s", code, body)
	}
	r.mu.Lock()
	r.claims[issURL(21)] = "calm-otter" // the ship the first launch made
	r.mu.Unlock()
	if code, body := r.launch(b.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"}); code != http.StatusConflict || !strings.Contains(body, "calm-otter") {
		t.Errorf("launch from B while a ship holds the child = %d %s, want 409 naming the ship", code, body)
	}
	got := r.launches()
	if len(got) != 1 || got[0].OrderID != OrderID(a.ID, issURL(21)) {
		t.Errorf("launches = %+v, want only A's, with A's campaign in the order id", got)
	}
}

func TestShutdownIsNotRecordedAsAReadError(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	g := r.gh.hold(rootKey)
	r.clock.Advance(31 * time.Minute)
	r.svc.Tick()
	await(t, "the read to start", g.reached())
	r.svc.Close()
	if got := r.get(c.ID).ReadErr; got != "" {
		t.Errorf("read error after shutdown = %q, want none", got)
	}
}

func (r *rig) list(query string) (raw string, got []campaignJSON) {
	r.t.Helper()
	code, body := r.do("GET", "/api/campaigns"+query, nil)
	var out struct {
		Campaigns []campaignJSON `json:"campaigns"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &out) != nil {
		r.t.Fatalf("GET /api/campaigns = %d %s", code, body)
	}
	return string(body), out.Campaigns
}

func TestTheListNamesEachCampaignWithoutItsTree(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.do("POST", "/api/campaigns/"+c.ID+"/unfollow", nil)
	_, got := r.list("")
	if len(got) != 1 {
		t.Fatalf("list = %+v, want one campaign", got)
	}
	g := got[0]
	if g.Title != "Issue 20" || g.Number != 20 || g.Repo != "https://github.com/acme/widgets" || g.FollowedAt == "" || g.EndedAt == "" || g.Root != nil {
		t.Errorf("list entry = %+v, want title, number, repo, followed_at, ended_at and no tree", g)
	}
	r2 := newRig(t, fixtureTree())
	r2.follow(rootURL)
	if _, got := r2.list(""); got[0].EndedAt != "" {
		t.Errorf("ended_at = %q for a followed campaign, want none", got[0].EndedAt)
	}
}

func TestReadyChildrenAreCountedByResolvedMode(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	check := func(when string, with, without int) {
		t.Helper()
		_, l := r.list("")
		for _, got := range []campaignJSON{r.get(c.ID), l[0]} {
			if got.ReadyWithYou != with || got.ReadyWithoutYou != without {
				t.Errorf("%s: ready with you %d, without %d, want %d and %d", when, got.ReadyWithYou, got.ReadyWithoutYou, with, without)
			}
		}
	}
	check("by default (28 with you; 21, 24, 27 without)", 1, 3)
	r.do("PUT", "/api/campaigns/"+c.ID+"/override", map[string]any{"child_url": issURL(21), "mode": "with-you"})
	check("after 21 is overridden to with you", 2, 2)
}

func TestNodesCarryLabelsAndTheirOverrideAgainstTheDefault(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.do("PUT", "/api/campaigns/"+c.ID+"/override", map[string]any{"child_url": issURL(21), "mode": "with-you"})
	got := r.get(c.ID)
	if l := got.Root.Labels; len(l) != 1 || l[0] != "wayfinder:map" {
		t.Errorf("root labels = %v, want the root's kind", l)
	}
	if l := got.Root.find(24).Labels; len(l) != 1 || l[0] != "wayfinder:research" {
		t.Errorf("child 24 labels = %v", l)
	}
	n := got.Root.find(21)
	if !n.Overridden || n.Mode != "with-you" || n.Skill.Kind != "commodore" || n.DefaultMode != "without-you" || n.DefaultSkill.Kind != "commodore" {
		t.Errorf("child 21 = %+v, want overridden to with-you over the default without-you, still on Commodore", n)
	}
	if n := got.Root.find(24); n.Overridden || n.DefaultMode != "without-you" {
		t.Errorf("child 24 = overridden %v default %q, want not overridden and its default mode", n.Overridden, n.DefaultMode)
	}
}

func TestTheCappedBlockerStandInIsMarked(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	tree := &github.TreeNode{Number: 20, Repo: "acme/widgets", URL: rootURL, Parent: true, Children: []*github.TreeNode{
		{Number: 21, Repo: "acme/widgets", URL: issURL(21), BlockedBy: []github.Blocker{
			{URL: issURL(21), Title: "More Blocked by lines than Admiral reads; check the issue", Capped: true},
			{URL: issURL(22), Title: "Issue 22"}}},
		{Number: 22, Repo: "acme/widgets", URL: issURL(22)}}}
	f, _, err := r.svc.Store.Follow(Followed{URL: rootURL, Fleet: "work", FollowedAt: r.clock.Now(), Tree: tree, ReadAt: r.clock.Now()})
	if err != nil {
		t.Fatal(err)
	}
	n := r.get(f.ID).Root.find(21)
	if len(n.Blockers) != 2 || !n.Blockers[0].Capped || n.Blockers[1].Capped {
		t.Errorf("blockers = %+v, want the stand-in capped and the real blocker not", n.Blockers)
	}
}

func TestTheViewSaysWhileAReadIsInFlightAndWhenItLastTried(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	g := r.gh.hold(rootKey)
	r.clock.Advance(31 * time.Minute)
	r.svc.Tick()
	await(t, "the read to start", g.reached())
	if !r.get(c.ID).Reading {
		t.Fatal("the campaign does not say it is reading while its read is held")
	}
	g.release()
	r.idle()
	if r.get(c.ID).Reading {
		t.Error("the campaign still says it is reading after the read finished")
	}
	want := r.clock.Now().UTC().Format(time.RFC3339)
	if got := r.get(c.ID); got.LastTried != want {
		t.Errorf("last_tried = %q, want %q", got.LastTried, want)
	}
	if err := writeFail(r.gh, "acme_widgets_20", "gh: HTTP 502"); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(31 * time.Minute)
	r.svc.Tick()
	want = r.clock.Now().UTC().Format(time.RFC3339)
	r.reaches("a failed attempt showing in last_tried", func() bool {
		g := r.get(c.ID)
		return g.ReadErr != "" && g.LastTried == want && g.LastRead != want
	})
}

func TestTheGetThatStartsARereadAnswersReading(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.gh.hold(rootKey) // released at cleanup
	r.clock.Advance(time.Minute)
	if got := r.get(c.ID); !got.Reading {
		t.Errorf("the page open that started a reread answered reading %v, want true", got.Reading)
	}
}

func TestLastTriedSurvivesARestart(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	s := openStore(t, home)
	f := followed(t, s)
	at := time.Unix(5000, 0).UTC()
	if err := s.SetRead(f.ID, nil, nil, at, "gh: HTTP 502"); err != nil {
		t.Fatal(err)
	}
	got, _ := openStore(t, home).Get(f.ID)
	if !got.TriedAt.Equal(at) || got.ReadError == "" {
		t.Errorf("after a restart tried %v error %q, want the failed attempt's time %v", got.TriedAt, got.ReadError, at)
	}
}

func TestASliceShipShowsOnEveryChildItHoldsUntilItIsGone(t *testing.T) {
	t.Parallel()
	r := newRig(t, iss{num: 20, labels: []string{"wayfinder:map"}, kids: []iss{
		{num: 21, labels: []string{"ready-for-agent"}},
		{num: 29, labels: []string{"ready-for-agent"}},
	}})
	r.svc.Claims = func() map[string]string { return ships.ClaimsOf(r.svc.Ships()) }
	c := r.follow(rootURL)
	r.setShips(ships.Ship{Name: "slice", Status: ships.StatusUnderway, URL: issURL(21), Issues: []string{issURL(21), issURL(29)}})
	got := r.get(c.ID)
	for _, num := range []int{21, 29} {
		if n := got.Root.find(num); n == nil || n.Status != "underway" || n.Ship != "slice" {
			t.Errorf("child %d = %+v, want underway with ship slice", num, n)
		}
	}
	r.setShips()
	got = r.get(c.ID)
	for _, num := range []int{21, 29} {
		if n := got.Root.find(num); n == nil || n.Status != "ready" {
			t.Errorf("child %d = %+v, want ready again once the slice ship is gone", num, n)
		}
	}
}

func sliceBody(issues ...int) map[string]any {
	urls := make([]string, 0, len(issues))
	for _, n := range issues {
		urls = append(urls, issURL(n))
	}
	return map[string]any{"issues": urls, "harness": "claude", "dir": "/work/x"}
}

func TestASliceLaunchIgnoresAnyway(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	body := sliceBody(31, 32)
	body["anyway"] = true
	if code, msg := r.launch(c.ID, body); code != http.StatusCreated {
		t.Fatalf("slice launch = %d %s, want 201", code, msg)
	}
	if got := r.launches(); len(got) != 1 || got[0].Anyway {
		t.Errorf("Launch got %+v, want one request with Anyway false", got)
	}
}

func TestLaunchASliceStartsOneCommodoreShipHoldingEveryChildAndNamingThemInItsText(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	body := sliceBody(32, 31)
	body["issues"] = []string{"https://github.com/ACME/widgets/issues/32/", issURL(31)} // spelled differently, launched as the canonical URLs
	body["autopilot"] = true
	if code, msg := r.launch(c.ID, body); code != http.StatusCreated {
		t.Fatalf("slice launch = %d %s, want 201", code, msg)
	}
	got := r.launches()
	if len(got) != 1 {
		t.Fatalf("Launch called %d times, want once for the whole slice", len(got))
	}
	q := got[0]
	if q.Source != SourceKey || q.Fleet != "work" || q.Skill.Kind != "commodore" || q.Autopilot {
		t.Errorf("request = %+v, want source campaign, fleet work, Commodore, autopilot off", q)
	}
	if want := []string{issURL(32), issURL(31)}; strings.Join(q.Issues, " ") != strings.Join(want, " ") {
		t.Errorf("Issues = %v, want the children in the order given %v", q.Issues, want)
	}
	if want := issURL(32) + "\n" + issURL(31); strings.TrimSpace(q.Text) != want {
		t.Errorf("Text = %q, want every child URL one per line: %q", q.Text, want)
	}
	if want := SliceOrderID(c.ID, []string{issURL(32), issURL(31)}); q.OrderID != want {
		t.Errorf("OrderID = %q, want the canonical launch's %q", q.OrderID, want)
	}
	text, title, repo, url, panel, err := r.svc.Order(SourceKey, q.OrderID)
	if err != nil || text != q.Text || title == "" || url != issURL(32) || repo != "https://github.com/acme/widgets" || panel != c.ID {
		t.Errorf("Order(slice) = text %q title %q repo %q url %q panel %q err %v, want the slice's text, a title, the first child's URL, the repo and the campaign", text, title, repo, url, panel, err)
	}
	before := r.gh.rootReads()
	r.svc.Launched(SourceKey, q.OrderID)
	r.reaches("a reread after the slice launched", func() bool { return r.gh.rootReads() > before })

	r.mu.Lock()
	r.claims[issURL(31)], r.claims[issURL(32)] = "calm-otter", "calm-otter"
	r.mu.Unlock()
	view := r.get(c.ID)
	for _, n := range []int{31, 32} {
		if ch := view.Root.find(n); ch.Status != "underway" || ch.Ship != "calm-otter" {
			t.Errorf("child %d = %s on %q, want underway with the slice's ship", n, ch.Status, ch.Ship)
		}
	}
}

func TestLaunchASliceClonesTheRepoOfItsChildren(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	body := sliceBody(31, 32)
	delete(body, "dir")
	body["clone"] = true
	if code, msg := r.launch(c.ID, body); code != http.StatusCreated {
		t.Fatalf("slice launch = %d %s, want 201", code, msg)
	}
	if got := r.launches(); len(got) != 1 || !got[0].Clone || got[0].CloneRepo != "github.com/acme/widgets" {
		t.Errorf("launches = %+v, want one cloning github.com/acme/widgets", got)
	}
}

func TestLaunchASliceKeepsItsForcedCommodoreWhateverTheModeOverrides(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	r.do("PUT", "/api/campaigns/"+c.ID+"/override", map[string]any{"child_url": issURL(37), "mode": "without-you"})
	if code, msg := r.launch(c.ID, sliceBody(31, 37)); code < 400 || code > 499 || !strings.Contains(msg, issURL(37)) {
		t.Errorf("slice with a child on the label skill none = %d %s, want a 4xx naming %s", code, msg, issURL(37))
	}
	if got := r.launches(); len(got) != 0 {
		t.Errorf("a refused slice still reached Launch: %v", got)
	}
}

func TestLaunchASliceRefusesWhatIsNotASlice(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	r.mu.Lock()
	r.claims[issURL(33)] = "bold-heron"
	r.mu.Unlock()
	both := sliceBody(31, 32)
	both["child_url"] = issURL(31)
	trailing := sliceBody(31, 32)
	trailing["issues"] = []string{issURL(31), issURL(32) + "/", issURL(31) + "/"}
	otherRepo := sliceBody(31)
	otherRepo["issues"] = []string{issURL(31), "https://github.com/acme/other/issues/39"}
	anyway := sliceBody(31, 36)
	anyway["start_anyway"] = true
	for _, tc := range []struct {
		name     string
		body     map[string]any
		code     int // 0 for any 4xx
		wantText string
	}{
		{"one issue", sliceBody(31), 400, ""},
		{"no issue", map[string]any{"issues": []string{}, "harness": "claude", "dir": "/work/x"}, 400, ""},
		{"a URL twice", sliceBody(31, 32, 31), 400, ""},
		{"a URL twice once normalized", trailing, 400, ""},
		{"child_url and issues together", both, 400, ""},
		{"not in the campaign", sliceBody(31, 99), 404, ""},
		{"a parent", sliceBody(31, 40), 400, ""},
		{"a done child", sliceBody(31, 35), 409, issURL(35)},
		{"an underway child", sliceBody(31, 33), 409, "bold-heron"},
		{"a blocked child", sliceBody(32, 34), 409, issURL(31)},
		{"a claimed child with no ship", sliceBody(31, 36), 0, issURL(36)},
		{"start_anyway does not apply to a slice", anyway, 0, issURL(36)},
		{"a With you child", sliceBody(31, 37), 0, issURL(37)},
		{"a child on another skill", sliceBody(31, 38), 0, issURL(38)},
		{"children of two repos", otherRepo, 400, ""},
	} {
		code, msg := r.launch(c.ID, tc.body)
		if (tc.code != 0 && code != tc.code) || (tc.code == 0 && (code < 400 || code > 499)) || !strings.Contains(msg, tc.wantText) || strings.TrimSpace(msg) == "" {
			t.Errorf("%s: launch = %d %s, want %d naming %q", tc.name, code, msg, tc.code, tc.wantText)
		}
	}
	if got := r.launches(); len(got) != 0 {
		t.Errorf("a refused slice still reached Launch: %v", got)
	}
}

func TestLaunchASliceAlreadyHeldByAShipIsRefusedNamingTheShip(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	if code, msg := r.launch(c.ID, sliceBody(31, 32)); code != http.StatusCreated {
		t.Fatalf("first slice launch = %d %s, want 201", code, msg)
	}
	r.mu.Lock()
	r.claims[issURL(31)], r.claims[issURL(32)] = "calm-otter", "calm-otter"
	r.mu.Unlock()
	for _, tc := range []struct {
		name  string
		issue []int
	}{{"the same set in reverse", []int{32, 31}}, {"one of them with a third child", []int{32, 33}}} {
		if code, msg := r.launch(c.ID, sliceBody(tc.issue...)); code != http.StatusConflict || !strings.Contains(msg, "calm-otter") {
			t.Errorf("%s: launch = %d %s, want 409 naming calm-otter", tc.name, code, msg)
		}
	}
	if got := r.launches(); len(got) != 1 {
		t.Errorf("Launch called %d times, want only the first slice", len(got))
	}
}

func launchWith(child int, skill any) map[string]any {
	b := map[string]any{"child_url": issURL(child), "harness": "claude", "dir": "/work/x"}
	if skill != nil {
		b["skill"] = skill
	}
	return b
}

func TestLaunchWithAPickedSkillRunsItForThatLaunchOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	if code, body := r.launch(c.ID, launchWith(21, map[string]string{"kind": "skill", "name": "tdd"})); code != http.StatusCreated {
		t.Fatalf("launch = %d %s, want 201", code, body)
	}
	got := r.launches()
	if len(got) != 1 || got[0].Skill.Kind != "skill" || got[0].Skill.Name != "tdd" || got[0].Text != issURL(21) {
		t.Fatalf("launches = %+v, want one on skill tdd with the ticket URL as text", got)
	}
	n := r.get(c.ID).Root.find(21)
	if n.Skill.Kind != "commodore" || n.Overridden {
		t.Errorf("child 21 after the launch = skill %+v overridden %v, want Commodore and no override saved", n.Skill, n.Overridden)
	}
}

func TestLaunchWithTheChildsOwnSkillKeepsItsSavedArgs(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	saved := r.get(c.ID).Root.find(24).Skill.Args
	if saved == "" {
		t.Fatal("child 24 has no saved args, the fixture changed")
	}
	for _, tc := range []struct {
		name  string
		child int
		skill map[string]string
		text  string
	}{
		{"its own skill, sent as the picker lists it", 24, map[string]string{"kind": "skill", "name": "wayfinder"}, saved},
		{"its own skill with a leading slash", 24, map[string]string{"kind": "skill", "name": "/wayfinder"}, saved},
	} {
		if code, body := r.launch(c.ID, launchWith(tc.child, tc.skill)); code != http.StatusCreated {
			t.Fatalf("%s: launch = %d %s", tc.name, code, body)
		}
		got := r.launches()
		if last := got[len(got)-1]; last.Text != tc.text {
			t.Errorf("%s: text = %q, want %q", tc.name, last.Text, tc.text)
		}
	}
}

func TestLaunchWithThePluginQualifiedNameOfTheChildsSkillKeepsItsSavedArgs(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	saved := r.get(c.ID).Root.find(24).Skill.Args
	if saved == "" {
		t.Fatal("child 24 has no saved args, the fixture changed")
	}
	if code, body := r.launch(c.ID, launchWith(24, map[string]string{"kind": "skill", "name": "mattpocock-skills:wayfinder"})); code != http.StatusCreated {
		t.Fatalf("launch = %d %s, want 201", code, body)
	}
	got := r.launches()
	if len(got) != 1 || got[0].Skill.Name != "mattpocock-skills:wayfinder" || got[0].Text != saved {
		t.Errorf("launches = %+v, want the qualified skill with the child's saved args %q", got, saved)
	}
}

func TestLaunchWithAnotherSkillDropsTheSavedArgs(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"tdd", "/$wayfinder"} {
		r := newRig(t, fixtureTree())
		c := r.follow(rootURL)
		if code, body := r.launch(c.ID, launchWith(24, map[string]string{"kind": "skill", "name": name})); code != http.StatusCreated {
			t.Fatalf("%s: launch = %d %s", name, code, body)
		}
		got := r.launches()
		if len(got) != 1 || got[0].Skill.Name != name || got[0].Text != issURL(24) {
			t.Errorf("%s: launches = %+v, want that skill with only the ticket URL, not the wayfinder args", name, got)
		}
	}
}

func TestLaunchWithNoSkillIsJustLaunch(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	if code, body := r.launch(c.ID, launchWith(21, map[string]string{"kind": "none"})); code != http.StatusCreated {
		t.Fatalf("launch = %d %s", code, body)
	}
	got := r.launches()
	if len(got) != 1 || got[0].Skill.Kind != "none" || got[0].Text != "Issue 21 "+issURL(21) {
		t.Errorf("launches = %+v, want skill none with the title and URL as text", got)
	}
}

func TestLaunchRefusesABadSkillBeforeLaunching(t *testing.T) {
	t.Parallel()
	r := newRig(t, sliceTree())
	c := r.follow(rootURL)
	slice := sliceBody(31, 32)
	slice["skill"] = map[string]string{"kind": "commodore"}
	for _, tc := range []struct {
		name string
		body map[string]any
		msg  string
	}{
		{"unknown kind", launchWith(31, map[string]string{"kind": "bogus"}), `skill kind is "commodore", "skill" or "none"`},
		{"empty kind", launchWith(31, map[string]string{"kind": ""}), `skill kind is "commodore", "skill" or "none"`},
		{"skill with no name", launchWith(31, map[string]string{"kind": "skill"}), ""},
		{"skill with a blank name", launchWith(31, map[string]string{"kind": "skill", "name": "  "}), ""},
		{"skill name with a space", launchWith(31, map[string]string{"kind": "skill", "name": "two words"}), ""},
		{"skill name with a newline", launchWith(31, map[string]string{"kind": "skill", "name": "a\nb"}), ""},
		{"a slice with a skill", slice, "a slice runs on the Commodore skill; send skill only with child_url"},
	} {
		code, msg := r.launch(c.ID, tc.body)
		msg = strings.ReplaceAll(msg, `\"`, `"`) // the body is JSON, which escapes the quotes
		if code != http.StatusBadRequest || !strings.Contains(msg, tc.msg) || strings.TrimSpace(msg) == "" {
			t.Errorf("%s: launch = %d %s, want 400 %q", tc.name, code, msg, tc.msg)
		}
	}
	if got := r.launches(); len(got) != 0 {
		t.Errorf("a refused launch still reached Launch: %v", got)
	}
}

func TestOverrideRefusesASkillWhateverItHoldsAndStoresNothing(t *testing.T) {
	t.Parallel()
	for name, skill := range map[string]any{"a skill": map[string]string{"kind": "none"}, "an empty skill": map[string]string{}, "a null skill": nil} {
		r := newRig(t, fixtureTree())
		c := r.follow(rootURL)
		code, b := r.do("PUT", "/api/campaigns/"+c.ID+"/override", map[string]any{"child_url": issURL(21), "mode": "with-you", "skill": skill})
		if code != http.StatusBadRequest || !strings.Contains(string(b), "skill") {
			t.Errorf("%s: override = %d %s, want 400 naming skill", name, code, b)
		}
		if n := r.get(c.ID).Root.find(21); n.Overridden || n.Mode != "without-you" {
			t.Errorf("%s: child 21 = %+v after the refusal, want its label default and no override", name, n)
		}
	}
}

func TestOverrideWithAModeSetsItAndAnEmptyModeClearsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	path := "/api/campaigns/" + c.ID + "/override"
	if code, b := r.do("PUT", path, map[string]any{"child_url": issURL(21), "mode": "with-you"}); code != http.StatusOK {
		t.Fatalf("set = %d %s", code, b)
	}
	if n := r.get(c.ID).Root.find(21); !n.Overridden || n.Mode != "with-you" {
		t.Errorf("child 21 = %+v, want overridden to with-you", n)
	}
	if code, b := r.do("PUT", path, map[string]any{"child_url": issURL(21), "mode": ""}); code != http.StatusOK {
		t.Fatalf("clear = %d %s", code, b)
	}
	if n := r.get(c.ID).Root.find(21); n.Overridden || n.Mode != "without-you" {
		t.Errorf("child 21 = %+v after an empty mode, want the label default without-you and no override", n)
	}
}

// storeWithOldOverrides rewrites the campaign's store file as an earlier Admiral wrote it, with skills in overrides.
func storeWithOldOverrides(t *testing.T, r *rig, id string, old map[string]any) {
	t.Helper()
	path := r.svc.Store.path
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Campaigns []map[string]any }
	if err := json.Unmarshal(b, &file); err != nil || len(file.Campaigns) != 1 {
		t.Fatalf("store file = %s (%v), want one campaign", b, err)
	}
	file.Campaigns[0]["Overrides"] = old
	out, _ := json.Marshal(file)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(filepath.Dir(path))
	if err != nil {
		t.Fatalf("a store holding an override with a skill failed to open: %v", err)
	}
	r.svc.Store = store
}

func TestAStoredOverrideThatStillCarriesASkillStartsTheChildOnItsLabelSkill(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	storeWithOldOverrides(t, r, c.ID, map[string]any{
		issURL(21): map[string]any{"Mode": "with-you", "Skill": map[string]string{"Kind": "none"}},
		issURL(24): map[string]any{"Mode": "", "Skill": map[string]string{"Kind": "commodore"}},
	})
	got := r.get(c.ID)
	if n := got.Root.find(21); n.Mode != "with-you" || n.Skill.Kind != "commodore" || !n.Overridden {
		t.Errorf("child 21 = %+v, want the stored mode with-you and its label skill Commodore", n)
	}
	if n := got.Root.find(24); n.Overridden || n.Skill.Kind != "skill" || n.Skill.Name != "wayfinder" {
		t.Errorf("child 24 = %+v, want not overridden by a skill-only override, on its label skill wayfinder", n)
	}
	if code, body := r.launch(c.ID, launchWith(21, nil)); code != http.StatusCreated {
		t.Fatalf("launch = %d %s", code, body)
	}
	if got := r.launches(); len(got) != 1 || got[0].Skill.Kind != "commodore" || got[0].Text != issURL(21) {
		t.Errorf("launches = %+v, want Commodore with the ticket URL, not the stored none", got)
	}
}

func TestTheNextWriteDropsAStoredSkill(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	storeWithOldOverrides(t, r, c.ID, map[string]any{issURL(21): map[string]any{"Mode": "with-you", "Skill": map[string]string{"Kind": "none"}}})
	if code, b := r.do("PUT", "/api/campaigns/"+c.ID+"/override", map[string]any{"child_url": issURL(24), "mode": "with-you"}); code != http.StatusOK {
		t.Fatalf("override = %d %s", code, b)
	}
	if b, _ := os.ReadFile(r.svc.Store.path); strings.Contains(string(b), `"Skill"`) {
		t.Errorf("store file after a write still holds a skill: %s", b)
	}
}

func rootBody() map[string]any {
	return map[string]any{"child_url": rootURL, "harness": "claude", "dir": "/work/x"}
}

func TestTheRootShowsAStatusModeAndSkillAndStaysOutOfTheTotals(t *testing.T) {
	t.Parallel()
	tree := fixtureTree()
	tree.labels = []string{"ready-for-agent"}
	r := newRig(t, tree)
	c := r.follow(rootURL)
	root := c.Root
	if !root.Parent || root.Status != "ready" || root.Mode != "without-you" || root.Skill.Kind != "commodore" || root.DefaultMode != "without-you" || root.Overridden {
		t.Errorf("root = %+v, want a parent that is ready, Without you on Commodore like a child with its label", root)
	}
	if c.Progress.Closed != 1 || c.Progress.Total != 7 {
		t.Errorf("progress = %+v, want the children only", c.Progress)
	}
	if c.Counts["ready"] != 4 || c.ReadyWithYou != 1 || c.ReadyWithoutYou != 3 {
		t.Errorf("counts %v ready with %d / without %d, want the four ready children and not the root", c.Counts, c.ReadyWithYou, c.ReadyWithoutYou)
	}
}

func TestLaunchOnTheRootStartsItsShipUnderTheRootsOrderID(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	if code, body := r.launch(c.ID, rootBody()); code != http.StatusCreated {
		t.Fatalf("launch on the root = %d %s, want 201", code, body)
	}
	got := r.launches()
	if len(got) != 1 {
		t.Fatalf("Launch called %d times, want once", len(got))
	}
	if q := got[0]; q.Source != SourceKey || q.OrderID != OrderID(c.ID, rootURL) || q.Autopilot || len(q.Issues) != 0 {
		t.Errorf("request = %+v, want source campaign, the root's order id, autopilot off and no slice", q)
	}
	text, title, _, url, panel, err := r.svc.Order(SourceKey, OrderID(c.ID, rootURL))
	if err != nil || url != rootURL || panel != c.ID || title != "Issue 20" || !strings.Contains(text, rootURL) {
		t.Errorf("Order(root) = text %q title %q url %q panel %q err %v, want the root's own order", text, title, url, panel, err)
	}
}

func TestLaunchOnAWayfinderLabelledRootHandsOverTheRootAlone(t *testing.T) {
	t.Parallel()
	tree := fixtureTree()
	tree.labels = []string{"wayfinder:research"}
	r := newRig(t, tree)
	c := r.follow(rootURL)
	if code, body := r.launch(c.ID, rootBody()); code != http.StatusCreated {
		t.Fatalf("launch on the root = %d %s, want 201", code, body)
	}
	text, _, _, _, _, err := r.svc.Order(SourceKey, OrderID(c.ID, rootURL))
	if err != nil || text != rootURL {
		t.Errorf("Order(root).text = %q err %v, want the root URL alone", text, err)
	}
}

func TestLaunchRefusesARootThatIsNotLaunchableAsItDoesAChild(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		mod   func(*iss)
		claim bool
		extra map[string]any
		code  int
		want  string
	}{
		{"done", func(i *iss) { i.closed = true }, false, nil, http.StatusConflict, "done"},
		{"blocked", func(i *iss) { i.blockedBy = []int{21} }, false, nil, http.StatusConflict, issURL(21)},
		{"held by a ship", func(*iss) {}, true, nil, http.StatusConflict, "bold-heron"},
		{"claimed with no ship", func(i *iss) { i.assignees = []string{"sam"} }, false, nil, http.StatusConflict, "start_anyway"},
		{"claimed with no ship and start_anyway", func(i *iss) { i.assignees = []string{"sam"} }, false, map[string]any{"start_anyway": true}, http.StatusCreated, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree := fixtureTree()
			tc.mod(&tree)
			r := newRig(t, tree)
			if tc.claim {
				r.mu.Lock()
				r.claims[rootURL] = "bold-heron"
				r.mu.Unlock()
			}
			c := r.follow(rootURL)
			body := rootBody()
			for k, v := range tc.extra {
				body[k] = v
			}
			code, msg := r.launch(c.ID, body)
			if code != tc.code || !strings.Contains(msg, tc.want) {
				t.Errorf("launch on the root = %d %s, want %d naming %q", code, msg, tc.code, tc.want)
			}
			if n := len(r.launches()); (tc.code == http.StatusCreated) != (n == 1) {
				t.Errorf("Launch called %d times for a %d answer", n, code)
			}
		})
	}
}

func TestTheRootShowsUnderwayWithItsShip(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	r.mu.Lock()
	r.claims[rootURL] = "bold-heron"
	r.mu.Unlock()
	if root := r.get(c.ID).Root; root.Status != "underway" || root.Ship != "bold-heron" {
		t.Errorf("root = %s on %q, want underway with the ship holding its claim", root.Status, root.Ship)
	}
}

func TestTheRootIsNeverPartOfASliceOrAnOverride(t *testing.T) {
	t.Parallel()
	tree := sliceTree()
	tree.labels = []string{"ready-for-agent"} // a root that would pass every other slice check
	r := newRig(t, tree)
	c := r.follow(rootURL)
	body := sliceBody(31)
	body["issues"] = []string{issURL(31), rootURL}
	if code, msg := r.launch(c.ID, body); code != http.StatusBadRequest {
		t.Errorf("slice naming the root = %d %s, want 400", code, msg)
	}
	if got := r.launches(); len(got) != 0 {
		t.Errorf("a slice naming the root still reached Launch: %v", got)
	}
	for _, urls := range [][]string{{issURL(31), rootURL}, {rootURL, issURL(31)}} {
		if _, _, _, _, _, err := r.svc.Order(SourceKey, SliceOrderID(c.ID, urls)); err == nil || err.Status != http.StatusBadRequest {
			t.Errorf("Order(slice %v) = %+v, want 400", urls, err)
		}
	}
	code, msg := r.do("PUT", "/api/campaigns/"+c.ID+"/override", map[string]any{"child_url": rootURL, "mode": "with-you"})
	if code != http.StatusBadRequest {
		t.Errorf("override on the root = %d %s, want 400", code, msg)
	}
	if root := r.get(c.ID).Root; root.Overridden {
		t.Errorf("root = %+v after the refusal, want no override", root)
	}
}
