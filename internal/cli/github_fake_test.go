// A fake gh, run as a copy of this test binary, that answers from the test's own state, and a clock that never waits.
package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type ghRequest struct{ Args, Env []string }

type ghReply struct {
	Stdout, Stderr string
	Code           int
}

// runFakeGH is the whole gh process: it hands its call to the test and prints what comes back.
func runFakeGH(server string) int {
	raw, _ := json.Marshal(ghRequest{os.Args[1:], os.Environ()})
	resp, err := http.Post(server, "application/json", bytes.NewReader(raw))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake gh:", err)
		return 2
	}
	defer resp.Body.Close()
	var r ghReply
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		fmt.Fprintln(os.Stderr, "fake gh:", err)
		return 2
	}
	_, _ = io.WriteString(os.Stdout, r.Stdout)
	_, _ = io.WriteString(os.Stderr, r.Stderr)
	return r.Code
}

// ghCheck is a check run, or with context set a commit status; state is its conclusion, or its status while unfinished.
type ghCheck struct {
	name, state string
	context     bool
}

func checkRun(name, state string) ghCheck { return ghCheck{name: name, state: state} }
func commitStatus(name, state string) ghCheck {
	return ghCheck{name: name, state: state, context: true}
}

// ghPR is one look at a pull request; an empty rollup is a head with no checks.
type ghPR struct {
	state, mergeable, mergeState string
	draft                        bool
	head, base, sha, rollup      string
	checks                       []ghCheck
	// lastCommit is the oid the rollup belongs to when it lags sha.
	lastCommit string
	// missing is "pr" or "repo" for NOT_FOUND; refused is any other error on this PR, at refusedAt under it.
	missing, refused, refusedAt string
}

func greenPR() ghPR {
	return ghPR{state: "OPEN", mergeable: "MERGEABLE", mergeState: "CLEAN", head: "feat/one", base: "main",
		sha: "a1b2c3d4e5f60718293a4b5c6d7e8f9001122334", rollup: "SUCCESS", checks: []ghCheck{checkRun("build", "SUCCESS")}}
}

func pendingPR() ghPR {
	p := greenPR()
	p.rollup, p.mergeState, p.checks = "PENDING", "BLOCKED", []ghCheck{checkRun("build", "IN_PROGRESS")}
	return p
}

func redPR() ghPR {
	p := greenPR()
	p.rollup, p.mergeState, p.checks = "FAILURE", "BLOCKED", []ghCheck{checkRun("build", "FAILURE")}
	return p
}

func barePR() ghPR {
	p := greenPR()
	p.rollup, p.checks = "", nil
	return p
}

type ghRefusal struct{ kind, message string }

const hourlyMessage = "API rate limit already exceeded for user ID 1."

var hourly = ghRefusal{"RATE_LIMIT", hourlyMessage}

type ghFake struct {
	t  *testing.T
	mu sync.Mutex
	// looks is each PR URL's successive states; the last one repeats.
	looks map[string][]ghPR
	seen  map[string]int
	// prRefusals and limitRefusals are consumed one per call of their kind; an empty kind lets that call through.
	prRefusals, limitRefusals []ghRefusal
	// always refuses every call of both kinds, or with onlyPRs just the PR reads.
	always  *ghRefusal
	onlyPRs bool
	// limit answers the dry-run query from the clock.
	limit      func(now time.Time) (used, remaining int, reset time.Time)
	clock      *ghClock
	calls      []ghRequest
	prCalls    [][]string // the PR URLs each batched read asked for
	limitCalls int
}

var (
	ghAlias = regexp.MustCompile(`(\w+)\s*:\s*repository\(\s*owner:\s*"([^"]+)"\s*,\s*name:\s*"([^"]+)"\s*\)\s*\{\s*pullRequest\(\s*number:\s*(\d+)\s*\)`)
	ghFirst = regexp.MustCompile(`contexts\s*\(\s*first:\s*(\d+)`)
	ghLimit = regexp.MustCompile(`(?:(\w+)\s*:\s*)?rateLimit\s*\(\s*dryRun:\s*true`)
)

// newGHFake puts the fake first on PATH as gh.
func newGHFake(t *testing.T) *ghFake {
	t.Helper()
	f := &ghFake{t: t, looks: map[string][]ghPR{}, seen: map[string]int{}}
	f.clock = &ghClock{t: t, start: time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)}
	f.clock.now = f.clock.start
	f.limit = func(now time.Time) (int, int, time.Time) { return 10, 4990, f.clock.start.Add(time.Hour) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ghRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(f.answer(req))
	}))
	t.Cleanup(srv.Close)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, name := t.TempDir(), "gh"
	if runtime.GOOS == "windows" {
		name += ".exe" // PATH lookup there passes over a name without one
	}
	if err := os.Symlink(self, filepath.Join(bin, name)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ADMIRAL_FAKE_GH", srv.URL)
	t.Setenv("ADMIRAL_HOME", t.TempDir())
	// A race build otherwise sleeps a second as each fake gh exits.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return f
}

// pr sets the successive looks at one PR and returns its URL.
func (f *ghFake) pr(number int, looks ...ghPR) string {
	u := fmt.Sprintf("https://github.com/acme/widgets/pull/%d", number)
	f.looks[u] = looks
	return u
}

func ghFailure(r ghRefusal) ghReply {
	reply := ghReply{Stderr: "gh: " + r.message + "\n", Code: 1}
	// An empty type is a refusal where only gh's own words survive.
	if r.kind != "-" {
		raw, _ := json.Marshal(map[string]any{"errors": []any{map[string]any{"type": r.kind, "message": r.message}}})
		reply.Stdout = string(raw)
	}
	return reply
}

func (f *ghFake) answer(req ghRequest) ghReply {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	if len(f.calls) > 200 {
		return ghFailure(ghRefusal{"-", "fake gh: more than 200 calls"})
	}
	query := ""
	for _, a := range req.Args {
		if q, ok := strings.CutPrefix(a, "query="); ok {
			query = q
		}
	}
	aliases := ghAlias.FindAllStringSubmatch(query, -1)
	limit := ghLimit.FindStringSubmatch(query)
	switch {
	case len(req.Args) < 2 || req.Args[0] != "api" || req.Args[1] != "graphql":
		return ghFailure(ghRefusal{"-", "fake gh: only api graphql is answered"})
	case len(aliases) > 0:
		return f.answerPRs(query, aliases)
	case limit != nil:
		f.limitCalls++
		if r, ok := f.refusal(&f.limitRefusals, false); ok {
			return ghFailure(r)
		}
		used, remaining, reset := f.limit(f.clock.Now())
		key := "rateLimit"
		if limit[1] != "" {
			key = limit[1]
		}
		raw, _ := json.Marshal(map[string]any{"data": map[string]any{key: map[string]any{
			"cost": 1, "used": used, "remaining": remaining, "resetAt": reset.UTC().Format(time.RFC3339)}}})
		return ghReply{Stdout: string(raw)}
	}
	return ghFailure(ghRefusal{"-", "fake gh: query not understood"})
}

func (f *ghFake) refusal(queue *[]ghRefusal, prs bool) (ghRefusal, bool) {
	if f.always != nil && (prs || !f.onlyPRs) {
		return *f.always, true
	}
	if len(*queue) == 0 {
		return ghRefusal{}, false
	}
	r := (*queue)[0]
	*queue = (*queue)[1:]
	return r, r.message != ""
}

func (f *ghFake) answerPRs(query string, aliases [][]string) ghReply {
	var asked []string
	for _, m := range aliases {
		asked = append(asked, fmt.Sprintf("https://github.com/%s/%s/pull/%s", m[2], m[3], m[4]))
	}
	f.prCalls = append(f.prCalls, asked)
	if r, ok := f.refusal(&f.prRefusals, true); ok {
		return ghFailure(r)
	}
	first := 0
	if m := ghFirst.FindStringSubmatch(query); m != nil {
		first, _ = strconv.Atoi(m[1])
	}
	if first > 100 {
		return ghFailure(ghRefusal{"-", "fake gh: GitHub allows first: 100 at most"})
	}
	data := map[string]any{}
	var errs []any
	fail := func(kind, message string, path ...any) {
		errs = append(errs, map[string]any{"type": kind, "path": path, "message": message})
	}
	for i, m := range aliases {
		alias, u := m[1], asked[i]
		looks := f.looks[u]
		p := ghPR{missing: "pr"}
		if len(looks) > 0 {
			p = looks[min(f.seen[u], len(looks)-1)]
		}
		f.seen[u]++
		switch {
		case p.missing == "repo":
			data[alias] = nil
			fail("NOT_FOUND", "Could not resolve to a Repository.", alias)
		case p.missing == "pr":
			data[alias] = map[string]any{"pullRequest": nil}
			fail("NOT_FOUND", "Could not resolve to a PullRequest.", alias, "pullRequest")
		case p.refused != "" && p.refusedAt == "":
			data[alias] = map[string]any{"pullRequest": nil}
			fail("FORBIDDEN", p.refused, alias, "pullRequest")
		default:
			node := p.node(u, m[4], first)
			if p.refusedAt != "" {
				node[p.refusedAt] = nil
				if p.refusedAt == "statusCheckRollup" {
					node["commits"] = map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"oid": p.sha, "statusCheckRollup": nil}}}}
				}
				fail("FORBIDDEN", p.refused, alias, "pullRequest", p.refusedAt)
			}
			data[alias] = map[string]any{"pullRequest": selected(node, query)}
		}
	}
	body := map[string]any{"data": data}
	reply := ghReply{}
	if len(errs) > 0 {
		body["errors"] = errs
		reply.Stderr, reply.Code = "gh: "+errs[0].(map[string]any)["message"].(string)+"\n", 1
	}
	raw, _ := json.Marshal(body)
	reply.Stdout = string(raw)
	return reply
}

func (p ghPR) node(url, number string, first int) map[string]any {
	var rollup any
	if p.rollup != "" {
		nodes := []any{}
		runs, statuses := map[string]int{}, map[string]int{}
		runCount, statusCount := 0, 0
		for _, c := range p.checks {
			var n map[string]any
			if c.context {
				statuses[c.state]++
				statusCount++
				n = map[string]any{"__typename": "StatusContext", "context": c.name, "state": c.state}
			} else {
				runs[c.state]++
				runCount++
				n = map[string]any{"__typename": "CheckRun", "name": c.name, "status": c.state, "conclusion": nil}
				if !slices.Contains([]string{"IN_PROGRESS", "QUEUED", "PENDING", "WAITING", "REQUESTED"}, c.state) {
					n["status"], n["conclusion"] = "COMPLETED", c.state
				}
			}
			if len(nodes) < first {
				nodes = append(nodes, n)
			}
		}
		counts := func(m map[string]int) []any {
			out := []any{}
			for state, n := range m {
				out = append(out, map[string]any{"state": state, "count": n})
			}
			return out
		}
		rollup = map[string]any{"state": p.rollup, "contexts": map[string]any{
			"totalCount": len(p.checks), "checkRunCount": runCount, "statusContextCount": statusCount,
			"checkRunCountsByState": counts(runs), "statusContextCountsByState": counts(statuses),
			"pageInfo": map[string]any{"hasNextPage": len(p.checks) > first}, "nodes": nodes}}
	}
	n, _ := strconv.Atoi(number)
	oid := cmp.Or(p.lastCommit, p.sha)
	return map[string]any{"url": url, "number": n, "state": p.state, "isDraft": p.draft, "headRefName": p.head, "baseRefName": p.base,
		"headRefOid": p.sha, "mergeable": p.mergeable, "mergeStateStatus": p.mergeState, "statusCheckRollup": rollup,
		"commits": map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"oid": oid, "statusCheckRollup": rollup}}}}}
}

// selected keeps only the fields the query names, so one it forgot to ask for is missing as it would be from GitHub.
func selected(v any, query string) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			if regexp.MustCompile(`\b` + k + `\b`).MatchString(query) {
				out[k] = selected(x, query)
			}
		}
		return out
	case []any:
		out := []any{}
		for _, x := range v {
			out = append(out, selected(x, query))
		}
		return out
	}
	return v
}

func (f *ghFake) asked() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.prCalls)
}

func (f *ghFake) ghCalls() []ghRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *ghFake) limitReads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.limitCalls
}

// ghClock moves only when the command waits, and fails a test that waits far too often.
type ghClock struct {
	t          *testing.T
	mu         sync.Mutex
	start, now time.Time
	waits      []time.Duration
}

func (c *ghClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *ghClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.waits) >= 100 {
		// A panic, not Fatal, since the caller may wait on another goroutine.
		panic("the command waited over 100 times")
	}
	c.waits = append(c.waits, d)
	c.now = c.now.Add(max(d, 0))
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

func (c *ghClock) waited() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.waits)
}

func (c *ghClock) elapsed() time.Duration { return c.Now().Sub(c.start) }

type ghRun struct {
	out, errOut string
	code        int
	err         error
}

// says is everything a person would read besides the answer itself.
func (r ghRun) says() string {
	if r.err != nil {
		return r.errOut + r.err.Error()
	}
	return r.errOut
}

func (f *ghFake) run(args ...string) ghRun {
	var out, errOut bytes.Buffer
	// Pairs with the handler's lock, since the race detector sees no order through the gh process between them.
	f.mu.Lock()
	f.mu.Unlock()
	err := githubCommand(args, IO{In: strings.NewReader(""), Out: &out, Err: &errOut}, f.clock)
	r := ghRun{out: out.String(), errOut: errOut.String(), err: err}
	var usage *UsageError
	var exit *ExitError
	switch {
	case errors.As(err, &usage):
		r.code = 2
	case errors.As(err, &exit):
		r.code = exit.Code
	case err != nil:
		r.code = 1
	}
	return r
}
