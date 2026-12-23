// The five-minute change check: what it rereads, what it leaves alone and how it fails.
package follow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type ghRequest struct {
	Host  string `json:"host"`
	Token string `json:"token"`
	Roots []struct {
		Field  string         `json:"field"`
		Args   map[string]any `json:"args"`
		Issues []int          `json:"issues"`
		Paths  []string       `json:"paths"`
	} `json:"roots"`
}

// requests reads back every GraphQL request gh was asked to send.
func (g *fakeGH) requests() []ghRequest {
	raw, _ := os.ReadFile(filepath.Join(g.dir, "graphql.log"))
	var out []ghRequest
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		var q ghRequest
		if json.Unmarshal([]byte(line), &q) == nil {
			out = append(out, q)
		}
	}
	return out
}

// marker switches one of the fake's failures on or off.
func (g *fakeGH) marker(name, body string, on bool) {
	path := filepath.Join(g.dir, name)
	var err error
	if on {
		err = os.WriteFile(path, []byte(body), 0o644)
	} else {
		err = os.Remove(path)
	}
	if err != nil {
		g.t.Fatal(err)
	}
}

// sweep moves the clock on, ticks and waits for everything the tick started.
func (r *rig) sweep(d time.Duration) {
	r.t.Helper()
	r.clock.Advance(d)
	r.svc.Tick()
	r.idle()
}

// sent is how many requests f made.
func (r *rig) sent(f func()) int {
	r.t.Helper()
	before := len(r.gh.requests())
	f()
	return len(r.gh.requests()) - before
}

func (r *rig) stored(id string) Followed {
	r.t.Helper()
	f, ok := r.svc.Store.Get(id)
	if !ok {
		r.t.Fatalf("campaign %s is not followed", id)
	}
	return f
}

// listed reads a campaign from the list, which starts no reread.
func (r *rig) inList(id string) campaignJSON {
	r.t.Helper()
	code, body := r.do("GET", "/api/campaigns", nil)
	var list struct {
		Campaigns []campaignJSON `json:"campaigns"`
	}
	if err := json.Unmarshal(body, &list); code != http.StatusOK || err != nil {
		r.t.Fatalf("GET /api/campaigns = %d %s", code, body)
	}
	for _, c := range list.Campaigns {
		if c.ID == id {
			return c
		}
	}
	r.t.Fatalf("campaign %s is not listed", id)
	return campaignJSON{}
}

// reread says whether the campaign was read in full since prev.
func (r *rig) reread(prev Followed) bool {
	r.t.Helper()
	return !r.stored(prev.ID).ReadAt.Equal(prev.ReadAt)
}

// quiet sweeps with nothing changed and fails if a campaign is read in full.
func (r *rig) quiet(ids ...string) {
	r.t.Helper()
	var prev []Followed
	for _, id := range ids {
		prev = append(prev, r.stored(id))
	}
	r.sweep(5 * time.Minute)
	for _, f := range prev {
		if r.reread(f) {
			r.t.Fatalf("campaign %s was read in full although nothing changed", f.URL)
		}
		if e := r.stored(f.ID).ReadError; e != "" {
			r.t.Fatalf("campaign %s shows %q after a check that found nothing", f.URL, e)
		}
	}
}

// other follows a second campaign, parent num with one child.
func (r *rig) other(num int) string {
	r.t.Helper()
	r.gh.set(iss{num: num, kids: []iss{{num: num + 1}}})
	return r.follow(issURL(num)).ID
}

// found answers the Part-of searches with these issues, each also readable by number.
func (g *fakeGH) found(author string, hits ...iss) {
	nodes := []any{}
	for _, h := range hits {
		n := h.node()
		n["authorAssociation"] = author
		g.set(h)
		nodes = append(nodes, n)
	}
	b, _ := json.Marshal(map[string]any{"data": map[string]any{"search": map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": nil}}}})
	g.respond("search", string(b))
}

// with is fixtureTree after edit.
func with(edit func(t *iss)) iss {
	t := fixtureTree()
	if edit != nil {
		edit(&t)
	}
	return t
}

const later = "2026-01-02T00:00:00Z"

func many(n int) []iss {
	kids := make([]iss, n)
	for i := range kids {
		kids[i] = iss{num: 100 + i}
	}
	return kids
}

func TestAChangeRereadsThatCampaignAndNoOtherAtTheNextSweep(t *testing.T) {
	t.Parallel()
	part := iss{num: 60, body: "Part of #20"}
	outside := func(done ...int) func(*iss) {
		return func(t *iss) { t.kids[1].blockedBy, t.kids[1].doneBlockers = []int{99}, done }
	}
	outsider := func(r *rig, num int, done bool) { r.gh.set(iss{num: num, closed: done}) }
	for _, tc := range []struct {
		name          string
		before, after func(r *rig)
		unsteady      bool // past what a check must see, so it may be read in full with nothing changed
	}{
		{name: "a child was updated", after: tree(func(t *iss) { t.kids[0].updatedAt = later })},
		{name: "a nested child was updated", after: tree(func(t *iss) { t.kids[5].kids[0].updatedAt = later })},
		{name: "the parent was updated", after: tree(func(t *iss) { t.updatedAt = later })},
		{name: "a child closed", after: tree(func(t *iss) { t.kids[0].closed = true })},
		{name: "the parent closed", after: tree(func(t *iss) { t.closed = true })},
		{name: "a sub-issue was added", after: tree(func(t *iss) { t.kids = append(t.kids, iss{num: 29}) })},
		{name: "a sub-issue was removed", after: tree(func(t *iss) { t.kids = t.kids[:6] })},
		{name: "the sub-issues were reordered", after: tree(func(t *iss) { t.kids[0], t.kids[1] = t.kids[1], t.kids[0] })},
		{name: "a leaf gained its first sub-issue", after: tree(func(t *iss) { t.kids[0].kids = []iss{{num: 29}} })},
		{name: "a Part-of hit appeared", after: func(r *rig) { r.gh.found("MEMBER", part) }},
		{name: "a Part-of hit was updated",
			before: func(r *rig) { r.gh.found("MEMBER", part) },
			after: func(r *rig) {
				p := part
				p.updatedAt = later
				r.gh.found("MEMBER", p)
			}},
		{name: "a blocker was added and updatedAt stayed", after: tree(func(t *iss) { t.kids[0].blockedBy = []int{25} })},
		{name: "a blocker outside the tree closed",
			before: func(r *rig) { outsider(r, 99, false); r.gh.set(with(outside())) },
			after:  func(r *rig) { outsider(r, 99, true); r.gh.set(with(outside(99))) }},
		{name: "a blocker named in a Part-of child's body closed",
			before: func(r *rig) {
				outsider(r, 98, false)
				r.gh.found("MEMBER", iss{num: 60, body: "Part of #20\nBlocked by #98"})
			},
			after: func(r *rig) { outsider(r, 98, true) }},
		{name: "a sub-issue past the hundredth was updated", unsteady: true,
			before: tree(func(t *iss) { t.kids = many(120) }),
			after:  tree(func(t *iss) { t.kids = many(120); t.kids[115].updatedAt = later })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, fixtureTree())
			if tc.before != nil {
				tc.before(r)
			}
			id := r.follow(rootURL).ID
			control := r.other(50)
			if tc.unsteady {
				r.quiet(control)
			} else {
				r.quiet(id, control)
			}
			prev, still := r.stored(id), r.stored(control)
			tc.after(r)
			r.sweep(5 * time.Minute)
			if !r.reread(prev) {
				t.Error("the changed campaign was not read again")
			}
			if r.reread(still) {
				t.Error("the unchanged campaign was read again")
			}
		})
	}
}

func tree(edit func(*iss)) func(*rig) { return func(r *rig) { r.gh.set(with(edit)) } }

func TestWhatTheTreeDoesNotShowNeverCountsAsAChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		before, after func(r *rig)
	}{
		{name: "a Part-of hit from an outsider",
			after: func(r *rig) { r.gh.found("NONE", iss{num: 60, body: "Part of #20", updatedAt: later}) }},
		{name: "a blocker that stays unreadable", before: func(r *rig) {
			r.gh.marker("resp/acme_widgets_97.notfound", "", true)
			r.gh.found("MEMBER", iss{num: 60, body: "Part of #20\nBlocked by #97"})
		}},
		{name: "blockers beyond the lookup cap", before: func(r *rig) {
			hits := []iss{}
			for k := range 3 {
				lines := []string{"Part of #20"}
				for n := range 20 {
					num := 200 + 20*k + n
					r.gh.set(iss{num: num})
					lines = append(lines, fmt.Sprintf("Blocked by #%d", num))
				}
				hits = append(hits, iss{num: 60 + k, body: strings.Join(lines, "\n")})
			}
			r.gh.found("MEMBER", hits...)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, fixtureTree())
			if tc.before != nil {
				tc.before(r)
			}
			id := r.follow(rootURL).ID
			r.quiet(id)
			if tc.after != nil {
				tc.after(r)
			}
			r.quiet(id)
		})
	}
}

func TestAnUnchangedCampaignIsReadInFullEveryThirtyMinutes(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	for range 5 {
		r.quiet(id)
	}
	prev := r.stored(id)
	r.sweep(5 * time.Minute)
	if !r.reread(prev) {
		t.Error("30 min after the last full read the campaign was not read in full")
	}
}

func TestACheckedCampaignShowsTheCheckTimeAndStillRereadsForThePageAndALaunch(t *testing.T) {
	t.Parallel()
	for name, open := range map[string]func(r *rig, id string){
		"the page opens": func(r *rig, id string) { r.get(id) },
		"a launch": func(r *rig, id string) {
			if code, body := r.launch(id, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"}); code != http.StatusCreated {
				r.t.Fatalf("launch = %d %s", code, body)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, fixtureTree())
			id := r.follow(rootURL).ID
			r.quiet(id)
			shown, err := time.Parse(time.RFC3339Nano, r.inList(id).LastRead)
			if err != nil || !shown.Equal(r.clock.Now()) {
				t.Errorf("last_read = %v (%v), want the time of the check, %v", shown, err, r.clock.Now())
			}
			// Under the launch window and the page floor, so only a check mistaken for a read holds these back.
			r.clock.Advance(10 * time.Second)
			prev := r.stored(id)
			open(r, id)
			r.idle()
			if !r.reread(prev) {
				t.Error("the check stood in for a full read")
			}
		})
	}
}

func TestAQuietCheckIsNotShownAsAReadAndTellsNobody(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	var told atomic.Int32
	r.svc.OnRead = func() { told.Add(1) }
	prev := r.stored(id)
	g := r.gh.hold("acme_widgets_20")
	r.clock.Advance(5 * time.Minute)
	r.svc.Tick()
	await(t, "the sweep to ask about the parent", g.reached())
	code, body := r.do("GET", "/api/campaigns", nil)
	if code != http.StatusOK || strings.Contains(string(body), `"reading":true`) {
		t.Errorf("while the check runs the list = %d %s, want no reading", code, body)
	}
	g.release()
	r.idle()
	if r.reread(prev) || told.Load() != 0 {
		t.Errorf("a check that found nothing read in full (%t) or called OnRead %d times", r.reread(prev), told.Load())
	}
}

func TestDueCampaignsShareTheChangeCheck(t *testing.T) {
	t.Parallel()
	cost := func(campaigns int) int {
		r := newRig(t, fixtureTree())
		ids := []string{r.follow(rootURL).ID}
		for n := 1; n < campaigns; n++ {
			ids = append(ids, r.other(40+10*n))
		}
		return r.sent(func() { r.quiet(ids...) })
	}
	// Four campaigns hold five parents, whose searches still fit one request.
	if one, four := cost(1), cost(4); one == 0 || four != one {
		t.Errorf("a quiet sweep made %d requests for one campaign and %d for four, want the same, above none", one, four)
	}
}

func TestEachHostIsAskedOnlyAboutItsOwnCampaigns(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	r.hasHost = func(string) bool { return true }
	id := r.follow(rootURL).ID
	r.gh.set(iss{num: 70, repo: "corp/tools", host: "acme.ghe.com", kids: []iss{{num: 71, repo: "corp/tools", host: "acme.ghe.com"}}})
	ghe := r.follow("https://acme.ghe.com/corp/tools/issues/70").ID
	before := len(r.gh.requests())
	r.quiet(id, ghe)
	asked := map[string]bool{}
	for _, q := range r.gh.requests()[before:] {
		asked[q.Host] = true
		for _, root := range q.Roots {
			if owner, ok := root.Args["owner"]; ok && (owner == "corp") != (q.Host == "acme.ghe.com") {
				t.Errorf("%s was asked about %v", q.Host, owner)
			}
		}
	}
	if !asked["github.com"] || !asked["acme.ghe.com"] {
		t.Errorf("the sweep asked %v, want both hosts", asked)
	}
}

func TestALargeCheckIsSplitIntoSmallRequests(t *testing.T) {
	t.Parallel()
	// Under a hundred children each, so no parent is past what a check can see.
	root := iss{num: 20}
	for p := range 4 {
		parent := iss{num: 1000 + p}
		for n := range 60 {
			parent.kids = append(parent.kids, iss{num: 100 + 60*p + n})
		}
		root.kids = append(root.kids, parent)
	}
	r := newRig(t, root)
	id := r.follow(rootURL).ID
	before := len(r.gh.requests())
	r.quiet(id)
	most := 0
	for _, q := range r.gh.requests()[before:] {
		aliased := 0
		for _, root := range q.Roots {
			aliased += len(root.Issues)
		}
		most = max(most, aliased)
	}
	if most == 0 || most > 150 {
		t.Errorf("the largest request asks for %d issues by number, want batches of about 100", most)
	}
}

func TestAFailedCheckKeepsTheTreesAndRecordsTheErrorWithoutRereadingEverything(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	ids := []string{r.follow(rootURL).ID, r.other(50)}
	healthy := r.sent(func() { r.quiet(ids...) })
	prev := []Followed{r.stored(ids[0]), r.stored(ids[1])}
	r.gh.marker("graphql.fail", "gh: HTTP 502", true)
	if n := r.sent(func() { r.sweep(5 * time.Minute) }); n > healthy {
		t.Errorf("the failed sweep made %d requests, want no more than the %d of a healthy one", n, healthy)
	}
	for _, f := range prev {
		got := r.stored(f.ID)
		if got.ReadError == "" || got.Tree == nil || r.reread(f) {
			t.Errorf("after the failed check %s: error %q, read again %t", f.URL, got.ReadError, r.reread(f))
		}
	}
	r.gh.marker("graphql.fail", "", false)
	r.quiet(ids...) // the baseline survived, and the error is gone without a full read
}

func TestAParentThatIsGoneAffectsOnlyItsOwnCampaign(t *testing.T) {
	t.Parallel()
	for name, marker := range map[string]string{
		"the issue is gone":      "resp/acme_gone_80.notfound",
		"the repository is gone": "resp/acme_gone.notfound",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, fixtureTree())
			id := r.follow(rootURL).ID
			r.gh.set(iss{num: 80, repo: "acme/gone", kids: []iss{{num: 81, repo: "acme/gone"}}})
			gone := r.follow("https://github.com/acme/gone/issues/80").ID
			r.quiet(id, gone)
			prev := r.stored(id)
			r.gh.marker(marker, "", true)
			r.sweep(5 * time.Minute)
			if r.stored(gone).ReadError == "" {
				t.Error("the campaign whose parent is gone shows no error")
			}
			if got := r.stored(id); got.ReadError != "" || r.reread(prev) {
				t.Errorf("the other campaign: error %q, read again %t", got.ReadError, r.reread(prev))
			}
		})
	}
}

func TestAFailedFullReadIsTriedAgainAtTheNextSweep(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	r.quiet(id)
	r.gh.failFile("acme_widgets_20", "gh: HTTP 502")
	r.clock.Advance(time.Minute)
	r.get(id)
	r.idle()
	if r.stored(id).ReadError == "" {
		t.Fatal("the failed read recorded no error")
	}
	r.gh.marker("resp/acme_widgets_20.fail", "", false)
	prev := r.stored(id)
	r.sweep(5 * time.Minute)
	if !r.reread(prev) || r.stored(id).ReadError != "" {
		t.Errorf("after a failed full read: read again %t, error %q", r.reread(prev), r.stored(id).ReadError)
	}
}

func TestARateLimitStopsTheSweepUntilTheNextFiveMinutes(t *testing.T) {
	t.Parallel()
	for name, wait := range map[string]time.Duration{
		"on the change check": 5 * time.Minute,
		"on the first reread": 31 * time.Minute, // every campaign is due a full read
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, fixtureTree())
			ids := []string{r.follow(rootURL).ID, r.other(50), r.other(60)}
			r.gh.marker("ratelimit", "", true)
			if n := r.sent(func() { r.sweep(wait) }); n != 1 {
				t.Errorf("the limited sweep made %d requests, want only the one that was refused", n)
			}
			for _, id := range ids {
				if r.stored(id).ReadError == "" {
					t.Errorf("campaign %s shows no error", r.stored(id).URL)
				}
			}
			if n := r.sent(func() { r.sweep(time.Minute) }); n != 0 {
				t.Errorf("a minute later %d requests were made, want none", n)
			}
			if n := r.sent(func() { r.sweep(4 * time.Minute) }); n != 1 {
				t.Errorf("five minutes later %d requests were made, want one more try", n)
			}
		})
	}
}

// restart reopens the store in a new service, as a restart of Admiral does.
func (r *rig) restart() {
	r.t.Helper()
	old := r.svc
	old.Close()
	store, err := OpenStore(r.storeHome)
	if err != nil {
		r.t.Fatal(err)
	}
	r.svc = &Service{Store: store, MaxShipsDefault: old.MaxShipsDefault, Route: old.Route, Clients: old.Clients,
		Ships: old.Ships, Claims: old.Claims, Launch: old.Launch, Now: old.Now, readsEnded: r.wakeIdlers}
	r.mux = http.NewServeMux()
	r.svc.Routes(r.mux)
	r.t.Cleanup(r.svc.Close)
}

func TestWhatACheckComparesAgainstSurvivesARestart(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	r.restart()
	r.quiet(id)
}

func TestACampaignSavedBeforeChangeChecksIsReadInFullOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	r.svc.Close()
	path := filepath.Join(r.storeHome, "campaigns.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Campaigns []map[string]json.RawMessage }
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	released := []string{"ID", "URL", "Fleet", "WorkRepo", "Overrides", "MaxShips", "FollowedAt", "EndedAt", "EndReason", "Tree", "ReadAt", "TriedAt", "ReadError"}
	for _, c := range file.Campaigns {
		for k := range c {
			if !slices.Contains(released, k) {
				delete(c, k)
			}
		}
	}
	if raw, err = json.Marshal(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	r.restart()
	prev := r.stored(id)
	r.sweep(5 * time.Minute)
	if !r.reread(prev) {
		t.Error("a campaign with nothing to compare against was not read in full")
	}
	r.quiet(id)
}

func TestACampaignFollowedAgainAfterAnUnfollowCanBeChecked(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	r.unfollow(id)
	r.gh.set(with(func(t *iss) { t.kids[0].updatedAt, t.kids[0].closed = later, true }))
	if code, body := r.do("POST", "/api/campaigns", map[string]string{"reference": rootURL}); code != http.StatusOK {
		t.Fatalf("following it again = %d %s", code, body)
	}
	if r.stored(id).Ended() {
		t.Fatal("the campaign followed again is still ended")
	}
	r.quiet(id)
}

func TestAReadAskedForDuringACheckIsNotOverwrittenByIt(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	r.quiet(id)
	g := r.gh.hold("acme_widgets_20")
	r.clock.Advance(5 * time.Minute)
	r.svc.Tick()
	await(t, "the sweep to ask about the parent", g.reached())
	r.gh.set(with(func(t *iss) { t.kids[0].closed = true }))
	r.get(id) // the page opens while the check is held
	g.release()
	r.idle()
	got := r.stored(id)
	if !got.ReadAt.Equal(r.clock.Now()) || !got.Tree.Children[0].Closed {
		t.Errorf("the campaign was last read at %v with child closed %t, want the read asked for during the check", got.ReadAt, got.Tree.Children[0].Closed)
	}
}

func TestManyParentsAreCheckedInQueriesOfAFewSearches(t *testing.T) {
	t.Parallel()
	root := iss{num: 20}
	for p := range 12 {
		root.kids = append(root.kids, iss{num: 1000 + p, kids: []iss{{num: 100 + p}}})
	}
	r := newRig(t, root)
	id := r.follow(rootURL).ID
	before := len(r.gh.requests())
	r.quiet(id)
	for _, q := range r.gh.requests()[before:] {
		searches := 0
		for _, root := range q.Roots {
			if root.Field == "search" {
				searches++
			}
		}
		if searches > 10 {
			t.Errorf("a change check query holds %d searches, want at most 10", searches)
		}
	}
}

func TestABlockerNumberPastAnIntStaysOutOfTheSharedCheck(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	r.gh.found("MEMBER", iss{num: 60, body: "Part of #20\nBlocked by #3000000000"})
	id := r.follow(rootURL).ID
	control := r.other(50)
	r.quiet(id, control)
}

func TestASeenChangeIsRereadThoughAnotherPartOfTheCheckFailed(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	r.quiet(id)
	prev := r.stored(id)
	r.gh.set(with(func(t *iss) { t.updatedAt = later }))
	r.gh.marker("checkerror", "", true)
	r.sweep(5 * time.Minute)
	if !r.reread(prev) {
		t.Error("the campaign seen to have changed was not read again")
	}
}

func TestAReadBegunBeforeTheCheckSawAChangeDoesNotStandInForTheReread(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	r.quiet(id)
	g := r.gh.hold("acme_widgets_20")
	r.clock.Advance(time.Minute)
	r.get(id)
	await(t, "the page's read to ask about the parent", g.reached())
	// Only the run already waiting stays held.
	r.gh.marker("gate_acme_widgets_20.released", "", true)
	r.gh.set(with(func(t *iss) { t.kids[0].closed = true }))
	r.clock.Advance(5 * time.Minute)
	r.svc.Tick()
	g.release()
	r.idle()
	if !r.stored(id).Tree.Children[0].Closed {
		t.Error("the sweep left the tree the older read stored")
	}
}

func TestAFailedCheckLeavesTheThirtyMinuteReadOnTime(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	id := r.follow(rootURL).ID
	for range 4 {
		r.quiet(id)
	}
	prev := r.stored(id)
	r.gh.marker("graphql.fail", "gh: HTTP 502", true)
	r.sweep(9 * time.Minute)
	r.gh.marker("graphql.fail", "", false)
	r.sweep(time.Minute)
	if !r.reread(prev) {
		t.Error("30 min after the last full read the campaign was not read in full")
	}
}
