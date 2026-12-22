// An AdmiralBot launch whose text or issues name something merged or closed is refused before anything starts.
package ships

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/testexe"
)

const (
	mergedItemPR    = "https://github.com/acme/widgets/pull/21"
	droppedItemPR   = "https://github.com/acme/widgets/pull/22"
	openItemPR      = "https://github.com/acme/widgets/pull/23"
	closedItemIssue = "https://github.com/acme/widgets/issues/31"
	openItemIssue   = "https://github.com/acme/widgets/issues/32"
)

// itemHub is every fleet's GitHub: what each answers by URL, and what each was asked.
type itemHub struct {
	mu        sync.Mutex
	states    map[string]map[string]string // by fleet, then lower-case URL; a URL left out goes unanswered
	err       error
	noClient  map[string]bool // by host
	calls     []itemCall
	deadlines []time.Time // zero for a call with none
}

type itemCall struct {
	fleet, host string
	urls        []string
}

type fleetItems struct {
	hub         *itemHub
	fleet, host string
}

func (f fleetItems) ItemStates(ctx context.Context, urls []string) (map[string]string, error) {
	h := f.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, itemCall{f.fleet, f.host, append([]string(nil), urls...)})
	dl, _ := ctx.Deadline()
	h.deadlines = append(h.deadlines, dl)
	if h.err != nil {
		return nil, h.err
	}
	out := map[string]string{}
	for _, u := range urls {
		if s, ok := h.states[f.fleet][strings.ToLower(u)]; ok {
			out[u] = s
		}
	}
	return out, nil
}

func (h *itemHub) client(fleet, host string) ItemGitHub {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.noClient[host] {
		return nil
	}
	return fleetItems{h, fleet, host}
}

func (h *itemHub) set(fleet, state string, urls ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.states[fleet] == nil {
		h.states[fleet] = map[string]string{}
	}
	for _, u := range urls {
		h.states[fleet][strings.ToLower(u)] = state
	}
}

func (h *itemHub) asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, c := range h.calls {
		out = append(out, c.urls...)
	}
	return out
}

func (h *itemHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls)
}

type closedRig struct {
	*wakeRig
	gh  *itemHub
	mux *http.ServeMux
	now time.Time
}

func newClosedRig(t *testing.T) *closedRig {
	t.Helper()
	c := &closedRig{wakeRig: newWakeRig(t, 0), mux: http.NewServeMux(), now: time.Now()}
	c.gh = seedItems(c.s)
	c.s.itemsNow = func() time.Time { return c.now }
	c.s.Routes(c.mux)
	return c
}

// seedItems gives s a GitHub where both fleets know the test items, and a clock that stands still.
func seedItems(s *Service) *itemHub {
	gh := &itemHub{states: map[string]map[string]string{}, noClient: map[string]bool{}}
	for _, fleet := range []string{"work", "home"} {
		gh.set(fleet, "OPEN", openItemPR, openItemIssue)
		gh.set(fleet, "MERGED", mergedItemPR)
		gh.set(fleet, "CLOSED", droppedItemPR, closedItemIssue)
	}
	now := time.Now()
	s.ItemGitHubFor = gh.client
	s.itemsNow = func() time.Time { return now }
	return gh
}

type launchAnswer struct {
	Error, Cause string
	Ship         *struct{ Session string }
	Unchecked    []struct{ URL, Reason string } `json:"unchecked_urls"`
	code         int
	raw          string
}

// post launches over the route as fleet's AdmiralBot, or as the engineer when bot is false.
func (c *closedRig) post(t *testing.T, fleet string, bot bool, fields map[string]any) launchAnswer {
	t.Helper()
	body := map[string]any{"fleet": fleet, "harness": "claude", "dir": c.checkout, "model": "opus", "skill": map[string]string{"kind": "none"}}
	for k, v := range fields {
		body[k] = v
		if v == nil {
			delete(body, k)
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/ships", strings.NewReader(string(b)))
	if bot {
		req = req.WithContext(actor.WithFleet(req.Context(), fleet))
	}
	rec := httptest.NewRecorder()
	c.mux.ServeHTTP(rec, req)
	got := launchAnswer{code: rec.Code, raw: rec.Body.String()}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("launch answered %d %s", rec.Code, rec.Body)
	}
	return got
}

func (c *closedRig) bot(t *testing.T, fields map[string]any) launchAnswer {
	t.Helper()
	return c.post(t, "work", true, fields)
}

func text(s string) map[string]any { return map[string]any{"text": s} }

func wantStarted(t *testing.T, got launchAnswer) {
	t.Helper()
	if got.code != http.StatusCreated || got.Ship == nil {
		t.Fatalf("launch = %d %s, want 201 with a ship", got.code, got.raw)
	}
}

// wantRefused asserts the closed_urls refusal, naming each URL with its state right after it.
func wantRefused(t *testing.T, got launchAnswer, states map[string]string) {
	t.Helper()
	if got.code != http.StatusConflict || got.Cause != launcher.CauseClosedURLs {
		t.Fatalf("answer = %d %s, want 409 with cause %q", got.code, got.raw, launcher.CauseClosedURLs)
	}
	for u, state := range states {
		if !regexp.MustCompile(regexp.QuoteMeta(u) + `\W{0,4}(is )?` + state + `\b`).MatchString(got.Error) {
			t.Errorf("refusal does not name %s as %s: %q", u, state, got.Error)
		}
	}
}

func wantUnchecked(t *testing.T, got launchAnswer, urls ...string) map[string]string {
	t.Helper()
	wantStarted(t, got)
	reasons := map[string]string{}
	for _, u := range got.Unchecked {
		reasons[u.URL] = u.Reason
	}
	for _, u := range urls {
		if reasons[u] == "" {
			t.Errorf("unchecked_urls %v lacks %s with a reason", got.Unchecked, u)
		}
	}
	if len(got.Unchecked) != len(urls) {
		t.Errorf("unchecked_urls = %v, want exactly %q", got.Unchecked, urls)
	}
	return reasons
}

func TestAnAdmiralBotLaunchNamingOnlyOpenItemsAsksAboutThemAndStarts(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)

	got := c.bot(t, map[string]any{"text": "build on " + openItemPR, "issues": []string{openItemIssue}})

	wantStarted(t, got)
	if strings.Contains(got.raw, "unchecked_urls") {
		t.Errorf("answer %s holds unchecked_urls with everything read", got.raw)
	}
	asked := strings.Join(c.gh.asked(), " ")
	for _, u := range []string{openItemPR, openItemIssue} {
		if !strings.Contains(asked, u) {
			t.Errorf("GitHub was asked about %q, want %s among them", asked, u)
		}
	}
}

func TestAnAdmiralBotLaunchNamingMergedOrClosedItemsIsRefusedNamingEachAndStartsNothing(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)

	got := c.bot(t, map[string]any{"text": "build on " + mergedItemPR + " and " + droppedItemPR + ", not " + openItemPR, "issues": []string{closedItemIssue}})

	wantRefused(t, got, map[string]string{mergedItemPR: "merged", droppedItemPR: "closed", closedItemIssue: "closed"})
	if strings.Contains(got.Error, openItemPR) {
		t.Errorf("refusal names the open %s: %q", openItemPR, got.Error)
	}
	for _, want := range []string{"known_closed", "othing was launched"} {
		if !strings.Contains(got.Error, want) {
			t.Errorf("refusal lacks %q, and AdmiralBot reads nothing but this text: %q", want, got.Error)
		}
	}
	if n := len(c.s.List()) + len(c.s.Pending()); n != 0 {
		t.Errorf("%d ships after the refusal, want none", n)
	}
}

func TestKnownClosedLetsOnlyThoseItemsThroughAndAnywayLetsNone(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	fields := func(extra map[string]any) map[string]any {
		f := map[string]any{"text": "follow up " + mergedItemPR, "issues": []string{closedItemIssue}}
		for k, v := range extra {
			f[k] = v
		}
		return f
	}
	both := map[string]string{mergedItemPR: "merged", closedItemIssue: "closed"}

	wantRefused(t, c.bot(t, fields(nil)), both)
	wantRefused(t, c.bot(t, fields(map[string]any{"anyway": true})), both)
	wantRefused(t, c.bot(t, fields(map[string]any{"known_closed": []string{mergedItemPR}})), map[string]string{closedItemIssue: "closed"})
	// The refusals claimed nothing, so the issue is still free to launch.
	wantStarted(t, c.bot(t, fields(map[string]any{"known_closed": []string{"https://GitHub.com/Acme/Widgets/pull/21/files", closedItemIssue}})))
}

func TestARefusedCloneLaunchRunsNoClone(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	testexe.Write(t, filepath.Join(dir, "gh"), "#!/bin/sh\necho \"$@\" >> \""+ran+"\"\nexit 1\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	c := newClosedRig(t)
	other := "https://github.com/acme/other/pull/7"
	c.gh.set("work", "MERGED", other)

	got := c.bot(t, map[string]any{"text": "build on " + other, "clone": true, "dir": nil})

	wantRefused(t, got, map[string]string{other: "merged"})
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("gh ran %q for a refused launch", b)
	}
}

func TestALaunchGoesAheadListingTheItemsItCouldNotRead(t *testing.T) {
	t.Parallel()
	hidden := "https://github.com/acme/hidden/pull/1"

	t.Run("the call fails", func(t *testing.T) {
		t.Parallel()
		c := newClosedRig(t)
		c.gh.err = errors.New("pull request lookup failed: API rate limit exceeded")
		reasons := wantUnchecked(t, c.bot(t, text("build on "+mergedItemPR+" for "+openItemIssue)), mergedItemPR, openItemIssue)
		if !strings.Contains(reasons[mergedItemPR], "rate limit") {
			t.Errorf("reason = %q, want the call's error", reasons[mergedItemPR])
		}
	})
	t.Run("GitHub gives no answer for one", func(t *testing.T) {
		t.Parallel()
		c := newClosedRig(t)
		wantUnchecked(t, c.bot(t, text("see "+hidden+"/files and "+openItemPR)), hidden)
	})
	t.Run("the fleet has no client for the host", func(t *testing.T) {
		t.Parallel()
		c := newClosedRig(t)
		c.gh.noClient["github.com"] = true
		wantUnchecked(t, c.bot(t, text("build on "+mergedItemPR)), mergedItemPR)
		if n := c.gh.count(); n != 0 {
			t.Errorf("GitHub calls = %d, want none", n)
		}
	})
	t.Run("another is merged", func(t *testing.T) {
		t.Parallel()
		c := newClosedRig(t)
		wantRefused(t, c.bot(t, text("see "+hidden+" and "+mergedItemPR)), map[string]string{mergedItemPR: "merged"})
	})
}

func numbered(n int) (urls []string, joined string) {
	for i := range n {
		urls = append(urls, "https://github.com/acme/widgets/issues/"+strconv.Itoa(1000+i))
	}
	return urls, strings.Join(urls, "\n")
}

func TestATextNamingManyItemsIsReadInOneCall(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	urls, all := numbered(35)
	c.gh.set("work", "OPEN", urls...)
	c.gh.set("work", "CLOSED", urls[30])

	got := c.bot(t, text(all))

	wantRefused(t, got, map[string]string{urls[30]: "closed"})
	if n := c.gh.count(); n != 1 {
		t.Errorf("GitHub calls = %d, want 1 for %d issues", n, len(urls))
	}
}

func TestOnlyAHundredItemsAreLookedUpAndTheRestAreReportedUnchecked(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	urls, all := numbered(101)
	c.gh.set("work", "OPEN", urls...)

	got := c.bot(t, text(all))

	wantStarted(t, got)
	if len(got.Unchecked) != 1 || got.Unchecked[0].Reason != "only the first 100 are looked up in one launch" {
		t.Errorf("unchecked_urls = %v, want the one over the cap with a reason", got.Unchecked)
	}
	if n := len(c.gh.asked()); n != 100 {
		t.Errorf("GitHub was asked about %d, want 100", n)
	}
}

func TestOneItemWrittenSeveralWaysIsAskedOnceAndNamedAsFirstWritten(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	first := "https://github.com/Acme/Widgets/issues/21"
	c.gh.set("work", "MERGED", first)

	got := c.bot(t, map[string]any{"text": "see (" + first + "#issuecomment-1), then " + mergedItemPR + "/files."})

	wantRefused(t, got, map[string]string{first: "merged"})
	const worded = "nothing was launched, because the launch links what is already merged or closed: " +
		"https://github.com/Acme/Widgets/issues/21 (merged). Correct the text, or launch again with them in known_closed if they are linked on purpose."
	if got.Error != worded {
		t.Errorf("refusal = %q, want %q", got.Error, worded)
	}
	if asked := c.gh.asked(); len(asked) != 1 {
		t.Errorf("GitHub was asked about %q, want the one item once", asked)
	}
	if strings.Contains(got.Error, "#issuecomment") || strings.Contains(got.Error, mergedItemPR) {
		t.Errorf("refusal = %q, want only the first spelling, without what follows the number", got.Error)
	}
}

func TestEachHostIsAskedThroughTheFleetsClientWithinOneTimeLimit(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	ghes := "https://ghe.example.com/globex/app/pull/12"
	c.gh.set("work", "OPEN", ghes)
	start := time.Now()

	wantStarted(t, c.bot(t, text("build on "+openItemPR+" and "+ghes)))

	got := map[string]string{}
	for _, call := range c.gh.calls {
		got[call.host] = call.fleet + " " + strings.Join(call.urls, " ")
	}
	if len(c.gh.calls) != 2 || got["github.com"] != "work "+openItemPR || got["ghe.example.com"] != "work "+ghes {
		t.Fatalf("calls = %+v, want one per host, each with its own URL, as fleet work", c.gh.calls)
	}
	latest := time.Now().Add(github.CallTimeout)
	for _, dl := range c.gh.deadlines {
		if dl.Before(start) || dl.After(latest) || !dl.Equal(c.gh.deadlines[0]) {
			t.Errorf("deadlines = %v, want one shared by both calls, at most %v from the launch", c.gh.deadlines, github.CallTimeout)
			break
		}
	}
}

func TestAnAnswerIsReusedForAMinute(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	launch := text("fix " + closedItemIssue + " after " + openItemPR)
	want := map[string]string{closedItemIssue: "closed"}
	wantRefused(t, c.bot(t, launch), want)

	c.now = c.now.Add(30 * time.Second)
	wantRefused(t, c.bot(t, text("fix "+closedItemIssue+" after "+openItemPR+" and "+openItemIssue)), want)
	if n := c.gh.count(); n != 2 {
		t.Fatalf("GitHub calls after 30s = %d, want a second for the one new item", n)
	}
	if got := c.gh.calls[1].urls; len(got) != 1 || got[0] != openItemIssue {
		t.Errorf("second call asked %q, want only %s", got, openItemIssue)
	}

	c.gh.set("work", "OPEN", closedItemIssue)
	c.now = c.now.Add(31 * time.Second)
	wantStarted(t, c.bot(t, launch))
	if n := c.gh.count(); n != 3 {
		t.Errorf("GitHub calls after a minute = %d, want 3", n)
	}
}

func TestAKnownClosedItemIsNotLookedUp(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)

	got := c.bot(t, map[string]any{"text": "follow up " + mergedItemPR, "known_closed": []string{mergedItemPR}})

	wantStarted(t, got)
	if n := c.gh.count(); n != 0 || strings.Contains(got.raw, "unchecked_urls") {
		t.Errorf("GitHub calls = %d, answer %s, want no lookup and nothing unchecked", n, got.raw)
	}
}

func TestAFailedReadIsNotRemembered(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	c.gh.err = errors.New("offline")
	wantUnchecked(t, c.bot(t, text("build on "+mergedItemPR)), mergedItemPR)

	c.gh.err = nil
	wantRefused(t, c.bot(t, text("build on "+mergedItemPR)), map[string]string{mergedItemPR: "merged"})
}

func TestOneFleetsAnswerIsNotUsedForAnother(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)
	wantRefused(t, c.bot(t, text("build on "+mergedItemPR)), map[string]string{mergedItemPR: "merged"})

	c.gh.set("home", "OPEN", mergedItemPR)
	wantStarted(t, c.post(t, "home", true, text("build on "+mergedItemPR)))
	if n := c.gh.count(); n != 2 {
		t.Errorf("GitHub calls = %d, want one for each fleet", n)
	}
}

// mooredPoll gives fleet's moored ship Saltpaw a poll that holds url in state, last answered at at.
func (c *closedRig) mooredPoll(t *testing.T, fleet, url, state string, at time.Time) {
	t.Helper()
	err := moor.Write(c.home, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: fleet, Harness: "claude",
		Checkout: c.checkout, PRs: []string{url}, MooredAt: time.Now().UTC().Truncate(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	c.s.mooredMu.Lock()
	defer c.s.mooredMu.Unlock()
	c.s.mooredLoaded = false
	c.s.loadMoored()
	c.s.polls()["saltpaw"] = polled{status: map[string]moor.Status{url: {State: state}}, at: at}
}

func TestAStateAPollAlreadyHoldsIsUsedWithoutACall(t *testing.T) {
	t.Parallel()
	for _, p := range []struct {
		name, url, state, word string
		age                    time.Duration
	}{
		{"merged, however long ago", mergedItemPR, "MERGED", "merged", 48 * time.Hour},
		{"closed within the minute", droppedItemPR, "CLOSED", "closed", 30 * time.Second},
	} {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			c := newClosedRig(t)
			c.mooredPoll(t, "work", p.url, p.state, c.now.Add(-p.age))

			wantRefused(t, c.bot(t, text("build on "+p.url)), map[string]string{p.url: p.word})
			if n := c.gh.count(); n != 0 {
				t.Errorf("GitHub calls = %d, want none", n)
			}
		})
	}
	t.Run("a ship underway", func(t *testing.T) {
		t.Parallel()
		c := newClosedRig(t)
		ship := c.mustLaunch(t, nil)
		c.options(t, ship.Session)
		seeded := false
		c.s.mooredMu.Lock()
		for _, sess := range c.s.sessions() {
			if sess.Name == ship.Session {
				c.s.runState(sess).poll = polled{status: map[string]moor.Status{mergedItemPR: {State: "MERGED"}}, at: c.now}
				seeded = true
			}
		}
		c.s.mooredMu.Unlock()
		if !seeded {
			t.Fatalf("no session %q to hold the poll", ship.Session)
		}

		wantRefused(t, c.bot(t, text("build on "+mergedItemPR)), map[string]string{mergedItemPR: "merged"})
		if n := c.gh.count(); n != 0 {
			t.Errorf("GitHub calls = %d, want none", n)
		}
	})
}

func TestAPollIsNotUsedWhenItIsOldAndClosedOrAnotherFleets(t *testing.T) {
	t.Parallel()
	for _, p := range []struct {
		name, fleet, url, state string
		age                     time.Duration
	}{
		{"closed over a minute ago", "work", droppedItemPR, "CLOSED", 2 * time.Minute},
		{"another fleet's", "home", mergedItemPR, "MERGED", 0},
	} {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			c := newClosedRig(t)
			c.mooredPoll(t, p.fleet, p.url, p.state, c.now.Add(-p.age))
			c.gh.set("work", "OPEN", p.url)

			wantStarted(t, c.bot(t, text("build on "+p.url)))
			if n := c.gh.count(); n != 1 {
				t.Errorf("GitHub calls = %d, want 1", n)
			}
		})
	}
}

func TestOnlyAdmiralBotsOwnTextAndIssuesAreLookedUp(t *testing.T) {
	t.Parallel()
	c := newClosedRig(t)

	wantStarted(t, c.post(t, "work", false, text("build on "+mergedItemPR)))
	_, lerr := c.s.Launch(context.Background(), c.keyReq(func(q *launcher.Request) { q.Text = "build on " + mergedItemPR }))
	if lerr != nil {
		t.Fatalf("Launch = %v, want a ship: a commitment launches this way", lerr)
	}
	wantStarted(t, c.bot(t, map[string]any{"source": "s", "order_id": "o1", "text": "build on " + mergedItemPR}))
	wantStarted(t, c.bot(t, map[string]any{"text": "tidy up", "note": "see " + mergedItemPR}))

	if n := c.gh.count(); n != 0 {
		t.Errorf("GitHub calls = %d, want none", n)
	}
}
